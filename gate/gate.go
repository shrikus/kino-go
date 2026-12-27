// Package gate: the door of a rented TorrServer (cmd/ts-gate, install/ts-node). A TorrServer knows no users apart: they
// all see one list, remove each other's torrents, change its settings, and a stream by a hash needs no login at all.
// The gate stands before one that nothing else reaches, and lets through only what a viewer's client asks of it:
//
//	/echo, /torrents, /torrent/upload, /cache, /ffp, /stream, /play, /settings (reading), /viewed (nothing kept), /download (the speed test)
//
// Everybody sees and touches only the torrents they added (owners.go); a .torrent is fetched by the gate, not by
// TorrServer (torrent.go: no address of the server's own network, no private tracker's release); streams and addresses
// at once are limited per account (streams.go). The accounts come from KinoGo (sync.go, modules/rent): the gate asks
// for them, so KinoGo needs no way in, and works on with the last ones while KinoGo is away.
package gate

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

type Config struct {
	Listen   string         // ":8080"
	Upstream string         // the TorrServer: http://torrserver:8090
	Auth     string         // TorrServer's own login, "name:password": without it anything that makes TorrServer call itself may stop it
	Kino     string         // KinoGo's address: https://kino.example.com
	Key      string         // this server's key, from KinoGo
	Dir      string         // where the accounts and the owners are kept over a restart
	Settings map[string]any // TorrServer's settings kept on it (CacheSize…); none: left alone
}

// Account: who may come in, as KinoGo gives it (modules/rent)
type Account struct {
	Login   string `json:"login"`
	Pass    string `json:"pass"`    // sha256 of the password, hex (the password is random: no salt needed)
	Until   int64  `json:"until"`   // unix; after it nothing new is let in
	Streams int    `json:"streams"` // videos at once
	IPs     int    `json:"ips"`     // addresses watching at once
}

type Gate struct {
	cfg    Config
	log    *slog.Logger
	up     *http.Client // to TorrServer
	fetch  *http.Client // .torrent files: public addresses only
	mu     sync.RWMutex
	accs   map[string]Account
	keys   map[string]string // a password's hash -> its account's login (keyed)
	own    *owners
	live   *streams
	upOK   bool // TorrServer answered at the last sync
	fails  *throttle
	busy   slots
	sizes  known   // torrents fit for TorrServer's arithmetic (check.go)
	large  weights // large ones added or read lately
	fresh  fresh   // magnets not looked at yet
	speed  pace    // speed tests
	locks  hashLocks
	left   orphans
	off    bool // KinoGo has this server switched off: nobody comes in, the lists wait (syncLoop only)
	stale  bool // the accounts are not on the disk yet (syncLoop only)
	synced time.Time
}

func New(cfg Config, log *slog.Logger) (*Gate, error) {
	cfg.Upstream, cfg.Kino = strings.TrimRight(cfg.Upstream, "/"), strings.TrimRight(cfg.Kino, "/")
	own, err := loadOwners(filepath.Join(cfg.Dir, "owners.json"))
	if err != nil {
		return nil, err
	}
	g := &Gate{cfg: cfg, log: log, accs: map[string]Account{}, own: own, live: newStreams(), fails: newThrottle(),
		up:    &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 64, IdleConnTimeout: time.Minute}},
		fetch: fetcher(core.RefusePrivate)}
	g.loadAccounts()
	return g, nil
}

// Run serves until ctx is done
func (g *Gate) Run(ctx context.Context) error {
	go g.syncLoop(ctx)
	go g.keepSettings(ctx)
	srv := &http.Server{Addr: g.cfg.Listen, Handler: g, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		<-ctx.Done()
		stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		srv.Shutdown(stop)
	}()
	err := srv.ListenAndServe()
	g.own.save()
	if ctx.Err() != nil {
		return nil
	}
	return err
}

func hashPass(p string) string {
	h := sha256.Sum256([]byte(p))
	return hex.EncodeToString(h[:])
}

// login: who asks — the header, or a stream's link with ?auth=<base64url of login:password>: a browser's own <video>
// drops a login written before the address and would ask the viewer for it
func login(r *http.Request) (user, pass string, ok bool) {
	if user, pass, ok = r.BasicAuth(); ok {
		return user, pass, true
	}
	if (r.Method == http.MethodGet || r.Method == http.MethodHead) && strings.HasPrefix(r.URL.Path, "/stream/") {
		if b, err := base64.RawURLEncoding.DecodeString(r.URL.Query().Get("auth")); err == nil {
			return strings.Cut(string(b), ":")
		}
	}
	return "", "", false
}

// account: the request's account by its Basic login or its address's key (false: none such, a wrong password)
func (g *Gate) account(r *http.Request) (Account, bool) {
	if key, _, ok := keyed(r.URL.Path); ok {
		g.mu.RLock()
		defer g.mu.RUnlock()
		a, ok := g.accs[g.keys[hashPass(key)]]
		return a, ok
	}
	user, pass, ok := login(r)
	if !ok {
		return Account{}, false
	}
	g.mu.RLock()
	a, found := g.accs[user]
	g.mu.RUnlock()
	same := subtle.ConstantTimeCompare([]byte(a.Pass), []byte(hashPass(pass))) == 1
	return a, found && same
}

// reKeyed: https://server/<password>/echo — an address of one's own, for programs that hand their player a link without
// the login (the TorrServe app). The passwords KinoGo makes are 12 of these characters (modules/rent, random), longer
// than any path here. TorrServe puts ":8090" after an address without a port, once more each time it is applied.
var reKeyed = regexp.MustCompile(`^/([a-z2-9]{12})(?::\d{1,5})*(/.*)?$`)

func keyed(path string) (key, rest string, ok bool) {
	m := reKeyed.FindStringSubmatch(path)
	if m == nil {
		return "", "", false
	}
	return m[1], cmp.Or(m[2], "/"), true
}

// asked: a turn for a small question to TorrServer; false: too many at once, answered already
func (g *Gate) asked(w http.ResponseWriter, a Account) (done func(), ok bool) {
	done, ok = g.busy.take(a.Login+" ask", maxAsk)
	if !ok {
		fail(w, http.StatusTooManyRequests, "слишком много запросов сразу")
	}
	return done, ok
}

func fail(w http.ResponseWriter, code int, msg string) {
	core.WriteJSON(w, code, map[string]string{"error": msg})
}

// place: where a viewer is, for the limits — an IPv4 address, or an IPv6 one's /64: a home has a whole one, and its
// devices change their addresses in it
func place(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Unmap().Is4() {
		return ip
	}
	p, _ := a.WithZone("").Prefix(64)
	return p.String()
}

func (g *Gate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	// any page may ask (KinoGo's, Lampa's): the login travels in a header the page must know, no cookies are used
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Expose-Headers", "Content-Length, Content-Range, Accept-Ranges")
	// a torrent's file may be a web page, and its link opens it at this server's name: no scripts, no forms there. A
	// player does not look at it.
	h.Set("Content-Security-Policy", "sandbox")
	if r.Method == http.MethodOptions {
		h.Set("Access-Control-Allow-Methods", "GET, HEAD, POST, OPTIONS")
		h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range, X-Requested-With")
		h.Set("Access-Control-Max-Age", "86400")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	r.Header.Del("X-Real-IP") // Caddy says who it is in X-Forwarded-For; this one is whatever the client wrote
	ip := place(core.ClientIP(r))
	a, ok := g.account(r)
	if !ok {
		// the wrong logins only: a right one from the same home (another device keeps an old password) goes on. The
		// passwords are random and long: there is no guessing one.
		if g.fails.blocked(ip) {
			fail(w, http.StatusTooManyRequests, "слишком много неверных паролей, попробуйте через 15 минут")
			return
		}
		_, _, key := keyed(r.URL.Path)
		if _, _, given := login(r); given || key || r.Header.Get("Authorization") != "" {
			if g.fails.fail(ip) == maxTries {
				g.log.Warn("wrong logins in a row: this address waits", "ip", ip, "agent", r.UserAgent())
			}
		} else { // a login that does not fit (its term is over) is not asked for again: a browser would show its window
			h.Set("WWW-Authenticate", `Basic realm="TorrServer"`)
		}
		fail(w, http.StatusUnauthorized, "нужны логин и пароль")
		return
	}
	if time.Now().Unix() >= a.Until {
		fail(w, http.StatusPaymentRequired, "срок аренды TorrServer закончился")
		return
	}
	if _, rest, ok := keyed(r.URL.Path); ok { // from here on as without the key: it is in no log
		u := *r.URL
		u.Path, u.RawPath = rest, ""
		r = r.WithContext(r.Context())
		r.URL = &u
	}
	p := r.URL.Path
	get, post := r.Method == http.MethodGet || r.Method == http.MethodHead, r.Method == http.MethodPost
	switch {
	case p == "/echo" && get:
		g.pass(w, r, "/echo", nil)
	case p == "/torrents" && post:
		g.torrents(w, r, a)
	case p == "/torrent/upload" && post:
		g.upload(w, r, a)
	case p == "/cache" && post:
		if done, ok := g.asked(w, a); ok {
			defer done()
			g.cache(w, r, a)
		}
	case p == "/settings" && post:
		g.settings(w, r, a)
	case p == "/viewed" && post: // one list for everybody on TorrServer: none here
		core.WriteJSON(w, 200, []any{})
	case strings.HasPrefix(p, "/download/") && get: // the client's speed test (megabytes): takes a place as a video does, one at a time
		n, err := strconv.Atoi(strings.TrimPrefix(p, "/download/"))
		if err != nil || n < 1 || n > 1000 {
			fail(w, http.StatusBadRequest, "size: 1–1000")
			return
		}
		done, why := g.measure(r, a)
		if why != "" {
			fail(w, http.StatusTooManyRequests, why)
			return
		}
		defer done()
		g.play(w, r, a, ip, "", "speed", "/download/"+strconv.Itoa(n), nil)
	case p == "/ffp/status" && get:
		g.pass(w, r, p, nil)
	case strings.HasPrefix(p, "/ffp/") && get:
		if hash, id, ok := hashAndID(strings.TrimPrefix(p, "/ffp/")); ok && g.own.has(a.Login, hash) {
			done, ok := g.busy.take(a.Login+" ffp", maxFfp)
			if !ok {
				fail(w, http.StatusTooManyRequests, "сервер ещё читает дорожки других раздач")
				return
			}
			defer done()
			// TorrServer's ffprobe goes on for its minute though nobody waits: the slot is held as long
			ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 70*time.Second)
			defer cancel()
			if g.ready(ctx, w, r, a.Login, hash) {
				g.pass(w, r.WithContext(ctx), "/ffp/"+hash+"/"+id, nil)
			}
			return
		}
		fail(w, http.StatusNotFound, "нет такой раздачи")
	case strings.HasPrefix(p, "/play/") && get:
		if hash, id, ok := hashAndID(strings.TrimPrefix(p, "/play/")); ok && g.own.has(a.Login, hash) {
			g.play(w, r, a, ip, hash, id, "/play/"+hash+"/"+id, nil)
			return
		}
		fail(w, http.StatusNotFound, "нет такой раздачи")
	case (p == "/stream" || strings.HasPrefix(p, "/stream/")) && get:
		g.stream(w, r, a, ip)
	default:
		fail(w, http.StatusNotFound, "not found")
	}
}

var (
	reHash = regexp.MustCompile(`^[0-9a-f]{40}$`)
	reID   = regexp.MustCompile(`^\d{1,6}$`)
)

func hashAndID(s string) (hash, id string, ok bool) {
	hash, id, _ = strings.Cut(s, "/")
	hash = strings.ToLower(hash)
	return hash, id, reHash.MatchString(hash) && reID.MatchString(id)
}

func (g *Gate) authorize(req *http.Request) {
	if name, pass, ok := strings.Cut(g.cfg.Auth, ":"); ok {
		req.SetBasicAuth(name, pass)
	}
}

// send: a request to TorrServer, without the viewer's login; path and query are the gate's own
func (g *Gate) send(r *http.Request, method, path string, q url.Values, ctype string, body io.Reader) (*http.Response, error) {
	u, err := url.Parse(g.cfg.Upstream)
	if err != nil {
		return nil, err
	}
	u.Path, u.RawQuery = path, q.Encode()
	req, err := http.NewRequestWithContext(r.Context(), method, u.String(), body)
	if err != nil {
		return nil, err
	}
	g.authorize(req)
	for _, k := range []string{"Range", "If-Range"} {
		if v := r.Header.Get(k); v != "" {
			req.Header.Set(k, v)
		}
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	return g.up.Do(req)
}

var passed = []string{"Content-Type", "Content-Length", "Content-Range", "Accept-Ranges", "Etag", "Last-Modified", "Cache-Control"}

func copyHeaders(w http.ResponseWriter, res *http.Response) {
	for _, k := range passed {
		if v := res.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/") { // read as what it says, a video's type is left to the player
		w.Header().Set("X-Content-Type-Options", "nosniff")
	}
}

func (g *Gate) down(w http.ResponseWriter, r *http.Request, err error) {
	if r.Context().Err() == nil {
		g.log.Warn("torrserver", "path", r.URL.Path, "err", err)
		fail(w, http.StatusBadGateway, "TorrServer на сервере не отвечает")
	}
}

// pass: a GET handed over as it is
func (g *Gate) pass(w http.ResponseWriter, r *http.Request, path string, q url.Values) {
	res, err := g.send(r, r.Method, path, q, "", nil)
	if err != nil {
		g.down(w, r, err)
		return
	}
	defer res.Body.Close()
	copyHeaders(w, res)
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}

// ask: a JSON request to TorrServer and its answer
func (g *Gate) ask(r *http.Request, path string, body any) (int, []byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	res, err := g.send(r, http.MethodPost, path, nil, "application/json", bytes.NewReader(b))
	if err != nil {
		return 0, nil, err
	}
	defer res.Body.Close()
	out, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	return res.StatusCode, out, err
}

func reply(w http.ResponseWriter, code int, b []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	w.Write(b)
}

// what a JSON request may be: Lampa sends its card of the film along; so many read at once for an account
const (
	maxBody = 256 << 10
	manyBod = 16
)

// body: a JSON request's, read into v whatever it is; false: answered already
func (g *Gate) body(w http.ResponseWriter, r *http.Request, a Account, v any) (err error, ok bool) {
	done, ok := g.busy.take(a.Login+" body", manyBod)
	if !ok {
		fail(w, http.StatusTooManyRequests, "слишком много запросов сразу")
		return nil, false
	}
	defer done()
	rc := http.NewResponseController(w)
	rc.SetReadDeadline(time.Now().Add(bodyFor)) // one sent by drops holds memory
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	rc.SetReadDeadline(time.Time{}) // for the reading only
	if err == nil && len(b) > maxBody {
		fail(w, http.StatusRequestEntityTooLarge, "слишком большой запрос")
		return nil, false
	}
	if err == nil {
		err = json.NewDecoder(bytes.NewReader(b)).Decode(v)
	}
	return err, true
}

var bodyFor = 15 * time.Second

func (g *Gate) cache(w http.ResponseWriter, r *http.Request, a Account) {
	var req struct {
		Hash string `json:"hash"`
	}
	if _, ok := g.body(w, r, a, &req); !ok {
		return
	}
	req.Hash = strings.ToLower(req.Hash)
	if !g.own.has(a.Login, req.Hash) {
		fail(w, http.StatusNotFound, "нет такой раздачи")
		return
	}
	code, b, err := g.ask(r, "/cache", map[string]any{"action": "get", "hash": req.Hash})
	if err != nil {
		g.down(w, r, err)
		return
	}
	var c map[string]any
	if code == 200 && json.Unmarshal(b, &c) == nil {
		if t, ok := c["Torrent"].(map[string]any); ok {
			c["Torrent"] = mine(t, g.own.of(a.Login)[req.Hash])
		}
		core.WriteJSON(w, 200, c)
		return
	}
	reply(w, code, b)
}

// readable: TorrServer's settings a client reads to play well; the rest (paths, keys) is the server's own
var readable = []string{"CacheSize", "ReaderReadAHead", "PreloadCache", "ConnectionsLimit", "TorrentDisconnectTimeout",
	"ResponsiveMode", "UseDisk", "DownloadRateLimit", "UploadRateLimit"}

func (g *Gate) settings(w http.ResponseWriter, r *http.Request, a Account) {
	var req struct {
		Action string `json:"action"`
	}
	if _, ok := g.body(w, r, a, &req); !ok {
		return
	}
	if req.Action != "get" {
		fail(w, http.StatusForbidden, "настройки арендованного TorrServer меняет администратор")
		return
	}
	code, b, err := g.ask(r, "/settings", map[string]any{"action": "get"})
	if err != nil {
		g.down(w, r, err)
		return
	}
	var all map[string]any
	if code != 200 || json.Unmarshal(b, &all) != nil {
		fail(w, http.StatusBadGateway, "TorrServer на сервере не отдал настройки")
		return
	}
	out := map[string]any{}
	for _, k := range readable {
		if v, ok := all[k]; ok {
			out[k] = v
		}
	}
	core.WriteJSON(w, 200, out)
}
