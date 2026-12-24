// Package iptv: live TV from IPTV providers — M3U playlists and their TV guides (XMLTV, a playlist's url-tvg or one
// given with it). A playlist belongs to a device, as its own TorrServer does: an IPTV subscription goes with a home
// and a box, not with a person. The device keeps its playlists' addresses and hands them over when it opens the TV;
// the server does the heavy part — downloads and parses the playlist and the guide (tens of MB), keeps the hours
// around now, takes frames — and keeps nothing of it but a cache: playlists in use are refreshed once a day,
// forgotten after a day unused. Live channels only for now (on-demand entries — type="movie|series|show" — are
// skipped). The client plays a channel itself: a box in its own player, a browser in the built-in one (HLS).
//
//	POST   /m/iptv/open               {"url", "epg"?}  -> {key, channels, groups, error?, loaded}  loaded at once (cached;
//	                                  not for guests; a playlist on the home network only for an admin — net.go)
//	POST   /m/iptv/refresh            {"key"}  load it again now (not while a load runs or right after one)
//	GET    /m/iptv/channels?keys=a,b  {"groups": [names], "channels": [{id, name, logo, group, archive}]}
//	GET    /m/iptv/now?keys=a,b       {id: {"now": prog, "next": prog}}
//	GET    /m/iptv/guide/{id}         [prog]  from 6 hours ago to a day and a half ahead
//	GET    /m/iptv/play/{id}          {"url", "direct"}  the stream (HLS): for this page, for a box's player
//	GET    /m/iptv/thumb/{id}         a frame of what is on (JPEG, 480 px; ffmpeg, kept 10 minutes)
//	GET    /m/iptv/legacy             [{id, name, url, epg, on}]  playlists this user kept on the server before (and
//	                                  the config's, for the owner): a device takes them over once
//
// A channel's id is "<key>.<stream>", the key comes from the playlist's address (and its guide's, when one is given:
// the same playlist with two guides is two sources). A children's profile sees the children's groups only; a guest
// and a children's profile never 18+.
package iptv

import (
	"context"
	"crypto/cipher"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/modules/limit"
)

func init() { core.Register("iptv", func() core.Module { return &Module{} }) }

type Config struct {
	Playlist string        `json:"playlist"` // offered to the owner's (the first admin's) devices to take over
	EPG      string        `json:"epg"`      // its TV guide; empty: the playlist's url-tvg
	Refresh  core.Duration `json:"refresh"`  // playlists and guides in use, default 24h
	// OwnServer: an admin's playlist may name this very server and the containers beside it (a udpxy on the same machine)
	OwnServer bool `json:"own_server"`
}

// Playlist: a playlist's address (and, from before, as the server kept it for a user — see /legacy)
type Playlist struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	URL   string `json:"url"`
	EPG   string `json:"epg,omitempty"`
	On    bool   `json:"on"`
	Owner string `json:"owner,omitempty"`
	Added int64  `json:"added,omitempty"`
}

// Channel is a live channel of a playlist; its id is "<key>.<stream>".
type Channel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Logo    string `json:"logo,omitempty"`
	Group   string `json:"group"`
	Archive int    `json:"archive,omitempty"` // days of catch-up the provider keeps
	tvg     string
	url     string
}

// Prog is a programme of the guide.
type Prog struct {
	Start int64  `json:"start"` // unix seconds
	Stop  int64  `json:"stop"`
	Title string `json:"title"`
	Desc  string `json:"desc,omitempty"`
}

// loaded: a playlist's channels and guide
type loaded struct {
	channels []Channel
	groups   []string
	epg      string
	guide    map[string][]Prog
	err      string // the load's error, for admins (no addresses: redact)
	msg      string // the same for everybody else (publicErr)
	at       time.Time
}

// source: a playlist some device uses
type source struct {
	pl      Playlist // ID is the key
	st      *loaded
	used    time.Time
	busy    chan struct{}   // closed when the playlist of a load in progress is in (its guide may still be coming)
	loading bool            // a load runs, until its guide is in too
	admin   bool            // opened by an admin: no caps of a user's
	lan     bool            // its addresses may be on the home network (homeList)
	size    int             // about what it holds in memory, bytes
	by      string          // the user who opened it first (the cap per user)
	users   map[string]bool // the users who opened it from its address themselves (they know it: share.go)
	fails   int             // loads failed in a row (the retries back off)
}

const (
	maxPerUser = 20               // live playlists a (non-admin) user may have opened
	retryFirst = time.Minute      // a playlist that never loaded is tried again on open after this
	retryEvery = 5 * time.Minute  // a failed load is tried again after this (doubling with each failure)
	retryMax   = 6 * time.Hour    // ... up to this (or the refresh period, when shorter)
	refreshDef = 24 * time.Hour   // the refresh period by default (iptv.refresh)
	tick       = 5 * time.Minute  // how often refreshAll looks
	justLoaded = 30 * time.Second // a refresh asked for sooner than this after a load is not done
)

var (
	errTooMany = errors.New("слишком много плейлистов")
	errTooBig  = errors.New("плейлисты слишком большие")
	errKey     = errors.New("этот плейлист не открыть")
)

type Module struct {
	cfg     Config
	h       *core.Host
	store   *core.Store
	http    *http.Client // public addresses only
	lanHTTP *http.Client // the home network too (admins' playlists)

	mu         sync.RWMutex
	sources    map[string]*source
	thumbs     thumbs
	shared     map[string]sharedPL // share.go: the playlists admins share, by key
	shareTo    map[string]bool     // the users they go to
	restricted map[string]bool     // keys once shared: never a key-alone pass again
	streams    chan struct{}       // the streams through the server now (a slot each)

	sealMu sync.Mutex
	aead   cipher.AEAD // the streams' tickets (share.go)
}

func (m *Module) logger() *slog.Logger {
	if m.h == nil { // tests
		return slog.Default()
	}
	return m.h.Log()
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "iptv", Name: "Live TV", Version: "2"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.h, m.store = h, h.Store()
	m.http, m.lanHTTP = newClient(false, false), newClient(true, m.cfg.OwnServer)
	m.sources = map[string]*source{}
	m.loadShares(ctx)
	h.Jobs().Every("iptv-refresh", tick, time.Minute, m.refreshAll)
	go func() {
		time.Sleep(5 * time.Second)
		m.warm(context.WithoutCancel(ctx))
	}()
	r := h.HTTP()
	r.HandleFunc("POST /open", m.handleOpen)
	r.HandleFunc("POST /refresh", m.handleRefresh)
	r.HandleFunc("GET /channels", m.handleChannels)
	r.HandleFunc("GET /now", m.handleNow)
	r.HandleFunc("GET /guide/{id}", m.handleGuide)
	r.HandleFunc("GET /play/{id}", m.handlePlay)
	r.HandleFunc("GET /thumb/{id}", m.handleThumb)
	r.HandleFunc("GET /legacy", m.handleLegacy)
	r.HandleFunc("GET /shared", m.handleShared)
	r.HandleFunc("POST /shared", m.handleSetShared)
	r.HandleFunc("GET /share", m.handleShare)
	r.HandleFunc("POST /share", m.handleSetShare)
	r.HandleFunc("GET /stream/{name}", m.handleStream)
	core.TicketPath("/m/iptv/stream/") // a box's player has no session: its ticket lets it in (share.go)
	core.OnUserRemoved(m.forget)
	core.OnUserRenamed(m.rename)
	core.OnUserRemoved(m.shareForget)
	core.OnUserRenamed(m.shareRename)
	return nil
}

// keyOf: a playlist's key — from its address (and its guide's, when one is given), the same on every device that
// has it; a playlist without a guide of its own keeps the key it always had
func keyOf(u, epg string) string {
	s := strings.TrimSpace(u)
	if epg = strings.TrimSpace(epg); epg != "" {
		s += "\n" + epg
	}
	h := sha1.Sum([]byte(s))
	return hex.EncodeToString(h[:5])
}

func validURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

// record: a playlist in use as the store keeps it (src/<key>), for warm after a restart
type record struct {
	URL  string `json:"url"`
	EPG  string `json:"epg,omitempty"`
	Used int64  `json:"used"`
	LAN  bool   `json:"lan,omitempty"`
	By   string `json:"by,omitempty"`
}

// warm: after a restart the playlists used in the last day are loaded at once (with their guides), not when a
// device opens the TV again — the guide takes a minute or two to come. Records gone stale go, and the snapshots
// nothing uses any more.
func (m *Module) warm(ctx context.Context) {
	all, _ := m.store.KVPrefix(ctx, "src/")
	kept := map[string]bool{}
	for k, b := range all {
		var p record
		if json.Unmarshal(b, &p) != nil || p.URL == "" || time.Since(time.Unix(p.Used, 0)) > 24*time.Hour ||
			k != "src/"+keyOf(p.URL, p.EPG) {
			m.store.DeleteKV(ctx, k)
			continue
		}
		kept[keyOf(p.URL, p.EPG)] = true
		m.open(ctx, p.URL, p.EPG, opener{name: p.By, lan: p.LAN, warm: true})
	}
	m.sweepSnaps(kept)
}

// sweepSnaps: the snapshots of playlists not in use (and not written in the last hour) go
func (m *Module) sweepSnaps(kept map[string]bool) {
	files, _ := filepath.Glob(filepath.Join(m.store.Dir, "iptv", "*.json.gz*"))
	for _, f := range files {
		key, _, _ := strings.Cut(filepath.Base(f), ".")
		fi, err := os.Stat(f)
		if err != nil || kept[key] || time.Since(fi.ModTime()) < time.Hour {
			continue
		}
		m.mu.RLock()
		live := m.sources[key] != nil
		m.mu.RUnlock()
		if !live {
			os.Remove(f)
		}
	}
}

// remember: a playlist in use is kept in the store (its address, its guide's), for warm after a restart
func (m *Module) remember(ctx context.Context, key string, p record) {
	p.Used = time.Now().Unix()
	b, _ := json.Marshal(p)
	m.store.SetKV(ctx, "src/"+key, b)
}

// recorded: what is kept under key is of this playlist, as its record says
func (m *Module) recorded(ctx context.Context, key, u, epg string) bool {
	b, ok, _ := m.store.KV(ctx, "src/"+key)
	var p record
	return ok && json.Unmarshal(b, &p) == nil && samePlaylist(p.URL, p.EPG, u, epg)
}

// opener: who opens a playlist — lan: an admin (the home network allowed); warm: the server itself after a restart
type opener struct {
	name      string
	lan, warm bool
}

// startLoad: a load of s, unless one runs (m.mu held); the channel closes when its playlist is in (nil: a load is
// past that, getting its guide)
func (m *Module) startLoad(ctx context.Context, s *source) chan struct{} {
	if s.loading {
		return s.busy
	}
	busy := make(chan struct{})
	s.busy, s.loading = busy, true
	go m.load(context.WithoutCancel(ctx), s, busy)
	return busy
}

// homeList: an admin's playlist whose streams may be on the home network — one that is there itself, or one an admin
// shares. An admin opening a list of the internet's does not let whoever writes it name addresses at home.
func (m *Module) homeList(ctx context.Context, u, epg string) bool {
	m.mu.RLock()
	p, ok := m.shared[keyOf(u, epg)]
	m.mu.RUnlock()
	if ok && samePlaylist(p.URL, p.EPG, u, epg) {
		return true
	}
	at := core.Resolve(ctx, u)
	for _, a := range at {
		if !blocked(a.Addr()) {
			return false
		}
	}
	return len(at) > 0
}

// samePlaylist: the addresses themselves, not their key (it is short: two may have one)
func samePlaylist(u, epg, u2, epg2 string) bool {
	return strings.TrimSpace(u) == strings.TrimSpace(u2) && strings.TrimSpace(epg) == strings.TrimSpace(epg2)
}

// open: the playlist at u, loaded now if it is not in the cache yet (its guide follows in the background)
func (m *Module) open(ctx context.Context, u, epg string, who opener) (*source, error) {
	key := keyOf(u, epg)
	lan := who.lan && m.homeList(ctx, u, epg)
	m.mu.Lock()
	s := m.sources[key]
	if p, ok := m.shared[key]; ok && !samePlaylist(p.URL, p.EPG, u, epg) || s != nil && !samePlaylist(s.pl.URL, s.pl.EPG, u, epg) {
		m.mu.Unlock() // another's key: never its channels, nor a mark that this user knows its address
		return nil, errKey
	}
	if s == nil {
		if !who.lan && !who.warm && who.name != "" && m.openedBy(who.name) >= maxPerUser {
			m.mu.Unlock()
			return nil, errTooMany
		}
		s = &source{pl: Playlist{ID: key, URL: u, EPG: epg, On: true}, admin: who.lan, lan: lan, by: who.name}
		m.sources[key] = s
		// written down before (snapshot.go): there at once; loaded afresh in the background when older than an hour
		if st, ok := m.loadSnap(key); ok && (epg == "" || st.epg == epg) && m.recorded(ctx, key, u, epg) {
			s.st, s.size = st, st.size()
			if time.Since(st.at) > time.Hour {
				m.startLoad(ctx, s)
			}
		}
	}
	now := false // an admin opens what could not be loaded for a user: tried at once
	if who.lan && !s.admin {
		s.admin, now = true, true
	}
	if lan && !s.lan {
		s.lan, now = true, true
	}
	if !who.warm && who.name != "" { // came with its address: this user knows it (share.go)
		if s.users == nil {
			s.users = map[string]bool{}
		}
		s.users[who.name] = true
	}
	var rec *record
	if time.Since(s.used) > time.Hour {
		rec = &record{URL: s.pl.URL, EPG: s.pl.EPG, LAN: s.admin, By: s.by}
	}
	s.used = time.Now()
	// a playlist that never loaded is not left so for hours: tried again (now and then, not on every open)
	if s.st != nil && len(s.st.channels) == 0 && !s.loading && (now || time.Since(s.st.at) > retryFirst) {
		s.st = nil
	}
	var busy chan struct{}
	if s.st == nil { // not loaded (else what there is, now — maybe being refreshed)
		busy = m.startLoad(ctx, s)
	}
	m.mu.Unlock()
	if rec != nil {
		m.remember(context.WithoutCancel(ctx), key, *rec)
	}
	if busy != nil {
		select { // the playlist itself takes seconds; the guide is not waited for
		case <-busy:
		case <-ctx.Done():
		}
	}
	return s, nil
}

// openedBy: the live playlists a user opened first (m.mu held)
func (m *Module) openedBy(user string) int {
	n := 0
	for _, s := range m.sources {
		if s.by == user {
			n++
		}
	}
	return n
}

// load fetches a playlist and then its guide
func (m *Module) load(ctx context.Context, s *source, busy chan struct{}) {
	m.mu.RLock()
	p, lan := s.pl, s.lan
	var old loaded
	if s.st != nil {
		old = *s.st
	}
	m.mu.RUnlock()
	st := &loaded{at: time.Now()}
	chs, groups, epg, err := m.loadList(ctx, s, p, lan)
	if err != nil {
		st.err, st.msg = redact(err.Error()), publicErr(err)
		m.logger().Warn("playlist", "key", p.ID, "err", st.err)
		// keep what worked
		st.channels, st.groups, st.guide, st.epg = old.channels, old.groups, old.guide, old.epg
	} else {
		st.channels, st.groups, st.epg = chs, groups, epg
		if p.EPG != "" {
			st.epg = p.EPG
		}
		if old.epg == st.epg {
			st.guide = old.guide // until the new one comes
		}
		m.logger().Info("playlist", "key", p.ID, "channels", len(chs), "groups", len(groups))
	}
	m.mu.Lock()
	s.st, s.busy = st, nil
	s.size = st.size()
	if err != nil {
		s.fails++
	} else {
		s.fails = 0
	}
	m.mu.Unlock()
	close(busy)
	if err == nil && st.epg != "" {
		if g, err := m.loadGuide(ctx, s, st, lan); err != nil {
			m.logger().Warn("guide", "key", p.ID, "err", redact(err.Error()))
		} else {
			m.mu.Lock()
			st.guide = g
			s.size = st.size()
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	s.loading = false
	current := s.st == st && m.sources[p.ID] == s
	m.mu.Unlock()
	if err == nil && current {
		m.saveSnap(p.ID, st) // for a restart
	}
}

// What loads cost: at most so many at once on the server and of one user, and so much kept of one user's playlists and
// guides (an admin's: not counted)
const userBytes = 128 << 20

var (
	listLoads, guideLoads     = make(chan struct{}, 8), make(chan struct{}, 4)
	listLoadsBy, guideLoadsBy = limit.Slots{Max: 3}, limit.Slots{Max: 1}
)

// turn waits for a place among the loads, by's own and the server's
func turn(ctx context.Context, all chan struct{}, one *limit.Slots, by string) (leave func(), err error) {
	mine, err := one.Wait(ctx, by)
	if err != nil {
		return nil, err
	}
	select {
	case all <- struct{}{}:
		return func() { <-all; mine() }, nil
	case <-ctx.Done():
		mine()
		return nil, ctx.Err()
	}
}

// room: what s may still hold of its user's bytes
func (m *Module) room(s *source) int {
	m.mu.RLock()
	defer m.mu.RUnlock()
	left := userBytes
	if s.admin {
		return left
	}
	for _, x := range m.sources {
		if x != s && x.by == s.by && !x.admin {
			left -= x.size
		}
	}
	return max(left, 0)
}

func (m *Module) loadList(ctx context.Context, s *source, p Playlist, lan bool) ([]Channel, []string, string, error) {
	wait, stop := context.WithTimeout(ctx, 2*time.Minute)
	defer stop()
	leave, err := turn(wait, listLoads, &listLoadsBy, s.by)
	if err != nil {
		return nil, nil, "", err
	}
	defer leave()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	chs, groups, epg, err := m.fetchPlaylist(ctx, p, lan)
	if err == nil && (&loaded{channels: chs}).size() > m.room(s) {
		return nil, nil, "", errTooBig
	}
	return chs, groups, epg, err
}

func (m *Module) loadGuide(ctx context.Context, s *source, st *loaded, lan bool) (map[string][]Prog, error) {
	leave, err := turn(ctx, guideLoads, &guideLoadsBy, s.by)
	if err != nil {
		return nil, err
	}
	defer leave()
	left := m.room(s) - (&loaded{channels: st.channels}).size()
	return m.fetchGuide(ctx, st.epg, st.channels, lan, min(max(left, 0), guideKept))
}

// size: about what it holds in memory
func (l *loaded) size() int {
	n := 0
	for _, c := range l.channels {
		n += c.size()
	}
	for _, list := range l.guide {
		for _, p := range list {
			n += p.size()
		}
	}
	return n
}

func (c Channel) size() int {
	return 160 + len(c.ID) + len(c.Name) + len(c.Logo) + len(c.Group) + len(c.tvg) + len(c.url)
}

func (p Prog) size() int { return 64 + len(p.Title) + len(p.Desc) }

// refresh: how often the playlists in use and their guides are loaded again
func (m *Module) refresh() time.Duration { return m.cfg.Refresh.Or(refreshDef) }

// retryAfter: when a playlist that failed n times in a row is tried again
func (m *Module) retryAfter(n int) time.Duration {
	limit := min(m.refresh(), retryMax)
	d := retryEvery
	for i := 1; i < n && d < limit; i++ {
		d *= 2
	}
	return min(d, limit)
}

// refreshAll: the playlists used today are loaded again (one after another: the guides are large), the failed
// ones sooner; the rest go — playlists unused for a day, ones that never loaded unused for an hour
func (m *Module) refreshAll(ctx context.Context) error {
	type job struct {
		s    *source
		busy chan struct{}
	}
	var todo []job
	var gone []string
	m.mu.Lock()
	for key, s := range m.sources {
		failed := s.st != nil && s.st.err != ""
		switch {
		case s.loading:
		case time.Since(s.used) > 24*time.Hour, s.st != nil && len(s.st.channels) == 0 && time.Since(s.used) > time.Hour:
			delete(m.sources, key)
			gone = append(gone, key)
		case s.st != nil && (time.Since(s.st.at) >= m.refresh()-time.Minute ||
			failed && time.Since(s.st.at) >= m.retryAfter(s.fails)):
			s.busy, s.loading = make(chan struct{}), true
			todo = append(todo, job{s, s.busy})
		}
	}
	m.mu.Unlock()
	for _, key := range gone {
		m.store.DeleteKV(ctx, "src/"+key)
		m.dropSnap(key)
	}
	for _, j := range todo {
		m.load(ctx, j.s, j.busy)
	}
	return nil
}

type sourceView struct {
	Key      string `json:"key"`
	Channels int    `json:"channels"`
	Groups   int    `json:"groups"`
	Error    string `json:"error,omitempty"`
	Loaded   int64  `json:"loaded,omitempty"`
	Loading  bool   `json:"loading,omitempty"`
}

// view: a source as ctx's user is shown it (the load's error in full for admins only)
func (m *Module) view(ctx context.Context, s *source) sourceView {
	v, _ := core.ViewerOf(ctx)
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := sourceView{Key: s.pl.ID, Loading: s.busy != nil}
	if s.st != nil {
		out.Channels, out.Groups, out.Error, out.Loaded = len(s.st.channels), len(s.st.groups), s.st.msg, s.st.at.Unix()
		if v.Admin {
			out.Error = s.st.err
		}
	}
	return out
}

// member: ctx's user may open playlists (not a guest: the server would load any address for anybody)
func member(w http.ResponseWriter, r *http.Request) (core.Viewer, bool) {
	v, ok := core.ViewerOf(r.Context())
	if !ok || v.Guest || v.Name == "" {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "ТВ — для вошедших пользователей"})
		return v, false
	}
	return v, true
}

func (m *Module) handleOpen(w http.ResponseWriter, r *http.Request) {
	v, ok := member(w, r)
	if !ok {
		return
	}
	var req struct{ URL, EPG string }
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		core.WriteJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	req.URL, req.EPG = strings.TrimSpace(req.URL), strings.TrimSpace(req.EPG)
	if !validURL(req.URL) || (req.EPG != "" && !validURL(req.EPG)) {
		core.WriteJSON(w, 400, map[string]string{"error": "ссылка вида http(s)://…"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
	defer cancel()
	s, err := m.open(ctx, req.URL, req.EPG, opener{name: v.Name, lan: v.Admin})
	if err != nil {
		code := http.StatusTooManyRequests
		if err == errKey {
			code = http.StatusConflict
		}
		core.WriteJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	core.WriteJSON(w, 200, m.view(r.Context(), s))
}

func (m *Module) handleRefresh(w http.ResponseWriter, r *http.Request) {
	if _, ok := member(w, r); !ok {
		return
	}
	var req struct{ Key string }
	json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req)
	m.mu.Lock()
	s := m.sources[req.Key]
	if s == nil {
		m.mu.Unlock()
		core.WriteJSON(w, 404, map[string]string{"error": "плейлист не открыт"})
		return
	}
	// one load at a time (its guide included), and none right after the last: what there is
	busy := s.busy
	if !s.loading && (s.st == nil || time.Since(s.st.at) >= justLoaded) {
		busy = m.startLoad(r.Context(), s)
	}
	m.mu.Unlock()
	if busy != nil {
		select {
		case <-busy:
		case <-r.Context().Done():
		}
	}
	core.WriteJSON(w, 200, m.view(r.Context(), s))
}

const kidsGroup = "Детские"

func adult(group string) bool { return strings.Contains(group, "18+") }

// allowed: whether ctx's user may see a group (children: the children's ones; guests and children: no 18+)
func allowed(ctx context.Context, group string) bool {
	v, _ := core.ViewerOf(ctx)
	if v.Kids {
		return strings.Contains(group, kidsGroup)
	}
	return !(v.Guest && adult(group))
}

// visible: the channels of the given playlists that ctx's user may see
func (m *Module) visible(ctx context.Context, keys []string) ([]Channel, []string) {
	var chs []Channel
	var groups []string
	seen := map[string]bool{}
	v, _ := core.ViewerOf(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, key := range keys {
		s := m.sources[key]
		if s == nil || s.st == nil || !m.mayOpen(v, key) { // a shared one: only to those it is shared with
			continue
		}
		s.used = time.Now()
		for _, c := range s.st.channels {
			if allowed(ctx, c.Group) {
				chs = append(chs, c)
			}
		}
		for _, g := range s.st.groups {
			if allowed(ctx, g) && !seen[g] {
				seen[g] = true
				groups = append(groups, g)
			}
		}
	}
	return chs, groups
}

func keysOf(r *http.Request) []string {
	var out []string
	for _, k := range strings.Split(r.URL.Query().Get("keys"), ",") {
		if k = strings.TrimSpace(k); k != "" {
			out = append(out, k)
		}
	}
	return out
}

func (m *Module) handleChannels(w http.ResponseWriter, r *http.Request) {
	chs, groups := m.visible(r.Context(), keysOf(r))
	if chs == nil {
		chs = []Channel{}
	}
	if groups == nil {
		groups = []string{}
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]any{"groups": groups, "channels": chs})
}

type nowNext struct {
	Now  *Prog `json:"now,omitempty"`
	Next *Prog `json:"next,omitempty"`
}

// guideOf: a channel's programmes (its playlist's guide); m.mu held
func (m *Module) guideOf(c Channel) []Prog {
	key, _, _ := strings.Cut(c.ID, ".")
	if s := m.sources[key]; s != nil && s.st != nil && s.st.guide != nil {
		return s.st.guide[c.tvg]
	}
	return nil
}

func (m *Module) handleNow(w http.ResponseWriter, r *http.Request) {
	chs, _ := m.visible(r.Context(), keysOf(r))
	now := time.Now().Unix()
	out := map[string]nowNext{}
	m.mu.RLock()
	for _, c := range chs {
		progs := m.guideOf(c)
		i := sort.Search(len(progs), func(i int) bool { return progs[i].Stop > now })
		var nn nowNext
		if i < len(progs) && progs[i].Start <= now {
			p := progs[i]
			p.Desc = ""
			nn.Now = &p
			i++
		}
		if i < len(progs) {
			p := progs[i]
			p.Desc = ""
			nn.Next = &p
		}
		if nn.Now != nil || nn.Next != nil {
			out[c.ID] = nn
		}
	}
	m.mu.RUnlock()
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

// channel: a channel by id ("<key>.<stream>"), if ctx's user may see it
func (m *Module) channel(ctx context.Context, id string) *Channel {
	key, _, _ := strings.Cut(id, ".")
	chs, _ := m.visible(ctx, []string{key})
	for i := range chs {
		if chs[i].ID == id {
			return &chs[i]
		}
	}
	return nil
}

func (m *Module) handleGuide(w http.ResponseWriter, r *http.Request) {
	c := m.channel(r.Context(), r.PathValue("id"))
	if c == nil {
		http.NotFound(w, r)
		return
	}
	m.mu.RLock()
	progs := append([]Prog{}, m.guideOf(*c)...)
	m.mu.RUnlock()
	core.WriteJSON(w, 200, progs)
}

func (m *Module) handlePlay(w http.ResponseWriter, r *http.Request) {
	c := m.channel(r.Context(), r.PathValue("id"))
	if c == nil {
		http.NotFound(w, r)
		return
	}
	m.hush(2 * time.Minute) // the subscription's connections go to the stream, not to frames
	// a playlist shared with this user: its streams through the server, the provider's address never sent
	v, _ := core.ViewerOf(r.Context())
	key, _, _ := strings.Cut(c.ID, ".")
	m.mu.RLock()
	hide := m.hidden(v, key)
	lan := m.sources[key] != nil && m.sources[key].lan
	m.mu.RUnlock()
	if hide {
		// the home network only when the admin's own playlist points there (an admin opened it: lan), for that host
		priv := lan && !publicHost(r.Context(), c.url)
		l, err := m.streamLink(r.Context(), core.BaseURL("", r), ticket{U: c.url, L: priv, K: key, N: v.Name})
		if err != nil {
			core.WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		core.WriteJSON(w, 200, map[string]string{"url": l, "direct": l})
		return
	}
	u := c.url
	// a browser on an https page may not load http media: providers mostly serve the same over https
	if strings.HasPrefix(u, "http://") && strings.HasPrefix(core.BaseURL("", r), "https://") {
		u = "https://" + strings.TrimPrefix(u, "http://")
	}
	// "url" for this page's own player, "direct" for a box's player (as the provider gave it)
	core.WriteJSON(w, 200, map[string]string{"url": u, "direct": c.url})
}

// --- playlists kept on the server before they became the device's

// legacy: ctx's user's old playlists (an old shared one is the owner's), and the config's for the owner
func (m *Module) legacy(ctx context.Context) []Playlist {
	v, _ := core.ViewerOf(ctx)
	if v.Guest || v.Name == "" {
		return nil
	}
	owner := core.Owner()
	var out []Playlist
	all, _ := m.store.KVPrefix(ctx, "playlist/")
	for _, b := range all {
		var p Playlist
		if json.Unmarshal(b, &p) != nil || p.URL == "" {
			continue
		}
		if p.Owner == v.Name || (p.Owner == "" && v.Name == owner) {
			p.Owner = ""
			out = append(out, p)
		}
	}
	if len(all) == 0 && m.cfg.Playlist != "" && v.Name == owner {
		out = append(out, Playlist{ID: keyOf(m.cfg.Playlist, m.cfg.EPG), Name: "IPTV", URL: m.cfg.Playlist, EPG: m.cfg.EPG, On: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Added < out[j].Added })
	return out
}

func (m *Module) handleLegacy(w http.ResponseWriter, r *http.Request) {
	out := m.legacy(r.Context())
	if out == nil {
		out = []Playlist{}
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

// forget / rename: a removed user's old playlists go with them; a renamed one's follow
func (m *Module) forget(ctx context.Context, user string) {
	all, _ := m.store.KVPrefix(ctx, "playlist/")
	for k, b := range all {
		var p Playlist
		if json.Unmarshal(b, &p) == nil && p.Owner == user {
			m.store.DeleteKV(ctx, k)
		}
	}
}

func (m *Module) rename(ctx context.Context, from, to string) {
	all, _ := m.store.KVPrefix(ctx, "playlist/")
	for k, b := range all {
		var p Playlist
		if json.Unmarshal(b, &p) == nil && p.Owner == from {
			p.Owner = to
			nb, _ := json.Marshal(p)
			m.store.SetKV(ctx, k, nb)
		}
	}
}
