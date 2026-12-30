package config

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	urlA = "https://www.royalmint.com/shop/a/?listId=x&listName=A%20B"
	urlB = "https://www.royalmint.com/shop/b/"
	urlC = "https://www.royalmint.com/shop/c/"
)

const sample = `# Top comment
coins:
  # about A
  - name: Coin A # inline
    url: ` + urlA + `

  # - name: Parked
  #   url: https://www.royalmint.com/shop/parked/

  - url: ` + urlB + `
  # after B

# End comment
`

func newEditor(t *testing.T, content string) *Editor {
	t.Helper()
	path := filepath.Join(t.TempDir(), "coins.yaml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return NewEditor(path)
}

func read(t *testing.T, e *Editor) string {
	t.Helper()
	data, err := os.ReadFile(e.Path())
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func wantCoins(t *testing.T, e *Editor, want ...Coin) {
	t.Helper()
	got, err := e.Coins()
	if err != nil {
		t.Fatalf("Coins: %v", err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("Coins = %+v, want %+v\nfile:\n%s", got, want, read(t, e))
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestEditKeepsComments(t *testing.T) {
	e := newEditor(t, sample)
	check := func(step string) {
		t.Helper()
		got := read(t, e)
		for _, c := range []string{"# Top comment", "# about A", "# - name: Parked", "#   url: https://www.royalmint.com/shop/parked/", "# after B", "# End comment"} {
			if n := strings.Count(got, c); n != 1 {
				t.Errorf("after %s: %q appears %d times, want 1\nfile:\n%s", step, c, n, got)
			}
		}
	}
	name := `Odd: "name" #1 £5`
	must(t, e.Add(name, urlC))
	check("add")
	wantCoins(t, e, Coin{"Coin A", urlA}, Coin{"", urlB}, Coin{name, urlC})
	for _, u := range []string{urlB, urlA, urlC} {
		must(t, e.Remove(u))
		check("remove " + u)
	}
	wantCoins(t, e)
	must(t, e.Add("", urlB))
	check("add to emptied list")
	wantCoins(t, e, Coin{"", urlB})
}

func TestAddRejectsDuplicatePage(t *testing.T) {
	e := newEditor(t, sample)
	for _, u := range []string{urlA, "https://WWW.royalmint.com/shop/a", "https://www.royalmint.com/shop/a/?listId=other"} {
		if err := e.Add("", u); !errors.Is(err, ErrDuplicate) {
			t.Errorf("Add(%q) = %v, want ErrDuplicate", u, err)
		}
	}
	if err := e.Remove(urlC); !errors.Is(err, ErrNotFound) {
		t.Errorf("Remove(unknown) = %v, want ErrNotFound", err)
	}
	if got := read(t, e); got != sample {
		t.Errorf("refused edits changed the file:\n%s", got)
	}
}

func TestAddToEmptyForms(t *testing.T) {
	for name, content := range map[string]string{
		"empty": "", "comments only": "# mine", "null list": "# mine\ncoins:\n",
		"flow list": "coins: []\n", "no coins key": "other: 1\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEditor(t, content)
			must(t, e.Add("C", urlC))
			wantCoins(t, e, Coin{"C", urlC})
			if strings.Contains(content, "# mine") && !strings.Contains(read(t, e), "# mine") {
				t.Errorf("comment lost:\n%s", read(t, e))
			}
		})
	}
	t.Run("missing file", func(t *testing.T) {
		e := NewEditor(filepath.Join(t.TempDir(), "coins.yaml"))
		if _, err := e.Coins(); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("Coins = %v, want ErrNotExist", err)
		}
		must(t, e.Add("C", urlC))
		wantCoins(t, e, Coin{"C", urlC})
	})
}

func TestHandEditBetweenWebEdits(t *testing.T) {
	e := newEditor(t, "coins:\r\n  - url: "+urlA+"\r\n")
	must(t, e.Add("", urlB))
	byHand := read(t, e) + "  - name: By hand\r\n    url: " + urlC + "\r\n"
	must(t, os.WriteFile(e.Path(), []byte(byHand), 0o644))
	must(t, e.Remove(urlA))
	wantCoins(t, e, Coin{"", urlB}, Coin{"By hand", urlC})
	if got := read(t, e); strings.Count(got, "\n") != strings.Count(got, "\r\n") {
		t.Errorf("CRLF line endings not kept: %q", got)
	}
}

func TestRefusedEditLeavesFileAlone(t *testing.T) {
	for name, content := range map[string]string{
		"invalid yaml":  "coins: [\n",
		"missing url":   "coins:\n  - name: x\n",
		"two documents": "coins: []\n---\ncoins: []\n",
	} {
		t.Run(name, func(t *testing.T) {
			e := newEditor(t, content)
			if err := e.Add("", urlC); err == nil {
				t.Error("Add succeeded, want an error")
			}
			if got := read(t, e); got != content {
				t.Errorf("file changed to %q", got)
			}
		})
	}
	t.Run("read-only file", func(t *testing.T) {
		e := newEditor(t, sample)
		must(t, os.Chmod(e.Path(), 0o444))
		t.Cleanup(func() { os.Chmod(e.Path(), 0o644) })
		if f, err := os.OpenFile(e.Path(), os.O_WRONLY, 0); err == nil {
			f.Close()
			t.Skip("running as a user that ignores file permissions")
		}
		if err := e.Add("", urlC); !errors.Is(err, os.ErrPermission) {
			t.Errorf("Add = %v, want ErrPermission", err)
		}
		if got := read(t, e); got != sample {
			t.Errorf("file changed to %q", got)
		}
	})
}
