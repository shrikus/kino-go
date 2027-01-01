package trackers

// Tracker accounts from the device (Settings): a login, a password, a session cookie — kept in the store over the
// config file, so credentials need not live in a config or a repository. The password never goes back out. Each
// user sees and sets their own (users.go); the owner's are the server's own. A guest sees the public trackers only
// and sets nothing.
//
//	GET  /m/trackers/accounts        [{id, name, private, login, username, password_set, cookie_set, enabled, healthy, error,
//	                                   own}]  (own: a private one an admin has not opened to the user — theirs alone:
//	                                   live searches with their account, no shared cache or index)
//	POST /m/trackers/accounts        {"id", "username"?, "password"?, "cookie"?} -> the tracker's entry after a login try
//	POST /m/trackers/enabled         {"id", "on"} -> the tracker's entry

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"kino-go/core"
)

func accountKey(id string) string { return "account/" + id }
func enabledKey(id string) string { return "enabled/" + id }

// storedAccount is what the store keeps for a tracker
type storedAccount struct {
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	Cookie    string `json:"cookie,omitempty"`
	UserAgent string `json:"user_agent,omitempty"` // the browser the cookie came from (a site binds its session to it)
}

// applyStored lays a stored account (key: the tracker's id, or "id@user") over acc; an error: the store was not read
// (a cancelled request), what is kept there is not known
func applyStored(ctx context.Context, store *core.Store, key string, acc *Account) error {
	b, ok, err := store.KV(ctx, accountKey(key))
	if err != nil || !ok {
		return err
	}
	var s storedAccount
	if json.Unmarshal(b, &s) != nil {
		return nil
	}
	if s.Username != "" {
		acc.Username = s.Username
	}
	if s.Password != "" {
		acc.Password = s.Password
	}
	if s.UserAgent != "" {
		acc.UserAgent = s.UserAgent
	}
	if s.Cookie != "" {
		acc.Cookie = s.Cookie
	}
	return nil
}

type accountView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Private     bool     `json:"private"` // the site needs an account
	Login       bool     `json:"login"`   // KinoGo logs in itself (else a cookie from a browser)
	Username    string   `json:"username,omitempty"`
	PasswordSet bool     `json:"password_set"`
	CookieSet   bool     `json:"cookie_set"`
	UserAgent   string   `json:"user_agent,omitempty"` // the browser's the cookie goes with (not a secret)
	Freeleech   bool     `json:"freeleech,omitempty"`  // the site marks freeleech releases
	FLOnly      bool     `json:"fl_only,omitempty"`    // this user takes only those
	Browser     bool     `json:"browser,omitempty"`    // a login in the server's browser can be done (remote.go)
	Enabled     bool     `json:"enabled"`
	Adult       bool     `json:"adult,omitempty"`
	Healthy     bool     `json:"healthy"`
	Captcha     bool     `json:"captcha,omitempty"`     // the site may ask for a code from a picture, typed in that browser
	CaptchaNow  bool     `json:"captcha_now,omitempty"` // it does now
	Error       string   `json:"error,omitempty"`
	LoginLost   bool     `json:"login_lost,omitempty"` // there is a login, and the site takes it no more
	Own         bool     `json:"own,omitempty"`        // a private tracker an admin has not opened to this user: on their own
	Lent        bool     `json:"lent,omitempty"`       // worked with the server's account (lent to this user, none of their own)
	Site        string   `json:"site"`                 // the address it is asked at now
	Mirrors     []string `json:"mirrors,omitempty"`    // the addresses it is known to answer at (sites.go)
}

// accountView: the tracker as ctx's user has it
func (t *Tracker) accountView(ctx context.Context) accountView {
	a := t.side(ctx)
	a.loginMu.Lock()
	acc := a.s.account()
	loginErr := a.loginErr
	a.loginMu.Unlock()
	_, login := t.drv.(Loginer)
	st := t.Status()
	v := accountView{ID: t.ID(), Name: t.info.Name, Private: t.private(), Login: login,
		Username: acc.Username, PasswordSet: acc.Password != "", CookieSet: acc.Cookie != "", UserAgent: acc.UserAgent,
		Freeleech: t.info.Freeleech, FLOnly: t.flOnlyFor(ctx), Browser: t.private() && hasFirefox(), Enabled: t.onFor(ctx),
		Adult: t.Adult(), Healthy: st.Healthy, Error: st.LastError, Own: a != t.own && !t.shared(ctx),
		Site: t.s.Base().String(), Mirrors: mirrors[t.ID()]}
	if view, _ := core.ViewerOf(ctx); !view.Admin {
		v.Error = "" // the server's side's: an admin's to read
	}
	if a == t.own && t.mayAskCode() && t.mayBrowse(ctx) && hasFirefox() {
		v.Captcha, v.CaptchaNow = true, t.health.resting() || t.masterCode.Load() != 0
	}
	if a == t.own && t.lent(ctx) {
		// the server's account lent: whose it is stays the owner's business
		v.Lent, v.Username, v.PasswordSet, v.CookieSet, v.UserAgent = true, "", false, false, ""
	}
	v.LoginLost = t.private() && !v.Lent && (acc.Username != "" || acc.Cookie != "" || acc.UserAgent != "") && a.lost.Load()
	if a != t.own {
		// a user's own account: their login's state, not the server's
		v.Healthy, v.Error = loginErr == nil, ""
		if loginErr != nil {
			v.Error = loginErr.Error()
		}
	}
	return v
}

func guestOf(ctx context.Context) bool {
	v, ok := core.ViewerOf(ctx)
	return ok && v.Guest
}

func (m *Module) handleAccounts(w http.ResponseWriter, r *http.Request) {
	out := make([]accountView, 0, len(m.trackers))
	for _, t := range m.trackers {
		if !t.allowed(r.Context()) {
			continue
		}
		out = append(out, t.accountView(r.Context()))
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleSetAccount(w http.ResponseWriter, r *http.Request) {
	if kidsRefused(w, r) {
		return
	}
	var req struct {
		ID       string  `json:"id"`
		Username *string `json:"username"`
		Password *string `json:"password"` // empty: keep the current one
		Cookie   *string `json:"cookie"`   // empty string: drop it
		// UserAgent: the browser's the cookie came from (TeamHD binds its session to it); empty: the server's own
		UserAgent *string `json:"user_agent"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	t := m.byID[req.ID]
	if t == nil {
		http.NotFound(w, r)
		return
	}
	a := t.accountSide(r.Context()) // their own even while the server's is lent
	if !t.allowed(r.Context()) || guestOf(r.Context()) || (a == t.own && !ownerOrNobody(r.Context())) {
		// a guest has no accounts; a public tracker's (shared) account is the owner's business
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "нельзя"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()

	a.loginMu.Lock()
	acc := a.s.account()
	if req.Username != nil {
		acc.Username = strings.TrimSpace(*req.Username)
	}
	if req.Password != nil && *req.Password != "" {
		acc.Password = *req.Password
	}
	if req.Cookie != nil {
		acc.Cookie = strings.TrimSpace(*req.Cookie)
	}
	if req.UserAgent != nil {
		acc.UserAgent = strings.TrimSpace(*req.UserAgent)
	}
	if err := t.saveAccount(ctx, a, acc); err != nil {
		a.loginMu.Unlock()
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	a.s.setAccount(acc)
	// new credentials: the next login is allowed at once
	a.loginBlocked, a.loginAt, a.loginErr = time.Time{}, time.Time{}, nil
	a.lost.Store(false)
	a.loginMu.Unlock()
	t.log.Info("account changed from the device", "user", a.user, "username", acc.Username != "", "cookie", acc.Cookie != "")

	if _, ok := t.drv.(Loginer); ok && acc.Username != "" && acc.Password != "" {
		if err := t.login(ctx, a); err != nil {
			v := t.accountView(r.Context())
			v.Error = err.Error()
			core.WriteJSON(w, 200, v)
			return
		}
	}
	v := t.accountView(r.Context())
	v.Error = "" // saved (and logged in, if it logs in): an older search error is not this answer
	core.WriteJSON(w, 200, v)
}

// mayBrowse: ctx's user may open the server's browser for the shared account (t.own): its owner; for a site that asks
// for a code from a picture any admin (they are told of it; no account is behind it)
func (t *Tracker) mayBrowse(ctx context.Context) bool {
	v, owner := ownerOf(ctx)
	return owner || v.Admin && t.mayAskCode() && !t.private()
}

func ownerOrNobody(ctx context.Context) bool {
	_, owner := ownerOf(ctx)
	return owner
}

// handleSetFLOnly: the asking user's "only freeleech" for a tracker that marks it
func (m *Module) handleSetFLOnly(w http.ResponseWriter, r *http.Request) {
	if kidsRefused(w, r) {
		return
	}
	var req struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	t := m.byID[req.ID]
	if t == nil || !t.info.Freeleech {
		http.NotFound(w, r)
		return
	}
	if guestOf(r.Context()) || !t.allowed(r.Context()) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "этот трекер вам не открыт"})
		return
	}
	if err := t.setFLOnlyFor(r.Context(), req.On); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	core.WriteJSON(w, 200, t.accountView(r.Context()))
}

// handleSetEnabled switches a tracker on or off for the asking user (kept over the config)
func (m *Module) handleSetEnabled(w http.ResponseWriter, r *http.Request) {
	if kidsRefused(w, r) {
		return
	}
	var req struct {
		ID string `json:"id"`
		On bool   `json:"on"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&req); err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	t := m.byID[req.ID]
	if t == nil {
		http.NotFound(w, r)
		return
	}
	if guestOf(r.Context()) || !t.allowed(r.Context()) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "этот трекер вам не открыт"})
		return
	}
	if err := t.setOnFor(r.Context(), req.On); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	t.log.Info("switched from the device", "user", t.side(r.Context()).user, "on", req.On)
	core.WriteJSON(w, 200, t.accountView(r.Context()))
}

// kidsRefused: a children's profile changes no tracker's settings (on or off, an account): a parent does — answered
// 403 here
func kidsRefused(w http.ResponseWriter, r *http.Request) bool {
	if v, ok := core.ViewerOf(r.Context()); ok && v.Kids {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "в детском профиле трекеры не меняются"})
		return true
	}
	return false
}
