// Package kinodb: KinoDB — the database of films and series, one record a title whatever catalog it came from. A
// title has KinoDB's own id inside (16 letters and digits, the same wherever the title went); the client knows titles
// by the other systems' ids (TMDB's, Kinopoisk's) and KinoDB finds the one title by any of them, a merged or a changed
// one too.
//
// KinoDB fetches nothing itself: what it has not got comes from its source (source.go) — on a KinoGo the master
// database (remote.go: the titles viewers open are taken from it and kept here), on kino-db the aggregator
// (master/kinofill). The same database and the same reading on both.
//
//	GET  /m/kinodb/title/{id}[?kind=movie|tv]  a title: {"uid", "kind", "ids": {...}, "deleted"?, "card"} — id is
//	                                           KinoDB's own, or another system's (TMDB's number with ?kind=, kp-…,
//	                                           tt…): found here, or taken from the source
//	GET  /m/kinodb/search?q=&limit=            titles by name (Russian, English, original), the most voted first:
//	                                           [{"uid", "kind", "ru", "en", "orig", "year", "poster", "rating",
//	                                           "ids": {"tmdb"?, "kp"?}}]
//	GET  /m/kinodb/status                      (admin) what it holds
//	GET  /m/kinodb/calendar, /next             the release calendar, the series' next episodes (schedule.go)
//	GET  /m/kinodb/markers?tmdb=&kp=&kind=&season=&episode=&duration=   a film's or an episode's intro and credits
//	                                           (markers.go)
package kinodb

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

func init() { core.Register("kinodb", func() core.Module { return &Module{} }) }

// Config: forget_days — a title nobody opened for so many days is forgotten (taken from the master again as it
// opens; a replica only); 0 — never, unset — 30
type Config struct {
	ForgetDays *int `json:"forget_days"`
}

type Module struct {
	cfg   Config
	db    *DB
	path  string // the database's file
	store *core.Store
	log   interface {
		Info(string, ...any)
		Warn(string, ...any)
	}
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "kinodb", Name: "KinoDB", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.store, m.log = h.Store(), h.Log()
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.path = filepath.Join(h.Store().Dir, "kinodb.db")
	db, err := Open(m.path, h.Log())
	if err != nil {
		return err
	}
	m.db = db
	current.Store(m)

	r := h.HTTP()
	r.HandleFunc("GET /title/{id}", m.handleTitle)
	r.HandleFunc("GET /search", m.handleSearch)
	r.HandleFunc("GET /people", m.handlePeople)
	r.HandleFunc("GET /status", m.handleStatus)
	r.HandleFunc("GET /markers", m.handleMarkers)   // markers.go: the player's «Пропустить заставку»
	r.HandleFunc("GET /markers/warm", m.handleWarm) // markers.go: a viewer's series' seasons asked ahead
	r.HandleFunc("GET /calendar", m.handleCalendar) // schedule.go: the films and series coming out
	r.HandleFunc("GET /next", m.handleNext)         // schedule.go: the series' next episodes

	// Status's numbers counted ahead (a count takes seconds: Status opened after a start waited for it); while Status
	// is open they are counted again once a minute in the background (titleCounts, counts), else every half an hour
	h.Jobs().Every("kinodb-counts", 30*time.Minute, 20*time.Second, func(ctx context.Context) error {
		m.titleCounts(ctx)
		m.counts(ctx)
		return nil
	})
	// the file shrunk once a day when much of it is empty (core/vacuum.go)
	// the titles nobody opens, forgotten once a day (forget.go)
	h.Jobs().Every("kinodb-forget", 24*time.Hour, 15*time.Minute, m.forget)
	h.Jobs().Every("kinodb-compact", 24*time.Hour, 25*time.Minute, func(ctx context.Context) error {
		_, err := core.Compact(ctx, m.db.db, filepath.Join(h.Store().Dir, "kinodb.db"), h.Log())
		return err
	})
	return nil
}

// card: what the client gets of a title
func (m *Module) card(ctx context.Context, t int64) (map[string]any, error) {
	x, err := m.db.Title(ctx, t)
	if err != nil {
		return nil, err
	}
	uid, err := m.db.UID(ctx, t)
	if err != nil {
		return nil, err
	}
	ids, err := m.db.IDs(ctx, t)
	if err != nil {
		return nil, err
	}
	refs := map[string]any{}
	for _, i := range ids {
		switch {
		case strings.HasPrefix(i.Sys, "tmdb:"):
			n, _ := strconv.Atoi(i.Val)
			if refs["tmdb"] == nil {
				refs["tmdb"] = n
			}
		case i.Sys == "kp":
			n, _ := strconv.Atoi(i.Val)
			if refs["kp"] == nil {
				refs["kp"] = n
			}
		case i.Sys == "imdb":
			if refs["imdb"] == nil {
				refs["imdb"] = i.Val
			}
		}
	}
	out := map[string]any{"uid": uid, "kind": x.Kind, "ids": refs, "ru": x.Ru, "en": x.En, "orig": x.Orig, "year": x.Year}
	if x.Deleted > 0 {
		out["deleted"] = x.Deleted
	}
	if c, ok, err := m.db.Card(ctx, t); err == nil && ok {
		out["card"] = c
	}
	return out, nil
}

func (m *Module) handleTitle(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, kind := r.PathValue("id"), r.URL.Query().Get("kind")
	var t int64
	var err error
	if isUID(id) {
		if t, err = m.db.ByUID(ctx, id); err == nil && t == 0 {
			if r := theRemote(); r != nil && m.pull(ctx, r, ID{"uid", id}) {
				t, err = m.db.ByUID(ctx, id)
			}
		}
	} else if legacy, ok := Legacy(id, kind); ok {
		t, err = m.resolve(ctx, legacy) // not here yet: taken from the source (resolve, source.go)
	} else {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if t == 0 {
		http.NotFound(w, r)
		return
	}
	c, err := m.card(ctx, t)
	if err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.db.Seen(ctx, t)
	core.WriteJSON(w, 200, c)
}

// forget: the titles nobody opened for forget_days out — on a replica only (with no master they would not come back)
func (m *Module) forget(ctx context.Context) error {
	days := 30
	if m.cfg.ForgetDays != nil {
		days = *m.cfg.ForgetDays
	}
	if days <= 0 || theRemote() == nil {
		return nil
	}
	n, err := m.db.Forget(ctx, time.Now().AddDate(0, 0, -days).Unix())
	if n > 0 {
		m.log.Info("kinodb: titles nobody opened forgotten", "titles", n, "days", days)
	}
	return err
}

// handlePeople: people by name (two words at least: a name and a surname) in the master's KinoDB — [] without one
func (m *Module) handlePeople(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	out := []PersonHit{}
	rem := theRemote()
	if rem == nil || len(strings.Fields(q)) < 2 {
		core.WriteJSON(w, 200, out)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	list, err := rem.People(ctx, q, 24)
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if list != nil {
		out = list
	}
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := ftsQuery(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out := []map[string]any{}
	if q == "" {
		core.WriteJSON(w, 200, out)
		return
	}
	if list, ok := remoteSearch(r.Context(), r.URL.Query().Get("q"), limit); ok {
		core.WriteJSON(w, 200, list) // a replica: the master's whole KinoDB is searched, not the few titles here
		return
	}
	rows, err := m.db.db.QueryContext(r.Context(), `SELECT t.uid, t.kind, t.ru, t.en, t.orig, t.year, t.poster, t.rating,
	COALESCE((SELECT val FROM ids WHERE title = t.id AND sys LIKE 'tmdb:%' ORDER BY prio DESC LIMIT 1), ''),
	COALESCE((SELECT val FROM ids WHERE title = t.id AND sys = 'kp' ORDER BY prio DESC LIMIT 1), '')
FROM titles_fts f JOIN titles t ON t.id = f.rowid WHERE titles_fts MATCH ? AND t.deleted = 0 AND t.merged_into = 0
ORDER BY t.votes DESC LIMIT ?`, q, limit)
	if err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	defer rows.Close()
	for rows.Next() {
		var uid, kind, ru, en, orig, poster, tmdb, kp string
		var year int
		var rating float64
		if rows.Scan(&uid, &kind, &ru, &en, &orig, &year, &poster, &rating, &tmdb, &kp) == nil {
			it := map[string]any{"uid": uid, "kind": kind, "ru": ru, "en": en, "orig": orig, "year": year, "poster": poster, "rating": rating}
			ids := map[string]any{}
			if n, _ := strconv.Atoi(tmdb); n > 0 {
				ids["tmdb"] = n
			}
			if n, _ := strconv.Atoi(kp); n > 0 {
				ids["kp"] = n
				if poster == "" { // no card's picture: Kinopoisk's through the server
					it["poster"] = "/m/ratings/kp/poster/" + kp
				}
			}
			it["ids"] = ids
			out = append(out, it)
		}
	}
	core.WriteJSON(w, 200, out)
}

// ftsQuery: every word, as a word's start ("дюна" finds "Дюна:")
func ftsQuery(text string) string {
	var parts []string
	for _, w := range strings.FieldsFunc(searchText(text), func(r rune) bool {
		return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'а' && r <= 'я' || r > 0x7f && r != 'ё')
	}) {
		parts = append(parts, `"`+strings.ReplaceAll(w, `"`, "")+`"*`)
	}
	return strings.Join(parts, " ")
}

func admin(r *http.Request) bool {
	v, ok := core.ViewerOf(r.Context())
	return ok && v.Admin
}

var titleCountsCache struct {
	sync.Mutex
	c       map[string]int64
	at      time.Time
	running bool
}

// titleCounts: Status's numbers of KinoDB — the titles counted in one pass over them (each its own pass took a second
// on a million: Status, asking every five seconds, waited ten for KinoDB and kept the database busy), once a minute
func (m *Module) titleCounts(ctx context.Context) map[string]int64 {
	titleCountsCache.Lock()
	if titleCountsCache.c == nil { // after a start: the last numbers kept, shown at once while they are counted again
		var k struct {
			C  map[string]int64 `json:"c"`
			At int64            `json:"at"`
		}
		if b, ok, _ := m.store.KV(ctx, "counts.titles"); ok && json.Unmarshal(b, &k) == nil && k.C != nil {
			titleCountsCache.c, titleCountsCache.at = k.C, time.Unix(k.At, 0)
		}
	}
	c, at := titleCountsCache.c, titleCountsCache.at
	if c != nil {
		// gone stale: counted again in the background, the last numbers served meanwhile (a pass takes seconds)
		if time.Since(at) >= time.Minute && !titleCountsCache.running {
			titleCountsCache.running = true
			go func() {
				n, err := m.countTitles(context.WithoutCancel(ctx))
				titleCountsCache.Lock()
				if err == nil {
					titleCountsCache.c, titleCountsCache.at = n, time.Now()
					m.keepCounts("counts.titles", n)
				}
				titleCountsCache.running = false
				titleCountsCache.Unlock()
			}()
		}
		titleCountsCache.Unlock()
		return c
	}
	titleCountsCache.Unlock()
	// to its end even when the request is gone; a failed count is not kept (its zeros were shown for a minute)
	c, err := m.countTitles(context.WithoutCancel(ctx))
	if err == nil {
		titleCountsCache.Lock()
		titleCountsCache.c, titleCountsCache.at = c, time.Now()
		m.keepCounts("counts.titles", c)
		titleCountsCache.Unlock()
	}
	return c
}

func (m *Module) countTitles(ctx context.Context) (map[string]int64, error) {
	var titles, films, series, deleted, merged, credits, seasons, conflicts, persons, episodes int64
	err := m.db.db.QueryRowContext(ctx, `SELECT
	COALESCE(SUM(merged_into = 0 AND deleted = 0), 0),
	COALESCE(SUM(merged_into = 0 AND deleted = 0 AND kind = 'movie'), 0),
	COALESCE(SUM(merged_into = 0 AND deleted = 0 AND kind = 'tv'), 0),
	COALESCE(SUM(deleted > 0 AND merged_into = 0), 0),
	COALESCE(SUM(merged_into > 0), 0),
	COALESCE(SUM(merged_into = 0 AND deleted = 0 AND credits_at > 0), 0),
	COALESCE(SUM(merged_into = 0 AND deleted = 0 AND kind = 'tv' AND seasons_at > 0), 0)
FROM titles`).Scan(&titles, &films, &series, &deleted, &merged, &credits, &seasons)
	for _, q := range []struct {
		dst *int64
		sql string
	}{{&conflicts, `SELECT COUNT(*) FROM conflicts`}, {&persons, `SELECT COUNT(*) FROM persons`}, {&episodes, `SELECT COUNT(*) FROM episodes`}} {
		if e := m.db.db.QueryRowContext(ctx, q.sql).Scan(q.dst); e != nil && err == nil {
			err = e
		}
	}
	return map[string]int64{"titles": titles, "films": films, "series": series, "deleted": deleted, "merged": merged,
		"conflicts": conflicts, "persons": persons, "with_credits": credits, "with_seasons": seasons, "episodes": episodes}, err
}

// keepCounts: Status's numbers kept across a restart (counting them again takes seconds, minutes on a slow disk)
func (m *Module) keepCounts(name string, c any) {
	b, err := json.Marshal(map[string]any{"c": c, "at": time.Now().Unix()})
	if err == nil {
		m.store.SetKV(context.Background(), name, b)
	}
}

func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		http.Error(w, "только для администратора", http.StatusForbidden)
		return
	}
	ctx := r.Context()
	out := map[string]any{}
	for k, v := range m.titleCounts(ctx) {
		out[k] = v
	}
	out["counts"] = m.counts(ctx) // part by part
	core.WriteJSON(w, 200, out)
}
