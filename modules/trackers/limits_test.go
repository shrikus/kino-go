package trackers

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/core/source"
)

// the trackers' status: a search's words never in an error; errors for admins alone, the trackers open to them for others
func TestStatusNoSearches(t *testing.T) {
	w := newWorld(t)
	err := &url.Error{Op: "Get", URL: "https://priv.invalid/browse.php?s=tajna", Err: errors.New("connection refused")}
	for _, tr := range w.m.trackers {
		tr.health.record(err, 0, 0)
	}
	if e := w.pub.Status().LastError; !strings.Contains(e, "https://priv.invalid") || !strings.Contains(e, "connection refused") || strings.Contains(e, "tajna") {
		t.Fatal(e)
	}
	var h health
	h.restore(savedHealth{LastErr: err.Error()}) // kept from before
	if strings.Contains(h.lastErr, "tajna") {
		t.Fatal(h.lastErr)
	}
	list := func(ctx context.Context) (ids string, errs int) {
		var out []HealthState
		json.Unmarshal(serve(w.m.handleStatus, "GET /status", ctx, "GET", "/status", "").Body.Bytes(), &out)
		for _, s := range out {
			ids += s.ID + " "
			if s.LastError != "" {
				errs++
			}
		}
		return ids, errs
	}
	if ids, errs := list(w.admin); ids != "priv pub " || errs != 2 {
		t.Fatal("an admin:", ids, errs)
	}
	for _, ctx := range []context.Context{w.guest, w.kid} {
		if ids, errs := list(ctx); ids != "pub " || errs != 0 {
			t.Fatal("a guest, a child:", ids, errs)
		}
	}
	if w.pub.accountView(w.anna).Error != "" || w.pub.accountView(w.admin).Error == "" {
		t.Fatal("the accounts' errors")
	}
}

// a site that may ask for a code is asked for a file only when somebody found the release: the index, a search's
// answer, a link signed here; an admin for any
func TestCodeSiteKnownOnly(t *testing.T) {
	defer func(d time.Duration) { codeGap = d }(codeGap)
	codeGap = 0
	w := newWorld(t)
	x, _ := testIndex(t)
	x.Upsert(context.Background(), "pub", []Release{{Ref: "5", Title: "Indexed"}})
	w.pub.index, w.pub.drv = x, askingDrv{&captchaDrv{fakeDrv: w.drv}}
	get := func(ctx context.Context, path string) int {
		return serve(w.m.handleDownload, "GET /dl/{tracker}/{ref}", ctx, "GET", path, "").Code
	}
	if c := get(w.guest, "/dl/pub/7"); c != http.StatusNotFound || w.drv.dls != 0 {
		t.Fatal("a made-up release:", c, w.drv.dls)
	}
	if c := get(w.guest, "/dl/pub/5"); c != http.StatusOK {
		t.Fatal("the index's:", c)
	}
	if c := get(nil, "/dl/pub/8?apikey="+w.pub.dlSig("8")); c != http.StatusOK {
		t.Fatal("a signed link:", c)
	}
	w.pub.noteFound([]Release{{Ref: "9"}})
	if c := get(w.anna, "/dl/pub/9"); c != http.StatusOK {
		t.Fatal("a live search's:", c)
	}
	if c := get(w.admin, "/dl/pub/10"); c != http.StatusOK {
		t.Fatal("an admin's:", c)
	}
}

// a release a live search just gave is noted by the search itself
func TestLiveFindNoted(t *testing.T) {
	w := newWorld(t)
	w.pub.drv = askingDrvLive{w.drv}
	defer func(d time.Duration) { codeGap = d }(codeGap)
	codeGap = 0
	if its, err := w.pub.Search(w.anna, source.Query{Text: "x"}); err != nil || len(its) != 1 || !w.pub.found.has("1") {
		t.Fatal(its, err)
	}
}

type askingDrvLive struct{ *fakeDrv }

func (askingDrvLive) AsksCode(context.Context, *Session) (bool, error) { return false, nil }

// files asked of a site for one viewer: so many, then no more; the kept ones and other viewers' go on
func TestFileRate(t *testing.T) {
	w := newWorld(t)
	get := func(ctx context.Context, ref string) int {
		return serve(w.m.handleDownload, "GET /dl/{tracker}/{ref}", ctx, "GET", "/dl/pub/"+ref, "").Code
	}
	if c := get(w.bob, "1"); c != http.StatusOK {
		t.Fatal(c)
	}
	for fileRate.Allow("user/bob") {
	}
	if c := get(w.bob, "2"); c != http.StatusTooManyRequests {
		t.Fatal("over the rate:", c)
	}
	if a, b, c := get(w.bob, "1"), get(w.anna, "3"), get(w.admin, "4"); a != 200 || b != 200 || c != 200 {
		t.Fatal(a, b, c)
	}
}

// a viewer over their searches: the index answers, no site is asked, now or behind
func TestIndexOnly(t *testing.T) {
	w := newWorld(t)
	ctx := IndexOnly(w.anna)
	if _, err := w.pub.Search(ctx, source.Query{Text: "film"}); !errors.Is(err, errTooOften) {
		t.Fatal("no index:", err)
	}
	x, _ := testIndex(t)
	x.Upsert(context.Background(), "pub", []Release{{Ref: "5", Title: "Film"}})
	w.pub.index, w.pub.indexOn = x, true
	its, err := w.pub.Search(ctx, source.Query{Text: "film"})
	time.Sleep(50 * time.Millisecond)
	if err != nil || len(its) != 1 || len(w.drv.asked()) != 0 {
		t.Fatal("the index:", its, err)
	}
}

// a children's device on the owner's account: no private tracker, no browser of the server's, no settings
func TestKidsDeviceOfOwner(t *testing.T) {
	w := newWorld(t)
	kid := core.WithViewer(context.Background(), core.Viewer{Name: core.Owner(), Kids: true, KidsDevice: true})
	if w.priv.onFor(kid) || !w.pub.onFor(kid) {
		t.Fatal("the private one is on, or the public one off")
	}
	if its, _ := w.priv.Search(kid, source.Query{Text: "x"}); len(its) != 0 {
		t.Fatal("found on a private tracker")
	}
	w.pub.drv = askingDrvLive{w.drv}
	for _, h := range []http.HandlerFunc{w.m.handleRemoteStart, w.m.handleSetFLOnly, w.m.handleIndexMine} {
		if c := serve(h, "POST /{tracker}/x", kid, "POST", "/pub/x", `{"id":"pub"}`).Code; c != http.StatusForbidden {
			t.Fatal(c)
		}
	}
}

// an account's cookie goes to its site and that one's subdomains, not to where a page of it leads
func TestCookieStaysHome(t *testing.T) {
	got := map[string]string{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got[r.Host] = r.Header.Get("Cookie") }))
	defer srv.Close()
	w := newWorld(t)
	s := w.priv.own.s.forUser("anna", Account{Cookie: "uid=SECRET"})
	base, _ := url.Parse("http://www.site.test/")
	s.base.Store(base)
	tr := &http.Transport{Proxy: func(*http.Request) (*url.URL, error) { return url.Parse(srv.URL) }}
	s.client.Transport = tr
	for _, u := range []string{"http://www.site.test/a", "http://dl.site.test/a", "http://retre.test/a", "http://evilsite.test/a"} {
		if _, _, err := s.Fetch(context.Background(), u); err != nil {
			t.Fatal(err)
		}
	}
	if got["www.site.test"] != "uid=SECRET" || got["dl.site.test"] != "uid=SECRET" || got["retre.test"] != "" || got["evilsite.test"] != "" {
		t.Fatal(got)
	}
}

// where the login browser is: every window's and tab's page counts; not known — not on the site
func TestRemoteEveryPage(t *testing.T) {
	fx := &firefox{dir: t.TempDir()}
	site, _ := url.Parse("https://www.site.test/")
	x := &remote{fx: fx, site: site, backAt: time.Now()} // just sent back: no key pressed here
	file := filepath.Join(fx.dir, "sessionstore-backups", "recovery.jsonlz4")
	os.MkdirAll(filepath.Dir(file), 0o755)
	show := func(js string) {
		// one LZ4 block of literals alone
		b := append([]byte("mozLz40\x00"), binary.LittleEndian.AppendUint32(nil, uint32(len(js)))...)
		b = append(b, 0xf0)
		n := len(js) - 15
		for ; n >= 255; n -= 255 {
			b = append(b, 255)
		}
		os.WriteFile(file, append(append(b, byte(n)), js...), 0o600)
	}
	tab := func(u string) string { return `{"index":1,"entries":[{"url":"` + u + `"}]}` }
	if x.keepOnSite() {
		t.Fatal("no session yet")
	}
	show(`{"windows":[{"selected":1,"tabs":[` + tab("https://site.test/login") + `]}]}`)
	if !x.keepOnSite() {
		t.Fatal("the login page")
	}
	os.Remove(file) // being replaced
	if !x.keepOnSite() {
		t.Fatal("a moment without the file")
	}
	x.readAt = time.Now().Add(-time.Minute)
	if x.keepOnSite() {
		t.Fatal("not read for a while")
	}
	show(`{"windows":[{"selected":1,"tabs":[` + tab("https://site.test/login") + `,` + tab("https://other.test/") + `]}]}`)
	if x.keepOnSite() {
		t.Fatal("another tab elsewhere")
	}
	show(`{"windows":[{"selected":1,"tabs":[` + tab("https://site.test/login") + `]},{"selected":1,"tabs":[` + tab("https://other.test/") + `]}]}`)
	if x.keepOnSite() {
		t.Fatal("another window elsewhere")
	}
	os.Remove(file)
	if x.keepOnSite() {
		t.Fatal("elsewhere, and then not read")
	}
}
