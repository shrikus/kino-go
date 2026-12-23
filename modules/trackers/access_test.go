package trackers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/core/source"
)

// fakeDrv answers searches and downloads without a site, noting which side (session key) asked
type fakeDrv struct {
	mu   sync.Mutex
	by   []string
	fail map[string]bool // session keys whose searches fail (a broken account)
	dls  int             // downloads asked of the site
}

func (d *fakeDrv) Info() Info { return Info{} }

func (d *fakeDrv) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.by = append(d.by, s.key)
	if d.fail[s.key] {
		return nil, errors.New("broken account")
	}
	return []Release{{Title: q.Text, Ref: "1"}}, nil
}

func (d *fakeDrv) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	d.mu.Lock()
	d.dls++
	d.mu.Unlock()
	return &Download{Torrent: []byte("d" + s.key)}, nil
}

func (d *fakeDrv) asked() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := d.by
	d.by = nil
	return out
}

func (d *fakeDrv) setFail(key string, on bool) {
	d.mu.Lock()
	d.fail[key] = on
	d.mu.Unlock()
}

// world: a private and a public tracker on a fake driver, a cache, the core's user records and a few viewers
type world struct {
	st     *core.Store
	m      *Module
	priv   *Tracker
	pub    *Tracker
	drv    *fakeDrv
	secret []byte

	anna, bob, guest, kid, admin context.Context
}

func newWorld(t *testing.T) *world {
	t.Helper()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	c, err := cache.New(db, t.TempDir(), cache.Config{}, log)
	if err != nil {
		t.Fatal(err)
	}
	bg := context.Background()
	w := &world{st: core.NewStore(db, t.TempDir(), "trackers"), drv: &fakeDrv{fail: map[string]bool{}}}
	if w.secret, err = loadDLSecret(bg, w.st); err != nil || len(w.secret) < 32 {
		t.Fatalf("the signing key: %v", err)
	}
	if again, _ := loadDLSecret(bg, w.st); string(again) != string(w.secret) {
		t.Fatal("the signing key is made once")
	}
	pol := cache.Policy{Fresh: time.Hour, Negative: time.Minute, Timeout: 5 * time.Second}
	mk := func(id, kind string) *Tracker {
		tr := userTracker(t, w.st, id, kind)
		tr.drv = w.drv
		tr.search = c.Namespace("trackers/search/" + id)
		tr.files = c.Namespace("trackers/files/" + id)
		tr.pol, tr.dlPol = pol, cache.Policy{Fresh: time.Hour, File: true, Timeout: 5 * time.Second}
		tr.dlSecret = w.secret
		return tr
	}
	w.priv, w.pub = mk("priv", "private"), mk("pub", "public")
	w.priv.own.s.setAccount(Account{Username: "owner", Password: "pw"})
	auth := core.NewStore(db, t.TempDir(), "core.auth")
	for name, rec := range map[string]string{
		"anna": `{"name":"anna","key":"ka"}`, "bob": `{"name":"bob","key":"kb"}`,
		"kid": `{"name":"kid","kids":true,"key":"kk"}`, "boss": `{"name":"boss","admin":true,"key":"kboss"}`,
	} {
		auth.SetKV(bg, "user/"+name, []byte(rec))
	}
	w.m = &Module{trackers: []*Tracker{w.priv, w.pub}, byID: map[string]*Tracker{"priv": w.priv, "pub": w.pub}, auth: auth,
		dlSecret: w.secret}
	w.anna = core.WithViewer(bg, core.Viewer{Name: "anna", Key: "ka"})
	w.bob = core.WithViewer(bg, core.Viewer{Name: "bob", Key: "kb"})
	w.guest = core.WithViewer(bg, core.Viewer{Name: core.GuestName, Guest: true})
	w.kid = core.WithViewer(bg, core.Viewer{Name: "kid", Kids: true, Key: "kk"})
	w.admin = core.WithViewer(bg, core.Viewer{Name: "boss", Admin: true, Key: "kboss"})
	return w
}

// open: an admin opened tracker tr to user
func (w *world) open(tr *Tracker, user string) {
	w.st.SetKV(context.Background(), allowKey(userKey(tr.ID(), user)), []byte("1"))
	tr.allow.Delete(user)
}

func TestKidsNoPrivate(t *testing.T) {
	w := newWorld(t)
	w.open(w.priv, "kid") // an admin opened it anyway
	if w.priv.allowed(w.kid) || w.priv.shared(w.kid) || w.priv.onFor(w.kid) {
		t.Fatal("a children's profile never has a private tracker")
	}
	if !w.pub.allowed(w.kid) || !w.pub.onFor(w.kid) {
		t.Fatal("a children's profile has the public ones")
	}
}

// the shared cache stands for the owner's side: an opened user with no account, or a broken one, neither searches
// for everybody as themselves nor leaves their failure to everybody
func TestSharedCacheSides(t *testing.T) {
	w := newWorld(t)
	w.open(w.priv, "anna")
	w.open(w.priv, "bob")

	// anna has no account: the shared search goes as the owner's side
	if rels, _, err := w.priv.query(w.anna, "one", nil); err != nil || len(rels) != 1 {
		t.Fatalf("anna without an account: %v %v", rels, err)
	}
	if by := w.drv.asked(); len(by) != 1 || by[0] != "priv" {
		t.Fatalf("searched as %v, want the owner's side", by)
	}
	// bob gets the shared cache
	if _, meta, err := w.priv.query(w.bob, "one", nil); err != nil || !meta.Hit || len(w.drv.asked()) != 0 {
		t.Fatalf("bob: the shared cache (%v, %+v)", err, meta)
	}

	// anna's account is broken: the owner's side tries, and the answer is everybody's
	w.priv.side(w.anna).s.setAccount(Account{Username: "anna", Password: "bad"})
	w.drv.setFail("priv@anna", true)
	if rels, _, err := w.priv.query(w.anna, "two", nil); err != nil || len(rels) != 1 {
		t.Fatalf("anna's broken account: %v %v", rels, err)
	}
	if by := w.drv.asked(); len(by) != 2 || by[0] != "priv@anna" || by[1] != "priv" {
		t.Fatalf("searched as %v, want anna's then the owner's", by)
	}

	// both fail: the failure is remembered, but bob (with a working account) searches on his own then
	w.drv.setFail("priv", true)
	if _, _, err := w.priv.query(w.anna, "three", nil); err == nil {
		t.Fatal("anna and the owner both failing")
	}
	w.drv.asked()
	w.priv.side(w.bob).s.setAccount(Account{Username: "bob", Password: "pw"})
	if rels, _, err := w.priv.query(w.bob, "three", nil); err != nil || len(rels) != 1 {
		t.Fatalf("bob after anna's failure: %v %v", rels, err)
	}
	if by := w.drv.asked(); len(by) != 1 || by[0] != "priv@bob" {
		t.Fatalf("searched as %v, want bob's own", by)
	}
}

// a removed or renamed user's own search results and .torrent files leave the cache
func TestForgetDropsCache(t *testing.T) {
	w := newWorld(t)
	bg := context.Background()
	put := func(ns *cache.Namespace, key string) {
		if err := ns.Put(key, []byte(`[]`), cache.Policy{Fresh: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	has := func(ns *cache.Namespace, key string) bool {
		_, _, ok := ns.Peek(key, cache.Policy{Fresh: time.Hour})
		return ok
	}
	put(w.priv.search, "1|x||@anna")
	put(w.priv.search, "1|x|")
	put(w.priv.search, "1|x||@xanna")
	put(w.priv.files, "10@anna")
	put(w.priv.files, "10")
	put(w.priv.files, "10@bob")
	w.m.forget(bg, "anna")
	if has(w.priv.search, "1|x||@anna") || has(w.priv.files, "10@anna") {
		t.Fatal("anna's cache after removal")
	}
	if !has(w.priv.search, "1|x|") || !has(w.priv.search, "1|x||@xanna") || !has(w.priv.files, "10") || !has(w.priv.files, "10@bob") {
		t.Fatal("somebody else's cache went too")
	}
	w.m.moveUser(bg, "bob", "rob")
	if has(w.priv.files, "10@bob") {
		t.Fatal("bob's files under his old name")
	}
}

func TestAuthorizedNeedsUser(t *testing.T) {
	m := &Module{}
	r := httptest.NewRequest("GET", "/dl/pub/1?apikey=anything", nil)
	if m.authorized(r) || m.adminOnly(r) {
		t.Fatal("a made-up key passed")
	}
	r = r.WithContext(core.WithViewer(r.Context(), core.Viewer{Name: "anna"}))
	if !m.authorized(r) || m.adminOnly(r) {
		t.Fatal("a user: authorized, not an admin")
	}
	r = r.WithContext(core.WithViewer(r.Context(), core.Viewer{Name: "boss", Admin: true}))
	if !m.adminOnly(r) {
		t.Fatal("an admin")
	}
}

// serve runs h behind a mux as ctx's viewer (a nil ctx: nobody)
func serve(h http.HandlerFunc, pattern string, ctx context.Context, method, target, body string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	mux.HandleFunc(pattern, h)
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	if ctx != nil {
		if v, ok := core.ViewerOf(ctx); ok {
			r = r.WithContext(core.WithViewer(r.Context(), v))
		}
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, r)
	return rec
}

func TestDownloadAccess(t *testing.T) {
	w := newWorld(t)
	dl := func(ctx context.Context, target string) int {
		return serve(w.m.handleDownload, "GET /dl/{tracker}/{ref}", ctx, "GET", target, "").Code
	}
	// a public tracker closed to anna: not hers to download from
	w.st.SetKV(context.Background(), allowKey("pub@anna"), []byte("0"))
	w.pub.allow.Delete("anna")
	if c := dl(w.anna, "/dl/pub/1"); c != http.StatusForbidden {
		t.Fatalf("a closed tracker: %d", c)
	}
	if c := dl(w.bob, "/dl/pub/1"); c != 200 {
		t.Fatalf("bob: %d", c)
	}
	if c := dl(w.kid, "/dl/priv/1"); c != http.StatusForbidden {
		t.Fatalf("a children's profile, a private tracker: %d", c)
	}
	// a guest's link: the file's own signature, a public tracker's only
	sig := w.pub.dlSig("a b")
	if c := dl(nil, "/dl/pub/a%20b?apikey="+sig); c != 200 {
		t.Fatalf("a signed public file: %d", c)
	}
	if c := dl(nil, "/dl/pub/2?apikey="+sig); c != http.StatusUnauthorized {
		t.Fatalf("another file with that signature: %d", c)
	}
	if c := dl(nil, "/dl/priv/1?apikey="+w.priv.dlSig("1")); c != http.StatusUnauthorized {
		t.Fatalf("a signed private file: %d", c)
	}
	if c := dl(nil, "/dl/pub/1?apikey=anything"); c != http.StatusUnauthorized {
		t.Fatalf("a made-up key: %d", c)
	}
}

func TestLinkKeys(t *testing.T) {
	w := newWorld(t)
	items, err := w.pub.Search(w.guest, source.Query{Text: "x"})
	if err != nil || len(items) != 1 || items[0].Torrent.Link != "/dl/pub/1?apikey="+w.pub.dlSig("1") {
		t.Fatalf("a guest's search: %+v %v", items, err)
	}
	items, _ = w.pub.Search(w.anna, source.Query{Text: "x"})
	if len(items) != 1 || items[0].Torrent.Link != "/dl/pub/1" {
		t.Fatalf("anna's search (her key is the caller's to add): %+v", items)
	}
}

func TestAccessAPI(t *testing.T) {
	w := newWorld(t)
	get := func(user string) (int, []accessView) {
		rec := serve(w.m.handleAccess, "GET /access", w.admin, "GET", "/access?user="+user, "")
		var out []accessView
		json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	set := func(user, id string, allowed bool) int {
		b, _ := json.Marshal(map[string]any{"user": user, "id": id, "allowed": allowed})
		return serve(w.m.handleSetAccess, "POST /access", w.admin, "POST", "/access", string(b)).Code
	}
	if c, _ := get("ghost"); c != http.StatusNotFound {
		t.Fatalf("an unknown user's card: %d", c)
	}
	if c := set("ghost", "priv", true); c != http.StatusNotFound {
		t.Fatalf("opening a tracker to nobody: %d", c)
	}
	if _, ok, _ := w.st.KV(context.Background(), allowKey("priv@ghost")); ok {
		t.Fatal("kept for nobody")
	}
	if c := set(core.GuestName, "pub", false); c != http.StatusNotFound {
		t.Fatalf("the guest is nobody's to set up: %d", c)
	}
	c, out := get("kid")
	if c != 200 || len(out) != 2 || out[0].ID != "priv" || !out[0].Locked || out[0].Allowed || out[1].Locked || !out[1].Allowed {
		t.Fatalf("the kid's card: %d %+v", c, out)
	}
	if c := set("kid", "priv", true); c != http.StatusBadRequest {
		t.Fatalf("opening a private tracker to a kid: %d", c)
	}
	if _, out := get("boss"); len(out) == 0 || !out[0].Allowed {
		t.Fatal("an admin's card: every tracker open (from the record, not the query)")
	}
	// closing a public tracker switches it off; reopening gives it back on
	if c := set("anna", "pub", false); c != 200 || w.pub.onFor(w.anna) {
		t.Fatalf("closed: %d", c)
	}
	if c := set("anna", "pub", true); c != 200 || !w.pub.onFor(w.anna) {
		t.Fatalf("reopened: %d, on %v", c, w.pub.onFor(w.anna))
	}
}

// a request given up before the store answered leaves nothing behind: no default is remembered over what is kept
func TestUnreadNotRemembered(t *testing.T) {
	w := newWorld(t)
	bg := context.Background()
	w.st.SetKV(bg, allowKey("pub@anna"), []byte("0"))
	w.open(w.priv, "bob")
	kept, _ := json.Marshal(storedAccount{Username: "anna", Password: "pw"})
	w.st.SetKV(bg, accountKey("priv@anna"), kept)
	w.st.SetKV(bg, enabledKey("priv@anna"), []byte("1"))
	w.st.SetKV(bg, lendKey("bob"), []byte("1"))
	l := &lends{store: w.st}
	w.priv.lend, w.pub.lend = l, l
	for _, v := range []context.Context{w.anna, w.bob} {
		dead, cancel := context.WithCancel(v)
		cancel()
		if w.pub.allowed(dead) {
			t.Fatal("let in unread")
		}
		w.pub.onFor(dead)
		w.priv.onFor(dead)
		a := w.priv.side(dead)
		if a == w.priv.own {
			t.Fatal("unread: given the owner's account")
		}
		if err := w.priv.saveAccount(bg, a, Account{}); err == nil {
			t.Fatal("saved over an unread account")
		}
	}
	if w.pub.allowed(w.anna) || !w.priv.onFor(w.anna) || !w.priv.side(w.anna).hasAccount() {
		t.Fatal("anna:", w.pub.allowed(w.anna), w.priv.onFor(w.anna), w.priv.side(w.anna).hasAccount())
	}
	if !w.priv.onFor(w.bob) || w.priv.side(w.bob) != w.priv.own {
		t.Fatal("bob's lent account lost")
	}
}

// what a search answers holds nobody's passkey
func TestItemNoPasskey(t *testing.T) {
	w := newWorld(t)
	h := strings.Repeat("ab", 20)
	b, _ := json.Marshal(w.priv.item(Release{Ref: "1", Title: "Film", Details: "https://x.invalid/details.php?id=1&passkey=s3cret",
		Magnet: "magnet:?xt=urn:btih:" + h + "&dn=Film&tr=" + url.QueryEscape("https://t.invalid/announce?passkey=s3cret")}))
	if strings.Contains(string(b), "s3cret") || !strings.Contains(string(b), h) {
		t.Fatal(string(b))
	}
	if d := w.priv.item(Release{Ref: "1", Details: "https://x.invalid/viewtopic.php?t=1"}).Torrent.Details; d == "" {
		t.Fatal("a release's page dropped")
	}
}
