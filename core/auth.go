package core

// Auth: the server's users. Each has a name, a password, a role (admin or not) and a key for .torrent links
// (/dl — what TorrServer calls without a session), made by the server. The first user, an
// admin, is set on the first visit, from the home network only (whoever reaches the site first from outside cannot
// take it); admins add and remove the others. A device logs in once and keeps the session for good; it remembers
// every user who logged in on it, and switching between them asks for no password. Requests
// from the home network pass without a session while "lan" is on (the default): they act as the first admin — the
// boxes at home need no login.
//
// Every request carries its user in the context (Viewer): modules keep per-user state with it.
//
// Open without a session: the client's page and assets, /img, /api/health, the auth API, and .torrent
// links (/dl) when called with a key. Everything else — the
// modules' API (/m/), /api/me, /api/users — needs a user. A user's key stands for
// them only where tools call without a session (keyPath: /dl) — it
// is handed to TorrServer and other servers, so it must not open the account itself.
//
// State changes (anything but GET, HEAD, OPTIONS) from another site's page are refused (Sec-Fetch-Site, Origin):
// the cookies are SameSite=Lax (None in a frame: our Samsung TV app; sameSite) and the home network's pass needs none. Their bodies are JSON (Content-Type
// application/json), and the home network's pass makes them only from a device it already knows (kg_device, not
// unlinked) — a page that drops its cookies (fetch with credentials: "omit") is not let in as the owner.
//
//	GET  /api/auth           {"setup", "setup_allowed", "authed", "guest", "lan", "lan_trusted",
//	                          "user": {"name", "admin", "key", "guest", "avatar"}, "accounts": [names logged in on
//	                          this device; at home: every user], "avatars": {name: "style:seed"}}
//	                          ("key" only with a session of the user's own: "" for the home network's pass)
//	POST /api/auth/avatar    {"avatar"}  the user's own picture ("style:seed", drawn by the client)
//	(from a children's profile, switch, logout, guest, pair and unlinking take {"pin"}: the parents' PIN; "pin" in
//	the state: it is set)
//	POST /api/auth/setup     {"name", "password", "guest"}  the first admin (and the guest login on or off), from the
//	                          home network; logs in
//	POST /api/auth/switch    {"name"}  to another user logged in on this device (no password); at home (the home
//	                          network trusted) to any user
//	POST /api/auth/login     {"name", "password"}  -> session cookie ("name" may be empty while there is only one user)
//	POST /api/auth/guest     the guest login (when an admin switched it on): no password, public trackers only
//	POST /api/auth/signup    {"name", "password"}  an account of one's own (when an admin switched it on), a regular
//	                          user; logs in
//	POST /api/auth/logout
//	POST /api/auth/password  {"old", "new"}  the user's own ("old" not asked of one who never had a password: "no_pass"
//	                          in the state's user)
//	POST /api/auth/lan       {"trusted"}     (admin) let the home network in without a password
//	(users.go: /api/users for admins, /api/me for everybody's own data)

import (
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	sessionCookie  = "kg_session"  // the device's current user
	sessionsCookie = "kg_sessions" // every user logged in on this device: switching needs no password
	sessionLife    = 10 * 365 * 24 * time.Hour
	guestLife      = 90 * 24 * time.Hour // a guest's: no password behind it, a press starts another
	guestsPerHour  = 30                  // guest logins from one address
	signupTries    = 20                  // tries to make an account from one address an hour (names are told taken)
	signupsPerAddr = 3                   // accounts made from one address an hour
	signupsPerHour = 30                  // accounts made in all an hour
	pbkdfRounds    = 300_000
)

// User is an account on the server.
type User struct {
	Name    string `json:"name"`
	Hash    string `json:"hash"`
	Admin   bool   `json:"admin"`
	Key     string `json:"key"` // /dl links' key (made by the server)
	Created int64  `json:"created"`
	NoPass  bool   `json:"no_pass,omitempty"`  // the password is a random one nobody knows (Accounts.Create): they set the first without it
	Avatar  string `json:"avatar,omitempty"`   // the picture: "style:seed", drawn by the client
	Kids    bool   `json:"kids,omitempty"`     // a children's profile: kids' catalogue only, leaving it takes the parents' PIN
	KidsAge int    `json:"kids_age,omitempty"` // a children's profile's age limit: 0, 6, 12 or 16 (none set: 12)
}

// validAvatar: "style:seed" — a few letters and a seed, nothing else
func validAvatar(s string) bool {
	style, seed, ok := strings.Cut(s, ":")
	if !ok || style == "" || seed == "" || len(s) > 64 {
		return false
	}
	for _, c := range style + seed {
		if !(c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
			return false
		}
	}
	return true
}

// setAvatar changes a user's picture
func (a *Auth) setAvatar(ctx context.Context, name, avatar string) error {
	if avatar != "" && !validAvatar(avatar) {
		return fmt.Errorf("bad picture")
	}
	return a.changeUser(ctx, name, func(u *User) error { u.Avatar = avatar; return nil })
}

// changeUser: fn changes a user's record, which is saved and kept — one change of the users at a time, so a change
// under way never brings back a user removed meanwhile, or the rights or the password they had
func (a *Auth) changeUser(ctx context.Context, name string, fn func(u *User) error) error {
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	u := a.user(name)
	if u == nil {
		return fmt.Errorf("нет пользователя %s", name)
	}
	next := *u
	if err := fn(&next); err != nil {
		return err
	}
	if err := a.saveUser(ctx, &next); err != nil {
		return err
	}
	a.mu.Lock()
	a.users[name] = &next
	if u.Key != next.Key {
		if a.keys[u.Key] == name {
			delete(a.keys, u.Key)
		}
		a.keys[next.Key] = name
	}
	a.mu.Unlock()
	return nil
}

// avatars: the pictures of these users (name -> "style:seed"; none: left out)
func (a *Auth) avatars(names []string) map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := map[string]string{}
	for _, n := range names {
		if u := a.users[n]; u != nil && u.Avatar != "" {
			out[n] = u.Avatar
		}
	}
	return out
}

// Viewer is the user a request acts for.
type Viewer struct {
	Name  string
	Admin bool
	Key   string
	Guest bool // the guest login (no password, no account of its own: public trackers only, nothing saved)
	Kids  bool // a children's profile: modules show children's things only
	Age   int  // a children's profile's age limit (0, 6, 12, 16): films rated above it are not shown
	// KidsDevice: a children's profile because the device is a children's one (the account itself may be any)
	KidsDevice bool
}

// GuestName is the guest login's user name (no real user may take it).
const GuestName = "guest"

var ownerFn func() string

// Owner: the server's owner — the oldest admin. Their tracker accounts are the server's own (the background index
// uses them); background work without a user acts as them.
func Owner() string {
	if ownerFn == nil {
		return ""
	}
	return ownerFn()
}

type viewerKey struct{}

// ViewerOf: the user of the request (ok false: none — an open path without a session).
func ViewerOf(ctx context.Context) (Viewer, bool) {
	v, ok := ctx.Value(viewerKey{}).(Viewer)
	return v, ok
}

// WithViewer: ctx acting for v (background work on a user's behalf, tests).
func WithViewer(ctx context.Context, v Viewer) context.Context {
	return context.WithValue(ctx, viewerKey{}, v)
}

type session struct {
	exp  time.Time
	user string
}

type Auth struct {
	store  *Store
	log    *slog.Logger
	public string // the configured public_url: its host is ours too (crossSite)

	saveMu sync.Mutex // held over a whole change of the users (read, saved, kept): taken before mu, never inside it
	pairs  pairings   // the codes devices wait with (pair.go)

	mu       sync.Mutex
	sessions map[string]session  // sha256(token) -> session, a cache of the store
	users    map[string]*User    // by name, a cache of the store
	keys     map[string]string   // key -> name
	fails    map[string]*failure // per client address
	guests   map[string]*failure // guest logins per client address: how many, and till when they are counted
	signups  map[string]*failure // tries to make an account per client address, as guests
	signed   map[string]*failure // accounts made, by address; "": all of them
	pruned   time.Time           // fails last pruned
	made     map[string]string   // name -> key: users a module's Create made (Accounts.Discard takes back only them)
	renaming map[string]string   // names being renamed now -> the new one: a second rename of the same user waits its turn
	sessGen  int                 // grows as stored sessions end or change hands: one read before that is not cached
	dev      devices             // the devices users come from (devices.go)
	loadErr  error               // the users or the devices not read: no users is a server to be set up by whoever comes
}

type failure struct {
	n     int            // guesses counted since the last right one or the last rest
	until time.Time      // resting till then
	last  time.Time      // the last guess (old entries are dropped)
	of    map[string]int // of n: the wrong passwords of each name
}

// kept: ctx for a change that is carried through once begun — the client gone half way (its tab closed, the proxy's
// timeout) does not cut it off
func kept(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
}

func newAuth(store *Store, log *slog.Logger) *Auth {
	a := &Auth{store: store, log: log, sessions: map[string]session{}, fails: map[string]*failure{},
		made: map[string]string{}, renaming: map[string]string{}}
	a.loadErr = errors.Join(a.loadUsers(context.Background()), a.loadDevices(context.Background()))
	ownerFn = func() string {
		if u := a.firstAdmin(); u != nil {
			return u.Name
		}
		return ""
	}
	return a
}

// loadUsers reads the users; an install from before users had one password: it becomes the user "admin".
func (a *Auth) loadUsers(ctx context.Context) error {
	all, err := a.store.KVPrefix(ctx, "user/")
	users := map[string]*User{}
	keys := map[string]string{}
	for _, b := range all {
		var u User
		if json.Unmarshal(b, &u) == nil && u.Name != "" {
			users[u.Name] = &u
			keys[u.Key] = u.Name
		}
	}
	if len(users) == 0 {
		if old := a.kv(ctx, "password"); old != "" {
			u := &User{Name: "admin", Hash: old, Admin: true, Key: newKey(), Created: time.Now().Unix()}
			if a.saveUser(ctx, u) == nil {
				users[u.Name] = u
				keys[u.Key] = u.Name
				a.store.DeleteKV(ctx, "password")
				a.log.Info("auth: the old password is now the user admin")
			}
		}
	}
	a.mu.Lock()
	a.users, a.keys = users, keys
	a.mu.Unlock()
	return err
}

func (a *Auth) saveUser(ctx context.Context, u *User) error {
	b, _ := json.Marshal(u)
	return a.store.SetKV(ctx, "user/"+u.Name, b)
}

func newKey() string {
	b := make([]byte, 16)
	rand.Read(b)
	return strings.ToLower(base64.RawURLEncoding.EncodeToString(b))
}

func (a *Auth) user(name string) *User {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.users[name]
}

// firstAdmin: the oldest admin (the home network acts as them)
func (a *Auth) firstAdmin() *User {
	a.mu.Lock()
	defer a.mu.Unlock()
	var best *User
	for _, u := range a.users {
		if u.Admin && (best == nil || u.Created < best.Created || (u.Created == best.Created && u.Name < best.Name)) {
			best = u
		}
	}
	return best
}

func (a *Auth) hasUsers() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.users) > 0
}

// UserByKey: the user whose key this is (/dl links, the TMDB proxy).
func (a *Auth) UserByKey(key string) (Viewer, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if u := a.users[a.keys[key]]; u != nil && key != "" {
		return viewer(u), true
	}
	return Viewer{}, false
}

func viewer(u *User) Viewer {
	return Viewer{Name: u.Name, Admin: u.Admin, Key: u.Key, Guest: u.Name == GuestName, Kids: u.Kids, Age: kidsAgeOf(u.KidsAge)}
}

// kidsAgeOf: an age limit as kept (-1: 0+, 0: not chosen — 12) as modules take it
func kidsAgeOf(age int) int {
	switch {
	case age < 0:
		return 0
	case age == 0:
		return 12
	}
	return age
}

// onDevice: the viewer as the request's device makes them — on a children's device a children's profile of the
// device's age (a children's account keeps its own limit if that is stricter), never an admin
func (a *Auth) onDevice(r *http.Request, v Viewer) Viewer {
	id := deviceOf(r)
	if id == "" {
		return v
	}
	d := a.device(id)
	if d == nil || !d.Kids {
		return v
	}
	age := kidsAgeOf(d.KidsAge)
	if !v.Kids || age < v.Age {
		v.Age = age
	}
	v.Kids, v.KidsDevice, v.Admin = true, true, false
	return v
}

// pinSet: the parents' PIN is set (an admin sets it; leaving a children's profile takes it)
func (a *Auth) pinSet(ctx context.Context) bool { return a.kv(ctx, "kids_pin") != "" }

// pinOK: the parents' PIN is right (a wrong guess costs like a wrong password)
func (a *Auth) pinOK(r *http.Request, pin string) bool {
	ip := ClientIP(r)
	if !a.attempt(ip) {
		return false
	}
	if checkPassword(a.kv(r.Context(), "kids_pin"), pin) {
		a.undo(ip)
		return true
	}
	a.failed(ip)
	return false
}

// kidsLocked: the request comes from a children's profile — leaving it takes the PIN
func kidsLocked(r *http.Request) bool {
	v, ok := ViewerOf(r.Context())
	return ok && v.Kids
}

// kidsLeave: a request that ends or replaces this device's session may go on — not from a children's profile, or
// with the parents' PIN in its body ({"pin"}); false: refused (answered)
func (a *Auth) kidsLeave(w http.ResponseWriter, r *http.Request) bool {
	if !kidsLocked(r) {
		return true
	}
	var req struct{ Pin string }
	readJSON(r, &req)
	if !a.pinOK(r, req.Pin) {
		WriteJSON(w, 403, map[string]string{"error": "нужен родительский PIN"})
		return false
	}
	return true
}

func validPIN(pin string) bool {
	if len(pin) < 4 || len(pin) > 8 {
		return false
	}
	for _, c := range pin {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// guestOn: the guest login is switched on (by an admin)
func (a *Auth) guestOn(ctx context.Context) bool { return a.kv(ctx, "guest") == "1" }

// protected: the requests that need a user (the rest is open, see the package comment). A .torrent link with a key
// goes on (the module checks it); without one it needs a session too.
// ticketPaths: modules' paths open without a login to a request with a ticket (?t=) — the module's handler checks it
// (a stream for a box's player, which has no session: iptv's share.go)
var ticketPaths sync.Map

// TicketPath: a module's path (its prefix) let through with a ticket of its own instead of a login
func TicketPath(prefix string) { ticketPaths.Store(prefix, true) }

func ticketed(r *http.Request) bool {
	if r.URL.Query().Get("t") == "" {
		return false
	}
	found := false
	ticketPaths.Range(func(k, _ any) bool {
		found = strings.HasPrefix(r.URL.Path, k.(string))
		return !found
	})
	return found
}

func protected(r *http.Request) bool {
	path := r.URL.Path
	if ticketed(r) {
		return false
	}
	if strings.HasPrefix(path, "/dl/") {
		return r.URL.Query().Get("apikey") == ""
	}
	for _, p := range []string{"/m/", "/api/cache", "/api/me", "/api/users", "/api/device", "/api/pair", "/api/migrations"} {
		if strings.HasPrefix(path, p) {
			return true
		}
	}
	return false
}

// keyPath: where a user's key stands for them — what calls without a session: .torrent links (TorrServer). Anywhere
// else a key is no login: it travels in links handed to TorrServer.
func keyPath(path string) bool {
	return strings.HasPrefix(path, "/dl/")
}

// textBody: a state change whose body is not JSON — a tracker's session handed in as a Cookie header (an admin's
// script, with their session)
var textBody = regexp.MustCompile(`^/m/trackers/[^/]+/cookies$`)

// safeMethod: a request that changes nothing (by HTTP's rules, which our handlers keep)
func safeMethod(m string) bool {
	return m == http.MethodGet || m == http.MethodHead || m == http.MethodOptions
}

// crossSite: the request comes from another site's page (a form posted there, its fetch). Browsers say so in
// Sec-Fetch-Site, and every cross-origin POST carries an Origin; scripts and TorrServer send neither.
func (a *Auth) crossSite(r *http.Request) bool {
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return true
	}
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	if err != nil || u.Hostname() == "" {
		// "null": a sandboxed frame, a file, a redirect from elsewhere — or our Samsung TV app's frame on Tizen 5.5
		// (2020), or an old Android box's WebView (Chrome 66), whose runtimes send null for our own page. The page
		// says it is ours (X-KinoGo; an older client in the frame only X-KinoGo-Frame): a header no other site's
		// page can send, a custom header needs a CORS preflight and this server allows none.
		return o != "null" || r.Header.Get("X-KinoGo") == "" && r.Header.Get("X-KinoGo-Frame") == ""
	}
	ours := []string{r.Host, r.Header.Get("X-Forwarded-Host")}
	if p, err := url.Parse(a.public); err == nil && a.public != "" {
		ours = append(ours, p.Host)
	}
	for _, h := range ours {
		// ports aside: cookies do not tell them apart either
		if host, _, err := net.SplitHostPort(h); err == nil {
			h = host
		}
		if h != "" && strings.EqualFold(strings.Trim(h, "[]"), u.Hostname()) {
			return false
		}
	}
	return true
}

// jsonBody: the request's body is JSON, or there is none (a form or text/plain post needs no CORS preflight — JSON
// does, so another site cannot send it)
func jsonBody(r *http.Request) bool {
	if r.ContentLength == 0 {
		return true
	}
	mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	return mt == "application/json"
}

// wrap finds the request's user (a session, a key, the home network) and lets it through when its path is open or
// it has one.
func (a *Auth) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !safeMethod(r.Method) {
			if a.crossSite(r) {
				// what it came with: an app's frame on some TV may send an Origin of its own
				a.log.Warn("auth: cross-site request refused", "path", r.URL.Path, "origin", r.Header.Get("Origin"),
					"host", r.Host, "forwarded_host", r.Header.Get("X-Forwarded-Host"), "fetch_site", r.Header.Get("Sec-Fetch-Site"),
					"referer", r.Header.Get("Referer"), "ua", r.UserAgent(), "ip", ClientIP(r))
				WriteJSON(w, http.StatusForbidden, map[string]string{"error": "cross-site request"})
				return
			}
			p := r.URL.Path
			api := strings.HasPrefix(p, "/m/") || strings.HasPrefix(p, "/api/")
			if api && !textBody.MatchString(p) && !jsonBody(r) {
				WriteJSON(w, http.StatusUnsupportedMediaType, map[string]string{"error": "the body must be application/json"})
				return
			}
		}
		byKey := r.URL.Query().Get("apikey") != "" // TorrServer: not a device of anybody's
		dev := deviceOf(r)                         // noted only when it came back: a browser or an app, not a script
		if !byKey && dev == "" {
			ensureDevice(w, r)
		}
		if id := deviceOf(r); id != "" {
			r = r.WithContext(context.WithValue(r.Context(), deviceCtxKey{}, id))
		}
		if v, ok := a.who(r); ok {
			v = a.onDevice(r, v)
			r = r.WithContext(WithViewer(r.Context(), v))
			if dev != "" && !v.Guest && strings.HasPrefix(r.URL.Path, "/api/") {
				a.touch(r, dev, v.Name)
			}
		} else if protected(r) {
			WriteJSON(w, http.StatusUnauthorized, map[string]string{"error": "login required"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// who: the request's user — its session's, its key's (keyPath only), or (home network, "lan" on) the first admin's
func (a *Auth) who(r *http.Request) (Viewer, bool) {
	u, err := a.sessionOf(r)
	if err != nil {
		return Viewer{}, false // whose session it is cannot be told: not the owner's by the home pass either
	}
	if u != nil {
		return viewer(u), true
	}
	if key := r.URL.Query().Get("apikey"); key != "" && keyPath(r.URL.Path) {
		if v, ok := a.UserByKey(key); ok {
			return v, true
		}
	}
	if o := a.homeOwner(r); o != "" {
		if u := a.user(o); u != nil {
			// the home pass acts as the owner but never hands out the owner's key: modules put v.Key into links
			// (.torrent), and a page at home without cookies must not read it from them; a
			// TorrServer at home fetches /dl by the home pass anyway
			v := viewer(u)
			v.Key = ""
			return v, true
		}
	}
	return Viewer{}, false
}

// homePass: the home network lets this request in without a session — "lan" on, a home address, a device not
// unlinked; a state change only from a device it already knows (one that came back with its cookie), so a page
// that drops its cookies is not the owner. A new device gets its cookie on its first visit (a GET).
func (a *Auth) homePass(r *http.Request) bool {
	if !a.lanTrusted(r.Context()) || !a.atHome(r) {
		return false
	}
	var d *Device
	if id := deviceOf(r); id != "" {
		d = a.device(id)
	}
	if d != nil && d.NoHome {
		return false
	}
	if safeMethod(r.Method) {
		return true
	}
	return d != nil && a.ownOrigin(r)
}

// ownOrigin: a state change by the home pass comes from a page of this server's own name. A proxy at home that
// rewrites Host (nginx's default Host is the upstream's address) makes a rebound page's request look like one by
// address; the browser's Origin still names the page's site, and the page cannot change it. No Origin (a script, an
// old TV) and "null" (our TV app's frame, checked by crossSite) pass.
func (a *Auth) ownOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" || o == "null" {
		return true
	}
	u, err := url.Parse(o)
	if err != nil || u.Host == "" {
		return false
	}
	return a.ownName(r.Context(), hostOnly(u.Host))
}

// atHome: the request comes from the home network to this server by a name of its own (ownHost). A home address
// alone is not enough: a page of another site whose name was made to point at this server's home address (DNS
// rebinding) reaches it from a browser at home with that site's name as its Host.
func (a *Auth) atHome(r *http.Request) bool {
	return isPrivate(ClientIP(r)) && a.ownHost(r)
}

// ownHost: the request's Host is a name of this server's — an address (no site's page has one for a name), a
// name no public DNS resolves (one word, .local, .lan, .home, .internal, .home.arpa, localhost…), the public_url's
// host, or one an admin listed (Администрирование → Адреса сервера). X-Forwarded-Host is not believed here: a page
// of the server's own origin (which a rebound one is) may send any header.
func (a *Auth) ownHost(r *http.Request) bool {
	h := hostOnly(r.Host)
	if h == "" {
		return true // HTTP/1.0 without a Host: no browser's page
	}
	return a.ownName(r.Context(), h)
}

// ownName: h (hostOnly's form) is a name of this server's, as ownHost tells
func (a *Auth) ownName(ctx context.Context, h string) bool {
	if net.ParseIP(h) != nil || localName(h) {
		return true
	}
	if p, err := url.Parse(a.public); err == nil && a.public != "" && strings.EqualFold(p.Hostname(), h) {
		return true
	}
	for _, x := range a.hosts(ctx) {
		if strings.EqualFold(x, h) {
			return true
		}
	}
	return false
}

// hostOnly: a Host header's name, without the port and brackets, lower case, no trailing dot
func hostOnly(h string) string {
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	return strings.TrimSuffix(strings.ToLower(strings.Trim(h, "[]")), ".")
}

// localTLDs: the endings no public DNS answers for — a page of the internet cannot be served under them
var localTLDs = []string{"local", "lan", "home", "internal", "localhost", "localdomain", "home.arpa", "intranet",
	"corp", "private", "test"}

// localName: a name only a home network resolves (one word: "kino", "nas"; or a local ending)
func localName(h string) bool {
	if !strings.Contains(h, ".") {
		return true
	}
	for _, t := range localTLDs {
		if h == t || strings.HasSuffix(h, "."+t) {
			return true
		}
	}
	return false
}

// hosts: the names of this server an admin listed (lower case)
func (a *Auth) hosts(ctx context.Context) []string {
	out := []string{}
	for _, x := range strings.Split(a.kv(ctx, "hosts"), ",") {
		if x = hostOnly(strings.TrimSpace(x)); x != "" {
			out = append(out, x)
		}
	}
	return out
}

// siteNames: the public_url's host and the names an admin listed
func (a *Auth) siteNames(ctx context.Context) []string {
	out := a.hosts(ctx)
	if p, err := url.Parse(a.public); err == nil && p.Hostname() != "" {
		out = append(out, hostOnly(p.Host))
	}
	return out
}

// cleanHosts: an admin's list as kept — names only (a pasted address loses its scheme, path and port)
func cleanHosts(list []string) ([]string, error) {
	out := []string{}
	for _, x := range list {
		x = strings.TrimSpace(x)
		if x == "" {
			continue
		}
		if u, err := url.Parse(x); err == nil && u.Host != "" {
			x = u.Host
		} else if i := strings.IndexAny(x, "/?#"); i >= 0 {
			x = x[:i]
		}
		x = hostOnly(x)
		if x == "" || strings.ContainsAny(x, " ,*@") || len(x) > 253 {
			return nil, fmt.Errorf("не адрес: %s", x)
		}
		if !contains(out, x) {
			out = append(out, x)
		}
	}
	if len(out) > 20 {
		return nil, fmt.Errorf("не больше 20 адресов")
	}
	return out, nil
}

// kvErr reads a setting whether the client still waits or not: a request may run on after its connection is gone, and
// a read cut off by that must not pass for a setting never made
func (a *Auth) kvErr(ctx context.Context, key string) (string, error) {
	v, _, err := a.store.KV(context.WithoutCancel(ctx), key)
	if err != nil {
		a.log.Error("auth: setting not read", "key", strings.SplitN(key, "/", 2)[0], "err", err)
	}
	return string(v), err
}

// kv: kvErr with "" for a failed read — only where "" is the strict answer
func (a *Auth) kv(ctx context.Context, key string) string {
	v, err := a.kvErr(ctx, key)
	if err != nil {
		return ""
	}
	return v
}

// lanTrusted: on unless switched off; a failed read is no trust
func (a *Auth) lanTrusted(ctx context.Context) bool {
	v, err := a.kvErr(ctx, "lan")
	return err == nil && v != "0"
}

// sessionUser: the user of the request's live session cookie, if any
func (a *Auth) sessionUser(r *http.Request) *User {
	u, _ := a.sessionOf(r)
	return u
}

// sessionOf: sessionUser that tells no session (nil, nil) from one that could not be read
func (a *Auth) sessionOf(r *http.Request) (*User, error) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	return a.tokenOf(r, c.Value)
}

// a sessions cookie's bounds: a token's length (login), and how many of them are looked up
const (
	tokenLen   = 43
	maxTokens  = 100
	maxHeaders = 64 << 10 // a request's headers (http.Server)
)

// deviceSessions: the device's sessions that are still good, as token -> user
func (a *Auth) deviceSessions(r *http.Request) (tokens []string, users []string) {
	c, err := r.Cookie(sessionsCookie)
	if err != nil {
		return nil, nil
	}
	n := 0
	for tok := range strings.SplitSeq(c.Value, ".") {
		if len(tok) != tokenLen {
			continue // not one of ours: not worth a look into the database
		}
		if n++; n > maxTokens {
			break
		}
		if u := a.tokenUser(r, tok); u != nil {
			tokens = append(tokens, tok)
			users = append(users, u.Name)
		}
	}
	return tokens, users
}

func (a *Auth) setCookies(w http.ResponseWriter, r *http.Request, current string, all []string) {
	exp := time.Now().Add(sessionLife)
	if current == "" {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r)})
	} else {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: current, Path: "/", Expires: exp, HttpOnly: true,
			Secure: secure(r), SameSite: sameSite(r)})
	}
	if len(all) == 0 {
		http.SetCookie(w, &http.Cookie{Name: sessionsCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secure(r)})
		return
	}
	http.SetCookie(w, &http.Cookie{Name: sessionsCookie, Value: strings.Join(all, "."), Path: "/", Expires: exp,
		HttpOnly: true, Secure: secure(r), SameSite: sameSite(r)})
}

// homeOwner: the user the home network lets in without a session ("" — not at home, or "lan" is off)
func (a *Auth) homeOwner(r *http.Request) string {
	if !a.homePass(r) {
		return ""
	}
	if u := a.firstAdmin(); u != nil {
		return u.Name
	}
	return ""
}

// tokenUser: the user of a live session token
func (a *Auth) tokenUser(r *http.Request, token string) *User {
	u, _ := a.tokenOf(r, token)
	return u
}

// tokenOf: tokenUser that tells no such session (nil, nil) from one that could not be read
func (a *Auth) tokenOf(r *http.Request, token string) (*User, error) {
	key := tokenKey(token)
	a.mu.Lock()
	s, ok := a.sessions[key]
	gen := a.sessGen
	a.mu.Unlock()
	for try := 0; !ok; try++ {
		v, err := a.kvErr(r.Context(), "session/"+key)
		if v == "" || err != nil {
			return nil, err
		}
		exp, rest, _ := strings.Cut(v, "|")
		name, dev, hasDev := strings.Cut(rest, "|") // "exp|user|device"
		if !hasDev && name != "" {
			// a session from before devices: it belongs to the device it comes from (so unlinking it ends it)
			if dev = deviceOf(r); dev != "" {
				a.store.SetKV(r.Context(), "session/"+key, []byte(v+"|"+dev))
			}
		}
		n, _ := strconv.ParseInt(exp, 10, 64)
		s = session{exp: time.Unix(n, 0), user: name}
		// a session from before users (no name) belonged to whoever knew the one password: it ends, its device
		// logs in again as a user
		a.mu.Lock()
		if to := a.renaming[s.user]; to != "" && a.users[s.user] == nil {
			s.user = to // renamed already, the stored session not yet
		}
		if ok = gen == a.sessGen; ok {
			a.sessions[key] = s
		} else if gen = a.sessGen; try == 2 {
			ok = true // sessions keep changing: this answer is not cached
		}
		a.mu.Unlock()
	}
	if !time.Now().Before(s.exp) {
		return nil, nil
	}
	if s.user == GuestName {
		if !a.guestOn(r.Context()) {
			return nil, nil // the guest login was switched off: its sessions end
		}
		return &User{Name: GuestName}, nil
	}
	return a.user(s.user), nil // a removed user's sessions end with them
}

func tokenKey(token string) string {
	h := sha256.Sum256([]byte(token))
	return hex.EncodeToString(h[:])
}

// login starts a session for user, makes it the device's current one and adds it to the device's list (an older
// session of the same user on this device is replaced)
func (a *Auth) login(w http.ResponseWriter, r *http.Request, user string) error {
	b := make([]byte, 32)
	rand.Read(b)
	token := base64.RawURLEncoding.EncodeToString(b)
	life := sessionLife
	if user == GuestName {
		life = guestLife
	}
	exp := time.Now().Add(life)
	key := tokenKey(token)
	dev := ensureDevice(w, r)
	if err := a.store.SetKV(r.Context(), "session/"+key, []byte(strconv.FormatInt(exp.Unix(), 10)+"|"+user+"|"+dev)); err != nil {
		return err
	}
	if user != GuestName {
		// somebody logged in here: an unlinked device is a device again (not by a guest's button: that needs no
		// password, and the home network's pass would come back with it)
		if d := a.device(dev); d != nil && d.NoHome {
			a.changeDevice(r.Context(), dev, func(d *Device) { d.NoHome, d.Left, d.LeftAt = false, "", 0 })
		}
		a.touch(r, dev, user)
	}
	a.mu.Lock()
	a.sessions[key] = session{exp: exp, user: user}
	a.mu.Unlock()
	tokens, users := a.deviceSessions(r)
	if c, err := r.Cookie(sessionCookie); err == nil && a.tokenUser(r, c.Value) != nil && !contains(tokens, c.Value) {
		tokens, users = append(tokens, c.Value), append(users, a.tokenUser(r, c.Value).Name) // from before the list
	}
	all := []string{}
	for i, tok := range tokens {
		if users[i] != user {
			all = append(all, tok)
		} else if user == GuestName {
			a.dropSession(r.Context(), tok) // replaced: nobody holds it now
		}
	}
	a.setCookies(w, r, token, append(all, token))
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (a *Auth) dropSession(ctx context.Context, token string) {
	key := tokenKey(token)
	if err := a.store.DeleteKV(context.WithoutCancel(ctx), "session/"+key); err != nil {
		a.log.Error("auth: session not ended", "err", err)
	}
	a.forgetSession(key)
}

// forgetSession: a stored session has ended: not cached any more, nor by a request that read it before
func (a *Auth) forgetSession(key string) {
	a.mu.Lock()
	delete(a.sessions, key)
	a.sessGen++
	a.mu.Unlock()
}

// dropSessions ends the stored sessions match picks (by user and device: "" — a session from before devices);
// the count ended; an error: some of them may be alive
func (a *Auth) dropSessions(ctx context.Context, match func(user, dev string) bool) (int, error) {
	all, err := a.store.KVPrefix(ctx, "session/")
	if err != nil {
		return 0, err
	}
	n := 0
	var errs []error
	for k, v := range all {
		_, rest, _ := strings.Cut(string(v), "|")
		name, dev, _ := strings.Cut(rest, "|") // "exp|user|device"
		if name == "" || !match(name, dev) {
			continue
		}
		if err := a.store.DeleteKV(ctx, k); err != nil {
			errs = append(errs, err)
			continue
		}
		a.forgetSession(strings.TrimPrefix(k, "session/"))
		n++
	}
	return n, errors.Join(errs...)
}

func secure(r *http.Request) bool {
	return r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
}

// sameSite: the cookies' SameSite — Lax, or None for a page in a frame (our Samsung TV app holds the client in one:
// a Lax cookie never comes into a frame of another site's page). None only over https (it needs Secure); the state
// changes stay guarded by crossSite (Sec-Fetch-Site, Origin), not by SameSite.
func sameSite(r *http.Request) http.SameSite {
	if secure(r) && (r.Header.Get("X-KinoGo-Frame") != "" || r.Header.Get("Sec-Fetch-Dest") == "iframe") {
		return http.SameSiteNoneMode
	}
	return http.SameSiteLaxMode
}

// hashSlots: password hashes made at once (each is ~0.1 s of a core): a flood of logins queues instead of taking
// every core
var hashSlots = make(chan struct{}, max(2, runtime.NumCPU()/2))

// errBusy: no hash slot came free in hashWait — the server answers "busy" (503), and the try is not counted
var errBusy = errors.New("сервер занят, попробуйте через минуту")

// hashWait: how long a hash waits for a slot: a flood queues behind it no longer than that
var hashWait = 10 * time.Second

func pbkdf(pw string, salt []byte, rounds, n int) ([]byte, error) {
	t := time.NewTimer(hashWait)
	defer t.Stop()
	select {
	case hashSlots <- struct{}{}:
	case <-t.C:
		return nil, errBusy
	}
	defer func() { <-hashSlots }()
	return pbkdf2.Key(sha256.New, pw, salt, rounds, n)
}

var dummy atomic.Value // dummyHash's, once made

// dummyHash: a hash of nobody's password, checked for an unknown name so it takes the time a real one does (errBusy:
// none made yet and no hash slot free — tried again the next time)
func dummyHash() (string, error) {
	if h, _ := dummy.Load().(string); h != "" {
		return h, nil
	}
	b := make([]byte, 18)
	rand.Read(b)
	h, err := hashPassword(base64.RawURLEncoding.EncodeToString(b))
	if err == nil {
		dummy.Store(h)
	}
	return h, err
}

func hashPassword(pw string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	k, err := pbkdf(pw, salt, pbkdfRounds, 32)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("pbkdf2-sha256$%d$%s$%s", pbkdfRounds, hex.EncodeToString(salt), hex.EncodeToString(k)), nil
}

func checkPassword(stored, pw string) bool {
	ok, err := verifyPassword(stored, pw)
	return ok && err == nil
}

// verifyPassword: checkPassword that tells a wrong password (false, nil) from no hash slot (false, errBusy)
func verifyPassword(stored, pw string) (bool, error) {
	p := strings.Split(stored, "$")
	if len(p) != 4 || p[0] != "pbkdf2-sha256" {
		return false, nil
	}
	rounds, _ := strconv.Atoi(p[1])
	salt, err1 := hex.DecodeString(p[2])
	want, err2 := hex.DecodeString(p[3])
	if err1 != nil || err2 != nil || rounds <= 0 {
		return false, nil
	}
	if rounds > 10*pbkdfRounds {
		return false, nil // not ours: no stored hash is made so slow
	}
	k, err := pbkdf(pw, salt, rounds, len(want))
	if err != nil {
		return false, err
	}
	return subtle.ConstantTimeCompare(k, want) == 1, nil
}

// Wrong guesses (passwords, the parents' PIN, pairing codes) are counted per client address — an IPv6 client per
// its /64, which one home line gets whole. An attempt is counted when it starts, before the slow hash, so a burst
// of requests sent at once gets no more tries than the same requests one by one: maxTries in a row, then
// restFor of rest. A right password clears the count; a right code or PIN takes its own try back.
const (
	maxTries = 5
	restFor  = 15 * time.Minute
)

// AddrGroup: the address a client is counted under — the address itself, an IPv6 one cut to its /64
func AddrGroup(ip string) string {
	p := net.ParseIP(ip)
	if p == nil || p.To4() != nil {
		return ip
	}
	return p.Mask(net.CIDRMask(64, 128)).String() + "/64"
}

// guestAllowed counts a guest login from ip; false: there were guestsPerHour of them this hour already
func (a *Auth) guestAllowed(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return hourly(&a.guests, AddrGroup(ip), guestsPerHour)
}

// hourly counts one more of k in m; false: there were most of them this hour already (a.mu held)
func hourly(m *map[string]*failure, k string, most int) bool {
	now := time.Now()
	if *m == nil {
		*m = map[string]*failure{}
	}
	f := (*m)[k]
	if f == nil || !now.Before(f.until) {
		f = &failure{until: now.Add(time.Hour)}
		(*m)[k] = f
	}
	if f.n >= most {
		return false
	}
	f.n++
	return true
}

// signupOn: people may make an account of their own (a name and a password)
func (a *Auth) signupOn(ctx context.Context) bool { return a.kv(ctx, "signup") == "1" }

// signup makes a regular user for whoever asks; the error is theirs to read, with its status
func (a *Auth) signup(ctx context.Context, ip, name, password string) (*User, int, error) {
	k := AddrGroup(ip)
	a.mu.Lock()
	ok := hourly(&a.signups, k, signupTries)
	a.mu.Unlock()
	if !ok {
		return nil, 429, errors.New("слишком много попыток, попробуйте через час")
	}
	if len(password) < 8 || len(password) > 200 {
		return nil, 400, errors.New("пароль — от 8 до 200 символов")
	}
	if !validName(name) {
		return nil, 400, errors.New("имя — буквы, цифры, «.», «-», «_», до 32 знаков")
	}
	// one that differs from a user's by its case only passes for them
	for _, u := range a.usersSorted() {
		if strings.EqualFold(u.Name, name) {
			return nil, 409, errors.New("имя занято, выберите другое")
		}
	}
	// counted before the account is made (many asked at once), given back when it was not
	a.mu.Lock()
	if ok = hourly(&a.signed, k, signupsPerAddr); ok {
		if ok = hourly(&a.signed, "", signupsPerHour); !ok {
			a.signed[k].n--
		}
	}
	a.mu.Unlock()
	if !ok {
		return nil, 429, errors.New("слишком много новых аккаунтов, попробуйте через час")
	}
	u, err := a.createUser(ctx, name, password, false)
	if err != nil {
		a.mu.Lock()
		for _, x := range []string{k, ""} {
			if f := a.signed[x]; f != nil && f.n > 0 {
				f.n--
			}
		}
		a.mu.Unlock()
		var taken takenError
		if errors.As(err, &taken) {
			return nil, 409, errors.New("имя занято, выберите другое")
		}
		return nil, 500, err
	}
	return u, 200, nil
}

// sweep forgets what is over: ended sessions, one-off devices, old counts. A guest's session from when it was kept
// as long as a user's gets a guest's term.
func (a *Auth) sweep(ctx context.Context) error {
	all, err := a.store.KVPrefix(ctx, "session/")
	if err != nil {
		return err
	}
	now := time.Now()
	last := now.Add(guestLife).Unix()
	forget := func(k string) { a.forgetSession(strings.TrimPrefix(k, "session/")) }
	for k, v := range all {
		exp, rest, _ := strings.Cut(string(v), "|")
		n, err := strconv.ParseInt(exp, 10, 64)
		if err != nil {
			continue
		}
		name, _, _ := strings.Cut(rest, "|")
		switch {
		case n <= now.Unix():
			if err := a.store.DeleteKV(ctx, k); err != nil {
				return err
			}
			forget(k)
		case name == GuestName && n > last:
			// only if it is still there: one ended meanwhile must not come back
			if _, err := a.store.DB.ExecContext(ctx, `UPDATE kv SET value = ? WHERE ns = ? AND key = ?`,
				[]byte(strconv.FormatInt(last, 10)+"|"+rest), a.store.ns, k); err != nil {
				return err
			}
			forget(k)
		}
	}
	a.mu.Lock()
	for _, m := range []map[string]*failure{a.guests, a.signups, a.signed} {
		for k, f := range m {
			if !now.Before(f.until) {
				delete(m, k)
			}
		}
	}
	a.mu.Unlock()
	return a.sweepDevices(ctx)
}

// throttled: this address is resting after too many wrong guesses (a look only: attempt counts)
func (a *Auth) throttled(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	f := a.fails[AddrGroup(ip)]
	return f != nil && time.Now().Before(f.until)
}

// attempt counts a guess from ip before it is checked; false: the address is resting (the guess is not made)
func (a *Auth) attempt(ip string) bool {
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pruneFails(now)
	k := AddrGroup(ip)
	f := a.fails[k]
	if f == nil {
		f = &failure{}
		a.fails[k] = f
	}
	f.last = now
	if now.Before(f.until) {
		return false
	}
	if f.n >= maxTries {
		f.n, f.until, f.of = 0, now.Add(restFor), nil
		a.log.Warn("auth: too many wrong guesses, resting", "ip", k)
		return false
	}
	f.n++
	return true
}

// undo takes a counted guess back: it was right (a code, the PIN)
func (a *Auth) undo(ip string) {
	a.mu.Lock()
	if f := a.fails[AddrGroup(ip)]; f != nil && f.n > 0 {
		f.n--
	}
	a.mu.Unlock()
}

// cleared: name's right password — this guess and the wrong ones of the same name are forgiven, not those of others:
// a login of one's own between them would make guessing somebody else's password free
func (a *Auth) cleared(ip, name string) {
	a.mu.Lock()
	if f := a.fails[AddrGroup(ip)]; f != nil {
		f.n = max(f.n-1-f.of[name], 0)
		delete(f.of, name)
	}
	a.mu.Unlock()
}

// wrong: the guess just counted was at name's password
func (a *Auth) wrong(ip, name string) {
	a.mu.Lock()
	if f := a.fails[AddrGroup(ip)]; f != nil && f.n > 0 {
		if f.of == nil {
			f.of = map[string]int{}
		}
		f.of[name]++
	}
	a.mu.Unlock()
}

// failed: a wrong guess (counted by attempt already) costs a second
func (a *Auth) failed(ip string) {
	time.Sleep(time.Second)
}

// pruneFails drops the addresses not seen for an hour and not resting (every few minutes; under a.mu)
func (a *Auth) pruneFails(now time.Time) {
	if now.Sub(a.pruned) < 5*time.Minute {
		return
	}
	a.pruned = now
	for k, f := range a.fails {
		if now.After(f.until) && now.Sub(f.last) > time.Hour {
			delete(a.fails, k)
		}
	}
}

// readJSON reads a small JSON body (application/json only: see jsonBody)
func readJSON(r *http.Request, v any) error {
	if !jsonBody(r) {
		return fmt.Errorf("the body must be application/json")
	}
	return json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(v)
}

// maxName: a user name's length at most, in bytes (a Cyrillic letter is two)
const maxName = 32

// validName: a user name — letters, digits, ".", "-", "_", up to maxName bytes
func validName(n string) bool {
	if n == "" || len(n) > maxName || strings.EqualFold(n, GuestName) {
		return false
	}
	for _, c := range n {
		if !(c == '.' || c == '-' || c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' ||
			c >= 'а' && c <= 'я' || c >= 'А' && c <= 'Я' || c == 'ё' || c == 'Ё') {
			return false
		}
	}
	return true
}

// createUser adds a user (the name taken: an error).
func (a *Auth) createUser(ctx context.Context, name, password string, admin bool, kids ...bool) (*User, error) {
	if !validName(name) {
		return nil, fmt.Errorf("имя — буквы, цифры, «.», «-», «_», до 32 знаков")
	}
	if len(password) < 6 {
		return nil, fmt.Errorf("пароль — хотя бы 6 символов")
	}
	if a.user(name) != nil {
		return nil, errTaken(name)
	}
	h, err := hashPassword(password) // slow: before the name is held, so the check and the taking are one step
	if err != nil {
		return nil, err
	}
	u := &User{Name: name, Hash: h, Admin: admin, Key: newKey(), Created: time.Now().Unix(), Kids: len(kids) > 0 && kids[0] && !admin}
	a.saveMu.Lock()
	defer a.saveMu.Unlock()
	a.mu.Lock()
	taken := a.users[name] != nil || a.renaming[name] != "" // a name being left: its sessions are still moving
	a.mu.Unlock()
	if taken {
		return nil, errTaken(name)
	}
	// sessions left of a removed user of this name (a removal once cut off half way) must not open the new one
	if _, err := a.dropSessions(ctx, func(user, _ string) bool { return user == name }); err != nil {
		return nil, err
	}
	a.mu.Lock()
	a.users[u.Name] = u // held: a second create of the name sees it at once
	a.keys[u.Key] = u.Name
	a.mu.Unlock()
	if err := a.saveUser(ctx, u); err != nil {
		a.mu.Lock()
		if a.users[name] == u {
			delete(a.users, name)
			delete(a.keys, u.Key)
		}
		a.mu.Unlock()
		return nil, err
	}
	return u, nil
}

// takenError: the name is someone's already
type takenError string

func (e takenError) Error() string {
	return "пользователь " + string(e) + " уже есть"
}

func errTaken(name string) error { return takenError(name) }

func (a *Auth) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth", func(w http.ResponseWriter, r *http.Request) {
		lan := a.atHome(r)
		has := a.hasUsers()
		out := map[string]any{"setup": !has, "setup_allowed": !has && lan, "ip": ClientIP(r), "guest": a.guestOn(r.Context()), "signup": a.signupOn(r.Context()),
			"session": a.sessionUser(r) != nil, "lan": lan, "lan_trusted": a.lanTrusted(r.Context()),
			// a home address by a name not counted as the server's: the admin may add it (Адреса сервера)
			"lan_foreign_host": !lan && isPrivate(ClientIP(r)), "host": hostOnly(r.Host)}
		if v, _ := ViewerOf(r.Context()); v.Admin && a.sessionUser(r) != nil {
			out["hosts"] = a.hosts(r.Context())
		}
		_, accounts := a.deviceSessions(r)
		if accounts == nil {
			accounts = []string{}
		}
		// at home (the home network trusted) any user is a choice away, no password
		if a.homeOwner(r) != "" {
			accounts = []string{}
			for _, u := range a.usersSorted() {
				accounts = append(accounts, u.Name)
			}
			if a.guestOn(r.Context()) {
				accounts = append(accounts, GuestName)
			}
		}
		out["accounts"] = accounts
		v, ok := ViewerOf(r.Context())
		out["authed"] = ok
		if ok {
			avatar := ""
			if u := a.user(v.Name); u != nil {
				avatar = u.Avatar
			}
			// the key is the user's to hand out: not to whoever the home network lets in as the owner
			key := ""
			if u := a.sessionUser(r); u != nil && u.Name == v.Name {
				key = v.Key
			}
			out["user"] = map[string]any{"name": v.Name, "admin": v.Admin, "key": key, "guest": v.Guest, "avatar": avatar, "kids": v.Kids, "age": v.Age,
				"kids_device": v.KidsDevice}
			if a.firstPassword(r, v) {
				out["user"].(map[string]any)["no_pass"] = true
			}
			out["pin"] = a.pinSet(r.Context())
			out["avatars"] = a.avatars(append(accounts, v.Name))
		}
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, 200, out)
	})
	mux.HandleFunc("POST /api/auth/setup", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Name, Password string
			Guest          bool
		}
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if a.hasUsers() || !a.atHome(r) {
			WriteJSON(w, 403, map[string]string{"error": "первый пользователь задаётся один раз и только из домашней сети"})
			return
		}
		if req.Name == "" {
			req.Name = "admin"
		}
		u, err := a.createUser(r.Context(), strings.TrimSpace(req.Name), req.Password, true)
		if err != nil {
			WriteJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		if req.Guest {
			a.store.SetKV(r.Context(), "guest", []byte("1"))
		}
		a.log.Info("auth: the first user", "user", u.Name, "guest", req.Guest, "ip", ClientIP(r))
		a.login(w, r, u.Name)
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
		ip := ClientIP(r)
		if !a.attempt(ip) {
			WriteJSON(w, 429, map[string]string{"error": "слишком много попыток, подождите 15 минут"})
			return
		}
		var req struct{ Name, Password string }
		readJSON(r, &req)
		u := a.user(strings.TrimSpace(req.Name))
		if strings.TrimSpace(req.Name) == "" {
			if all := a.usersSorted(); len(all) == 1 {
				u = a.user(all[0].Name) // the only user: the password is enough
			}
		}
		stored, err := dummyHash() // an unknown name is checked as long as a real one: the time tells no names
		if u != nil {
			stored = u.Hash
		}
		ok := false
		if err == nil {
			ok, err = verifyPassword(stored, req.Password)
		}
		if err != nil {
			a.undo(ip)
			WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		if u == nil || !ok {
			if u != nil {
				a.wrong(ip, u.Name)
			}
			a.failed(ip)
			WriteJSON(w, 403, map[string]string{"error": "неверное имя или пароль"})
			return
		}
		a.cleared(ip, u.Name)
		if err := a.login(w, r, u.Name); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: login", "user", u.Name, "ip", ip)
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/guest", func(w http.ResponseWriter, r *http.Request) {
		if !a.guestOn(r.Context()) {
			WriteJSON(w, 403, map[string]string{"error": "гостевой вход выключен"})
			return
		}
		if !a.kidsLeave(w, r) {
			return // a guest sees more than a children's profile
		}
		if !a.guestAllowed(ClientIP(r)) {
			WriteJSON(w, 429, map[string]string{"error": "слишком много гостевых входов с вашего адреса, попробуйте через час"})
			return
		}
		if err := a.login(w, r, GuestName); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: guest login", "ip", ClientIP(r))
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/signup", func(w http.ResponseWriter, r *http.Request) {
		if !a.hasUsers() || !a.signupOn(r.Context()) {
			WriteJSON(w, 403, map[string]string{"error": "регистрация выключена"})
			return
		}
		if !a.kidsLeave(w, r) {
			return // a new account sees more than a children's profile
		}
		var req struct{ Name, Password string }
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		ip := ClientIP(r)
		u, status, err := a.signup(r.Context(), ip, strings.TrimSpace(req.Name), req.Password)
		if err != nil {
			WriteJSON(w, status, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: user added", "user", u.Name, "by", "signup", "ip", ip)
		if err := a.login(w, r, u.Name); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		// the current user leaves this device; another one logged in on it (if any) becomes current
		if !a.kidsLeave(w, r) {
			return
		}
		tokens, _ := a.deviceSessions(r)
		cur := ""
		if c, err := r.Cookie(sessionCookie); err == nil {
			cur = c.Value
			a.dropSession(r.Context(), c.Value)
		}
		rest := []string{}
		for _, tok := range tokens {
			if tok != cur {
				rest = append(rest, tok)
			}
		}
		next := ""
		if len(rest) > 0 {
			next = rest[0]
		}
		a.setCookies(w, r, next, rest)
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/switch", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name, Pin string }
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if kidsLocked(r) {
			// out of a children's profile: the parents' PIN (to another children's profile too: the PIN keeps it simple)
			if !a.pinOK(r, req.Pin) {
				WriteJSON(w, 403, map[string]string{"error": "нужен родительский PIN"})
				return
			}
		}
		tokens, users := a.deviceSessions(r)
		for i, name := range users {
			if name == req.Name {
				a.setCookies(w, r, tokens[i], tokens)
				WriteJSON(w, 200, map[string]any{})
				return
			}
		}
		if o := a.homeOwner(r); o != "" {
			switch {
			case req.Name == o:
				a.login(w, r, o) // a session of the owner's own (not just the home network's pass)
			case a.user(req.Name) != nil || (req.Name == GuestName && a.guestOn(r.Context())):
				a.login(w, r, req.Name) // the home network is trusted: any user without a password
			default:
				WriteJSON(w, 404, map[string]string{"error": "нет такого пользователя"})
				return
			}
			WriteJSON(w, 200, map[string]any{})
			return
		}
		WriteJSON(w, 403, map[string]string{"error": "этот пользователь не входил на этом устройстве"})
	})
	mux.HandleFunc("POST /api/auth/password", func(w http.ResponseWriter, r *http.Request) {
		ip := ClientIP(r)
		v, ok := ViewerOf(r.Context())
		if !ok {
			WriteJSON(w, 401, map[string]string{"error": "login required"})
			return
		}
		var req struct{ Old, New string }
		if readJSON(r, &req) != nil || len(req.New) < 6 {
			WriteJSON(w, 400, map[string]string{"error": "новый пароль — хотя бы 6 символов"})
			return
		}
		u := a.user(v.Name)
		if v.Guest {
			WriteJSON(w, 403, map[string]string{"error": "у гостя нет пароля"})
			return
		}
		if a.firstPassword(r, v) {
			// nothing was let in by the password there was: the sessions stay
			ctx, stop := kept(r.Context())
			defer stop()
			if err := a.setPassword(ctx, v.Name, req.New); err != nil {
				WriteJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			a.log.Info("auth: the first password set", "user", v.Name, "ip", ip)
			WriteJSON(w, 200, map[string]any{})
			return
		}
		if !a.attempt(ip) {
			WriteJSON(w, 429, map[string]string{"error": "слишком много попыток, подождите 15 минут"})
			return
		}
		if u == nil || !checkPassword(u.Hash, req.Old) {
			a.failed(ip)
			WriteJSON(w, 403, map[string]string{"error": "неверный текущий пароль"})
			return
		}
		a.undo(ip)
		ctx, stop := kept(r.Context())
		defer stop()
		r = r.WithContext(ctx)
		if err := a.setPassword(r.Context(), u.Name, req.New); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		// every session ends, this device's too, which gets a new one: a session stolen before (this device's cookies
		// copied) goes with the old password
		ended, err := a.dropSessions(r.Context(), func(user, _ string) bool { return user == u.Name })
		a.pairs.drop(u.Name)
		if err != nil {
			a.log.Error("auth: password changed, its sessions not all ended", "user", u.Name, "err", err)
			WriteJSON(w, 500, map[string]string{"error": errSessionsLeft})
			return
		}
		if err := a.login(w, r, u.Name); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: password changed", "user", u.Name, "ip", ip, "sessions_ended", ended)
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/avatar", func(w http.ResponseWriter, r *http.Request) {
		v, ok := ViewerOf(r.Context())
		var req struct{ Avatar string }
		if !ok || v.Guest || readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if err := a.setAvatar(r.Context(), v.Name, req.Avatar); err != nil {
			WriteJSON(w, 400, map[string]string{"error": err.Error()})
			return
		}
		WriteJSON(w, 200, map[string]any{})
	})
	mux.HandleFunc("POST /api/auth/lan", func(w http.ResponseWriter, r *http.Request) {
		// changing who gets in without a password needs an admin's real session, not the home network's pass; on a
		// children's device nobody is an admin (onDevice)
		u := a.sessionUser(r)
		if v, _ := ViewerOf(r.Context()); u == nil || !v.Admin {
			WriteJSON(w, 401, map[string]string{"error": "войдите паролем администратора"})
			return
		}
		var req struct {
			Trusted *bool
			Hosts   *[]string // the server's own names (ownHost)
		}
		if readJSON(r, &req) != nil {
			WriteJSON(w, 400, map[string]string{"error": "bad request"})
			return
		}
		if req.Hosts != nil {
			list, err := cleanHosts(*req.Hosts)
			if err != nil {
				WriteJSON(w, 400, map[string]string{"error": err.Error()})
				return
			}
			if err := a.store.SetKV(r.Context(), "hosts", []byte(strings.Join(list, ","))); err != nil {
				WriteJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
			a.log.Info("auth: server names", "hosts", list, "by", u.Name)
		}
		if req.Trusted != nil {
			v := "1"
			if !*req.Trusted {
				v = "0"
			}
			if err := a.store.SetKV(r.Context(), "lan", []byte(v)); err != nil {
				WriteJSON(w, 500, map[string]string{"error": err.Error()})
				return
			}
		}
		WriteJSON(w, 200, map[string]any{"lan_trusted": a.lanTrusted(r.Context()), "hosts": a.hosts(r.Context())})
	})
	a.userRoutes(mux)
	a.deviceRoutes(mux)
	a.pairRoutes(mux)
}

// errSessionsLeft: a password is changed, but sessions of before may be alive
const errSessionsLeft = "пароль изменён, но не все прежние входы завершены — смените его ещё раз"

// firstPassword: v may set a password without the old one — nobody knows it, and the request comes with a session of
// their own, not by the home network's pass, not from a children's profile
func (a *Auth) firstPassword(r *http.Request, v Viewer) bool {
	u := a.sessionUser(r)
	return u != nil && u.Name == v.Name && u.NoPass && !v.Guest && !v.Kids
}

func (a *Auth) setPassword(ctx context.Context, name, pw string) error {
	h, err := hashPassword(pw)
	if err != nil {
		return err
	}
	return a.changeUser(ctx, name, func(u *User) error {
		u.Hash, u.NoPass = h, false
		u.Key = newKey() // the /dl links' key too: one read with a stolen session dies with the old password
		return nil
	})
}

// usersSorted: the users by name
func (a *Auth) usersSorted() []User {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]User, 0, len(a.users))
	for _, u := range a.users {
		out = append(out, *u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// IsPrivate: an address of a home or loopback network (a client at home, see ClientIP)
func IsPrivate(ip string) bool { return isPrivate(ip) }

// isPrivate: an address of a home or loopback network
func isPrivate(ip string) bool {
	p := net.ParseIP(ip)
	return p != nil && (p.IsPrivate() || p.IsLoopback())
}
