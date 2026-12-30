package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"
)

var (
	// ErrDuplicate means the product page is already in the coin list.
	ErrDuplicate = errors.New("that page is already being tracked")
	// ErrNotFound means no coin in the list has the given URL.
	ErrNotFound = errors.New("that coin isn't in the list (already removed?)")
)

// Editor changes a coins.yaml file in place. The file stays the only copy of
// the list: every call re-reads it, so hand edits are always picked up. The
// lock covers edits made through this Editor, not those of other programs.
type Editor struct {
	path string
	mu   sync.Mutex
}

// NewEditor returns an Editor for the coins.yaml at path, which need not exist.
func NewEditor(path string) *Editor { return &Editor{path: path} }

// Path returns the file being edited.
func (e *Editor) Path() string { return e.path }

// Coins returns the current list. The error wraps fs.ErrNotExist if there is no
// file yet.
func (e *Editor) Coins() ([]Coin, error) {
	cfg, err := Load(e.path)
	if err != nil {
		return nil, err
	}
	return cfg.Coins, nil
}

// PageKey identifies a product page by host and path. It ignores the query,
// because the Mint adds navigation parameters such as ?listId=... to its links.
func PageKey(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || u.Host == "" {
		return rawURL
	}
	return strings.ToLower(u.Hostname()) + strings.TrimRight(u.Path, "/")
}

// Add appends a coin, creating the file if needed. An empty name is left out.
func (e *Editor) Add(name, rawURL string) error {
	return e.edit(func(coins []Coin, list *yaml.Node) ([]Coin, error) {
		key := PageKey(rawURL)
		for _, c := range coins {
			if PageKey(c.URL) == key {
				return nil, ErrDuplicate
			}
		}
		added := Coin{Name: name, URL: rawURL}
		item := &yaml.Node{Kind: yaml.MappingNode}
		if name != "" {
			item.Content = append(item.Content, stringNode("name"), stringNode(name))
		}
		item.Content = append(item.Content, stringNode("url"), stringNode(rawURL))
		list.Content = append(list.Content, item)
		list.Style &^= yaml.FlowStyle // an emptied list is written as []
		return append(slices.Clone(coins), added), nil
	})
}

// Remove deletes the coin with exactly this URL.
func (e *Editor) Remove(rawURL string) error {
	return e.edit(func(coins []Coin, list *yaml.Node) ([]Coin, error) {
		var keep []Coin
		var nodes []*yaml.Node
		var orphans []string // comments whose coin has gone, awaiting a new home
		for i, c := range coins {
			item := list.Content[i]
			if c.URL == rawURL {
				orphans = append(orphans, comments(item)...)
				continue
			}
			item.HeadComment = joinComments(append(orphans, item.HeadComment)...)
			orphans = nil
			keep = append(keep, c)
			nodes = append(nodes, item)
		}
		if len(keep) == len(coins) {
			return nil, ErrNotFound
		}
		if len(nodes) > 0 {
			last := nodes[len(nodes)-1]
			last.FootComment = joinComments(append([]string{last.FootComment}, orphans...)...)
		} else {
			list.FootComment = joinComments(append([]string{list.FootComment}, orphans...)...)
		}
		list.Content = nodes
		return keep, nil
	})
}

// comments returns the whole-line comments attached to n and its children. The
// parser ties a comment to the nearest coin even when it is about something
// else, such as a commented-out coin, so removing a coin must not drop them.
func comments(n *yaml.Node) []string {
	out := []string{n.HeadComment}
	for _, c := range n.Content {
		out = append(out, comments(c)...)
	}
	return append(out, n.FootComment)
}

func joinComments(parts ...string) string {
	parts = slices.DeleteFunc(parts, func(s string) bool { return s == "" })
	return strings.Join(parts, "\n")
}

func stringNode(s string) *yaml.Node {
	n := &yaml.Node{}
	n.SetString(s)
	return n
}

// edit applies change to the parsed file and writes the result back. change
// gets the current coins with their matching YAML list, and returns the coins
// the edited list should hold.
func (e *Editor) edit(change func([]Coin, *yaml.Node) ([]Coin, error)) error {
	e.mu.Lock()
	defer e.mu.Unlock()

	path := e.path
	if real, err := filepath.EvalSymlinks(path); err == nil {
		path = real // replace the target, not the link
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read config %q: %w", path, err)
	}
	crlf := bytes.Contains(data, []byte("\r\n"))
	data = bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))

	cfg, err := parse(path, data)
	if err != nil {
		return err
	}
	doc, list, err := coinList(data)
	if err != nil {
		return fmt.Errorf("edit config %q: %w", path, err)
	}
	if len(list.Content) != len(cfg.Coins) {
		return fmt.Errorf("edit config %q: unsupported layout; edit the file by hand", path)
	}
	want, err := change(cfg.Coins, list)
	if err != nil {
		return err
	}

	var buf bytes.Buffer
	if doc.Kind == 0 { // nothing but comments, which the parser drops
		buf.Write(data)
		if len(data) > 0 && !bytes.HasSuffix(data, []byte("\n")) {
			buf.WriteByte('\n')
		}
		doc = &yaml.Node{Kind: yaml.MappingNode, Content: []*yaml.Node{stringNode("coins"), list}}
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}

	// Never replace the user's file with something that reads back differently.
	out := buf.Bytes()
	got, err := parse(path, out)
	if err != nil {
		return err
	}
	if !slices.Equal(got.Coins, want) {
		return fmt.Errorf("edit config %q: result did not read back correctly; file left unchanged", path)
	}
	if crlf {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return writeAtomic(path, out)
}

// coinList parses data and returns the document with the node of its coins
// list, adding an empty list if there is none. A document of Kind 0 means data
// holds no YAML content; the returned list is then not attached to it.
func coinList(data []byte) (doc, list *yaml.Node, err error) {
	doc = &yaml.Node{}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(doc); errors.Is(err, io.EOF) {
		return &yaml.Node{}, &yaml.Node{Kind: yaml.SequenceNode}, nil
	} else if err != nil {
		return nil, nil, err
	}
	if err := dec.Decode(&yaml.Node{}); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("file holds more than one YAML document; edit it by hand")
	}

	root := doc.Content[0]
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		return &yaml.Node{}, &yaml.Node{Kind: yaml.SequenceNode}, nil
	}
	if root.Kind != yaml.MappingNode {
		return nil, nil, errors.New("top level is not a mapping")
	}
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value != "coins" {
			continue
		}
		list = root.Content[i+1]
		if list.Kind == yaml.ScalarNode && list.Tag == "!!null" { // "coins:" alone
			list.Kind, list.Tag, list.Value = yaml.SequenceNode, "", ""
		}
		if list.Kind != yaml.SequenceNode {
			return nil, nil, errors.New("coins is not a plain list; edit the file by hand")
		}
		return doc, list, nil
	}
	list = &yaml.Node{Kind: yaml.SequenceNode}
	root.Content = append(root.Content, stringNode("coins"), list)
	return doc, list, nil
}

// writeAtomic replaces path by renaming a finished temp file over it, so a
// reader sees the old file or the new one and never a partial write.
func writeAtomic(path string, data []byte) error {
	mode := fs.FileMode(0o644)
	// A rename can replace a file that is itself read-only, so ask first.
	f, err := os.OpenFile(path, os.O_WRONLY, 0)
	switch {
	case err == nil:
		if info, err := f.Stat(); err == nil {
			mode = info.Mode().Perm()
		}
		f.Close()
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("coin list is not writable: %w", err)
	}

	tmp, err := os.CreateTemp(filepath.Dir(path), ".coins-*.tmp")
	if err != nil {
		return fmt.Errorf("coin list folder is not writable: %w", err)
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(mode)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), path)
	}
	if err != nil {
		return fmt.Errorf("write coin list: %w", err)
	}
	return nil
}
