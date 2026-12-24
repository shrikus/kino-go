// Package kinodb: the catalog's titles — the master's (kinoapi's: TMDB's and Kinopoisk's in one card), read through
// modules/kinoapi/api and kept in the core cache. Nothing is held here of its own: a title is asked of the master when
// opened (its card, people, seasons, skip markers) and served from the cache while fresh.
//
//	GET /m/kinodb/search?q=&limit=        titles by name: [{"kind", "ru", "en", "orig", "year", "poster", "rating",
//	                                      "ids": {"tmdb"?, "kp"?}}]
//	GET /m/kinodb/people?q=               people by name (any word of it, two letters at least): [{"tmdb", "ru", "en", "photo", "titles"}]
//	GET /m/kinodb/calendar?days=30&kind=&known=1   the titles coming out, day by day: [{"id", "type", "title",
//	                                      "original"?, "year"?, "poster"?, "rating"?, "date"}]
//	GET /m/kinodb/next?ids=1399,kp-123    each series' next episode: {"1399": {"date", "s", "e", "name"?}, "kp-123":
//	                                      {"ended": true}}
//	GET /m/kinodb/markers?tmdb=&kp=&kind=&season=&episode=&duration=   a film's or an episode's intro, recap, credits
//	GET /m/kinodb/markers/warm?items=1399:2,kp-123:1   series' seasons whose markers the master is asked ahead
//	GET /m/kinodb/status                  (admin) what the master holds
package kinodb

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"kino-go/core"
	"kino-go/modules/kinoapi/api"
)

func init() { core.Register("kinodb", func() core.Module { return &Module{} }) }

type Module struct {
	log interface {
		Info(string, ...any)
		Warn(string, ...any)
	}
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "kinodb", Name: "Каталог", Version: "2"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.log = h.Log()
	// the database a server before the master's API kept (a replica of the old master): not used any more
	for _, f := range []string{"kinodb.db", "kinodb.db-wal", "kinodb.db-shm"} {
		if err := os.Remove(filepath.Join(h.Store().Dir, f)); err == nil {
			m.log.Info("kinodb: the old database removed", "file", f)
		}
	}
	r := h.HTTP()
	r.HandleFunc("GET /search", m.handleSearch)
	r.HandleFunc("GET /people", m.handlePeople)
	r.HandleFunc("GET /status", m.handleStatus)
	r.HandleFunc("GET /markers", m.handleMarkers)
	r.HandleFunc("GET /markers/warm", m.handleWarm)
	r.HandleFunc("GET /calendar", m.handleCalendar)
	r.HandleFunc("GET /next", m.handleNext)
	return nil
}

func fail(w http.ResponseWriter, err error) {
	core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
}

func admin(r *http.Request) bool {
	v, ok := core.ViewerOf(r.Context())
	return ok && v.Admin
}

func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	out := []map[string]any{}
	if q == "" {
		core.WriteJSON(w, 200, out)
		return
	}
	var res struct {
		Data []apiTitle `json:"data"`
	}
	if err := api.Get(r.Context(), "/titles/search", url.Values{"q": {q}, "limit": {strconv.Itoa(limit)}}, api.Short, &res); err != nil {
		fail(w, err)
		return
	}
	kids, kidsAge := false, 0
	if v, ok := core.ViewerOf(r.Context()); ok && v.Kids {
		kids, kidsAge = true, v.Age
	}
	for i := range res.Data {
		t := &res.Data[i]
		if kids && !kidsTitle(t, kidsAge) {
			continue // a children's profile finds children's things only (its cards are refused anyway)
		}
		ids := map[string]any{}
		if t.ID.TMDB > 0 {
			ids["tmdb"] = t.ID.TMDB
		}
		if t.ID.Kinopoisk > 0 {
			ids["kp"] = t.ID.Kinopoisk
		}
		poster := TMDBPath(img(t.Images.Poster))
		if poster == "" && t.ID.Kinopoisk > 0 {
			poster = "/m/ratings/kp/poster/" + strconv.Itoa(t.ID.Kinopoisk)
		}
		out = append(out, map[string]any{"kind": t.Type, "ru": strings.TrimSpace(t.Title["ru"]), "en": strings.TrimSpace(t.Title["en"]),
			"orig": strings.TrimSpace(t.Title["original"]), "year": t.Release.Year, "poster": poster, "rating": t.rating(), "ids": ids})
	}
	core.WriteJSON(w, 200, out)
}

// handlePeople: people by name — the start of any word of it, «Питт» as well as «Брэд Питт» (two letters at least,
// [] for less)
func (m *Module) handlePeople(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	out := []map[string]any{}
	if v, ok := core.ViewerOf(r.Context()); ok && v.Kids {
		core.WriteJSON(w, 200, out) // a children's profile gets no people (their pages are not offered to it)
		return
	}
	if utf8.RuneCountInString(q) < 2 {
		core.WriteJSON(w, 200, out)
		return
	}
	var res struct {
		Data []struct {
			ID    int    `json:"id"`
			Ru    string `json:"name_ru"`
			En    string `json:"name_en"`
			Photo string `json:"profile_path"`
		} `json:"data"`
	}
	if err := api.Get(r.Context(), "/people", url.Values{"q": {q}, "limit": {"24"}}, api.Short, &res); err != nil {
		fail(w, err)
		return
	}
	for _, p := range res.Data {
		en := p.En
		if cyrillic(en) {
			en = ""
		}
		out = append(out, map[string]any{"tmdb": p.ID, "ru": p.Ru, "en": en, "photo": TMDBPath(img(p.Photo)), "titles": 0})
	}
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		http.Error(w, "только для администратора", http.StatusForbidden)
		return
	}
	var res struct {
		Data map[string]any `json:"data"`
	}
	out := map[string]any{"key_set": api.On()}
	if err := api.Get(r.Context(), "/stats", nil, api.Short, &res); err != nil {
		out["error"] = err.Error()
	} else {
		for k, v := range res.Data {
			out[k] = v
		}
	}
	core.WriteJSON(w, 200, out)
}

// --- the calendar and the next episodes

const calendarDays = 60

// calendarDay: a day's titles of a kind coming out (the master's 100 most popular of it)
func calendarDay(ctx context.Context, day, kind string) []map[string]any {
	var res struct {
		Data []apiTitle `json:"data"`
	}
	q := url.Values{"from": {day}, "to": {day}, "type": {kind}, "limit": {"100"}}
	if api.Get(ctx, "/releases/calendar", q, api.Card, &res) != nil {
		return nil
	}
	var out []map[string]any
	for i := range res.Data {
		if it := res.Data[i].listItem(); it != nil {
			it["date"] = day
			it["votes"] = res.Data[i].votes()
			out = append(out, it)
		}
	}
	return out
}

func (t *apiTitle) votes() int {
	n := 0
	for _, r := range []*apiRating{t.Ratings.Kinopoisk, t.Ratings.IMDb, t.Ratings.TMDB} {
		if r != nil && r.Votes > n {
			n = r.Votes
		}
	}
	return n
}

func (m *Module) handleCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if v, ok := core.ViewerOf(ctx); ok && v.Kids { // a children's profile: the calendar is not sorted for them
		core.WriteJSON(w, 200, []any{})
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > calendarDays {
		days = 30
	}
	kinds := []string{"movie", "tv"}
	if k := r.URL.Query().Get("kind"); k == "movie" || k == "tv" {
		kinds = []string{k}
	}
	known := r.URL.Query().Get("known") == "1"
	type job struct {
		day, kind string
	}
	var jobs []job
	for d := 0; d <= days; d++ {
		for _, k := range kinds {
			jobs = append(jobs, job{time.Now().AddDate(0, 0, d).Format("2006-01-02"), k})
		}
	}
	got := make([][]map[string]any, len(jobs))
	api.Waves(len(jobs), func(i int) { got[i] = calendarDay(ctx, jobs[i].day, jobs[i].kind) })
	out := []map[string]any{}
	for d := 0; d < len(got); {
		// a day: its kinds together, the most voted first
		day := jobs[d].day
		var list []map[string]any
		for ; d < len(got) && jobs[d].day == day; d++ {
			list = append(list, got[d]...)
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i]["votes"].(int) > list[j]["votes"].(int) })
		for _, it := range list {
			delete(it, "votes")
			if known && (it["poster"] == nil || !cyrillic(it["title"].(string))) {
				continue
			}
			out = append(out, it)
		}
		if len(out) >= 400 {
			out = out[:400]
			break
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=600")
	core.WriteJSON(w, 200, out)
}

type nextEp struct {
	Date  string `json:"date,omitempty"`
	S     int    `json:"s,omitempty"`
	E     int    `json:"e,omitempty"`
	Name  string `json:"name,omitempty"`
	Ended bool   `json:"ended,omitempty"`
}

// seriesRef: a client's id of a series ("1399", "kp-123")
func seriesRef(id string) ref {
	if kp, ok := strings.CutPrefix(id, "kp-"); ok {
		n, _ := strconv.Atoi(kp)
		return ref{kind: "tv", kp: n}
	}
	n, _ := strconv.Atoi(id)
	return ref{kind: "tv", tmdb: n}
}

func (m *Module) handleNext(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	type series struct {
		id string
		ref
	}
	var list []series
	for n, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		id = strings.TrimSpace(id)
		if s := seriesRef(id); id != "" && n < 100 && s.ok() {
			list = append(list, series{id, s})
		}
	}
	out := map[string]nextEp{}
	var mu sync.Mutex
	api.Waves(len(list), func(i int) {
		s := list[i]
		var ahead chan nextEp // TMDB's id is known: the schedule is asked together with the title
		if s.tmdb > 0 {
			ahead = make(chan nextEp, 1)
			go func() { ahead <- scheduled(ctx, s.tmdb) }()
		}
		t, ok := title(ctx, s.ref)
		if !ok || t.Type != "tv" {
			return
		}
		var e nextEp
		if ahead != nil {
			e = <-ahead
		} else if t.ID.TMDB > 0 {
			e = scheduled(ctx, t.ID.TMDB)
		}
		if e.Date == "" && (t.Release.Status == "Ended" || t.Release.Status == "Canceled") {
			e.Ended = true
		}
		if e.Date != "" || e.Ended {
			mu.Lock()
			out[s.id] = e
			mu.Unlock()
		}
	})
	core.WriteJSON(w, 200, out)
}

// scheduled: a series' next episode by the master's schedule (none — the zero one)
func scheduled(ctx context.Context, tmdb int) nextEp {
	var res struct {
		Data []struct {
			S      int    `json:"season_number"`
			E      int    `json:"episode_number"`
			NameRu string `json:"name_ru"`
			NameEn string `json:"name_en"`
			Date   string `json:"air_date"`
		} `json:"data"`
	}
	if api.Get(ctx, "/tv/"+strconv.Itoa(tmdb)+"/schedule", nil, api.Schedule, &res) != nil || len(res.Data) == 0 {
		return nextEp{}
	}
	x := res.Data[0]
	return nextEp{Date: x.Date, S: x.S, E: x.E, Name: first(x.NameRu, x.NameEn)}
}

// --- the skip markers

type apiMarks struct {
	IntroStart   *float64 `json:"introStart"`
	IntroEnd     *float64 `json:"introEnd"`
	RecapStart   *float64 `json:"recapStart"`
	RecapEnd     *float64 `json:"recapEnd"`
	CreditsStart *float64 `json:"creditsStart"`
	CreditsEnd   *float64 `json:"creditsEnd"`
	PreviewStart *float64 `json:"previewStart"`
	PreviewEnd   *float64 `json:"previewEnd"`
}

func num(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

// handleMarkers: a film's or an episode's markers for the player
func (m *Module) handleMarkers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tmdb, _ := strconv.Atoi(q.Get("tmdb"))
	kp, _ := strconv.Atoi(q.Get("kp"))
	season, _ := strconv.Atoi(q.Get("season"))
	episode, _ := strconv.Atoi(q.Get("episode"))
	dur, _ := strconv.ParseFloat(q.Get("duration"), 64)
	kind := q.Get("kind")
	if kind != "tv" {
		kind, season, episode = "movie", 0, 0
	}
	t := ref{kind: kind, tmdb: tmdb, kp: kp}
	out := map[string]any{}
	if !t.ok() || kind == "tv" && (season <= 0 || episode <= 0) {
		core.WriteJSON(w, 200, out)
		return
	}
	var path string
	aq := url.Values{}
	if kind == "tv" {
		path = seriesPath(t) + "/seasons/" + strconv.Itoa(season) + "/episodes/" + strconv.Itoa(episode) + "/skip-markers"
	} else {
		path, aq = t.path()+"/skip-markers", t.query("")
	}
	if dur > 0 {
		aq.Set("duration_ms", strconv.FormatInt(int64(dur*1000), 10))
	}
	var res struct {
		Data apiMarks `json:"data"`
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if api.Get(ctx, path, aq, api.Short, &res) == nil {
		d := res.Data
		for name, p := range map[string][2]float64{"intro": {num(d.IntroStart), num(d.IntroEnd)}, "recap": {num(d.RecapStart), num(d.RecapEnd)},
			"credits": {num(d.CreditsStart), num(d.CreditsEnd)}, "preview": {num(d.PreviewStart), num(d.PreviewEnd)}} {
			if p[1] > p[0] || (name == "credits" && p[0] > 0) {
				out[name] = p
			}
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=600")
	core.WriteJSON(w, 200, out)
}

// warming: the seasons' markers waiting to be asked, by one worker at a time
var warming struct {
	sync.Mutex
	queue   []string
	queued  map[string]bool // in the queue or being asked
	running bool
}

const warmMax = 200

// handleWarm: series' seasons whose markers the master is asked ahead, in the background (it fetches them softly)
func (m *Module) handleWarm(w http.ResponseWriter, r *http.Request) {
	var paths []string
	for n, it := range strings.Split(r.URL.Query().Get("items"), ",") {
		id, s, ok := strings.Cut(strings.TrimSpace(it), ":")
		season, _ := strconv.Atoi(s)
		t := seriesRef(id)
		if !ok || season <= 0 || n >= 40 || !t.ok() {
			continue
		}
		p := seriesPath(t) + "/seasons/" + strconv.Itoa(season) + "/skip-markers"
		var none struct{}
		if !api.Peek(p, url.Values{"episodes": {"all"}}, api.Short, &none) {
			paths = append(paths, p)
		}
	}
	core.WriteJSON(w, 200, map[string]int{"asked": len(paths)})
	if len(paths) == 0 {
		return
	}
	warmAhead(paths)
}

// warmAhead queues paths for the one worker that asks them (a path queued or being asked is not added again; at
// most warmMax wait): calls in a burst add work, not goroutines
func warmAhead(paths []string) {
	warming.Lock()
	defer warming.Unlock()
	if warming.queued == nil {
		warming.queued = map[string]bool{}
	}
	for _, p := range paths {
		if !warming.queued[p] && len(warming.queue) < warmMax {
			warming.queue = append(warming.queue, p)
			warming.queued[p] = true
		}
	}
	if warming.running || len(warming.queue) == 0 {
		return
	}
	warming.running = true
	go func() {
		for {
			warming.Lock()
			if len(warming.queue) == 0 {
				warming.running = false
				warming.Unlock()
				return
			}
			p := warming.queue[0]
			warming.queue = warming.queue[1:]
			warming.Unlock()
			warmOne(p)
			warming.Lock()
			delete(warming.queued, p)
			warming.Unlock()
		}
	}()
}

// warmOne: one series' markers asked of the master; a panic in it costs that one, not the queue (the worker would
// otherwise stop with running left true, and no warm-up would start again)
var warmOne = func(p string) {
	defer func() { recover() }()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var res struct{}
	api.Get(ctx, p, url.Values{"episodes": {"all"}}, api.Short, &res)
}

// kidsTitle: a found title a children's profile of that age limit may see — children's genres (kidsFit: none known
// is none), and no Russian rating above the limit
func kidsTitle(t *apiTitle, limit int) bool {
	if !kidsFit(genreIDsOf(t.Genres), adultOf(t.Genres)) {
		return false
	}
	a := age(t.Release.AgeRating)
	return a < 0 || a <= limit
}
