package trackers

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"kino-go/core"
)

// whoseDrv: a tracker whose .torrent names the session it was taken with
type whoseDrv struct{ *fakeDrv }

func (d whoseDrv) Download(_ context.Context, s *Session, _ string) (*Download, error) {
	return &Download{Torrent: []byte("d8:announce-of-" + s.key + "e")}, nil
}

// A user's .torrent, with their passkey, is nobody else's: not by a ref made to look like their key, nor by a new
// user of their name.
func TestOwnTorrentKept(t *testing.T) {
	w := newWorld(t)
	x, _ := testIndex(t)
	w.priv.index, w.priv.drv = x, whoseDrv{w.drv}
	bg := context.Background()
	x.Upsert(bg, "priv", []Release{{Ref: "1", Title: "A title"}})
	w.open(w.priv, "anna")
	w.open(w.priv, "bob")
	w.priv.lend = &lends{store: w.st}
	w.st.SetKV(bg, lendKey("bob"), []byte("1"))
	w.priv.mine(w.anna, "anna").s.setAccount(Account{Username: "a", Password: "p"})
	if _, err := w.priv.download(w.anna, "1"); err != nil {
		t.Fatal(err)
	}
	keys := w.priv.files.KeysEnding("@anna")
	if len(keys) != 1 {
		t.Fatalf("anna's key: %v of %v", keys, w.priv.files.KeysEnding(""))
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /dl/{tracker}/{ref}", w.m.handleDownload)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/dl/priv/"+url.PathEscape(keys[0]), nil).WithContext(w.bob))
	if rec.Code == 200 {
		t.Fatalf("bob got %s", rec.Body)
	}
	w.priv.dropCached(bg, "anna")
	if left := w.priv.files.KeysEnding("@anna"); len(left) != 0 {
		t.Fatalf("left after anna: %v", left)
	}
}

// Posting to a tracker with the server's account takes a POST: a link on another site's page is a GET.
func TestPagePostsByPost(t *testing.T) {
	w := newWorld(t)
	w.m.byID["priv"] = w.priv
	ctx := core.WithViewer(context.Background(), core.Viewer{Name: "boss", Admin: true})
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("POST", "/m/trackers/priv/page?path=x", strings.NewReader(`{}`)).WithContext(ctx)
	r.SetPathValue("tracker", "priv")
	w.m.handlePage(rec, r)
	if rec.Code != 400 {
		t.Fatalf("an empty form: %d", rec.Code)
	}
}

func TestRemoteOnSite(t *testing.T) {
	site, _ := url.Parse("https://www.tracker.example/")
	x := &remote{site: site}
	for href, want := range map[string]bool{"": true, "about:blank": true, "https://tracker.example/login": true, "https://m.tracker.example/": true,
		"https://tracker.example.evil.org/": false, "https://evil.org/?tracker.example": false, "file:///data/kino.db": false} {
		if x.onSite(href) != want {
			t.Errorf("%q", href)
		}
	}
	if !strings.Contains(firefoxPrefs("127.0.0.1:1", "x"), `"widget.disable_file_pickers", true`) {
		t.Error("file dialogs are on")
	}
}
