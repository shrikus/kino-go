// Package watch is the "Watch" button: it finds the releases of a title on all torrent sources (not 18+),
// checks them against the card, ranks them (modules/rank) and serves the client plugin that plays the best
// one through the viewer's TorrServer, falling back to the next when a torrent doesn't start.
//
//	GET /m/watch/search?title=&original_title=&year=&serial=1&season=&episode=&3d=1&max_res=&all=1
//	                    &from=live         every tracker searched live (waits for the slowest); else from the index
//	                                       where it has the title's releases, the live search refreshing it behind
//	                    &from=live&stream=1  the same as an event stream: each tracker's releases as it answers, an event
//	                                       {"found" (of all so far), "sources": [its state], "items"}; the last — {"done": true}
//	                    &tmdb=&kp=&imdb=   the card's ids: KinoDB's names of it (an English one the client lacks)
//	                                       count as the card's too, its year when the client has none
//	                    &adult=1           «Клубничка» (modules/adult): the adult trackers switched on for the viewer
//	                                       only, by the words given (title, original_title); every release found is
//	                                       the card's (their titles name it in their own way)
package watch

import (
	"context"
	_ "embed"
	"encoding/json"
	"html"
	"net/http"
	"net/url"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"kino-go/core"
	"kino-go/core/source"
	"kino-go/modules/adult"
	"kino-go/modules/kinodb"
	"kino-go/modules/limit"
	"kino-go/modules/rank"
	"kino-go/modules/trackers"
)

func init() { core.Register("watch", func() core.Module { return &Module{} }) }

type Config struct {
	Deadline core.Duration `json:"deadline"` // how long a search waits for sources, default 15s
	Limit    int           `json:"limit"`    // releases in the answer at most, default 300 (the client shows them 20 at a time)
}

type Module struct {
	h   *core.Host
	cfg Config
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "watch", Name: "Watch", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.h = h
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	h.HTTP().HandleFunc("GET /search", m.handleSearch)
	return nil
}

// Item is one release in the answer.
type Item struct {
	Source   string        `json:"source"`
	Title    string        `json:"title"`
	Link     string        `json:"link"`             // absolute: .torrent or a redirect to the magnet
	Magnet   string        `json:"magnet,omitempty"` // when the tracker lists it
	Hash     string        `json:"hash,omitempty"`   // the info hash (lower case) when the tracker lists it
	Ref      string        `json:"ref"`              // the release as "<source>|<path>" (no key): stable across users
	Details  string        `json:"details,omitempty"`
	Size     int64         `json:"size"`
	Seeders  int           `json:"seeders"`
	Leechers int           `json:"leechers"`
	Date     string        `json:"date,omitempty"`
	Score    int           `json:"score"`
	Badges   []string      `json:"badges"`
	Reasons  []string      `json:"reasons,omitempty"`
	Features rank.Features `json:"features"`
	// Freeleech: "gold" — the tracker does not count the download, "silver" — half
	Freeleech string     `json:"freeleech,omitempty"`
	Match     rank.Match `json:"match"`

	cand rank.Candidate
}

type sourceState struct {
	ID      string `json:"id"`
	Results int    `json:"results"`
	Error   string `json:"error,omitempty"`
}

// searches: the ones that may ask the trackers' sites, of one viewer (a card opened is two: the index, then live); past
// them the index alone answers
var searches = limit.Rate{Burst: 120, Every: 10 * time.Second}

func (m *Module) handleSearch(w http.ResponseWriter, r *http.Request) {
	card := rank.CardFrom(r)
	prefs := rank.PrefsFrom(r)
	if len(card.Titles) == 0 {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "title or original_title is required"})
		return
	}
	adultMode := r.URL.Query().Get("adult") == "1"
	if adultMode && !adult.Allowed(r.Context(), m.h.Sources()) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "раздел недоступен"})
		return
	}
	kids := false
	if v, ok := core.ViewerOf(r.Context()); ok && v.Kids {
		kids = true
		q := r.URL.Query()
		tmdb, _ := strconv.Atoi(q.Get("tmdb"))
		kp, _ := strconv.Atoi(q.Get("kp"))
		if !kidsCard(r.Context(), &card, tmdb, kp, v.Age) {
			core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "в детском профиле это недоступно"})
			return
		}
	}
	if !limit.Admin(r.Context()) && !searches.Allow(limit.Who(r)) {
		r = r.WithContext(trackers.IndexOnly(r.Context())) // too many in a row: the sites are not asked
	}
	start := time.Now()
	cats := []int{2000}
	if card.Serial {
		cats = []int{5000}
	}
	if adultMode {
		cats = []int{6000}
	}
	// the Russian and the original title are separate searches: trackers name releases differently (an original one in
	// hieroglyphs is changed for the English below: searchTexts)
	var texts []string
	seen := map[string]bool{}
	for _, t := range card.Titles {
		if n := rank.Normalize(t); n != "" && !seen[n] {
			seen[n] = true
			texts = append(texts, t)
		}
	}
	// KinoDB's names of the card: a release named by one of them is the card's too (not searched for: the ones the
	// client gave are, but for hieroglyphs), its year when the client gave none
	english := ""
	q := r.URL.Query()
	tmdb, _ := strconv.Atoi(q.Get("tmdb"))
	kp, _ := strconv.Atoi(q.Get("kp"))
	kind := "movie"
	if card.Serial {
		kind = "tv"
	}
	if n, ok := kinodb.Lookup(r.Context(), kind, tmdb, kp, q.Get("imdb")); !adultMode && ok && (n.Kind == "" || n.Kind == kind) {
		for _, t := range []string{n.Ru, n.En, n.Orig} {
			if k := rank.Normalize(t); k != "" && !seen[k] {
				seen[k] = true
				card.Titles = append(card.Titles, t)
			}
		}
		if card.Year == 0 {
			card.Year = n.Year
		}
		english = n.En
	}
	if !adultMode {
		texts = searchTexts(texts, english)
	}
	indexFirst := q.Get("from") != "live" // from=index: the index's answer alone, no live search after it
	var sources []source.Source
	if adultMode {
		sources = adult.AdultSources(r.Context(), m.h.Sources())
	} else {
		for _, s := range m.h.Sources().All() {
			if s.Kind() == source.Torrent && !source.HasTag(s, "adult") {
				sources = append(sources, s)
			}
		}
	}

	// the section's releases are checked against the scene or the film itself: its title or code, and who is in it (a
	// client that sends no «who» has the first performer in the second search text, before the title)
	var fits *adult.Fitter
	if adultMode {
		who := strings.Split(q.Get("who"), "|")
		if q.Get("who") == "" && len(card.Titles) > 1 {
			if name, ok := strings.CutSuffix(card.Titles[1], card.Titles[0]); ok {
				who = []string{name}
			}
		}
		fits = adult.NewFitter(card.Titles[0], who[:min(len(who), 40)])
	}

	var (
		mu     sync.Mutex
		items  []source.Item
		states map[string]*sourceState
	)
	// search: every source asked; each (when given) is told of a source once all its searches are done, one at a time
	search := func(indexFirst bool, each func(st sourceState, found []source.Item)) {
		ctx, cancel := context.WithTimeout(r.Context(), m.cfg.Deadline.Or(15*time.Second))
		defer cancel()
		var wg sync.WaitGroup
		items, states = nil, map[string]*sourceState{}
		for _, s := range sources { // all before the first search starts: the searches read the map
			states[s.ID()] = &sourceState{ID: s.ID()}
		}
		for _, s := range sources {
			left := len(texts)
			var own []source.Item
			for _, text := range texts {
				wg.Add(1)
				go func() {
					defer wg.Done()
					found, err := s.Search(ctx, source.Query{Text: text, Categories: cats, Title: text, Year: card.Year, Serial: card.Serial,
						Season: card.Season, Episode: card.Episode, IndexFirst: indexFirst})
					mu.Lock()
					defer mu.Unlock()
					st := states[s.ID()]
					if err != nil {
						st.Error = err.Error()
					} else {
						st.Results += len(found)
						items = append(items, found...)
						own = append(own, found...)
					}
					if left--; left == 0 && each != nil {
						each(*st, own)
					}
				}()
			}
		}
		wg.Wait()
	}

	base := core.BaseURL(m.h.PublicURL(), r)
	key := linkKey(r.Context())
	all := r.URL.Query().Get("all") == "1" && !kids
	limit := m.cfg.Limit
	if limit <= 0 {
		limit = 300
	}
	// fit: the releases of the answer
	fit := func(out []Item) []Item {
		res := []Item{}
		for _, it := range out {
			if (all || it.Match.OK) && len(res) < limit {
				res = append(res, it)
			}
		}
		return res
	}
	if !indexFirst && q.Get("stream") == "1" {
		h := w.Header()
		h.Set("Content-Type", "text/event-stream; charset=utf-8")
		h.Set("Cache-Control", "no-store, no-transform")
		h.Set("X-Accel-Buffering", "no") // nginx in front passes each on at once
		rc := http.NewResponseController(w)
		tell := func(v map[string]any) {
			b, _ := json.Marshal(v)
			w.Write([]byte("data: " + string(b) + "\n\n"))
			rc.Flush()
		}
		found := 0
		search(false, func(st sourceState, items []source.Item) {
			out := m.rankItems(items, card, prefs, base, key, fits)
			found += len(out)
			tell(map[string]any{"found": found, "sources": []sourceState{st}, "items": fit(out)})
		})
		tell(map[string]any{"done": true, "took_ms": time.Since(start).Milliseconds()})
		return
	}
	search(indexFirst, nil)
	out := m.rankItems(items, card, prefs, base, key, fits)
	live := false
	if indexFirst && !anyMatch(out) && q.Get("from") != "index" { // the index knows none of it (a new title): the trackers live
		m.h.Log().Info("no match in the index, searching live", "titles", texts, "year", card.Year, "serial", card.Serial,
			"found", len(out), "ms", time.Since(start).Milliseconds())
		live = true
		search(false, nil)
		out = m.rankItems(items, card, prefs, base, key, fits)
	}
	var ss []sourceState
	for _, s := range sources {
		ss = append(ss, *states[s.ID()])
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]any{
		"card": card, "prefs": prefs, "took_ms": time.Since(start).Milliseconds(), "live": live,
		"found": len(out), "sources": ss, "items": fit(out),
	})
}

// searchTexts: what the trackers are asked for — a title in letters they do not name releases by (Japanese, Korean,
// Chinese…: neither Cyrillic nor Latin ones, no digits) is changed for the English one, or left out when there is
// none or it is there already; the only title there is stays
func searchTexts(texts []string, english string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(t string) {
		if n := rank.Normalize(t); n != "" && !seen[n] {
			seen[n] = true
			out = append(out, t)
		}
	}
	foreign := false
	for _, t := range texts {
		if readable(t) {
			add(t)
		} else {
			foreign = true
		}
	}
	if foreign && readable(english) {
		add(english)
	}
	if len(out) == 0 {
		return texts
	}
	return out
}

// readable: a title with a Cyrillic or a Latin letter, or a digit («1917»)
func readable(t string) bool {
	return strings.ContainsFunc(t, func(r rune) bool { return unicode.In(r, unicode.Cyrillic, unicode.Latin) || unicode.IsDigit(r) })
}

// kidsCard: a children's profile searches for a children's card only (one it was shown), never a title typed by hand —
// the card gets KinoDB's names and year, whatever the request says; false: not a children's one, or it has no name there
func kidsCard(ctx context.Context, card *rank.Card, tmdb, kp, age int) bool {
	kind := "movie"
	if card.Serial {
		kind = "tv"
	}
	if (tmdb <= 0 && kp <= 0) || !kinodb.KidsOK(ctx, kind, tmdb, kp, age) {
		return false
	}
	n, _ := kinodb.Lookup(ctx, kind, tmdb, kp, "")
	card.Titles, card.Year = nil, n.Year
	for _, t := range []string{n.Ru, n.Orig} {
		if t != "" {
			card.Titles = append(card.Titles, t)
		}
	}
	if len(card.Titles) == 0 && n.En != "" {
		card.Titles = []string{n.En}
	}
	return len(card.Titles) > 0
}

// anyMatch: some release is the card's
func anyMatch(items []Item) bool {
	for _, it := range items {
		if it.Match.OK {
			return true
		}
	}
	return false
}

// linkKey: the key .torrent links carry — the viewer's own: the tracker hands TorrServer the file with their passkey,
// not somebody else's. A viewer the core gives no key (a guest; whoever the home network's pass let in without a
// session of their own) gets none: their links to public trackers carry each file's own signature (the trackers
// module), and a TorrServer at home gets in by the pass.
func linkKey(ctx context.Context) string {
	v, _ := core.ViewerOf(ctx)
	return v.Key
}

// rankItems de-duplicates (the same release from both searches, the same info hash twice on one tracker — the one
// with more seeders stays; one torrent on several trackers stays on each: the client shows them as one release with
// its trackers), checks every release against the card and sorts by score.
// loose: every release is the card's («Клубничка»: found by the scene's own words, named every studio's way).
func (m *Module) rankItems(items []source.Item, card rank.Card, prefs rank.Prefs, base, key string, fits *adult.Fitter) []Item {
	parsed := parseTitles(items)
	byKey := map[string]int{}
	var out []Item
	for _, it := range items {
		t := it.Torrent
		if t == nil {
			continue
		}
		dup := it.Source + "|" + t.Link
		if t.InfoHash != "" {
			dup = it.Source + "|" + strings.ToUpper(t.InfoHash)
		}
		if i, ok := byKey[dup]; ok {
			if t.Seeders <= out[i].Seeders {
				continue
			}
			out = append(out[:i], out[i+1:]...)
			for k, v := range byKey {
				if v > i {
					byKey[k] = v - 1
				}
			}
		}
		f := parsed[it.Title]
		kind := rank.KindOf(t.Categories)
		match := card.Check(f, kind)
		if fits != nil {
			ok, exact := fits.Fits(html.UnescapeString(it.Title))
			match = rank.Match{OK: ok, Exact: exact}
			if !ok {
				match.Reason = "другое название"
			}
			f.Voices = nil // the genres' words, no voice-over studios («BBC»)
		}
		sc := rank.Rate(f, match, t.Seeders, t.Size, prefs)
		// freeleech: a little ahead among equals (an exact name is 30), never over a resolution or a swarm
		switch t.Freeleech {
		case "gold":
			sc.Value += 20
			sc.Reasons = append(sc.Reasons, "freeleech")
		case "silver":
			sc.Value += 10
			sc.Reasons = append(sc.Reasons, "half freeleech")
		}
		link := base + t.Link
		if key != "" {
			sep := "?"
			if strings.Contains(t.Link, "?") {
				sep = "&"
			}
			link += sep + "apikey=" + url.QueryEscape(key)
		}
		item := Item{
			Source: it.Source, Title: html.UnescapeString(it.Title), Link: link, // some trackers leave &amp; in titles
			Magnet: t.Magnet, Details: t.Details,
			Hash: strings.ToLower(t.InfoHash), Ref: it.Source + "|" + keyless(t.Link),
			Size: t.Size, Seeders: t.Seeders, Leechers: t.Leechers,
			Score: sc.Value, Badges: sc.Badges, Reasons: sc.Reasons, Features: f, Match: match, Freeleech: t.Freeleech,
			cand: rank.Candidate{Features: f, Match: match, Score: sc, Seeders: t.Seeders},
		}
		if !t.Date.IsZero() {
			item.Date = t.Date.Format(time.RFC3339)
		}
		if item.Badges == nil {
			item.Badges = []string{}
		}
		byKey[dup] = len(out)
		out = append(out, item)
	}
	rank.Sort(out, func(i Item) *rank.Candidate { return &i.cand })
	return out
}

// parseTitles: the releases' titles parsed, each once (the Russian and the original title's searches find the same
// releases), on every core: parsing is most of a search's own time (0.5 ms a title: 1,800 releases of a popular
// title took 2 s in a row)
func parseTitles(items []source.Item) map[string]rank.Features {
	out := map[string]rank.Features{}
	var titles []string
	for _, it := range items {
		if _, ok := out[it.Title]; !ok && it.Torrent != nil {
			out[it.Title] = rank.Features{}
			titles = append(titles, it.Title)
		}
	}
	feats := make([]rank.Features, len(titles))
	var next atomic.Int64
	var wg sync.WaitGroup
	for range min(runtime.NumCPU(), len(titles)) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := int(next.Add(1)) - 1; i < len(titles); i = int(next.Add(1)) - 1 {
				feats[i] = rank.Parse(titles[i])
			}
		}()
	}
	wg.Wait()
	for i, t := range titles {
		out[t] = feats[i]
	}
	return out
}

// keyless: a release link without its access key (a guest's link carries a per-file signature): the same release
// is the same ref for everybody
func keyless(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return link
	}
	q := u.Query()
	q.Del("apikey")
	u.RawQuery = q.Encode()
	return u.String()
}
