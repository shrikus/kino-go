package tmdb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/kinoapi/api"
	"kino-go/modules/kinodb"
)

// The client's catalog API: one small, trimmed answer per screen, assembled from cached TMDB calls.
//
//	GET /m/tmdb/home?cat=&page=           rows of the home screen or a section (movie, tv, cartoons, anime), 6 a page
//	GET /m/tmdb/card/{movie|tv}/{id}      a title: details, seasons, trailers, cast
//	GET /m/tmdb/next?ids=…                series' next episodes: {id: {"date", "s", "e", "ended"}}
//	GET /m/tmdb/season/{id}/{n}           episodes of a season
//	GET /img/{size}/{file}                TMDB images through the cache (w185, w342, w500, w780, w1280, original)

// Item is a title in a row or in search results.
type Item struct {
	ID       int     `json:"id"`
	Type     string  `json:"type"` // movie | tv
	Title    string  `json:"title"`
	Original string  `json:"original,omitempty"`
	Year     string  `json:"year,omitempty"`
	Poster   string  `json:"poster,omitempty"`
	Backdrop string  `json:"backdrop,omitempty"`
	Rating   float64 `json:"rating,omitempty"`
	Role     string  `json:"role,omitempty"` // a person's filmography: whom they played, what they did there
}

type Row struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Icon  string `json:"icon,omitempty"`  // fire | top | star: a round icon before the title
	Photo string `json:"photo,omitempty"` // a person's row: their photo before the name
	Wide  bool   `json:"wide,omitempty"`  // wide cards (backdrops)
	Items []Item `json:"items"`
	More  bool   `json:"more,omitempty"` // it has more than this (handleRow gives it whole)
	err   error  // the row did not come (handleHome: when none came, the screen is told why)
}

// tmdbItem is the union of TMDB's movie and tv list entries.
type tmdbItem struct {
	ID            int     `json:"id"`
	MediaType     string  `json:"media_type"`
	Title         string  `json:"title"`
	Name          string  `json:"name"`
	OriginalTitle string  `json:"original_title"`
	OriginalName  string  `json:"original_name"`
	ReleaseDate   string  `json:"release_date"`
	FirstAirDate  string  `json:"first_air_date"`
	PosterPath    string  `json:"poster_path"`
	BackdropPath  string  `json:"backdrop_path"`
	VoteAverage   float64 `json:"vote_average"`
	VoteCount     int     `json:"vote_count"`
	GenreIDs      []int   `json:"genre_ids"`
	Adult         bool    `json:"adult"`
}

func (t tmdbItem) item(kind string) Item {
	if t.MediaType != "" {
		kind = t.MediaType
	}
	it := Item{ID: t.ID, Type: kind, Poster: t.PosterPath, Backdrop: t.BackdropPath, Rating: round1(t.VoteAverage)}
	if kind == "tv" {
		it.Title, it.Original, it.Year = t.Name, t.OriginalName, year(t.FirstAirDate)
	} else {
		it.Title, it.Original, it.Year = t.Title, t.OriginalTitle, year(t.ReleaseDate)
	}
	if it.Original == it.Title {
		it.Original = ""
	}
	return it
}

func year(date string) string {
	if len(date) >= 4 {
		return date[:4]
	}
	return ""
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }

// upstream: a TMDB API path's address (key and language added here)
func (m *Module) upstream(ctx context.Context, path string, params url.Values) (string, error) {
	if params == nil {
		params = url.Values{}
	}
	if theMaster() == nil {
		return "", errNoMaster
	}
	params.Set("api_key", masterKey)
	if params.Get("language") == "" {
		params.Set("language", "ru-RU")
	}
	return "https://api.themoviedb.org/3/" + strings.TrimLeft(path, "/") + "?" + params.Encode(), nil
}

// call fetches a TMDB API path through the cache.
func (m *Module) call(ctx context.Context, path string, params url.Values, v any) error {
	_, err := m.callAt(ctx, path, params, v)
	return err
}

// policy: how long an answer is kept. TMDB counts its lists anew once a day (one of recent titles has the day in its
// address), a person's titles change rarer still: asked every few hours they would only spend the master's limit.
func (m *Module) policy(path string) cache.Policy {
	p := m.apiPol
	if m.cfg.APIFresh > 0 {
		return p // the admin's own
	}
	path = strings.TrimLeft(path, "/")
	switch {
	case strings.HasPrefix(path, "person/"):
		p.Fresh = max(p.Fresh, 3*24*time.Hour)
	case strings.HasPrefix(path, "discover/"), strings.HasSuffix(path, "/top_rated"):
		p.Fresh = max(p.Fresh, 24*time.Hour)
	}
	return p
}

// callAt: call, and when TMDB gave the answer (the cache's copy: when it was stored)
func (m *Module) callAt(ctx context.Context, path string, params url.Values, v any) (time.Time, error) {
	upstream, err := m.upstream(ctx, path, params)
	if err != nil {
		return time.Time{}, err
	}
	data, meta, err := m.api.Get(ctx, upstream, m.policy(path), func(ctx context.Context) ([]byte, error) { return m.fetch(ctx, upstream) })
	if err != nil {
		return time.Time{}, err
	}
	if err := json.Unmarshal(data, v); err != nil {
		m.api.Delete(upstream) // not to be served again: asked afresh next time
		return time.Time{}, fmt.Errorf("TMDB: %s: bad answer", strings.SplitN(path, "?", 2)[0])
	}
	if meta.Stored.IsZero() {
		return time.Now(), nil
	}
	return meta.Stored, nil
}

// peek: a TMDB API path's answer when the cache has it (of any age kept), with no call, and when it was stored
func (m *Module) peek(ctx context.Context, path string, params url.Values, v any) (time.Time, bool) {
	upstream, err := m.upstream(ctx, path, params)
	if err != nil {
		return time.Time{}, false
	}
	data, meta, ok := m.api.Peek(upstream, m.policy(path))
	return meta.Stored, ok && json.Unmarshal(data, v) == nil
}

// Actor: one of a title's cast
type Actor struct {
	ID    int    `json:"id"`
	Name  string `json:"name"`
	Photo string `json:"photo,omitempty"`
	Role  string `json:"role,omitempty"`
}

// Card is a title's page.
type Card struct {
	Item
	Overview  string    `json:"overview,omitempty"`
	Tagline   string    `json:"tagline,omitempty"`
	Genres    []string  `json:"genres,omitempty"`
	Countries []string  `json:"countries,omitempty"`
	Runtime   int       `json:"runtime,omitempty"` // minutes (episode runtime for series)
	Votes     int       `json:"votes,omitempty"`
	IMDB      string    `json:"imdb,omitempty"`
	Status    string    `json:"status,omitempty"`
	Seasons   []Season  `json:"seasons,omitempty"`
	Trailers  []Trailer `json:"trailers,omitempty"`
	Cast      []string  `json:"cast,omitempty"`
	Actors    []Actor   `json:"actors,omitempty"` // the cast with photos and roles (the card's row)
	Makers    []Actor   `json:"makers,omitempty"` // directors, writers, a series' creators, with photos; Role: director | writer | creator
	Directors []string  `json:"directors,omitempty"`
	Logo      string    `json:"logo,omitempty"`
	Related   []Item    `json:"related,omitempty"`
	KP        *KPInfo   `json:"kp,omitempty"` // Kinopoisk's part (kpextras.go)
	// More: KinoDB's card, TMDB's not in the cache yet — the client asks for it (?src=tmdb) and takes what this one
	// lacks (Card.fill)
	More bool `json:"more,omitempty"`
}

type Season struct {
	N        int    `json:"n"`
	Name     string `json:"name"`
	Episodes int    `json:"episodes"`
	Year     string `json:"year,omitempty"`
	Poster   string `json:"poster,omitempty"`
}

type Trailer struct {
	Key  string `json:"key"` // YouTube
	Name string `json:"name"`
	Lang string `json:"lang,omitempty"` // its language (ru, en): the client puts the viewer's first
}

// tmdbVideo: one of a title's videos as TMDB lists them
type tmdbVideo struct {
	Key, Name, Site, Type string
	Lang                  string `json:"iso_639_1"`
	Official              bool   `json:"official"`
	Size                  int    `json:"size"`
}

var idRe = regexp.MustCompile(`^\d+$`)

// handleNext: series' next episodes (bookmarks show when the next one comes) —
// GET /m/tmdb/next?ids=1399,66732  {id: {"date", "s", "e", "ended"}}; answers come from the cache (hours)
func (m *Module) handleNext(w http.ResponseWriter, r *http.Request) {
	type next struct {
		Date  string `json:"date,omitempty"`
		S     int    `json:"s,omitempty"`
		E     int    `json:"e,omitempty"`
		Ended bool   `json:"ended,omitempty"`
	}
	var ids []string
	for _, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		if idRe.MatchString(id) && len(ids) < 100 {
			ids = append(ids, id)
		}
	}
	out := map[string]next{}
	var mu sync.Mutex
	api.Waves(len(ids), func(i int) {
		var d struct {
			Status string `json:"status"`
			Next   *struct {
				AirDate string `json:"air_date"`
				Season  int    `json:"season_number"`
				Episode int    `json:"episode_number"`
			} `json:"next_episode_to_air"`
		}
		if m.call(r.Context(), "tv/"+ids[i], nil, &d) != nil {
			return
		}
		n := next{Ended: d.Status == "Ended" || d.Status == "Canceled"}
		if d.Next != nil && d.Next.AirDate != "" {
			n = next{Date: d.Next.AirDate, S: d.Next.Season, E: d.Next.Episode}
		}
		if n != (next{}) {
			mu.Lock()
			out[ids[i]] = n
			mu.Unlock()
		}
	})
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleCard(w http.ResponseWriter, r *http.Request) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	if (kind != "movie" && kind != "tv") || !idRe.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	if r.Header.Get("X-KinoGo-Ahead") != "" {
		if m.ahead.Add(1) > aheadMax || !api.Spare() {
			m.ahead.Add(-1)
			core.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "busy"})
			return
		}
		defer m.ahead.Add(-1)
	}
	ctx := r.Context()
	tid, _ := strconv.Atoi(id)
	// the people from KinoDB, asked together with the card itself: one after the other a card opened twice as long
	var actors, makers []kinodb.Person
	var known bool
	people := make(chan struct{})
	go func() {
		defer close(people)
		actors, makers, known = kinodb.People(ctx, kind, tid, 0, "")
	}()
	c, code, err := m.card(ctx, kind, id, tid, r.URL.Query().Get("src") == "tmdb")
	if err != nil {
		core.WriteJSON(w, code, map[string]string{"error": err.Error()})
		return
	}
	// KinoDB's people when it has the title's credits (Russian names and roles); else TMDB's, as they came
	if <-people; known {
		c.withKinoDBPeople(actors, makers)
	}
	core.WriteJSON(w, 200, c)
}

// withKinoDBPeople: the card's people from KinoDB (Russian names and roles); TMDB's makers of a job KinoDB's list has
// none of stay (the aggregator lists actors and directors only: the writers, a series' creators are TMDB's)
func (c *Card) withKinoDBPeople(actors, makers []kinodb.Person) {
	has := map[string]bool{}
	for _, p := range makers {
		has[p.Role] = true
	}
	var tmdbMakers []Actor
	for _, p := range c.Makers {
		if !has[p.Role] {
			tmdbMakers = append(tmdbMakers, p)
		}
	}
	c.Cast, c.Actors, c.Makers, c.Directors = nil, nil, nil, nil
	for i, p := range actors {
		if i < 10 {
			c.Cast = append(c.Cast, p.Name)
		}
		c.Actors = append(c.Actors, Actor{ID: p.TMDB, Name: p.Name, Photo: p.Photo, Role: p.Role})
	}
	for _, p := range makers {
		c.Makers = append(c.Makers, Actor{ID: p.TMDB, Name: p.Name, Photo: p.Photo, Role: p.Role})
	}
	c.Makers = append(c.Makers, tmdbMakers...)
	for _, p := range c.Makers {
		if p.Role == "director" || p.Role == "creator" {
			c.Directors = append(c.Directors, p.Name)
		}
	}
}

// aheadMax: the cards asked ahead of a viewer (a poster dwelt on, the client's ahead.ts) built at once, of all the
// viewers; one more is refused without a word to the master, and so is any while the key's limit is half
// taken (api.Spare) — it is a guess, the room is for the cards really opened
const aheadMax = 2

// errBadCard: TMDB answered a title with something not a card (its own fault, not TMDB's being down)
var errBadCard = errors.New("bad answer")

// how tmdbCard asks: the cache's copy only, through the cache, or TMDB itself past the cache (the walk: a hundred
// thousand answers would fill the cache for nothing — they are kept in KinoDB)
type askHow int

const (
	askCached askHow = iota
	askThrough
	askDirect
)

// tmdbCard: a title's card from TMDB, with what a children's profile is judged by (askCached: ok false when the cache
// has none), and when TMDB gave it. askDirect's error is TMDB's own (an upstreamError: its HTTP status)
func (m *Module) tmdbCard(ctx context.Context, kind, id string, how askHow) (keptCard, time.Time, bool, error) {
	var d struct {
		tmdbItem
		Overview       string `json:"overview"`
		Tagline        string `json:"tagline"`
		Runtime        int    `json:"runtime"`
		EpisodeRunTime []int  `json:"episode_run_time"`
		VoteCount      int    `json:"vote_count"`
		Status         string `json:"status"`
		Genres         []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"genres"`
		ProductionCount []struct{ Name string } `json:"production_countries"`
		Seasons         []struct {
			SeasonNumber int    `json:"season_number"`
			Name         string `json:"name"`
			EpisodeCount int    `json:"episode_count"`
			AirDate      string `json:"air_date"`
			PosterPath   string `json:"poster_path"`
		} `json:"seasons"`
		ExternalIDs struct {
			IMDB string `json:"imdb_id"`
		} `json:"external_ids"`
		Videos struct {
			Results []tmdbVideo
		} `json:"videos"`
		Credits struct {
			Cast []struct {
				ID          int    `json:"id"`
				Name        string `json:"name"`
				Character   string `json:"character"`
				ProfilePath string `json:"profile_path"`
			}
			Crew []struct {
				ID          int    `json:"id"`
				Name        string `json:"name"`
				Job         string `json:"job"`
				ProfilePath string `json:"profile_path"`
			}
		} `json:"credits"`
		Images struct {
			Logos []struct {
				FilePath string `json:"file_path"`
				Lang     string `json:"iso_639_1"`
			} `json:"logos"`
		} `json:"images"`
		Recommendations struct {
			Results []tmdbItem `json:"results"`
		} `json:"recommendations"`
		CreatedBy []struct {
			ID          int    `json:"id"`
			Name        string `json:"name"`
			ProfilePath string `json:"profile_path"`
		} `json:"created_by"`
		ReleaseDates struct {
			Results []struct {
				Country string `json:"iso_3166_1"`
				Dates   []struct {
					Cert string `json:"certification"`
				} `json:"release_dates"`
			} `json:"results"`
		} `json:"release_dates"`
	}
	params := url.Values{"append_to_response": {"videos,credits,external_ids,images,recommendations,release_dates"},
		"include_image_language": {"ru,en,null"}, "include_video_language": {"ru,en"}}
	var at time.Time
	switch how {
	case askCached:
		var ok bool
		if at, ok = m.peek(ctx, kind+"/"+id, params, &d); !ok {
			return keptCard{}, at, false, nil
		}
	case askThrough:
		var err error
		if at, err = m.callAt(ctx, kind+"/"+id, params, &d); err != nil {
			return keptCard{}, at, false, errors.New(clientErr(err))
		}
	default:
		upstream, err := m.upstream(ctx, kind+"/"+id, params)
		if err != nil {
			return keptCard{}, at, false, err
		}
		data, err := m.fetch(ctx, upstream)
		if err != nil {
			return keptCard{}, at, false, err
		}
		if err := json.Unmarshal(data, &d); err != nil || d.ID == 0 {
			return keptCard{}, at, false, fmt.Errorf("TMDB: %s/%s: %w", kind, id, errBadCard)
		}
		at = time.Now()
	}
	k := keptCard{Adult: d.Adult, RuAge: -1, Released: d.ReleaseDate}
	if kind == "tv" {
		k.Released = d.FirstAirDate
	}
	for _, g := range d.Genres {
		k.GenreIDs = append(k.GenreIDs, g.ID)
	}
	for _, c := range d.ReleaseDates.Results { // the film's Russian rating, if TMDB has one
		if c.Country == "RU" {
			for _, x := range c.Dates {
				if a := ratingAge(x.Cert); a > k.RuAge {
					k.RuAge = a
				}
			}
		}
	}
	c := Card{Item: d.tmdbItem.item(kind), Overview: d.Overview, Tagline: d.Tagline, Runtime: d.Runtime,
		Votes: d.VoteCount, IMDB: d.ExternalIDs.IMDB, Status: d.Status}
	if c.Runtime == 0 && len(d.EpisodeRunTime) > 0 {
		c.Runtime = d.EpisodeRunTime[0]
	}
	for _, g := range d.Genres {
		c.Genres = append(c.Genres, g.Name)
	}
	for _, p := range d.ProductionCount {
		c.Countries = append(c.Countries, p.Name)
	}
	for _, s := range d.Seasons {
		if s.SeasonNumber > 0 && s.EpisodeCount > 0 {
			c.Seasons = append(c.Seasons, Season{s.SeasonNumber, s.Name, s.EpisodeCount, year(s.AirDate), s.PosterPath})
		}
	}
	// trailers first, then teasers; the official ones first, the bigger first; a «shorts» clip last (a tall phone's)
	rank := func(v tmdbVideo) int {
		s := v.Size
		if v.Type == "Trailer" {
			s += 4000
		}
		if v.Official {
			s += 2000
		}
		if n := strings.ToLower(v.Name); strings.Contains(n, "short") || strings.Contains(n, "#") || strings.Contains(n, "шортс") {
			s -= 10000
		}
		return s
	}
	vids := d.Videos.Results[:0:0]
	for _, v := range d.Videos.Results {
		if v.Site == "YouTube" && (v.Type == "Trailer" || v.Type == "Teaser") {
			vids = append(vids, v)
		}
	}
	sort.SliceStable(vids, func(i, j int) bool { return rank(vids[i]) > rank(vids[j]) })
	for _, v := range vids {
		c.Trailers = append(c.Trailers, Trailer{v.Key, v.Name, v.Lang})
	}
	for i, p := range d.Credits.Cast {
		if i == 20 {
			break
		}
		if i < 10 {
			c.Cast = append(c.Cast, p.Name)
		}
		c.Actors = append(c.Actors, Actor{ID: p.ID, Name: p.Name, Photo: p.ProfilePath, Role: p.Character})
	}
	seen := map[string]bool{}
	maker := func(id int, name, photo, role string) {
		if k := role + strconv.Itoa(id); !seen[k] {
			seen[k] = true
			c.Makers = append(c.Makers, Actor{ID: id, Name: name, Photo: photo, Role: role})
		}
	}
	for _, p := range d.CreatedBy {
		c.Directors = append(c.Directors, p.Name)
		maker(p.ID, p.Name, p.ProfilePath, "creator")
	}
	for _, p := range d.Credits.Crew {
		switch p.Job {
		case "Director":
			c.Directors = append(c.Directors, p.Name)
			maker(p.ID, p.Name, p.ProfilePath, "director")
		case "Screenplay", "Writer", "Story", "Teleplay":
			maker(p.ID, p.Name, p.ProfilePath, "writer")
		}
	}
	// a logo in Russian first, then English
	sort.SliceStable(d.Images.Logos, func(i, j int) bool { return logoRank(d.Images.Logos[i].Lang) < logoRank(d.Images.Logos[j].Lang) })
	if len(d.Images.Logos) > 0 {
		c.Logo = d.Images.Logos[0].FilePath
	}
	for _, t := range d.Recommendations.Results {
		if !t.Adult && t.PosterPath != "" && len(c.Related) < 20 {
			c.Related = append(c.Related, t.item(kind))
			k.RelatedKids = append(k.RelatedKids, kidsFit(t.GenreIDs, t.Adult))
		}
	}
	k.Card = c
	return k, at, true, nil
}

func logoRank(lang string) int {
	switch lang {
	case "ru":
		return 0
	case "en":
		return 1
	}
	return 2
}

type Episode struct {
	N        int     `json:"n"`
	Name     string  `json:"name"`
	Overview string  `json:"overview,omitempty"`
	Still    string  `json:"still,omitempty"`
	Date     string  `json:"date,omitempty"`
	Runtime  int     `json:"runtime,omitempty"`
	Rating   float64 `json:"rating,omitempty"`
}

func (m *Module) handleSeason(w http.ResponseWriter, r *http.Request) {
	id, n := r.PathValue("id"), r.PathValue("n")
	if !idRe.MatchString(id) || !idRe.MatchString(n) {
		http.NotFound(w, r)
		return
	}
	// KinoDB's season first (Russian names and descriptions; asked for now when not there yet), else TMDB's
	tid, _ := strconv.Atoi(id)
	sn, _ := strconv.Atoi(n)
	if name, list, ok := kinodb.SeasonEpisodes(r.Context(), tid, 0, sn); ok {
		or := func(a, b string) string {
			if a != "" {
				return a
			}
			return b
		}
		eps := []Episode{}
		for _, e := range list {
			eps = append(eps, Episode{e.N, or(e.NameRu, e.NameEn), or(e.AboutRu, e.AboutEn), e.Still, e.AirDate, e.Runtime, round1(e.Rating)})
		}
		core.WriteJSON(w, 200, map[string]any{"n": sn, "name": name, "episodes": eps})
		return
	}
	var d struct {
		Name     string `json:"name"`
		Episodes []struct {
			EpisodeNumber int     `json:"episode_number"`
			Name          string  `json:"name"`
			Overview      string  `json:"overview"`
			StillPath     string  `json:"still_path"`
			AirDate       string  `json:"air_date"`
			Runtime       int     `json:"runtime"`
			VoteAverage   float64 `json:"vote_average"`
		} `json:"episodes"`
	}
	if err := m.call(r.Context(), "tv/"+id+"/season/"+n, nil, &d); err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": clientErr(err)})
		return
	}
	eps := []Episode{}
	for _, e := range d.Episodes {
		eps = append(eps, Episode{e.EpisodeNumber, e.Name, e.Overview, e.StillPath, e.AirDate, e.Runtime, round1(e.VoteAverage)})
	}
	season, _ := strconv.Atoi(n)
	core.WriteJSON(w, 200, map[string]any{"n": season, "name": d.Name, "episodes": eps})
}

var imgSizes = map[string]bool{"w92": true, "w154": true, "w185": true, "w300": true, "w342": true, "w500": true,
	"w780": true, "w1280": true, "w1920_and_h1080_bestv2": true, "original": true}

// imgFile: a picture's name as TMDB has them — nothing that would make one picture many (a «?n=1» after it)
var imgFile = regexp.MustCompile(`^[A-Za-z0-9_-]{1,100}\.(jpg|jpeg|png|svg|webp)$`)

// handleImage: /img/{size}/{file} — TMDB images from the pictures' folder or our disk cache, immutable for clients.
func (m *Module) handleImage(w http.ResponseWriter, r *http.Request) {
	size, file := r.PathValue("size"), r.PathValue("file")
	if !imgSizes[size] || !imgFile.MatchString(file) {
		http.NotFound(w, r)
		return
	}
	upstream := "https://image.tmdb.org/t/p/" + size + "/" + file
	fetch := func(ctx context.Context) ([]byte, error) { return m.fetchPicture(ctx, upstream) }
	var data []byte
	var err error
	if m.pics != nil {
		data, err = m.pics.get(r.Context(), size, file, fetch) // the pictures' folder (picdir.go)
	} else {
		data, _, err = m.img.Get(r.Context(), upstream, m.imgPol, fetch)
	}
	if err != nil {
		http.Error(w, clientErr(err), http.StatusBadGateway)
		return
	}
	ct := http.DetectContentType(data)
	if strings.HasSuffix(file, ".svg") {
		ct = "image/svg+xml" // a logo: sniffed as text/xml, which an <img> does not draw
	}
	if !strings.HasPrefix(ct, "image/") {
		http.Error(w, "not a picture", http.StatusBadGateway)
		return
	}
	core.Untrusted(w)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Write(data)
}
