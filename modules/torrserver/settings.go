package torrserver

// Every user's own TorrServer — there is no shared one: where it is and how to log in, kept on the server and the same
// on all the user's devices (a device may still have its own, the client's business). The owner's comes from the
// config file (and what the owner set over it); anybody else has none until they set it — the client shows that in
// red. TorrServer's own settings (cache, preload, connections) the client reads and writes on TorrServer itself.
//
//	GET  /m/torrserver/settings[?user=NAME]  {"url", "default_url", "public_url", "default_public_url", "user",
//	                                          "has_password", "save_db", "backup_url", "backup_public_url",
//	                                          "backup_user", "backup_has_password", "away"}  (no password goes out)
//	POST /m/torrserver/settings[?user=NAME]  {"url"?, "public_url"?, "user"?, "password"?, "save_db"?} -> the same;
//	                                          "url": "" / "public_url": "" — none (the owner: the config's again);
//	                                          "user": "" — no login. ?user — an admin sets up somebody else's.
//	                                          "backup_url" (… "backup_password"): a second TorrServer, taken when
//	                                          the first does not answer (the client's choice, torr.ts); "" — none

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"kino-go/core"
)

const settingsKey = "torrserver/settings" // the owner's; anybody else's: settingsKey + "@" + name

// plainBase: a TorrServer's address as paths are added to it — http(s), a host, maybe a path; no query, fragment
// or login in it (a "?" would make what this server adds a parameter of another address: the login has fields of
// its own)
func plainBase(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil && u.RawQuery == "" &&
		!u.ForceQuery && u.Fragment == "" && !strings.ContainsAny(u.Opaque, "?#")
}

// splitLogin: an address with a login in it (http://user:pass@host:8090, as some put it) as the address without it
// and the login apart — TorrServer's login has fields of its own, and an address with one is refused elsewhere
func splitLogin(raw string) (base, user, pass string, had bool) {
	u, err := url.Parse(raw)
	if err != nil || u.User == nil {
		return raw, "", "", false
	}
	user = u.User.Username()
	pass, _ = u.User.Password()
	u.User = nil
	return u.String(), user, pass, true
}

// moveLogins: the logins found in l's addresses moved into its fields (a field set already wins); changed: any
func moveLogins(l *local) (changed bool) {
	if base, user, pass, had := splitLogin(l.URL); had {
		l.URL, changed = base, true
		if !l.Login || l.User == "" {
			l.Login, l.User, l.Password = true, user, pass
		}
	}
	if base, _, _, had := splitLogin(l.PublicURL); had {
		l.PublicURL, changed = base, true
	}
	if base, user, pass, had := splitLogin(l.BackupURL); had {
		l.BackupURL, changed = base, true
		if l.BackupUser == "" {
			l.BackupUser, l.BackupPassword = user, pass
		}
	}
	if base, _, _, had := splitLogin(l.BackupPublic); had {
		l.BackupPublic, changed = base, true
	}
	return changed
}

// errNoAddress: the user has no TorrServer yet
var errNoAddress = errors.New("TorrServer не задан: Настройки → TorrServer")

// local is what we keep in the store for a user.
type local struct {
	URL string `json:"url,omitempty"` // empty: none (the owner: the config's address)
	// PublicURL: the address for players outside the home network; empty: none (the owner: the config's public_url)
	PublicURL string `json:"public_url,omitempty"`
	// Login: User and Password below replace the config's (the owner; also when "no login" was chosen)
	Login    bool   `json:"login,omitempty"`
	User     string `json:"user,omitempty"`
	Password string `json:"password,omitempty"`
	SaveDB   bool   `json:"save_db"` // added releases stay in TorrServer's list

	// the backup TorrServer: the client takes it when this one does not answer
	BackupURL      string `json:"backup_url,omitempty"`
	BackupPublic   string `json:"backup_public_url,omitempty"`
	BackupUser     string `json:"backup_user,omitempty"`
	BackupPassword string `json:"backup_password,omitempty"`
}

// conf is a user's TorrServer as it is used
type conf struct {
	URL, Public, User, Password string
	SaveDB                      bool
	Rented                      bool  // ts-gate stands before it (modules/rent)
	Backup                      *conf // the backup one; nil — none
}

// whose: the user ctx acts for, and whether that is the owner (background work acts for the owner)
func whose(ctx context.Context) (string, bool) {
	v, ok := core.ViewerOf(ctx)
	if !ok || v.Name == core.Owner() {
		return core.Owner(), true
	}
	return v.Name, false
}

func keyOf(name string, owner bool) string {
	if owner {
		return settingsKey
	}
	return settingsKey + "@" + name
}

// localOf: what the user set (cached); nothing when it could not be read
func (m *Module) localOf(ctx context.Context, name string, owner bool) local {
	l, _ := m.readLocal(ctx, name, owner)
	return l
}

// readLocal: what the user set (cached); an error: the store was not read (a cancelled request), nothing is cached
// and nothing may be saved over what it keeps
func (m *Module) readLocal(ctx context.Context, name string, owner bool) (local, error) {
	key := keyOf(name, owner)
	m.mu.RLock()
	l, ok := m.users[key]
	m.mu.RUnlock()
	if ok {
		return l, nil
	}
	l = local{}
	b, ok, err := m.store.KV(ctx, key)
	if err != nil {
		return l, err
	}
	if ok {
		json.Unmarshal(b, &l)
		if moveLogins(&l) { // kept from before logins in addresses were refused: moved once, for good
			if b, err := json.Marshal(l); err == nil {
				m.store.SetKV(ctx, key, b)
			}
		}
	}
	m.mu.Lock()
	m.users[key] = l
	m.mu.Unlock()
	return l, nil
}

// ownConf: ctx's user's own TorrServer (URL "" — none); the one in use may be a rented one (rented.go)
func (m *Module) ownConf(ctx context.Context) conf {
	name, owner := whose(ctx)
	l := m.localOf(ctx, name, owner)
	c := conf{URL: l.URL, Public: l.PublicURL, SaveDB: l.SaveDB}
	if l.Login {
		c.User, c.Password = l.User, l.Password
	}
	if l.BackupURL != "" {
		c.Backup = &conf{URL: l.BackupURL, Public: l.BackupPublic, User: l.BackupUser, Password: l.BackupPassword, SaveDB: l.SaveDB}
	}
	if owner {
		if c.URL == "" {
			c.URL = m.cfg.URL
			if base, user, pass, had := splitLogin(c.URL); had { // the config file's address with a login in it
				c.URL = base
				if !l.Login && m.cfg.User == "" {
					c.User, c.Password = user, pass
				}
			}
		}
		if c.Public == "" {
			c.Public = m.cfg.PublicURL
		}
		if !l.Login && m.cfg.User != "" {
			c.User, c.Password = m.cfg.User, m.cfg.Password
		}
	}
	return c
}

func (m *Module) settingsView(ctx context.Context) map[string]any {
	name, owner := whose(ctx)
	l := m.localOf(ctx, name, owner)
	c := m.ownConf(ctx)
	out := map[string]any{"url": c.URL, "save_db": c.SaveDB, "public_url": l.PublicURL, "user": c.User,
		"has_password": c.Password != ""}
	if owner {
		out["default_url"], out["default_public_url"] = m.cfg.URL, m.cfg.PublicURL
	}
	if b := c.Backup; b != nil {
		out["backup_url"], out["backup_public_url"], out["backup_user"], out["backup_has_password"] = b.URL, b.Public, b.User, b.Password != ""
	}
	if x := rentedOf(ctx, name); x != nil {
		out["rented"] = x.Name // in use instead of the address above
	}
	if until, trial := termOf(name); until > 0 { // they rent, whether it is in use now or not
		out["rented_trial"], out["rented_until"] = trial, until
	}
	return out
}

// settingsFor: the settings as the asker's screen shows them. away — the server sees the asker from the internet, not from
// its home network: a server in the internet sees everybody so, and an address of its own for "outside" is of no use there
func (m *Module) settingsFor(ctx context.Context, r *http.Request) map[string]any {
	out := m.settingsView(ctx)
	out["away"] = !core.IsPrivate(core.ClientIP(r))
	return out
}

// whom: the user a settings request is about — the asker; an admin may name another (?user=)
func whom(w http.ResponseWriter, r *http.Request) (context.Context, bool) {
	ctx := r.Context()
	v, ok := core.ViewerOf(ctx)
	if name := r.URL.Query().Get("user"); name != "" && ok && name != v.Name {
		if !v.Admin {
			core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
			return nil, false
		}
		return core.WithViewer(ctx, core.Viewer{Name: name}), true
	}
	if ok && v.Guest {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "у гостя нет своего TorrServer"})
		return nil, false
	}
	return ctx, true
}

func (m *Module) handleSettings(w http.ResponseWriter, r *http.Request) {
	ctx, ok := whom(w, r)
	if !ok {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, m.settingsFor(ctx, r))
}

func (m *Module) handleSetSettings(w http.ResponseWriter, r *http.Request) {
	if v, ok := core.ViewerOf(r.Context()); ok && v.Kids {
		// a children's profile sees its TorrServer, it does not change it (the address, the login): a parent does
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "в детском профиле TorrServer не меняется"})
		return
	}
	ctx, ok := whom(w, r)
	if !ok {
		return
	}
	var req struct {
		URL    *string `json:"url"`
		Public *string `json:"public_url"`
		User   *string `json:"user"`
		Pass   *string `json:"password"`
		SaveDB *bool   `json:"save_db"`

		BackupURL    *string `json:"backup_url"`
		BackupPublic *string `json:"backup_public_url"`
		BackupUser   *string `json:"backup_user"`
		BackupPass   *string `json:"backup_password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	name, owner := whose(ctx)
	next, err := m.readLocal(ctx, name, owner)
	if err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	// a login written into an address goes to its own fields (unless those come too)
	for _, f := range []struct {
		addr       *string
		user, pass **string
	}{{req.URL, &req.User, &req.Pass}, {req.BackupURL, &req.BackupUser, &req.BackupPass}, {req.Public, nil, nil}, {req.BackupPublic, nil, nil}} {
		if f.addr == nil {
			continue
		}
		base, user, pass, had := splitLogin(strings.TrimSpace(*f.addr))
		if !had {
			continue
		}
		*f.addr = base
		if f.user != nil && *f.user == nil {
			*f.user, *f.pass = &user, &pass
		}
	}
	if req.URL != nil {
		// not checked from here: the client reaches TorrServer, and shows whether it answers
		next.URL = strings.TrimRight(strings.TrimSpace(*req.URL), "/")
		if u, err := url.Parse(next.URL); next.URL != "" && (err != nil || !plainBase(u)) {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "адрес вида http://192.168.1.10:8090"})
			return
		}
	}
	if req.Public != nil {
		// not checked from here: the public address is usually what this server cannot reach (outside, hairpin)
		pub := strings.TrimRight(strings.TrimSpace(*req.Public), "/")
		if u, err := url.Parse(pub); pub != "" && (err != nil || !plainBase(u)) {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "адрес вида https://torr.example.com"})
			return
		}
		next.PublicURL = pub
	}
	if req.User != nil || req.Pass != nil {
		c := m.ownConf(ctx)
		next.Login, next.User, next.Password = true, c.User, c.Password
		if req.User != nil {
			next.User = strings.TrimSpace(*req.User)
		}
		if req.Pass != nil {
			next.Password = *req.Pass
		}
		if next.User == "" {
			next.Password = ""
		}
	}
	if req.SaveDB != nil {
		next.SaveDB = *req.SaveDB
	}
	for _, f := range []struct {
		in   *string
		to   *string
		hint string
	}{{req.BackupURL, &next.BackupURL, "адрес вида http://192.168.1.11:8090"}, {req.BackupPublic, &next.BackupPublic, "адрес вида https://torr2.example.com"}} {
		if f.in == nil {
			continue
		}
		v := strings.TrimRight(strings.TrimSpace(*f.in), "/")
		if u, err := url.Parse(v); v != "" && (err != nil || !plainBase(u)) {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": f.hint})
			return
		}
		*f.to = v
	}
	if req.BackupUser != nil {
		next.BackupUser = strings.TrimSpace(*req.BackupUser)
	}
	if req.BackupPass != nil {
		next.BackupPassword = *req.BackupPass
	}
	if next.BackupUser == "" {
		next.BackupPassword = ""
	}
	if next.BackupURL == "" { // no backup: nothing of it kept
		next.BackupPublic, next.BackupUser, next.BackupPassword = "", "", ""
	}
	b, _ := json.Marshal(next)
	key := keyOf(name, owner)
	if err := m.store.SetKV(ctx, key, b); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.mu.Lock()
	m.users[key] = next
	m.mu.Unlock()
	core.WriteJSON(w, 200, m.settingsFor(ctx, r))
}

// a user removed or renamed: their TorrServer goes or follows (the owner's key is not a name)
func (m *Module) forget(ctx context.Context, user string) {
	key := settingsKey + "@" + user
	m.store.DeleteKV(ctx, key)
	m.mu.Lock()
	delete(m.users, key)
	m.mu.Unlock()
}

func (m *Module) rename(ctx context.Context, from, to string) {
	key := settingsKey + "@" + from
	if b, ok, err := m.store.KV(ctx, key); err == nil && ok {
		m.store.SetKV(ctx, settingsKey+"@"+to, b)
		m.store.DeleteKV(ctx, key)
	}
	m.mu.Lock()
	delete(m.users, key)
	delete(m.users, settingsKey+"@"+to)
	m.mu.Unlock()
}
