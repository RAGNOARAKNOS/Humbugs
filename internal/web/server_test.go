package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ragnoaraknos/Humbugs/internal/config"
	"github.com/ragnoaraknos/Humbugs/internal/model"
	"github.com/ragnoaraknos/Humbugs/internal/store"
)

const (
	urlOld = "https://www.royalmint.com/shop/old/?listId=x"
	urlNew = "https://www.royalmint.com/shop/new/"
)

// newSite returns a dashboard whose store holds one scraped coin (SKU OLD, at
// urlOld). An empty yaml leaves the config file missing.
func newSite(t *testing.T, yaml string, allowEdit bool) (http.Handler, *config.Editor) {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	now := time.Now().UTC()
	if err := st.UpsertCoin("OLD", "Old coin", urlOld, now); err != nil {
		t.Fatal(err)
	}
	if err := st.InsertSnapshot(model.Snapshot{SKU: "OLD", CapturedAt: now, TotalAvailable: 5}); err != nil {
		t.Fatal(err)
	}
	ed := config.NewEditor(filepath.Join(dir, "coins.yaml"))
	if yaml != "" {
		if err := os.WriteFile(ed.Path(), []byte(yaml), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	srv, err := NewServer(st, ed, allowEdit)
	if err != nil {
		t.Fatal(err)
	}
	return srv.Handler(), ed
}

func get(h http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func post(h http.Handler, path string, form url.Values, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for i := 0; i < len(headers); i += 2 {
		r.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func wantBody(t *testing.T, w *httptest.ResponseRecorder, status int, want []string, not ...string) {
	t.Helper()
	body := w.Body.String()
	if w.Code != status {
		t.Errorf("status = %d, want %d", w.Code, status)
	}
	for _, s := range want {
		if !strings.Contains(body, s) {
			t.Errorf("body lacks %q:\n%s", s, body)
		}
	}
	for _, s := range not {
		if strings.Contains(body, s) {
			t.Errorf("body unexpectedly has %q:\n%s", s, body)
		}
	}
}

func count(t *testing.T, ed *config.Editor) int {
	t.Helper()
	coins, err := ed.Coins()
	if err != nil {
		t.Fatal(err)
	}
	return len(coins)
}

func TestAddAndRemove(t *testing.T) {
	h, _ := newSite(t, "coins:\n  - url: https://www.royalmint.com/shop/old\n", true)
	wantBody(t, get(h, "/"), 200, []string{"1 coin(s) tracked", `href="/manage"`}, "no longer tracked", "awaiting first scrape")

	w := post(h, "/manage/add", url.Values{"url": {" " + urlNew + " "}, "name": {" New   <coin> "}}, "Sec-Fetch-Site", "same-origin")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/manage?done=added" {
		t.Fatalf("add = %d to %q\n%s", w.Code, w.Header().Get("Location"), w.Body)
	}
	wantBody(t, get(h, "/manage?done=added"), 200, []string{"Coin added", "New &lt;coin&gt;", `action="manage/add"`, `action="manage/remove"`})
	wantBody(t, get(h, "/"), 200, []string{"2 coin(s) tracked", "New &lt;coin&gt;", "awaiting first scrape"})

	w = post(h, "/manage/remove", url.Values{"url": {"https://www.royalmint.com/shop/old"}})
	if w.Code != http.StatusSeeOther {
		t.Fatalf("remove = %d\n%s", w.Code, w.Body)
	}
	wantBody(t, get(h, "/"), 200, []string{"1 coin(s) tracked", "Old coin", "no longer tracked"})
	wantBody(t, get(h, "/coin/OLD"), 200, []string{"No longer tracked"})
}

func TestRefusedEdits(t *testing.T) {
	h, ed := newSite(t, "coins:\n  - url: "+urlOld+"\n", true)
	for _, bad := range []string{
		"", "nonsense", "http://www.royalmint.com/shop/x", "https://www.royalmint.com/",
		"https://royalmint.com.evil.example/shop/x", "https://evilroyalmint.com/shop/x",
		"https://www.royalmint.com@evil.example/x", "https://user@www.royalmint.com/x",
		"https://www.royalmint.com:8443/x", "https://www.royalmint.com/a b", "file:///etc/passwd",
	} {
		if w := post(h, "/manage/add", url.Values{"url": {bad}}); w.Code != http.StatusBadRequest {
			t.Errorf("add %q = %d, want 400", bad, w.Code)
		}
	}
	// An error page sits at /manage/add, so its form actions need another base.
	wantBody(t, post(h, "/manage/add", url.Values{"url": {urlOld}, "name": {"Kept"}}), http.StatusConflict,
		[]string{"already being tracked", `action="add"`, `value="Kept"`})
	wantBody(t, post(h, "/manage/remove", url.Values{"url": {urlNew}}), http.StatusNotFound, []string{"already removed"})

	good := url.Values{"url": {urlNew}}
	for _, headers := range [][]string{
		{"Sec-Fetch-Site", "cross-site"},
		{"Origin", "https://evil.example"},
	} {
		if w := post(h, "/manage/add", good, headers...); w.Code != http.StatusForbidden {
			t.Errorf("cross-site add with %v = %d, want 403", headers, w.Code)
		}
	}
	if n := count(t, ed); n != 1 {
		t.Errorf("%d coins after refused edits, want 1", n)
	}
}

func TestEditingOff(t *testing.T) {
	h, ed := newSite(t, "coins:\n  - url: "+urlOld+"\n", false)
	for _, path := range []string{"/manage/add", "/manage/remove"} {
		if w := post(h, path, url.Values{"url": {urlOld}}); w.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", path, w.Code)
		}
	}
	if n := count(t, ed); n != 1 {
		t.Errorf("%d coins, want 1", n)
	}
	wantBody(t, get(h, "/manage"), 200, []string{"Editing is off", "/shop/old/"}, "<form")
	wantBody(t, get(h, "/"), 200, []string{"Old coin"}, "/manage")
}

func TestUnreadableCoinList(t *testing.T) {
	h, _ := newSite(t, "", true)
	wantBody(t, get(h, "/"), 200, []string{"Old coin", "1 coin(s) tracked"}, "no longer tracked", "Couldn't read")
	wantBody(t, get(h, "/manage"), 200, []string{"No coins listed"}, `role="alert"`)

	h, _ = newSite(t, "coins: [\n", true)
	wantBody(t, get(h, "/"), 200, []string{"Old coin", "Couldn't read the coin list"}, "no longer tracked")
	wantBody(t, get(h, "/manage"), 200, []string{`role="alert"`})
}
