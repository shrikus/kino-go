package trackers

// The server's accounts lent to a user: an admin lets a user work private trackers with the server's own accounts (the
// owner's: what the index runs on) instead of accounts of their own. For every private tracker opened to them (the
// shared side) and with no account of their own set, they search, take the index and download as the owner — the
// .torrent files carry the owner's passkey, so their downloads count on the owner's account at the tracker. An
// account of their own still wins. Never a guest's or a children's profile's (lockedFor).
//
//	GET  /m/trackers/lend?user=NAME   {"on"}            (admin)
//	POST /m/trackers/lend             {"user", "on"}    (admin)

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"kino-go/core"
)

// lends: who has the server's accounts lent ("lend/<user>" in the module's store, cached)
type lends struct {
	store *core.Store
	m     sync.Map // user -> bool
}

func lendKey(user string) string { return "lend/" + user }

func (l *lends) on(ctx context.Context, user string) bool {
	if l == nil || l.store == nil || user == "" {
		return false
	}
	if v, ok := l.m.Load(user); ok {
		return v.(bool)
	}
	b, ok, err := l.store.KV(ctx, lendKey(user))
	if err != nil {
		return false // not known (a cancelled request): asked again the next time
	}
	on := ok && string(b) == "1"
	l.m.Store(user, on)
	return on
}

// lentTo: ctx's user works this private tracker with the server's account when they have none of their own
func (t *Tracker) lentTo(ctx context.Context) bool {
	v, owner := ownerOf(ctx)
	if owner || v.Guest || !t.private() || t.lockedFor(v) {
		return false
	}
	return t.lend.on(ctx, v.Name) && t.shared(ctx)
}

// hasAccount: side a has an account of its own to log in with (a login and a password, or a cookie)
func (a *acct) hasAccount() bool {
	acc := a.s.account()
	return acc.Username != "" && acc.Password != "" || acc.Cookie != ""
}

// lent: ctx's user is working this tracker with the server's account (lent, none of their own)
func (t *Tracker) lent(ctx context.Context) bool {
	_, owner := ownerOf(ctx)
	return !owner && t.private() && t.side(ctx) == t.own
}

func (m *Module) handleLend(w http.ResponseWriter, r *http.Request) {
	if !adminOnlyReq(w, r) {
		return
	}
	v, ok := m.userOf(r.Context(), r.URL.Query().Get("user"))
	if !ok {
		noUser(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]bool{"on": m.lends.on(r.Context(), v.Name)})
}

func (m *Module) handleSetLend(w http.ResponseWriter, r *http.Request) {
	if !adminOnlyReq(w, r) {
		return
	}
	var req struct {
		User string `json:"user"`
		On   bool   `json:"on"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil || req.User == "" {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	v, ok := m.userOf(r.Context(), req.User)
	if !ok {
		noUser(w)
		return
	}
	if req.On && v.Kids {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "детскому профилю — только публичные трекеры без 18+"})
		return
	}
	ctx := r.Context()
	var err error
	if req.On {
		err = m.h.Store().SetKV(ctx, lendKey(v.Name), []byte("1"))
	} else {
		err = m.h.Store().DeleteKV(ctx, lendKey(v.Name))
	}
	if err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.lends.m.Store(v.Name, req.On)
	for _, t := range m.trackers {
		if !t.private() {
			continue
		}
		t.enabled.Delete(v.Name) // their default changes: on while lent
		if a := t.mine(core.WithViewer(ctx, v), v.Name); !req.On && !a.unread && !a.hasAccount() {
			// taken back: a tracker they switched on with the server's account goes off again (no account to search with)
			t.own.s.store.DeleteKV(ctx, enabledKey(userKey(t.ID(), v.Name)))
		}
	}
	m.h.Log().Info("trackers: the server's accounts", "user", v.Name, "lent", req.On)
	core.WriteJSON(w, 200, map[string]bool{"on": req.On})
}
