// Package trackers is the torrent-tracker module: one driver per tracker (own Go parsers, no Cardigann),
// sessions with persisted cookies, cached search, health and /dl/ for .torrent/magnet.
package trackers

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/limit"
)

func init() { core.Register("trackers", func() core.Module { return &Module{} }) }

type Config struct {
	Timeout  core.Duration            `json:"timeout"` // one tracker request, default 20s
	Cache    CacheConfig              `json:"cache"`
	Index    IndexConfig              `json:"index"`
	Trackers map[string]TrackerConfig `json:"trackers"`
}

type CacheConfig struct {
	Fresh core.Duration `json:"fresh"` // search results served as is, default 15m
	Stale core.Duration `json:"stale"` // then served and refreshed in the background, default 2h
	Keep  core.Duration `json:"keep"`  // fallback when a tracker is down, default 7 days
}

type Module struct {
	h        *core.Host
	cfg      Config
	auth     *core.Store // the core's users (userOf), read only
	dlSecret []byte      // signs a guest's links to public trackers' files (dlSig)
	trackers []*Tracker
	byID     map[string]*Tracker
	lends    lends  // lend.go: users the server's accounts are lent to
	index    *Index // the trackers' index (each tracker holds it too)
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "trackers", Name: "Torrent trackers", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.h = h
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.auth = core.NewStore(h.Store().DB, h.Store().Dir, "core.auth")
	var err error
	if m.dlSecret, err = loadDLSecret(ctx, h.Store()); err != nil {
		return err
	}
	m.byID = map[string]*Tracker{}
	m.lends.store = h.Store()
	timeout := m.cfg.Timeout.Or(20 * time.Second)
	searchPol := cache.Policy{
		Fresh:    m.cfg.Cache.Fresh.Or(15 * time.Minute),
		Stale:    m.cfg.Cache.Stale.Or(2 * time.Hour),
		Keep:     m.cfg.Cache.Keep.Or(7 * 24 * time.Hour),
		Negative: 30 * time.Second,
		Timeout:  2*timeout + 70*time.Second, // room for a challenge, a re-login and a retry
	}
	dlPol := cache.Policy{
		Fresh:    24 * time.Hour,
		Keep:     30 * 24 * time.Hour, // past a day only a fallback, when the tracker fails (kinozal's daily cap, a block)
		Negative: time.Minute,
		Timeout:  2*timeout + 70*time.Second,
		File:     true,
	}
	// the index in a file of its own (owndb.go: moved out of kino.db once)
	own, err := openOwnDB(ctx, h.Store().DB, h.Store().Dir, h.Log())
	if err != nil {
		return err
	}
	index, err := openIndex(own)
	if err != nil {
		return err
	}
	index.log = h.Log()
	if _, err := own.ExecContext(ctx, probeIndex); err != nil { // probecand.go: the tracks walk's order
		return err
	}
	m.index = index
	active.Store(m)
	h.Cache("kdbimg").Drop() // the release pages' pictures (the old KinoDB), read no more
	// the file shrunk once a day when much of it is empty (a purge, the old tables dropped): core/vacuum.go
	ownPath := filepath.Join(h.Store().Dir, "trackers.db")
	h.Jobs().Every("trackers-compact", 24*time.Hour, 20*time.Minute, func(ctx context.Context) error {
		_, err := core.Compact(ctx, own, ownPath, h.Log())
		return err
	})
	// every tracker KinoGo knows; the config (or Settings) decides which are on
	ids := make([]string, 0, len(drivers))
	for id := range drivers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	solver := newSolver(h.Log()) // the checks in front of sites passed in the server's own browser (firefox.go)
	for id := range m.cfg.Trackers {
		if _, ok := drivers[id]; !ok {
			h.Log().Warn("no driver for tracker", "tracker", id)
		}
	}
	for _, id := range ids {
		tc, inConfig := m.cfg.Trackers[id]
		drv := drivers[id]()
		info := drv.Info()
		site := tc.Site
		if site == "" {
			site = info.Site
		}
		acc := Account{Username: tc.Username, Password: tc.Password, Cookie: tc.Cookie, UserAgent: tc.UserAgent}
		if err := applyStored(ctx, h.Store(), id, &acc); err != nil { // set from the device: over the config
			return fmt.Errorf("tracker %s: its account: %w", id, err)
		}
		log := h.Log().With("tracker", id)
		s, err := newSession(id, site, info.Charset, cmp.Or(info.Parallel, 2), acc, h.Store(), timeout, solver, log)
		if err != nil {
			return fmt.Errorf("tracker %s: %w", id, err)
		}
		s.referer = info.Referer
		s.refererURL = info.RefererURL
		if info.CA != "" {
			if err := s.trustCA(info.CA); err != nil {
				return fmt.Errorf("tracker %s: %w", id, err)
			}
		}
		t := &Tracker{
			drv: drv, info: info, s: s, tags: tc.Tags,
			log:       log,
			search:    h.Cache("search/" + id),
			files:     h.Cache("files/" + id),
			pol:       searchPol,
			dlPol:     dlPol,
			cats:      map[string][]int{},
			own:       &acct{s: s},
			index:     index,
			indexOn:   tc.Index == nil || *tc.Index,
			useIndex:  m.indexFor,
			indexCats: tc.IndexCats,
			dlSecret:  m.dlSecret,
			lend:      &m.lends,
			others:    func(id string) *Tracker { return m.byID[id] },
		}
		if len(t.indexCats) == 0 {
			t.indexCats = m.cfg.Index.Cats
		}
		t.applySite(ctx) // the address an admin chose in Settings
		// the cookies after the address: they are put on the site's host, and they are the saved address's (loaded on
		// the config's, rutracker.org's, while the site was rutracker.net, they never went out: every start met
		// Cloudflare's challenge, a browser's ~6 s, and logged in again)
		s.loadCookies(ctx)
		if len(t.indexCats) == 0 {
			t.indexCats = defaultIndexCats
			if t.Adult() {
				t.indexCats = []int{6000}
			}
		}
		for _, c := range info.Cats {
			t.cats[c.ID] = append(t.cats[c.ID], c.Newznab)
		}
		if len(t.tags) == 0 {
			t.tags = info.Tags // the driver's defaults ("adult")
		}
		t.on.Store(inConfig && (tc.Enabled == nil || *tc.Enabled))
		if v, ok, _ := h.Store().KV(ctx, enabledKey(id)); ok {
			t.on.Store(string(v) == "1") // switched on the device
		}
		m.trackers = append(m.trackers, t)
		m.byID[id] = t
		h.Sources().Add(t)
	}
	on := 0
	for _, t := range m.trackers {
		if t.On() {
			on++
		}
	}
	h.Log().Info("trackers", "enabled", on, "known", len(m.trackers))
	m.loadHealth(ctx)                                                                 // health_store.go: as it was before the restart
	h.Jobs().Every("trackers-health", healthSaveEvery, healthSaveEvery, m.saveHealth) // …and kept for the next one
	h.Jobs().Every("trackers-codes", 5*time.Minute, time.Minute, m.masterCodes)       // codes.go
	h.Jobs().Every("index-purge", 24*time.Hour, 30*time.Second, m.purgeNonVideo)      // indexable.go: daily
	core.OnUserRemoved(m.forget)
	core.OnUserRenamed(m.moveUser)

	r := h.HTTP()
	r.HandleRootFunc("GET /dl/{tracker}/{ref}", m.handleDownload)
	r.HandleFunc("GET /status", m.handleStatus)
	r.HandleFunc("GET /accounts", m.handleAccounts)
	r.HandleFunc("POST /accounts", m.handleSetAccount)
	r.HandleFunc("POST /enabled", m.handleSetEnabled)
	r.HandleFunc("POST /freeleech", m.handleSetFLOnly)
	r.HandleFunc("POST /{tracker}/browser", m.handleRemoteStart) // remote.go: a login in the server's browser
	r.HandleFunc("GET /{tracker}/browser/frame", m.handleRemoteFrame)
	r.HandleFunc("GET /{tracker}/browser/state", m.handleRemoteState)
	r.HandleFunc("POST /{tracker}/browser/input", m.handleRemoteInput)
	r.HandleFunc("POST /{tracker}/browser/done", m.handleRemoteDone)
	r.HandleFunc("POST /{tracker}/browser/close", m.handleRemoteClose)
	r.HandleFunc("GET /index", m.handleIndex)
	r.HandleFunc("POST /index/mine", m.handleIndexMine)
	r.HandleFunc("GET /access", m.handleAccess)
	r.HandleFunc("POST /access", m.handleSetAccess)
	r.HandleFunc("GET /lend", m.handleLend)
	r.HandleFunc("POST /lend", m.handleSetLend)
	r.HandleFunc("POST /{tracker}/cookies", m.handleCookies)
	r.HandleFunc("POST /{tracker}/site", m.handleSite)
	r.HandleFunc("GET /{tracker}/sites", m.handleSites)
	r.HandleFunc("GET /{tracker}/page", m.handlePage)
	r.HandleFunc("POST /{tracker}/page", m.handlePage)
	return nil
}

// authorized: the request has a user (their session, or their key on /dl/ — the core found it)
func (m *Module) authorized(r *http.Request) bool {
	_, ok := core.ViewerOf(r.Context())
	return ok
}

// adminOnly: the server-wide actions (session cookies, index jobs) — an admin's
func (m *Module) adminOnly(r *http.Request) bool {
	v, ok := core.ViewerOf(r.Context())
	return ok && v.Admin
}

// handleStatus: how the trackers do — for an admin all of them, their last errors too; for anybody else the ones open to
// them, without the errors
func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	admin := m.adminOnly(r)
	out := make([]HealthState, 0, len(m.trackers))
	for _, t := range m.trackers {
		if !admin && !t.allowed(r.Context()) {
			continue
		}
		st := t.Status()
		if !admin {
			st.LastError, st.Login = "", ""
		}
		st.Enabled = t.onFor(r.Context()) // the asking user's switch
		if n, ok := counts(t.ID()); ok {
			st.Master = &n
		}
		if t.index != nil {
			st.Kept = t.index.Count(r.Context(), t.ID())
		}
		out = append(out, st)
	}
	core.WriteJSON(w, 200, out)
}

// handleDownload: GET /dl/{tracker}/{ref} — with a user (theirs: their side, their passkey) or the module's key (the
// owner's); a guest's link to a public tracker's file carries that file's own signature instead of a key (dlSig).
func (m *Module) handleDownload(w http.ResponseWriter, r *http.Request) {
	t := m.byID[r.PathValue("tracker")]
	ref := r.PathValue("ref")
	signed := t != nil && t.signed(r.URL.Query().Get("apikey"), ref)
	if !m.authorized(r) && !signed {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	if t == nil {
		http.NotFound(w, r)
		return
	}
	if !t.allowed(r.Context()) {
		http.Error(w, "этот трекер вам не открыт", http.StatusForbidden)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), m.cfg.Timeout.Or(20*time.Second)+15*time.Second)
	defer cancel()
	if !limit.Admin(ctx) {
		ctx = context.WithValue(ctx, askerKey{}, asker{limit.Who(r), signed})
	}
	d, err := t.download(ctx, ref)
	switch {
	case errors.Is(err, errTooOften):
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	case errors.Is(err, errNotFound), errors.Is(err, ErrGone):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	if d.Magnet != "" {
		w.Header().Set("Cache-Control", "no-store")
		http.Redirect(w, r, d.Magnet, http.StatusFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-bittorrent")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s-%s.torrent"`, t.ID(), ref))
	w.Write(d.Torrent)
}

// handleCookies takes a session from outside (a browser, another instance): body is a Cookie header
// "name=value; name2=value2". For sites that ask for a captcha at login, or cookie-only ones (TeamHD).
func (m *Module) handleCookies(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	t := m.byID[r.PathValue("tracker")]
	if t == nil {
		http.NotFound(w, r)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	cookies, err := http.ParseCookie(strings.TrimSpace(string(body)))
	if err != nil || len(cookies) == 0 {
		http.Error(w, "body must be a Cookie header: name=value; name2=value2", http.StatusBadRequest)
		return
	}
	t.setSession(r.Context(), cookies)
	core.WriteJSON(w, 200, map[string]any{"tracker": t.ID(), "cookies": len(cookies)})
}

// handlePage: one page of a tracker's site as the server's own session gets it (its cookies, User-Agent and pace),
// decoded to UTF-8 — for an admin writing or fixing a driver: the saved pages its tests read are taken so
// (?path=forum/viewforum.php&q=f=1&start=50; a POST with ?path= and {"post": "<form>", "from": "<page>"} posts as that
// page's script, the answer as it is), never with curl. Posting is a POST of ours too: a link of another site's page
// must not make an admin's browser do it.
func (m *Module) handlePage(w http.ResponseWriter, r *http.Request) {
	if !m.adminOnly(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	t := m.byID[r.PathValue("tracker")]
	path := r.URL.Query().Get("path")
	if t == nil || path == "" || strings.Contains(path, "://") || strings.HasPrefix(path, "//") {
		http.NotFound(w, r) // the tracker's own site only
		return
	}
	var body []byte
	var err error
	if r.Method == http.MethodPost { // what a page's script posts ({"post": "act=serial…", "from": "series/"})
		var req struct{ Post, From string }
		if json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req) != nil || req.Post == "" {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
			return
		}
		var v url.Values
		if v, err = url.ParseQuery(req.Post); err == nil {
			body, err = t.s.PostXHR(r.Context(), path, req.From, v)
		}
	} else {
		var p *Page
		if p, err = t.s.Get(r.Context(), path, r.URL.Query().Get("q")); err == nil {
			body = p.Body
		}
	}
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	t.s.saveCookies(r.Context())
	core.Untrusted(w) // the tracker's page as text to read: its scripts never run on this origin
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write(body)
}

// The index: the releases searches found (live ones, and the master database's: master.go), kept here and searched
// with them. A user may keep their searches to live ones only.
//
//	GET  /m/trackers/index       {"releases", "mine"}  mine: whether this user's searches take the index
//	POST /m/trackers/index/mine  {"on"}  this user's own (off — their searches go live only)
func (m *Module) handleIndex(w http.ResponseWriter, r *http.Request) {
	n := 0
	for _, t := range m.trackers {
		if t.index != nil {
			n += t.index.Count(r.Context(), t.ID())
		}
	}
	core.WriteJSON(w, 200, map[string]any{"releases": n, "mine": m.indexFor(r.Context())})
}

// indexFor: whether ctx's user takes the index's releases in their searches (yes unless they switched it off)
func (m *Module) indexFor(ctx context.Context) bool {
	v, ok := core.ViewerOf(ctx)
	if !ok || v.Guest || v.Name == "" || m.h == nil {
		return true
	}
	b, _, _ := m.h.Store().KV(ctx, "index/mine@"+v.Name)
	return string(b) != "0"
}

func (m *Module) handleIndexMine(w http.ResponseWriter, r *http.Request) {
	if kidsRefused(w, r) {
		return
	}
	v, _ := core.ViewerOf(r.Context())
	var req struct {
		On bool `json:"on"`
	}
	if v.Guest || v.Name == "" || json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	key := "index/mine@" + v.Name
	if req.On {
		m.h.Store().DeleteKV(r.Context(), key)
	} else {
		m.h.Store().SetKV(r.Context(), key, []byte("0"))
	}
	m.handleIndex(w, r)
}
