package kinoapi

// Other sites' ratings and Kinopoisk's extras for a card, from the master's titles (it keeps Kinopoisk's, IMDb's and
// OMDb's ratings, Kinopoisk's facts, people, collections and videos), and Kinopoisk's Russian-voiced trailers through
// this server.
//
//	GET /m/ratings/{kind}/{id}                   a title's ratings ({"kp", "kp_votes", "kp_id", "imdb", "imdb_votes",
//	                                             "rt", "rt_fresh", "mc"}; id "kp-123" — a Kinopoisk-only title's)
//	GET /m/ratings/facts?kind=&tmdb=&kp=         Kinopoisk's facts and bloopers of a title: {"facts": [{"text",
//	                                             "blooper"?, "spoiler"?}]}
//	GET /m/ratings/person-facts?tmdb=            a person's Kinopoisk facts and page, by the master's link of the TMDB
//	                                             person to Kinopoisk's: {"facts": [{"text"}], "kp"?, "person"?}
//	GET /m/ratings/kp/person/{kp}                a Kinopoisk person
//	GET /m/ratings/kp/collection/{name}?limit=   a Kinopoisk collection (top250-movies, top250-tv, popular-movies,
//	                                             popular-tv, popular) as items: {"items", "total"}
//	GET /m/ratings/kp/trailers/{id}              a film's (Kinopoisk's id) Russian-voiced trailers: {"trailers": [{"id",
//	                                             "name"}]}
//	GET /m/ratings/kp/trailer/{tid}/index.m3u8   the trailer's playlist through this server (Kinopoisk's widget's stream)
//	GET /m/ratings/kp/hls?u=…                    a segment from Yandex's stream hosts

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/modules/kinoapi/api"
	"kino-go/modules/kinodb"
)

type ratingsState struct {
	mu      sync.Mutex
	streams map[int]stream // a trailer's stream address, read off its widget's page
}

type stream struct {
	url string
	at  time.Time
}

var hc = &http.Client{Timeout: 30 * time.Second}

// hlsClient: the trailer stream's proxy (/kp/hls) — a redirect is followed only to another Yandex stream address,
// so the proxy never reaches anything else through Yandex's answer
var hlsClient = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 || !yandexStream(req.URL.String()) {
		return errors.New("a redirect off Yandex's streams")
	}
	return nil
}}

// hlsType: what a trailer's piece may be served as (a playlist, a segment, a key); anything else as bytes
func hlsType(ct string) string {
	mt, _, _ := mime.ParseMediaType(ct)
	switch {
	case mt == "application/vnd.apple.mpegurl", mt == "application/x-mpegurl", mt == "audio/mpegurl",
		mt == "video/mp2t", mt == "video/mp4", mt == "audio/mp4", mt == "audio/aac", mt == "audio/mpeg":
		return mt
	}
	return "application/octet-stream"
}

func (m *Module) routeRatings(r *core.Router) {
	r.HandleRootFunc("GET /m/ratings/{kind}/{id}", m.handleRatings)
	r.HandleRootFunc("GET /m/ratings/facts", m.handleFacts)
	r.HandleRootFunc("GET /m/ratings/person-facts", m.handlePersonFacts)
	r.HandleRootFunc("GET /m/ratings/kp/person/{kp}", m.handleKPPerson)
	r.HandleRootFunc("GET /m/ratings/kp/collection/{name}", m.handleKPCollection)
	r.HandleRootFunc("GET /m/ratings/kp/trailers/{id}", m.handleKPTrailers)
	r.HandleRootFunc("GET /m/ratings/kp/trailer/{tid}/index.m3u8", m.handleKPTrailer)
	r.HandleRootFunc("GET /m/ratings/kp/trailer/{tid}/master.m3u8", m.handleKPTrailerMaster)
	r.HandleRootFunc("GET /m/ratings/kp/list", m.handleKPList)
	r.HandleRootFunc("GET /m/ratings/kp/hls", m.handleKPHLS)
}

func kids(ctx context.Context) bool {
	v, ok := core.ViewerOf(ctx)
	return ok && v.Kids
}

func (m *Module) handleRatings(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if kind != "movie" && kind != "tv" {
		http.NotFound(w, r)
		return
	}
	var tmdb, kp int
	if s, ok := strings.CutPrefix(id, "kp-"); ok {
		kp, _ = strconv.Atoi(s)
	} else {
		tmdb, _ = strconv.Atoi(id)
	}
	if tmdb <= 0 && kp <= 0 {
		http.NotFound(w, r)
		return
	}
	out, ok := kinodb.RatingsOf(r.Context(), kind, tmdb, kp)
	if !ok {
		out = map[string]any{}
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	core.WriteJSON(w, 200, out)
}

// titlePath: a title's path on the master by the client's ids (TMDB's with its kind, else Kinopoisk's)
func titlePath(q url.Values) (string, url.Values, bool) {
	kind := q.Get("kind")
	if kind != "tv" {
		kind = "movie"
	}
	if n, _ := strconv.Atoi(q.Get("tmdb")); n > 0 {
		return "/titles/by/tmdb/" + strconv.Itoa(n), url.Values{"type": {kind}}, true
	}
	if n, _ := strconv.Atoi(q.Get("kp")); n > 0 {
		return "/titles/by/kinopoisk/" + strconv.Itoa(n), nil, true
	}
	return "", nil, false
}

func (m *Module) handleFacts(w http.ResponseWriter, r *http.Request) {
	list := []map[string]any{}
	if path, q, ok := titlePath(r.URL.Query()); ok {
		var res struct {
			Data []struct {
				Text    string `json:"text"`
				Type    string `json:"type"`
				Spoiler bool   `json:"spoiler"`
			} `json:"data"`
		}
		if api.Get(r.Context(), path+"/facts", q, api.Card, &res) == nil {
			for _, f := range res.Data {
				if strings.TrimSpace(f.Text) == "" {
					continue
				}
				x := map[string]any{"text": f.Text}
				if f.Type == "BLOOPER" {
					x["blooper"] = true
				}
				if f.Spoiler {
					x["spoiler"] = true
				}
				list = append(list, x)
			}
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	core.WriteJSON(w, 200, map[string]any{"facts": list})
}

func (m *Module) handlePersonFacts(w http.ResponseWriter, r *http.Request) {
	empty := map[string]any{"facts": []any{}}
	tmdb, err := strconv.Atoi(r.URL.Query().Get("tmdb"))
	if err != nil || tmdb <= 0 || kids(r.Context()) {
		core.WriteJSON(w, 200, empty)
		return
	}
	// the master's link of the TMDB person to Kinopoisk's (people-kp-link: by the titles' credits)
	var link struct {
		Data struct {
			KP int `json:"kinopoisk_id"`
		} `json:"data"`
	}
	if api.Get(r.Context(), "/people/"+strconv.Itoa(tmdb), nil, api.Card, &link) != nil || link.Data.KP <= 0 {
		core.WriteJSON(w, 200, empty)
		return
	}
	p, err := kpPerson(r.Context(), link.Data.KP)
	if err != nil {
		core.WriteJSON(w, 200, empty)
		return
	}
	facts := []map[string]any{}
	if list, ok := p["facts"].([]string); ok {
		for _, f := range list {
			if f = strings.TrimSpace(f); f != "" {
				facts = append(facts, map[string]any{"text": f})
			}
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	core.WriteJSON(w, 200, map[string]any{"facts": facts, "kp": link.Data.KP, "person": p})
}

// kpPerson: a Kinopoisk person as the client's KPPerson
func kpPerson(ctx context.Context, kp int) (map[string]any, error) {
	var res struct {
		Data struct {
			Name struct {
				Ru string `json:"ru"`
				En string `json:"en"`
			} `json:"name"`
			Photo      string   `json:"photo"`
			Sex        string   `json:"sex"`
			Birthday   string   `json:"birthday"`
			Death      string   `json:"death"`
			BirthPlace string   `json:"birthPlace"`
			DeathPlace string   `json:"deathPlace"`
			Growth     int      `json:"growth"`
			Profession string   `json:"profession"`
			Awards     int      `json:"hasAwards"`
			Facts      []string `json:"facts"`
			Spouses    []struct {
				KP       int    `json:"personId"`
				Name     string `json:"name"`
				Relation string `json:"relation"`
				Children int    `json:"children"`
				Divorced bool   `json:"divorced"`
				Reason   string `json:"divorcedReason"`
			} `json:"spouses"`
			Films []struct {
				KP      int     `json:"filmId"`
				Ru      string  `json:"nameRu"`
				En      string  `json:"nameEn"`
				Year    int     `json:"year"`
				Rating  float64 `json:"rating"`
				Job     string  `json:"professionKey"`
				Role    string  `json:"description"`
				General bool    `json:"general"`
			} `json:"films"`
		} `json:"data"`
	}
	if err := api.Get(ctx, "/people/by/kinopoisk/"+strconv.Itoa(kp), nil, api.Card, &res); err != nil {
		return nil, err
	}
	d := res.Data
	out := map[string]any{"kp": kp}
	set := func(k string, v any) {
		switch x := v.(type) {
		case string:
			if x != "" {
				out[k] = x
			}
		case int:
			if x != 0 {
				out[k] = x
			}
		default:
			out[k] = v
		}
	}
	set("ru", d.Name.Ru)
	set("en", d.Name.En)
	set("photo", d.Photo)
	set("sex", d.Sex)
	set("birthday", d.Birthday)
	set("death", d.Death)
	set("birth_place", d.BirthPlace)
	set("death_place", d.DeathPlace)
	set("growth", d.Growth)
	set("profession", d.Profession)
	set("awards", d.Awards)
	if len(d.Facts) > 0 {
		out["facts"] = d.Facts
	}
	var spouses []map[string]any
	for _, s := range d.Spouses {
		x := map[string]any{}
		if s.KP > 0 {
			x["kp"] = s.KP
		}
		for k, v := range map[string]string{"name": s.Name, "relation": s.Relation, "reason": s.Reason} {
			if v != "" {
				x[k] = v
			}
		}
		if s.Children > 0 {
			x["children"] = s.Children
		}
		if s.Divorced {
			x["divorced"] = true
		}
		spouses = append(spouses, x)
	}
	if spouses != nil {
		out["spouses"] = spouses
	}
	var films []map[string]any
	for _, f := range d.Films {
		if f.KP <= 0 {
			continue
		}
		x := map[string]any{"kp": f.KP}
		for k, v := range map[string]string{"ru": f.Ru, "en": f.En, "job": f.Job, "role": f.Role} {
			if v != "" {
				x[k] = v
			}
		}
		if f.Year > 0 {
			x["year"] = f.Year
		}
		if f.Rating > 0 {
			x["rating"] = f.Rating
		}
		if f.General {
			x["general"] = true
		}
		films = append(films, x)
	}
	if films != nil {
		out["films"] = films
	}
	return out, nil
}

func (m *Module) handleKPPerson(w http.ResponseWriter, r *http.Request) {
	kp, err := strconv.Atoi(r.PathValue("kp"))
	if err != nil || kp <= 0 || kids(r.Context()) {
		http.NotFound(w, r)
		return
	}
	p, err := kpPerson(r.Context(), kp)
	if errors.Is(err, api.ErrNotFound) {
		http.NotFound(w, r)
		return
	}
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	core.WriteJSON(w, 200, p)
}

var collections = map[string]bool{"top250-movies": true, "top250-tv": true, "popular-movies": true, "popular-tv": true, "popular": true}

func (m *Module) handleKPCollection(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !collections[name] {
		http.NotFound(w, r)
		return
	}
	items := []map[string]any{}
	out := map[string]any{"items": items, "total": 0}
	if kids(r.Context()) {
		core.WriteJSON(w, 200, out)
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 100 {
		limit = 100
	}
	total := 0
	for page := 1; len(items) < limit && page <= 13; page++ {
		var res struct {
			Data []struct {
				ID struct {
					TMDB int `json:"tmdb"`
					KP   int `json:"kinopoisk"`
				} `json:"id"`
				Type  string            `json:"type"`
				Year  int               `json:"year"`
				Title map[string]string `json:"title"`
				Rate  struct {
					IMDb float64 `json:"imdb"`
					KP   float64 `json:"kinopoisk"`
				} `json:"ratings"`
			} `json:"data"`
			Meta struct {
				Total      int `json:"total"`
				TotalPages int `json:"totalPages"`
			} `json:"meta"`
		}
		if err := api.Get(r.Context(), "/collections/"+name, url.Values{"page": {strconv.Itoa(page)}}, api.Card, &res); err != nil {
			if page == 1 {
				core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
				return
			}
			break
		}
		total = res.Meta.Total
		for _, x := range res.Data {
			title := strings.TrimSpace(x.Title["ru"])
			if title == "" {
				title = strings.TrimSpace(x.Title["original"])
			}
			if title == "" || (x.Type != "movie" && x.Type != "tv") || (x.ID.TMDB <= 0 && x.ID.KP <= 0) {
				continue
			}
			it := map[string]any{"type": x.Type, "title": title}
			if o := strings.TrimSpace(x.Title["original"]); o != "" && o != title {
				it["original"] = o
			}
			if x.Year > 0 {
				it["year"] = strconv.Itoa(x.Year)
			}
			if x.Rate.KP > 0 {
				it["rating"] = x.Rate.KP
			} else if x.Rate.IMDb > 0 {
				it["rating"] = x.Rate.IMDb
			}
			if x.ID.TMDB > 0 {
				it["id"] = x.ID.TMDB
			} else {
				it["id"] = "kp-" + strconv.Itoa(x.ID.KP)
			}
			if x.ID.KP > 0 {
				it["kp"] = x.ID.KP // the poster's fallback (below), taken out before the answer
			}
			items = append(items, it)
			if len(items) >= limit {
				break
			}
		}
		if page >= res.Meta.TotalPages {
			break
		}
	}
	// the card's pictures (TMDB's, the card shows the same), Kinopoisk's poster only where there are none: the ones
	// the server does not hold yet are asked of the master now (a row's poster changed to TMDB's once somebody opened
	// the card)
	ids := map[string][]int{}
	for _, it := range items {
		if id, ok := it["id"].(int); ok {
			ids[it["type"].(string)] = append(ids[it["type"].(string)], id)
		}
	}
	pics := map[string]map[int]kinodb.Picture{}
	for kind, list := range ids {
		pics[kind] = kinodb.PicturesFetch(r.Context(), kind, list)
	}
	for _, it := range items {
		if id, ok := it["id"].(int); ok {
			if p := pics[it["type"].(string)][id]; p.Poster != "" {
				it["poster"], it["backdrop"] = p.Poster, p.Backdrop
			}
		}
		if kp, ok := it["kp"].(int); ok && it["poster"] == nil {
			it["poster"] = "/m/ratings/kp/poster/" + strconv.Itoa(kp)
		}
		delete(it, "kp")
	}
	out["items"], out["total"] = items, total
	core.WriteJSON(w, 200, out)
}

// --- Kinopoisk's Russian-voiced trailers

var (
	kpWidgetID  = regexp.MustCompile(`/discovery/trailer/(\d+)`)
	kpStreamURL = regexp.MustCompile(`%22streamUrl%22:%22(https.*?)%22`)
	hlsWidth    = regexp.MustCompile(`RESOLUTION=(\d+)x\d+`)
	hlsAudio    = regexp.MustCompile(`AUDIO="([^"]*)"`)
	hlsURI      = regexp.MustCompile(`URI="([^"]*)"`)
)

type kpTrailerRef struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// russianTrailer: a video Kinopoisk names a trailer or a teaser with a Russian voice — not one with Russian subtitles,
// not a clip or an interview
func russianTrailer(name string) bool {
	n := strings.ToLower(name)
	if strings.Contains(n, "субтитр") || !(strings.Contains(n, "трейлер") || strings.Contains(n, "тизер")) {
		return false
	}
	return strings.Contains(n, "дублир") || strings.Contains(n, "русский язык") || strings.Contains(n, "русская озвучка")
}

type video struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Site string `json:"site"`
}

// kpRussianTrailers: of Kinopoisk's videos of a film, the widget trailers with a Russian voice, trailers before teasers
func kpRussianTrailers(items []video) []kpTrailerRef {
	var trailers, teasers []kpTrailerRef
	seen := map[int]bool{}
	for _, v := range items {
		m := kpWidgetID.FindStringSubmatch(v.URL)
		if v.Site != "KINOPOISK_WIDGET" || m == nil || !russianTrailer(v.Name) {
			continue
		}
		id, _ := strconv.Atoi(m[1])
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		t := kpTrailerRef{ID: id, Name: v.Name}
		if strings.Contains(strings.ToLower(v.Name), "трейлер") {
			trailers = append(trailers, t)
		} else {
			teasers = append(teasers, t)
		}
	}
	return append(append([]kpTrailerRef{}, trailers...), teasers...)
}

func (m *Module) handleKPTrailers(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		http.NotFound(w, r)
		return
	}
	var res struct {
		Data []video `json:"data"`
	}
	list := []kpTrailerRef{}
	if err := api.Get(r.Context(), "/titles/by/kinopoisk/"+strconv.Itoa(id)+"/videos", nil, api.Card, &res); err == nil {
		list = kpRussianTrailers(res.Data)
	} else if !errors.Is(err, api.ErrNotFound) {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	core.WriteJSON(w, 200, map[string]any{"trailers": list})
}

// fetchText: a page or a playlist (Yandex's addresses redirect: followed), up to max bytes
func fetchText(ctx context.Context, u string, max int64) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("User-Agent", api.UA)
	resp, err := hc.Do(req)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max))
	return string(b), resp.Request.URL.String(), err
}

// kpStream: a Kinopoisk trailer's stream address, read off its widget's page (kept 12 hours: it lives about two days)
func (m *Module) kpStream(ctx context.Context, tid int, fresh bool) (string, error) {
	s := &m.ratings
	s.mu.Lock()
	if s.streams == nil {
		s.streams = map[int]stream{}
	}
	st, ok := s.streams[tid]
	s.mu.Unlock()
	if ok && !fresh && time.Since(st.at) < 12*time.Hour {
		return st.url, nil
	}
	page, _, err := fetchText(ctx, "https://widgets.kinopoisk.ru/discovery/trailer/"+strconv.Itoa(tid)+"?onlyPlayer=1", 4<<20)
	if err != nil {
		return "", err
	}
	u, err := streamOfWidget(page)
	if err != nil {
		return "", err
	}
	s.mu.Lock()
	if len(s.streams) > 2000 {
		s.streams = map[int]stream{}
	}
	s.streams[tid] = stream{u, time.Now()}
	s.mu.Unlock()
	return u, nil
}

// streamOfWidget: the trailer's stream in a widget page's state (URL-encoded JSON in the page)
func streamOfWidget(page string) (string, error) {
	m := kpStreamURL.FindStringSubmatch(page)
	if m == nil {
		return "", errors.New("no stream on the widget's page")
	}
	u, err := url.QueryUnescape(m[1])
	if err != nil || !strings.HasPrefix(u, "https://") {
		return "", errors.New("a stream address not understood")
	}
	return u, nil
}

// pickVariant: of a master playlist's qualities the widest up to 1280 (the narrowest if all are wider); "" — none
func pickVariant(master string) string {
	_, v := variantUpTo(master, 1280)
	return v
}

// variantUpTo: a master playlist's quality the widest up to max (the narrowest if all are wider): its #EXT-X-STREAM-INF
// line and its address
func variantUpTo(master string, max int) (inf, addr string) {
	var best, narrow [2]string
	bestW, narrowW := 0, 1<<30
	lines := strings.Split(master, "\n")
	for i := 0; i < len(lines)-1; i++ {
		l := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(l, "#EXT-X-STREAM-INF") || strings.Contains(lines[i+1], "redundant=") {
			continue
		}
		next := strings.TrimSpace(lines[i+1])
		w := 0
		if m := hlsWidth.FindStringSubmatch(l); m != nil {
			w, _ = strconv.Atoi(m[1])
		}
		if w <= max && w > bestW {
			best, bestW = [2]string{l, next}, w
		}
		if w < narrowW {
			narrow, narrowW = [2]string{l, next}, w
		}
	}
	if best[1] == "" {
		best = narrow
	}
	return best[0], best[1]
}

// oneVariant: a master playlist of one quality, up to 1920 wide, with its own sound — some trailers have it in a
// playlist apart, and a quality alone is silent (AVPlayer does not start it at all). The addresses go through
// /kp/list. "" — no quality in it
func oneVariant(master, base string) string {
	inf, addr := variantUpTo(master, 1920)
	b, err := url.Parse(base)
	if addr == "" || err != nil {
		return ""
	}
	list := func(ref string) string {
		u, err := b.Parse(ref)
		if err != nil {
			return ref
		}
		return "/m/ratings/kp/list?u=" + url.QueryEscape(u.String())
	}
	out := "#EXTM3U\n#EXT-X-VERSION:4\n"
	if g := hlsAudio.FindStringSubmatch(inf); g != nil {
		for _, l := range strings.Split(master, "\n") {
			l = strings.TrimSpace(l)
			if strings.HasPrefix(l, "#EXT-X-MEDIA:") && strings.Contains(l, "TYPE=AUDIO") && strings.Contains(l, `GROUP-ID="`+g[1]+`"`) {
				out += hlsURI.ReplaceAllStringFunc(l, func(m string) string { return `URI="` + list(m[5:len(m)-1]) + `"` }) + "\n"
			}
		}
	}
	return out + inf + "\n" + list(addr) + "\n"
}

// throughUs: a media playlist with its segments' (and keys') addresses made absolute and sent through /kp/hls
func throughUs(playlist, base string) string {
	b, _ := url.Parse(base)
	var out strings.Builder
	sc := bufio.NewScanner(strings.NewReader(playlist))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		through := func(ref string) string {
			u, err := b.Parse(ref)
			if err != nil {
				return ref
			}
			return "/m/ratings/kp/hls?u=" + url.QueryEscape(u.String())
		}
		if strings.HasPrefix(l, "#") {
			l = hlsURI.ReplaceAllStringFunc(l, func(m string) string { return `URI="` + through(m[5:len(m)-1]) + `"` })
		} else if l != "" {
			l = through(l)
		}
		out.WriteString(l + "\n")
	}
	return out.String()
}

// yandexStream: an address the server passes through — Yandex's stream hosts only (not an open proxy)
func yandexStream(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" {
		return false
	}
	h := u.Hostname()
	return h == "strm.yandex.ru" || strings.HasSuffix(h, ".strm.yandex.net") || strings.HasSuffix(h, ".strm.yandex.ru")
}

// kpMaster: a trailer's master playlist and where it came from
func (m *Module) kpMaster(ctx context.Context, tid int, fresh bool) (master, at string, err error) {
	stream, err := m.kpStream(ctx, tid, fresh)
	if err != nil {
		return "", "", err
	}
	return fetchText(ctx, stream, 1<<20)
}

func writePlaylist(w http.ResponseWriter, list string) {
	w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
	w.Header().Set("Cache-Control", "no-store") // its addresses are signed for a while
	io.WriteString(w, list)
}

// handleKPTrailerMaster: a trailer with its sound, for a player that takes a master playlist (the Apple TV app's)
func (m *Module) handleKPTrailerMaster(w http.ResponseWriter, r *http.Request) {
	tid, err := strconv.Atoi(r.PathValue("tid"))
	if err != nil || tid <= 0 {
		http.NotFound(w, r)
		return
	}
	for try := 0; try < 2; try++ { // a stream kept past its life: its address read again, once
		var master, at string
		if master, at, err = m.kpMaster(r.Context(), tid, try > 0); err != nil {
			continue
		}
		if list := oneVariant(master, at); list != "" {
			writePlaylist(w, list)
			return
		}
		err = errors.New("no quality in the stream")
	}
	http.Error(w, err.Error(), http.StatusBadGateway)
}

// handleKPList: a media playlist of a trailer's master (oneVariant)
func (m *Module) handleKPList(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("u")
	if !yandexStream(u) {
		http.Error(w, "not a Yandex stream", http.StatusForbidden)
		return
	}
	media, at, err := fetchText(r.Context(), u, 1<<20)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writePlaylist(w, throughUs(media, at))
}

func (m *Module) handleKPTrailer(w http.ResponseWriter, r *http.Request) {
	tid, err := strconv.Atoi(r.PathValue("tid"))
	if err != nil || tid <= 0 {
		http.NotFound(w, r)
		return
	}
	var list string
	for try := 0; try < 2; try++ { // a stream kept past its life: its address read again, once
		var master, at string
		if master, at, err = m.kpMaster(r.Context(), tid, try > 0); err != nil {
			continue
		}
		v := pickVariant(master)
		if v == "" {
			err = errors.New("no quality in the stream")
			continue
		}
		base, _ := url.Parse(at)
		vu, perr := base.Parse(v)
		if perr != nil {
			err = perr
			continue
		}
		var media string
		if media, at, err = fetchText(r.Context(), vu.String(), 1<<20); err != nil {
			continue
		}
		list = throughUs(media, at)
		break
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writePlaylist(w, list)
}

func (m *Module) handleKPHLS(w http.ResponseWriter, r *http.Request) {
	u := r.URL.Query().Get("u")
	if !yandexStream(u) {
		http.Error(w, "not a Yandex stream", http.StatusForbidden)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, u, nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", api.UA)
	resp, err := hlsClient.Do(req)
	if err != nil {
		http.Error(w, "stream: "+err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		http.Error(w, "stream: HTTP "+strconv.Itoa(resp.StatusCode), http.StatusBadGateway)
		return
	}
	core.Untrusted(w) // Yandex's bytes on this origin: opened by themselves they run nothing
	w.Header().Set("Content-Type", hlsType(resp.Header.Get("Content-Type")))
	if cl := resp.Header.Get("Content-Length"); cl != "" {
		w.Header().Set("Content-Length", cl)
	}
	w.Header().Set("Cache-Control", "private, max-age=3600")
	io.Copy(w, resp.Body)
}
