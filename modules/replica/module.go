// Package replica: this KinoGo as a lazy replica of the master database — KinoDB's titles, the trackers' releases
// and the releases' tracks kept by a separate system (kino-db, cmd/kino-db) in Supabase. Nothing of them is
// fetched here from the aggregator, TMDB or Kinopoisk, and the index's walks stand still: what a viewer opens comes
// from the master and is kept here (KinoDB, the index, the tracks' store); TMDB's catalog and the ratings (other
// sites', Kinopoisk's) go through kino-db itself (its keys, not ours: /m/ratings/ here is a proxy to it). Handed
// back: the tracks read here (a client's, the tracks walk's) and what a title opened here lacks (asked for there).
//
// The master is read only with an account: this server signs in to Supabase with its login and password (an admin of
// kino-db hands them out: kino-db key add) and goes with the account's token — to the database, and to
// kino-db for TMDB and the ratings. It also takes the master's changes of the titles it holds.
//
// One address: the master database's (https), behind which a proxy sends /tmdb/ and /m/ratings/ to kino-db and
// the rest to Supabase. Plain http only to a home address (a server next to it, no certificate).
//
//	GET  /m/replica/settings  (admin) {"url", "anon_key", "login", "password" (set or not), "on", "status",
//	                          "mirror"?: the master's own copying of another database (a master that is a copy)}
//	POST /m/replica/settings  (admin) {"url"?, "anon_key"?, "login"?, "password"?} — "" clears; checked by
//	                          signing in
//	*    /m/ratings/…         kino-db's, for this server's viewer
//	                          (but Kinopoisk's pictures: fetched here, modules/tmdb/pictures.go)
package replica

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/modules/kinodb"
	"kino-go/modules/supa"
	"kino-go/modules/tmdb"
	"kino-go/modules/torrserver"
	"kino-go/modules/trackers"
)

func init() { core.Register("replica", func() core.Module { return &Module{} }) }

// Config: the master (Settings over it)
type Config struct {
	URL      string `json:"url"`      // the master database's address (Supabase's gateway): https://db.example.com
	AnonKey  string `json:"anon_key"` // its public (anon) key
	Login    string `json:"login"`    // this server's account on the master (kino-db key add)
	Password string `json:"password"` // its password
}

func (c Config) on() bool {
	return safeURL(c.URL) == nil && c.AnonKey != "" && c.Login != "" && c.Password != ""
}

var errPlain = errors.New("адрес мастер-базы — только https:// (http:// — лишь к адресу домашней сети)")

// safeURL: an address the password and the token may go to — https, or http to a home address
func safeURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return errors.New("адрес мастер-базы не указан или неверный")
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		h := u.Hostname()
		if ip := net.ParseIP(h); h == "localhost" || ip != nil && (ip.IsPrivate() || ip.IsLoopback()) {
			return nil
		}
	}
	return errPlain
}

const settingsKV = "settings"

type Module struct {
	cfg   Config // the config's
	store *core.Store
	log   interface {
		Info(string, ...any)
		Warn(string, ...any)
	}

	mu   sync.RWMutex
	set  Config // in force: Settings over the config
	db   *supa.Client
	last struct {
		at  time.Time
		err string
	}
	// the master's own copying from another (a master that is a mirror: kdb_mirror), asked at most every 15 s
	mirror struct {
		at  time.Time
		val json.RawMessage
	}
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "replica", Name: "Мастер-база", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.store, m.log = h.Store(), h.Log()
	m.apply(m.settings(ctx))
	r := h.HTTP()
	r.HandleFunc("GET /settings", m.handleSettings)
	r.HandleFunc("POST /settings", m.handleSetSettings)
	r.HandleRoot("GET /m/ratings/", http.HandlerFunc(m.handleRatings))
	r.HandleRoot("POST /m/ratings/", http.HandlerFunc(m.handleRatings))
	h.Jobs().Every("replica-changes", 5*time.Minute, time.Minute, m.changes)
	h.Jobs().Every("replica-calendar", 6*time.Hour, 2*time.Minute, m.calendar)
	return nil
}

// settings: Settings over the config
func (m *Module) settings(ctx context.Context) Config {
	c := m.cfg
	if b, ok, _ := m.store.KV(ctx, settingsKV); ok {
		var s Config
		if json.Unmarshal(b, &s) == nil {
			c = s
		}
	}
	return c
}

// apply: the master set in force — the other modules told (or told there is none)
func (m *Module) apply(c Config) {
	m.mu.Lock()
	m.set = c
	if c.on() {
		m.db = supa.Login(c.URL, c.AnonKey, c.Login, c.Password)
	} else {
		m.db = nil
	}
	m.mu.Unlock()
	if !c.on() {
		kinodb.SetRemote(nil)
		trackers.SetMaster(nil)
		torrserver.SetMaster(nil)
		tmdb.SetMaster("", nil)
		return
	}
	kinodb.SetRemote(m)
	trackers.SetMaster(releases{m})
	torrserver.SetMaster(m)
	tmdb.SetMaster(c.URL, m.token)
	m.log.Info("replica: the master database", "url", c.URL, "login", c.Login)
}

func (m *Module) client() (*supa.Client, Config) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.db, m.set
}

var errOff = errors.New("no master database")

// mirrorStatus: how the master copies another database, when it is a copy (its kdb_mirror: {source, ok, rows,
// took_ms, error, error_at}); nil — it is not one (no such function), or it did not answer. Status shows it.
func (m *Module) mirrorStatus(ctx context.Context) json.RawMessage {
	m.mu.RLock()
	at, val := m.mirror.at, m.mirror.val
	m.mu.RUnlock()
	if time.Since(at) < 15*time.Second {
		return val
	}
	db, _ := m.client()
	val = nil
	if db != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		var raw json.RawMessage
		if db.RPC(ctx, "kdb_mirror", map[string]any{}, &raw) == nil && len(raw) > 0 && string(raw) != "null" {
			val = raw
		}
		cancel()
	}
	m.mu.Lock()
	m.mirror.at, m.mirror.val = time.Now(), val
	m.mu.Unlock()
	return val
}

// note: the last answer of the master (Settings shows it)
func (m *Module) note(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.last.at = time.Now()
	m.last.err = ""
	if err != nil {
		m.last.err = err.Error()
	}
}

func (m *Module) rpc(ctx context.Context, fn string, args, out any) error {
	db, _ := m.client()
	if db == nil {
		return errOff
	}
	err := db.RPC(ctx, fn, args, out)
	var se supa.Error
	if err == nil || errors.As(err, &se) && se.Status < 500 {
		m.note(nil) // it answered
	} else {
		m.note(err)
	}
	return err
}

// --- kinodb.Remote

func (m *Module) Title(ctx context.Context, sys, val string) (json.RawMessage, error) {
	var raw json.RawMessage
	err := m.rpc(ctx, "kdb_title", map[string]string{"p_sys": sys, "p_val": val}, &raw)
	return raw, err
}

func (m *Module) Search(ctx context.Context, q string, limit int) ([]kinodb.SearchHit, error) {
	var out []kinodb.SearchHit
	err := m.rpc(ctx, "kdb_search", map[string]any{"p_q": q, "p_limit": limit}, &out)
	return out, err
}

func (m *Module) People(ctx context.Context, q string, limit int) ([]kinodb.PersonHit, error) {
	var out []kinodb.PersonHit
	err := m.rpc(ctx, "kdb_people_search", map[string]any{"p_q": q, "p_limit": limit}, &out)
	return out, err
}

func (m *Module) Want(ctx context.Context, uid, what string) error {
	var ok bool
	return m.rpc(ctx, "kdb_want", map[string]string{"p_uid": uid, "p_what": what}, &ok)
}

func (m *Module) Schedule(ctx context.Context, uid string) ([]kinodb.SchedEp, int64, error) {
	var out *struct {
		List []kinodb.SchedEp `json:"list"`
		At   int64            `json:"at"`
	}
	if err := m.rpc(ctx, "kdb_schedule_get", map[string]string{"p_uid": uid}, &out); err != nil || out == nil {
		return nil, 0, err
	}
	return out.List, out.At, nil
}

// calendar: the master's calendar from today, kept here with its titles
func (m *Module) calendar(ctx context.Context) error {
	if db, _ := m.client(); db == nil {
		return nil
	}
	var out struct {
		Days   []kinodb.CalendarDay `json:"days"`
		Titles []json.RawMessage    `json:"titles"`
	}
	if err := m.rpc(ctx, "kdb_calendar_get", map[string]string{"p_from": time.Now().Format("2006-01-02")}, &out); err != nil {
		return err
	}
	return kinodb.TakeCalendar(ctx, out.Days, out.Titles)
}

// --- trackers.Master (a method of another name: Search is KinoDB's)

type releases struct{ m *Module }

func (r releases) Search(ctx context.Context, tracker, text string, limit int) (json.RawMessage, error) {
	var raw json.RawMessage
	err := r.m.rpc(ctx, "rel_search", map[string]any{"p_tracker": tracker, "p_q": text, "p_limit": limit}, &raw)
	return raw, err
}

func (r releases) Counts(ctx context.Context) (map[string]int, error) {
	var out map[string]int
	err := r.m.rpc(ctx, "rel_counts", map[string]any{}, &out)
	return out, err
}

func (r releases) Seeds(ctx context.Context, rows []trackers.SeedRow) (int, error) {
	var n int
	err := r.m.rpc(ctx, "submit_seeds", map[string]any{"p_rows": rows}, &n)
	return n, err
}

// --- torrserver.Master

func (m *Module) Probes(ctx context.Context, hashes, refs []string) (map[string]json.RawMessage, map[string]json.RawMessage, error) {
	if hashes == nil {
		hashes = []string{}
	}
	if refs == nil {
		refs = []string{}
	}
	var out struct {
		Hash map[string]json.RawMessage `json:"hash"`
		Ref  map[string]json.RawMessage `json:"ref"`
	}
	err := m.rpc(ctx, "probes_get", map[string]any{"p_hashes": hashes, "p_refs": refs}, &out)
	return out.Hash, out.Ref, err
}

func (m *Module) Submit(ctx context.Context, body json.RawMessage) error {
	var ok bool
	err := m.rpc(ctx, "submit_probe", map[string]any{"p_body": body}, &ok)
	if err == nil && !ok {
		err = errors.New("the master refused the tracks")
	}
	if err != nil {
		m.log.Warn("replica: tracks not handed to the master", "err", err)
	}
	return err
}

func (m *Module) ProbeCounts(ctx context.Context) (torrserver.ProbeCounts, error) {
	var out torrserver.ProbeCounts
	err := m.rpc(ctx, "probes_counts", map[string]any{}, &out)
	return out, err
}

func (m *Module) Unprobed(ctx context.Context, ids []string, seeders int, hash string, limit int) ([]trackers.ProbeCandidate, error) {
	var rows []struct {
		Tracker  string `json:"tracker"`
		Ref      string `json:"ref"`
		Title    string `json:"title"`
		Magnet   string `json:"magnet"`
		InfoHash string `json:"infohash"`
		Seeders  int    `json:"seeders"`
	}
	err := m.rpc(ctx, "rel_unprobed", map[string]any{"p_trackers": ids, "p_seeders": seeders, "p_hash": hash, "p_limit": limit}, &rows)
	out := make([]trackers.ProbeCandidate, 0, len(rows))
	for _, r := range rows {
		mg := r.Magnet
		if mg == "" {
			mg = "magnet:?xt=urn:btih:" + r.InfoHash
		}
		out = append(out, trackers.ProbeCandidate{Tracker: r.Tracker, Ref: r.Ref, Title: r.Title, Magnet: mg, Hash: strings.ToLower(r.InfoHash), Seeders: r.Seeders})
	}
	return out, err
}

// --- the ratings: kino-db's, for this server's viewer

func (m *Module) handleRatings(w http.ResponseWriter, r *http.Request) {
	_, c := m.client()
	if !c.on() {
		core.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "мастер-база не настроена"})
		return
	}
	target, err := url.Parse(c.URL)
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	token, err := m.token(r.Context())
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "мастер-база не пустила: " + err.Error()})
		return
	}
	v, _ := core.ViewerOf(r.Context())
	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			q := pr.Out.URL.Query()
			q.Del("apikey")
			pr.Out.URL.RawQuery = q.Encode()
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Set("Authorization", "Bearer "+token)
			pr.Out.Header.Set(viewerHeader, viewerValue(v))
		},
		ModifyResponse: func(res *http.Response) error {
			res.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, err error) {
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "kino-db не ответил: " + err.Error()})
		},
	}
	rp.ServeHTTP(w, r)
}

// viewerHeader: who a request to kino-db is for — "user", "guest", "kids:<age>" (kino-db shows a guest or a
// child only theirs)
const viewerHeader = "X-Kino-Viewer"

func viewerValue(v core.Viewer) string {
	switch {
	case v.Kids:
		return "kids:" + strconv.Itoa(v.Age)
	case v.Guest || v.Name == "":
		return "guest"
	}
	return "user"
}

// token: this server's token on the master now (kino-db takes it for /tmdb/ and /m/ratings/)
func (m *Module) token(ctx context.Context) (string, error) {
	db, _ := m.client()
	if db == nil {
		return "", errOff
	}
	return db.Token(ctx)
}

// --- the changes feed

const changesKV = "changes"

const feedPage = 1000 // the feed's rows a request

// changes: the titles changed on the master since the last time — the ones held here taken again when next opened.
// The first run only finds where the feed ends: a title not taken lately is asked again anyway when opened.
func (m *Module) changes(ctx context.Context) error {
	db, _ := m.client()
	if db == nil {
		return nil
	}
	var since int64
	first := true
	if b, ok, _ := m.store.KV(ctx, changesKV); ok {
		since, _ = strconv.ParseInt(string(b), 10, 64)
		first = false
	}
	// pages of feedPage: PostgREST gives no more rows a request than its max-rows (1000 in Supabase's compose file),
	// whatever the limit asked; a short page is the feed's end
	for page := 0; page < 1000; page++ {
		var rows []struct {
			UID string `json:"uid"`
			Seq int64  `json:"seq"`
		}
		if err := m.rpc(ctx, "kdb_changes", map[string]any{"p_since": since, "p_limit": feedPage}, &rows); err != nil {
			return err
		}
		if len(rows) == 0 {
			break
		}
		if !first {
			var held []string
			for _, r := range rows {
				if kinodb.Held(ctx, r.UID) {
					held = append(held, r.UID)
				}
			}
			kinodb.Stale(held)
		}
		since = rows[len(rows)-1].Seq
		m.store.SetKV(ctx, changesKV, []byte(strconv.FormatInt(since, 10)))
		if len(rows) < feedPage {
			break
		}
	}
	return nil
}

// --- Settings

func admin(r *http.Request) bool {
	v, ok := core.ViewerOf(r.Context())
	return ok && v.Admin
}

func (m *Module) handleSettings(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	_, c := m.client()
	m.mu.RLock()
	st := map[string]any{}
	if !m.last.at.IsZero() {
		st["at"] = m.last.at.Unix()
		if m.last.err != "" {
			st["error"] = m.last.err
		}
	}
	m.mu.RUnlock()
	out := map[string]any{"url": c.URL, "anon_key": c.AnonKey != "", "login": c.Login,
		"password": c.Password != "", "on": c.on(), "status": st}
	if mv := m.mirrorStatus(r.Context()); mv != nil {
		out["mirror"] = mv
	}
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleSetSettings(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	var req struct {
		URL      *string `json:"url"`
		AnonKey  *string `json:"anon_key"`
		Login    *string `json:"login"`
		Password *string `json:"password"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	_, c := m.client()
	trim := func(p *string, to *string) {
		if p != nil {
			*to = strings.TrimSpace(*p)
		}
	}
	trim(req.URL, &c.URL)
	trim(req.AnonKey, &c.AnonKey)
	if req.Login != nil && strings.TrimSpace(*req.Login) != c.Login {
		c.Password = "" // the old password was another account's: never tried against the new one
	}
	trim(req.Login, &c.Login)
	if req.Password != nil {
		c.Password = *req.Password
	}
	c.URL = strings.TrimRight(c.URL, "/")
	if c.URL != "" {
		if err := safeURL(c.URL); err != nil {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	if c.on() {
		// checked by signing in and one request
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		db := supa.Login(c.URL, c.AnonKey, c.Login, c.Password)
		if _, err := db.Token(ctx); err != nil {
			msg := "мастер-база не ответила: " + err.Error()
			if errors.Is(err, supa.ErrLogin) {
				msg = "логин или пароль не подошли"
			}
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
			return
		}
		var rows []json.RawMessage
		if err := db.RPC(ctx, "kdb_changes", map[string]any{"p_since": 1 << 62, "p_limit": 1}, &rows); err != nil {
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "мастер-база не ответила: " + err.Error()})
			return
		}
	}
	b, _ := json.Marshal(c)
	if err := m.store.SetKV(r.Context(), settingsKV, b); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.store.DeleteKV(r.Context(), changesKV) // another master, another feed
	m.apply(c)
	m.handleSettings(w, r)
}
