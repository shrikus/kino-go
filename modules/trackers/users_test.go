package trackers

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"kino-go/core"
)

func userTracker(t *testing.T, st *core.Store, id, kind string) *Tracker {
	t.Helper()
	s, err := newSession(id, "https://"+id+".invalid", "", 1, Account{}, st, time.Second, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	tr := &Tracker{info: Info{ID: id, Type: kind}, s: s, own: &acct{s: s}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	tr.on.Store(true)
	return tr
}

func TestTrackersPerUser(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := core.NewStore(db, t.TempDir(), "trackers")
	priv := userTracker(t, st, "priv", "private")
	pub := userTracker(t, st, "pub", "public")
	bg := context.Background() // background work: the owner's side
	anna := core.WithViewer(bg, core.Viewer{Name: "anna"})
	guest := core.WithViewer(bg, core.Viewer{Name: core.GuestName, Guest: true})

	if !priv.onFor(bg) || !pub.onFor(bg) {
		t.Fatal("the owner's switches")
	}
	if priv.onFor(anna) || !pub.onFor(anna) {
		t.Fatal("a user's defaults: private off, public on")
	}
	// a private tracker not opened by an admin: a plain user's own (their account, no shared cache or index)
	if !priv.allowed(anna) || priv.shared(anna) || !pub.allowed(anna) || !pub.shared(anna) {
		t.Fatal("access: private on a user's own, public shared")
	}
	boss := core.WithViewer(bg, core.Viewer{Name: "boss", Admin: true})
	if !priv.allowed(boss) || !priv.shared(boss) {
		t.Fatal("admins have every private tracker shared")
	}
	kid := core.WithViewer(bg, core.Viewer{Name: "kid", Kids: true})
	if priv.allowed(kid) || priv.allowed(guest) {
		t.Fatal("a child or a guest: no private tracker")
	}
	if err := priv.setOnFor(anna, true); err != nil || !priv.onFor(anna) {
		t.Fatal("a user switches a private tracker on with their own account")
	}
	priv.setOnFor(anna, false)
	st.SetKV(bg, allowKey("priv@anna"), []byte("1"))
	priv.allow.Delete("anna")
	if !priv.shared(anna) {
		t.Fatal("opened by an admin: shared")
	}
	// a public tracker can be closed to a user too
	st.SetKV(bg, allowKey("pub@anna"), []byte("0"))
	pub.allow.Delete("anna")
	if pub.allowed(anna) || pub.onFor(anna) {
		t.Fatal("a public tracker closed to anna")
	}
	st.DeleteKV(bg, allowKey("pub@anna"))
	pub.allow.Delete("anna")
	if priv.onFor(guest) || !pub.onFor(guest) {
		t.Fatal("a guest: public only")
	}
	// a user's own switch and account, apart from the owner's
	if err := priv.setOnFor(anna, true); err != nil || !priv.onFor(anna) || !priv.On() {
		t.Fatalf("anna's switch: %v", err)
	}
	priv.setOnFor(anna, false)
	if priv.onFor(anna) || !priv.onFor(bg) {
		t.Fatal("anna's switch off leaves the owner's on")
	}
	if a := priv.side(anna); a == priv.own || a.user != "anna" || a.s.key != "priv@anna" || a.s.sem != priv.own.s.sem {
		t.Fatalf("anna's side of a private tracker: %+v", a)
	}
	if pub.side(anna) != pub.own {
		t.Fatal("a public tracker: one shared session")
	}
	a := priv.side(anna)
	priv.saveAccount(anna, a, Account{Username: "anna", Password: "pw"})
	if b, ok, _ := st.KV(anna, accountKey("priv@anna")); !ok || len(b) == 0 {
		t.Fatal("anna's account kept under her key")
	}
	if _, ok, _ := st.KV(anna, accountKey("priv")); ok {
		t.Fatal("anna's account landed on the owner's")
	}
	// a removed user leaves nothing behind
	m := &Module{trackers: []*Tracker{priv, pub}}
	priv.setOnFor(anna, true)
	m.forget(bg, "anna")
	if _, ok, _ := st.KV(bg, accountKey("priv@anna")); ok {
		t.Fatal("anna's account after removal")
	}
	if priv.onFor(anna) {
		t.Fatal("anna's switch after removal")
	}
}

// the server's accounts lent to a user: a private tracker opened to them works as the owner's until they set their own
func TestLend(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := core.NewStore(db, t.TempDir(), "trackers")
	l := &lends{store: st}
	priv := userTracker(t, st, "priv", "private")
	priv.lend = l
	bg := context.Background()
	anna := core.WithViewer(bg, core.Viewer{Name: "anna"})
	kid := core.WithViewer(bg, core.Viewer{Name: "kid", Kids: true})

	st.SetKV(bg, lendKey("anna"), []byte("1"))
	st.SetKV(bg, lendKey("kid"), []byte("1"))
	if priv.side(anna) == priv.own || priv.onFor(anna) {
		t.Fatal("lent, but the tracker not opened to her: her own side, off")
	}
	st.SetKV(bg, allowKey("priv@anna"), []byte("1"))
	priv.allow.Delete("anna")
	priv.enabled.Delete("anna")
	if priv.side(anna) != priv.own || !priv.onFor(anna) || !priv.lent(anna) {
		t.Fatal("lent and opened: the owner's side, on")
	}
	if v := priv.accountView(anna); !v.Lent || v.Username != "" {
		t.Fatalf("the owner's login shown to her: %+v", v)
	}
	if priv.accountSide(anna) == priv.own {
		t.Fatal("what she types goes to her own account")
	}
	if priv.side(kid) != priv.own && priv.lentTo(kid) {
		t.Fatal("never a children's profile")
	}
	// her own account wins
	a := priv.accountSide(anna)
	a.s.setAccount(Account{Username: "anna", Password: "pw"})
	if priv.side(anna) != a || priv.lent(anna) {
		t.Fatal("her own account set: hers")
	}
}

// whose login the site takes no more: said to them until an answer comes through or they log in again
func TestLoginLost(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	priv := userTracker(t, core.NewStore(db, t.TempDir(), "trackers"), "priv", "private")
	anna := core.WithViewer(context.Background(), core.Viewer{Name: "anna"})
	a := priv.accountSide(anna)
	refused := func() (int, error) { return 0, ErrLoggedOut }
	if _, err := withLogin(anna, priv, a, refused); err == nil || priv.accountView(anna).LoginLost {
		t.Fatal("no account: there is nothing to lose", err)
	}
	a.s.setAccount(Account{Cookie: "uid=1"})
	if withLogin(anna, priv, a, refused); !priv.accountView(anna).LoginLost {
		t.Fatal("her cookie is taken no more")
	}
	if _, err := withLogin(anna, priv, a, func() (int, error) { return 1, nil }); err != nil || priv.accountView(anna).LoginLost {
		t.Fatal("the site answers again", err)
	}
}
