// Package kinoapi: the master — a kinoapi (KinoM API, https://api.kinom.net) this KinoGo takes its catalog from (KinoDB's
// cards, people, seasons, skip markers, the calendar: modules/kinodb; TMDB's lists through it: modules/tmdb; other
// sites' ratings and Kinopoisk's extras: ratings.go) and the trackers' releases and their tracks (the master's
// /api/v1/kinogo/rpc/ calls); handed back: the tracks read here and the live seeders seen here. This server holds no
// key of the sites: one address and the server's API key there (made on the master's site).
//
//	GET  /m/kinoapi/settings  (admin) {"url", "key" (set or not), "on", "status": {"at", "error"?}}
//	POST /m/kinoapi/settings  (admin) {"url"?, "key"?} — "" clears; checked by one request
package kinoapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/kinoapi/api"
	"kino-go/modules/tmdb"
	"kino-go/modules/torrserver"
	"kino-go/modules/trackers"
)

func init() { core.Register("kinoapi", func() core.Module { return &Module{} }) }

// Config: the master (Settings over it)
type Config struct {
	URL string `json:"url"` // https://kinoapi.example.com
	Key string `json:"key"` // this server's API key there (kino_live_…)
}

func (c Config) on() bool { return safeURL(c.URL) == nil && c.Key != "" }

var errPlain = errors.New("адрес мастер-базы — только https:// (http:// — лишь к адресу домашней сети)")

// safeURL: an address the key may go to — https, or http to a home address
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
	cfg   Config
	store *core.Store
	ns    *cache.Namespace
	log   interface {
		Info(string, ...any)
		Warn(string, ...any)
	}
	ratings ratingsState

	mu   sync.RWMutex
	set  Config
	last struct {
		at  time.Time
		err string
	}
	searches searches  // search.go
	readOnly time.Time // the key may not write: nothing is handed over until then (hand)
}

// readOnlyFor: how long a key the master took nothing from hands nothing over
const readOnlyFor = time.Hour

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "kinoapi", Name: "Мастер-база", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.store, m.log, m.ns = h.Store(), h.Log(), h.Cache("api")
	m.apply(m.settings(ctx))
	r := h.HTTP()
	r.HandleFunc("GET /settings", m.handleSettings)
	r.HandleFunc("POST /settings", m.handleSetSettings)
	m.routeRatings(r) // ratings.go: /m/ratings/…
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

// apply: the master in force — the other modules told (or told there is none)
func (m *Module) apply(c Config) {
	m.mu.Lock()
	m.set = c
	m.readOnly = time.Time{} // another key may write
	m.mu.Unlock()
	if !c.on() {
		api.Set("", "", nil)
		trackers.SetMaster(nil)
		torrserver.SetMaster(nil)
		tmdb.SetMaster(nil)
		return
	}
	api.Set(c.URL, c.Key, m.ns)
	trackers.SetMaster(releases{m})
	torrserver.SetMaster(m)
	tmdb.SetMaster(api.TMDB)
	m.log.Info("kinoapi: the master", "url", c.URL)
}

func (m *Module) config() Config {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.set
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
	err := api.RPC(ctx, fn, args, out)
	var ae api.Error
	switch {
	case refusal(err) != "":
		m.note(errors.New(refusal(err)))
	case err == nil || errors.As(err, &ae) && ae.Status < 500:
		m.note(nil) // it answered
	default:
		m.note(err)
	}
	return err
}

// refusal: what an admin is told when the master takes the key no more ("" — it is not that)
func refusal(err error) string {
	if api.Banned(err) {
		return "мастер-база на время закрыла доступ с адреса этого сервера: слишком много запросов"
	}
	var ae api.Error
	if errors.As(err, &ae) {
		switch ae.Status {
		case http.StatusUnauthorized:
			return "ключ не подошёл"
		case http.StatusPaymentRequired:
			return "у ключа нет действующей подписки: оформите или продлите её на сайте мастер-базы"
		}
	}
	return ""
}

// notAllowed: the call is not for this key (the reads say whether the key itself is good)
func notAllowed(err error) bool {
	var ae api.Error
	return errors.As(err, &ae) && !api.Banned(err) && (ae.Status == http.StatusUnauthorized || ae.Status == http.StatusPaymentRequired || ae.Status == http.StatusForbidden)
}

// hand: a call that hands something to the master. A key that only reads is no error: what it would hand over is
// dropped, and nothing is sent for readOnlyFor. taken: the master was asked and answered
func (m *Module) hand(ctx context.Context, fn string, args, out any) (taken bool, err error) {
	m.mu.RLock()
	off := time.Now().Before(m.readOnly)
	m.mu.RUnlock()
	if off {
		return false, nil
	}
	err = api.RPC(ctx, fn, args, out)
	if notAllowed(err) {
		m.mu.Lock()
		m.readOnly = time.Now().Add(readOnlyFor)
		m.mu.Unlock()
		m.log.Info("kinoapi: the key only reads, nothing is handed to the master")
		return false, nil
	}
	return err == nil, err
}

// --- trackers.Master

type releases struct{ m *Module }

func (r releases) Counts(ctx context.Context) (map[string]int, error) {
	var out map[string]int
	err := r.m.rpc(ctx, "rel_counts", map[string]any{}, &out)
	return out, err
}

func (r releases) Seeds(ctx context.Context, rows []trackers.SeedRow) (int, error) {
	var n int
	_, err := r.m.hand(ctx, "submit_seeds", map[string]any{"p_rows": rows}, &n)
	return n, err
}

func (r releases) Releases(ctx context.Context, rows []trackers.ReleaseRow) (int, error) {
	var n int
	_, err := r.m.hand(ctx, "submit_releases", map[string]any{"p_rows": rows}, &n)
	return n, err
}

func (r releases) Gone(ctx context.Context, rows []trackers.GoneRow) (int, error) {
	var n int
	_, err := r.m.hand(ctx, "submit_gone", map[string]any{"p_rows": rows}, &n)
	return n, noCall(err)
}

func (r releases) Codes(ctx context.Context) ([]trackers.CodeAsked, error) {
	var out []trackers.CodeAsked
	err := api.RPC(ctx, "tracker_codes", map[string]any{}, &out)
	return out, noCall(err)
}

func (r releases) CodeTyped(ctx context.Context, tracker string) (bool, error) {
	var ok bool
	err := api.RPC(ctx, "tracker_code_typed", map[string]any{"p_tracker": tracker}, &ok)
	return ok, noCall(err)
}

// noCall: a 404 is an older master without the call, a refusal — a call for the master's own server only
func noCall(err error) error {
	if errors.Is(err, api.ErrNotFound) || notAllowed(err) {
		return trackers.ErrNoCall
	}
	return err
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
	taken, err := m.hand(ctx, "submit_probe", map[string]any{"p_body": body}, &ok)
	if taken && !ok {
		err = errors.New("the master refused the tracks")
	}
	if err != nil {
		m.log.Warn("kinoapi: tracks not handed to the master", "err", err)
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
	c := m.config()
	m.mu.RLock()
	st := map[string]any{}
	if !m.last.at.IsZero() {
		st["at"] = m.last.at.Unix()
		if m.last.err != "" {
			st["error"] = m.last.err
		}
	}
	m.mu.RUnlock()
	core.WriteJSON(w, 200, map[string]any{"url": c.URL, "key": c.Key != "", "on": c.on(), "status": st})
}

func (m *Module) handleSetSettings(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	var req struct {
		URL *string `json:"url"`
		Key *string `json:"key"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	c := m.config()
	if req.URL != nil {
		u := strings.TrimRight(strings.TrimSpace(*req.URL), "/")
		if u != c.URL {
			c.Key = "" // the old key was another master's: never sent to the new one
		}
		c.URL = u
	}
	if req.Key != nil {
		c.Key = strings.TrimSpace(*req.Key)
	}
	if c.URL != "" {
		if err := safeURL(c.URL); err != nil {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}
	if c.on() {
		// checked by one call with the key
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		prev := m.config()
		api.Set(c.URL, c.Key, m.ns)
		err := api.RPC(ctx, "rel_counts", map[string]any{}, nil)
		if err != nil {
			m.apply(prev)
			msg := "мастер-база не ответила: " + err.Error()
			if why := refusal(err); why != "" {
				msg = why
			}
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": msg})
			return
		}
	}
	b, _ := json.Marshal(c)
	if err := m.store.SetKV(r.Context(), settingsKV, b); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.apply(c)
	m.handleSettings(w, r)
}
