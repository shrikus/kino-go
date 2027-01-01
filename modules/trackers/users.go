package trackers

// Trackers per user. Every user has their own side of a tracker: switched on or off, and for a private tracker their
// own account (login, password or cookie) with its own session — the .torrent files they get carry their own
// passkey, never somebody else's. The owner (the oldest admin, core.Owner) has the server's own side: the accounts
// from the config and from before users, used by the background index too. Public trackers have one shared session
// (no account) and are open to everybody, on by default — unless an admin closed one to a user. A private tracker
// is off for a user until they switch it on with their own account, and then it is theirs in one of two ways:
// opened to them by an admin (/m/trackers/access; admins have every one opened) — the shared side: search results
// cached for everybody and the index; not opened (or closed again) — on their own: searched live with their account,
// results cached for them only, the index neither read nor fed. A guest has the public ones only; a children's
// profile the public ones without 18+ (never a private one, whatever an admin opened).
//
//	GET  /m/trackers/access?user=NAME   [{id, name, private, adult, allowed, enabled, locked}]  a user's access (admin);
//	                                    locked: never theirs (a children's profile: private and 18+ ones)
//	POST /m/trackers/access             {"user", "id", "allowed"}  open or close a tracker to them  (admin); reopening
//	                                    a public one gives it back switched on
//
// Requests to a site share one limit whoever makes them (the site counts our address, not our users).

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
)

func allowKey(key string) string { return "allow/" + key }

// allowed: ctx's user may use the tracker — the owner and admins every one; a guest the public ones; a children's
// profile the public ones without 18+; another user a public one unless an admin closed it to them, a private one
// always (with their own account; shared says how).
func (t *Tracker) allowed(ctx context.Context) bool {
	v, _ := ownerOf(ctx)
	if t.lockedFor(v) {
		return false
	}
	if t.private() && !v.Guest {
		return true // on their own account at least
	}
	return t.shared(ctx)
}

// lockedFor: never v's, whatever an admin opened — a children's profile has no private and no adult trackers
func (t *Tracker) lockedFor(v core.Viewer) bool {
	return v.Kids && (t.Adult() || t.private())
}

// shared: ctx's user has the tracker's shared side — the owner and admins every one; a guest the public ones; another
// user a public one unless an admin closed it to them, a private one when an admin opened it. A private one not
// shared is the user's own: live searches only, cached for them alone (query).
func (t *Tracker) shared(ctx context.Context) bool {
	v, owner := ownerOf(ctx)
	if t.lockedFor(v) {
		return false
	}
	if owner || v.Admin {
		return true
	}
	if v.Guest {
		return !t.private()
	}
	return t.allowedFor(ctx, v.Name)
}

func (t *Tracker) allowedFor(ctx context.Context, user string) bool {
	if a, ok := t.allow.Load(user); ok {
		return a.(bool)
	}
	a := !t.private() // the default: public open, private closed
	b, ok, err := t.own.s.store.KV(ctx, allowKey(userKey(t.ID(), user)))
	if err != nil {
		return false // not known (a cancelled request): closed, and asked again the next time
	}
	if ok {
		a = string(b) == "1"
	}
	t.allow.Store(user, a)
	return a
}

// acct is one user's side of a tracker: their session and login state.
type acct struct {
	user string // "" = the owner's (the server's own)
	s    *Session
	// unread: what is kept for them could not be read; for one request only, nothing is saved over it
	unread bool

	loginMu      sync.Mutex
	loginAt      time.Time
	loginBlocked time.Time
	loginErr     error
	// lost: the site took the session no more and logging in again did not work (or there is nothing to log in with);
	// until an answer comes through, or a new login
	lost atomic.Bool
}

// usable: side a can search as itself — it has something to log in with (a login and a password, a cookie, a kept
// session) and its login is not blocked after a failure. A login under way counts as usable: it ends either way.
func (a *acct) usable() bool {
	if a.loginMu.TryLock() {
		blocked := time.Now().Before(a.loginBlocked)
		a.loginMu.Unlock()
		if blocked {
			return false
		}
	}
	acc := a.s.account()
	return acc.Username != "" && acc.Password != "" || acc.Cookie != "" || len(a.s.jar.Cookies(a.s.Base())) > 0
}

func (t *Tracker) private() bool { return t.info.Type != "public" }

// ownerOf: ctx acts for the owner (or for nobody: background work, the module's own API key)
func ownerOf(ctx context.Context) (core.Viewer, bool) {
	v, ok := core.ViewerOf(ctx)
	return v, !ok || v.Name == core.Owner()
}

// side: the account ctx's user works with — the owner's for the owner, for public trackers and for background
// work; a user's own for a private tracker, or the owner's when the server's accounts are lent to them and they have
// none of their own (lend.go).
func (t *Tracker) side(ctx context.Context) *acct {
	a := t.accountSide(ctx)
	if a != t.own && !a.unread && !a.hasAccount() && t.lentTo(ctx) {
		return t.own
	}
	return a
}

// accountSide: the account ctx's user sets up — the owner's for the owner and for public trackers, a user's own for a
// private tracker (lent or not: what they type is theirs)
func (t *Tracker) accountSide(ctx context.Context) *acct {
	v, owner := ownerOf(ctx)
	if owner || !t.private() {
		return t.own
	}
	return t.mine(ctx, v.Name)
}

// mine: user's own side of the tracker (their account and session)
func (t *Tracker) mine(ctx context.Context, user string) *acct {
	if a, ok := t.users.Load(user); ok {
		return a.(*acct)
	}
	acc := Account{}
	err := applyStored(ctx, t.own.s.store, userKey(t.ID(), user), &acc)
	a := &acct{user: user, s: t.own.s.forUser(user, acc)}
	if err == nil {
		err = a.s.loadCookies(ctx)
	}
	if err != nil {
		a.unread = true
		return a
	}
	got, _ := t.users.LoadOrStore(user, a)
	return got.(*acct)
}

// userKey: where a user's own state of tracker id is kept ("account/<key>", "enabled/<key>", cookies)
func userKey(id, user string) string { return id + "@" + user }

// onFor: the tracker is switched on for ctx's user. The owner: the server's switch (the config, Settings). Others:
// their own switch, by default on for a public tracker and off for a private one; a guest: public ones only.
// OnFor: the tracker is switched on for ctx's user (and theirs to use) — other modules ask it (adult: «Клубничка»)
func (t *Tracker) OnFor(ctx context.Context) bool { return t.onFor(ctx) }

func (t *Tracker) onFor(ctx context.Context) bool {
	v, owner := ownerOf(ctx)
	if t.lockedFor(v) {
		return false // the owner's account on a children's device too
	}
	if owner {
		return t.On()
	}
	if !t.allowed(ctx) {
		return false
	}
	kept, ok := t.enabled.Load(v.Name)
	if !ok {
		b, set, err := t.own.s.store.KV(ctx, enabledKey(userKey(t.ID(), v.Name)))
		if err != nil {
			return false // not known (a cancelled request): asked again the next time
		}
		if set {
			kept = string(b) == "1"
		}
		t.enabled.Store(v.Name, kept)
	}
	if on, set := kept.(bool); set {
		return on
	}
	return !t.private() || t.lentTo(ctx) // a private one: on while the server's account is lent
}

// setOnFor switches the tracker for ctx's user
func (t *Tracker) setOnFor(ctx context.Context, on bool) error {
	v, owner := ownerOf(ctx)
	val := "0"
	if on {
		val = "1"
	}
	if owner {
		if err := t.own.s.store.SetKV(ctx, enabledKey(t.ID()), []byte(val)); err != nil {
			return err
		}
		t.on.Store(on)
		return nil
	}
	if err := t.own.s.store.SetKV(ctx, enabledKey(userKey(t.ID(), v.Name)), []byte(val)); err != nil {
		return err
	}
	t.enabled.Store(v.Name, on)
	return nil
}

var errUnread = errors.New("аккаунт не прочитан, попробуйте ещё раз")

// saveAccount keeps an account for side a (the owner's under the tracker's own key)
func (t *Tracker) saveAccount(ctx context.Context, a *acct, acc Account) error {
	if a.unread {
		return errUnread
	}
	key := t.ID()
	if a.user != "" {
		key = userKey(t.ID(), a.user)
	}
	b, _ := json.Marshal(storedAccount{Username: acc.Username, Password: acc.Password, Cookie: acc.Cookie, UserAgent: acc.UserAgent})
	return t.own.s.store.SetKV(ctx, accountKey(key), b)
}

// moveUser moves what the trackers keep for a renamed user
func (m *Module) moveUser(ctx context.Context, from, to string) {
	if m.h != nil {
		if v, ok, _ := m.h.Store().KV(ctx, "index/mine@"+from); ok { // their own index switch
			m.h.Store().SetKV(ctx, "index/mine@"+to, v)
			m.h.Store().DeleteKV(ctx, "index/mine@"+from)
		}
		if v, ok, _ := m.h.Store().KV(ctx, lendKey(from)); ok { // the server's accounts lent to them
			m.h.Store().SetKV(ctx, lendKey(to), v)
			m.h.Store().DeleteKV(ctx, lendKey(from))
		}
		m.lends.m.Delete(from)
		m.lends.m.Delete(to)
	}
	for _, t := range m.trackers {
		st := t.own.s.store
		a, b := userKey(t.ID(), from), userKey(t.ID(), to)
		for _, pre := range []string{"account/", "enabled/", "allow/", "cookies/", "ua/"} {
			if v, ok, _ := st.KV(ctx, pre+a); ok {
				st.SetKV(ctx, pre+b, v)
				st.DeleteKV(ctx, pre+a)
			}
		}
		t.users.Delete(from) // their side comes back under the new name, from the store
		t.enabled.Delete(from)
		t.allow.Delete(from)
		t.dropCached(ctx, from) // keyed by the old name: fetched again under the new one
	}
}

// forget drops what the trackers keep for a removed user
func (m *Module) forget(ctx context.Context, user string) {
	if m.h != nil {
		m.h.Store().DeleteKV(ctx, "index/mine@"+user)
		m.h.Store().DeleteKV(ctx, lendKey(user))
		m.lends.m.Delete(user)
	}
	for _, t := range m.trackers {
		key := userKey(t.ID(), user)
		st := t.own.s.store
		for _, k := range []string{accountKey(key), enabledKey(key), allowKey(key), "cookies/" + key, "ua/" + key} {
			st.DeleteKV(ctx, k)
		}
		t.users.Delete(user)
		t.enabled.Delete(user)
		t.allow.Delete(user)
		t.dropCached(ctx, user)
	}
}

// dropCached removes what the cache keeps under a user's name: their own search results ("…|@user", query) and their
// .torrent files ("ref#title@user", download — with their passkey), so a new user of the same name never gets them.
func (t *Tracker) dropCached(ctx context.Context, user string) {
	for _, c := range []struct {
		ns     *cache.Namespace
		suffix string
	}{{t.search, "|@" + user}, {t.files, "@" + user}} {
		if c.ns == nil {
			continue
		}
		for _, key := range c.ns.KeysEnding(c.suffix) {
			c.ns.Delete(key)
		}
	}
}

type accessView struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Private bool   `json:"private"`
	Adult   bool   `json:"adult,omitempty"`
	Allowed bool   `json:"allowed"`
	Enabled bool   `json:"enabled"`
	Locked  bool   `json:"locked,omitempty"` // never theirs: a children's profile's private and 18+ trackers
}

func adminOnlyReq(w http.ResponseWriter, r *http.Request) bool {
	if v, ok := core.ViewerOf(r.Context()); !ok || !v.Admin {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return false
	}
	return true
}

// userOf: a user as the core keeps them — whether there is one, an admin, a children's profile. The core shows its
// users to modules only through the request's viewer and the rename/remove hooks, so this reads its record
// ("user/<name>" in the core.auth namespace; the fields as core.User has them). The guest is nobody's to set up.
func (m *Module) userOf(ctx context.Context, name string) (core.Viewer, bool) {
	if m.auth == nil || name == "" || name == core.GuestName {
		return core.Viewer{}, false
	}
	b, ok, err := m.auth.KV(ctx, "user/"+name)
	if err != nil || !ok {
		return core.Viewer{}, false
	}
	var u struct {
		Name  string `json:"name"`
		Admin bool   `json:"admin"`
		Kids  bool   `json:"kids"`
	}
	if json.Unmarshal(b, &u) != nil || u.Name != name {
		return core.Viewer{}, false
	}
	return core.Viewer{Name: u.Name, Admin: u.Admin, Kids: u.Kids}, true
}

func noUser(w http.ResponseWriter) {
	core.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "нет такого пользователя"})
}

// handleAccess: a user's trackers as an admin sees them
func (m *Module) handleAccess(w http.ResponseWriter, r *http.Request) {
	if !adminOnlyReq(w, r) {
		return
	}
	v, ok := m.userOf(r.Context(), r.URL.Query().Get("user"))
	if !ok {
		noUser(w)
		return
	}
	// their switches, as they would see them (admin, a children's profile: from their record)
	ctx := core.WithViewer(r.Context(), v)
	out := make([]accessView, 0, len(m.trackers))
	for _, t := range m.trackers {
		out = append(out, accessView{ID: t.ID(), Name: t.info.Name, Private: t.private(), Adult: t.Adult(),
			Allowed: t.shared(ctx), Enabled: t.onFor(ctx), Locked: t.lockedFor(v)})
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

// handleSetAccess opens a tracker to a user, or closes it (closed: switched off too; a public one reopened: back to
// its default, on)
func (m *Module) handleSetAccess(w http.ResponseWriter, r *http.Request) {
	if !adminOnlyReq(w, r) {
		return
	}
	var req struct {
		User    string `json:"user"`
		ID      string `json:"id"`
		Allowed bool   `json:"allowed"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil || req.User == "" {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	t := m.byID[req.ID]
	if t == nil {
		http.NotFound(w, r)
		return
	}
	v, ok := m.userOf(r.Context(), req.User)
	if !ok {
		noUser(w) // nothing kept for a name nobody has: a user added later under it starts clean
		return
	}
	if req.Allowed && t.lockedFor(v) {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "детскому профилю — только публичные трекеры без 18+"})
		return
	}
	val := "0"
	if req.Allowed {
		val = "1"
	}
	key := userKey(t.ID(), req.User)
	st := t.own.s.store
	if err := st.SetKV(r.Context(), allowKey(key), []byte(val)); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	t.allow.Store(req.User, req.Allowed)
	switch {
	case !req.Allowed:
		st.SetKV(r.Context(), enabledKey(key), []byte("0"))
		t.enabled.Store(req.User, false)
	case !t.private():
		// closing switched it off: reopened, a public one is on again (a private one waits for the user's account)
		st.DeleteKV(r.Context(), enabledKey(key))
		t.enabled.Delete(req.User)
	}
	t.log.Info("access changed", "user", req.User, "allowed", req.Allowed)
	core.WriteJSON(w, 200, map[string]any{})
}

// flOnlyKey: a user's "only freeleech" for a tracker ("<id>" — the owner's, "<id>@<user>" — another user's)
func (t *Tracker) flOnlyKey(ctx context.Context) string {
	v, owner := ownerOf(ctx)
	if owner || v.Name == "" {
		return "flonly/" + t.ID()
	}
	return "flonly/" + userKey(t.ID(), v.Name)
}

// flOnlyFor: ctx's user takes only this tracker's freeleech releases (Settings → Трекеры → «Только фрилич»)
func (t *Tracker) flOnlyFor(ctx context.Context) bool {
	if !t.info.Freeleech {
		return false
	}
	b, ok, _ := t.own.s.store.KV(ctx, t.flOnlyKey(ctx))
	return ok && string(b) == "1"
}

func (t *Tracker) setFLOnlyFor(ctx context.Context, on bool) error {
	if !on {
		return t.own.s.store.DeleteKV(ctx, t.flOnlyKey(ctx))
	}
	return t.own.s.store.SetKV(ctx, t.flOnlyKey(ctx), []byte("1"))
}
