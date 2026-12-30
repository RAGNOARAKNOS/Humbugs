package web

import (
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"github.com/ragnoaraknos/Humbugs/internal/config"
	"github.com/ragnoaraknos/Humbugs/internal/model"
	"github.com/ragnoaraknos/Humbugs/internal/royalmint"
)

const (
	maxFormBytes = 16 << 10
	maxNameRunes = 120
)

// tracking is the coin list as read for one request. If the list is missing or
// unreadable, known is false and no coin is labelled either way.
type tracking struct {
	known bool
	coins []config.Coin
	err   error // why the list couldn't be read; nil if there is no file
}

func (s *Server) tracking() tracking {
	coins, err := s.coins.Coins()
	if errors.Is(err, fs.ErrNotExist) {
		return tracking{}
	}
	return tracking{known: err == nil, coins: coins, err: err}
}

// untracked reports whether a stored coin has been dropped from the coin list.
func (t tracking) untracked(c model.Coin) bool {
	if !t.known {
		return false
	}
	key := config.PageKey(c.URL)
	for _, tc := range t.coins {
		if config.PageKey(tc.URL) == key {
			return false
		}
	}
	return true
}

// coinRow is a stored coin plus whether it is still in the coin list.
type coinRow struct {
	model.Coin
	Untracked bool
}

// split labels the stored coins and returns the listed ones that have no stored
// data yet. The store only learns of a coin when it is first scraped.
func (t tracking) split(stored []model.Coin) (rows []coinRow, pending []config.Coin) {
	seen := make(map[string]bool, len(stored))
	for _, c := range stored {
		seen[config.PageKey(c.URL)] = true
		rows = append(rows, coinRow{Coin: c, Untracked: t.untracked(c)})
	}
	for _, c := range t.coins {
		if !seen[config.PageKey(c.URL)] {
			pending = append(pending, c)
		}
	}
	return rows, pending
}

// managePage is the data for manage.html.
type managePage struct {
	AllowEdit bool
	Path      string
	Coins     []config.Coin
	Notice    string
	Error     string
	// Base prefixes the form actions. They are relative so that they also work
	// behind a proxy serving Humbugs under a sub-path, and so depend on whether
	// the page is shown at /manage or, after an error, at /manage/add.
	Base      string
	Name, URL string // add form values, kept after an error
}

func (s *Server) handleManage(w http.ResponseWriter, r *http.Request) {
	page := managePage{Base: "manage/"}
	switch r.URL.Query().Get("done") {
	case "added":
		page.Notice = "Coin added. It will appear on the dashboard with data after the next scrape."
	case "removed":
		page.Notice = "Coin removed. It won't be scraped any more, but its history is kept."
	}
	s.renderManage(w, http.StatusOK, page)
}

func (s *Server) handleAdd(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	name := strings.Join(strings.Fields(strings.ToValidUTF8(r.PostFormValue("name"), "")), " ")
	if runes := []rune(name); len(runes) > maxNameRunes {
		name = string(runes[:maxNameRunes])
	}
	url := strings.TrimSpace(r.PostFormValue("url"))

	status, err := http.StatusBadRequest, royalmint.CheckURL(url)
	if err == nil {
		err = s.coins.Add(name, url)
		status = editStatus(err)
	}
	if err != nil {
		s.renderManage(w, status, managePage{Error: err.Error(), Name: name, URL: url})
		return
	}
	http.Redirect(w, r, "/manage?done=added", http.StatusSeeOther)
}

func (s *Server) handleRemove(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := s.coins.Remove(r.PostFormValue("url")); err != nil {
		s.renderManage(w, editStatus(err), managePage{Error: err.Error()})
		return
	}
	http.Redirect(w, r, "/manage?done=removed", http.StatusSeeOther)
}

func editStatus(err error) int {
	switch {
	case errors.Is(err, config.ErrDuplicate):
		return http.StatusConflict
	case errors.Is(err, config.ErrNotFound):
		return http.StatusNotFound
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) renderManage(w http.ResponseWriter, status int, page managePage) {
	tr := s.tracking()
	page.AllowEdit, page.Path, page.Coins = s.allowEdit, s.coins.Path(), tr.coins
	if tr.err != nil && page.Error == "" {
		page.Error = tr.err.Error()
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	s.render(w, "manage.html", page)
}
