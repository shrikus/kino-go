package tmdb

// The rows of the home screen and of the catalog sections:
// a few fixed rows first — some with a round icon (popular, top, high rated) and wide cards (in cinemas) — then a
// mix of popular actors' filmographies, themes by TMDB keywords (space, zombies, revenge…), genres and eras ("Golden
// 2000s"), shuffled once a day. The client loads them a page (6 rows) at a time as the viewer scrolls down.

import (
	"context"
	"hash/fnv"
	"math/rand"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"sync"
	"time"

	"kino-go/core"
)

type rowDef struct {
	id, title, path, kind string
	params                url.Values
	icon                  string // fire | top | star
	wide                  bool
	photo                 string // a person's row: their photo
	credits               bool   // path is a person's credits: the items are in "cast"
}

// animeKeyword is TMDB's "anime" keyword: cartoons exclude it, the anime section is Japanese animation.
const animeKeyword = "210024"

const pageRows = 6

// discover builds discover parameters from pairs.
func discover(kv ...string) url.Values {
	v := url.Values{}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v
}

// with adds pairs to a copy of base.
func with(base url.Values, kv ...string) url.Values {
	v := url.Values{}
	for k, vs := range base {
		v[k] = append([]string(nil), vs...)
	}
	for i := 0; i+1 < len(kv); i += 2 {
		v.Set(kv[i], kv[i+1])
	}
	return v
}

type keyword struct {
	id    string
	title string
	tv    bool // also for series
}

// keywords: themes (TMDB keyword ids)
var keywords = []keyword{
	{"9663", "Сиквелы", false}, {"9717", "По комиксам", false}, {"9882", "Космос", true}, {"10349", "Выживание", true},
	{"12377", "Зомби", true}, {"10873", "Школа", true}, {"9748", "Месть", true}, {"703", "Сыщики", true},
	{"14544", "Роботы", true}, {"3133", "Вампиры", true}, {"9951", "Инопланетяне", true}, {"6149", "Полиция", true},
	{"5484", "Перерождение", true}, {"470", "Шпионы", true}, {"10617", "Катастрофы", true},
}

type genre struct{ id, title string }

var movieGenres = []genre{
	{"28", "Боевики"}, {"12", "Приключения"}, {"35", "Комедии"}, {"80", "Криминал"}, {"99", "Документальные"},
	{"18", "Драмы"}, {"10751", "Семейные"}, {"14", "Фэнтези"}, {"36", "Исторические"}, {"27", "Ужасы"},
	{"10402", "Музыкальные"}, {"9648", "Детективы"}, {"10749", "Мелодрамы"}, {"878", "Фантастика"}, {"53", "Триллеры"},
	{"10752", "Военные"}, {"37", "Вестерны"},
}

var tvGenres = []genre{
	{"10759", "Боевики и приключения"}, {"35", "Комедии"}, {"80", "Криминал"}, {"99", "Документальные"}, {"18", "Драмы"},
	{"10751", "Семейные"}, {"10762", "Детские"}, {"9648", "Детективы"}, {"10764", "Реалити-шоу"},
	{"10765", "Фантастика и фэнтези"}, {"10768", "Война и политика"}, {"37", "Вестерны"},
}

// eras: "best of" years, five years each, and their comedies
var eras = []struct {
	from          int
	title, comedy string
}{{2000, "Золотые 2000-е", "Смех 2000-х"}, {2010, "Хиты 2010-х", "Юмор 2010-х"}, {2015, "Современная классика", "Современные комедии"}}

func dateKey(kind string) string {
	if kind == "tv" {
		return "first_air_date"
	}
	return "primary_release_date"
}

// sections lists a section's rows: fixed ones, then the shuffled mix.
func (m *Module) sections(ctx context.Context, cat, genreID string) []rowDef {
	now := time.Now()
	y := now.Year()
	today := now.Format("2006-01-02")
	monthsAgo := now.AddDate(0, -4, 0).Format("2006-01-02")
	yearAgo := now.AddDate(-1, 0, 0).Format("2006-01-02")
	rewatch := func(kind string, base url.Values) url.Values {
		d := dateKey(kind)
		return with(base, d+".gte", strconv.Itoa(y-7)+"-01-01", d+".lte", strconv.Itoa(y-2)+"-12-31")
	}
	lastYear := func(kind string, base url.Values) url.Values {
		if kind == "tv" {
			return with(base, "first_air_date_year", strconv.Itoa(y-1))
		}
		return with(base, "primary_release_year", strconv.Itoa(y-1))
	}
	var fixed, mix []rowDef
	themed := func(kind string, base url.Values) {
		for _, k := range keywords {
			if kind == "tv" && !k.tv {
				continue
			}
			mix = append(mix, rowDef{id: kind + "_k" + k.id, title: k.title, path: "discover/" + kind, kind: kind,
				params: with(base, "with_keywords", k.id)})
		}
	}
	erasOf := func(kind string, base url.Values, comedies bool) {
		d := dateKey(kind)
		for _, e := range eras {
			p := with(base, d+".gte", strconv.Itoa(e.from)+"-01-01", d+".lte", strconv.Itoa(e.from+5)+"-12-31")
			mix = append(mix, rowDef{id: kind + "_y" + strconv.Itoa(e.from), title: e.title, path: "discover/" + kind, kind: kind, params: p})
			if comedies {
				mix = append(mix, rowDef{id: kind + "_c" + strconv.Itoa(e.from), title: e.comedy, path: "discover/" + kind, kind: kind,
					params: with(p, "with_genres", "35")})
			}
		}
	}
	genresOf := func(kind string, list []genre) {
		for _, g := range list {
			mix = append(mix, rowDef{id: kind + "_g" + g.id, title: g.title, path: "discover/" + kind, kind: kind,
				params: discover("with_genres", g.id, "without_keywords", animeKeyword)})
		}
	}
	highRated := func(kind string, base url.Values) rowDef {
		return rowDef{id: kind + "_high", title: "С высоким рейтингом", path: "discover/" + kind, kind: kind, icon: "star",
			params: with(rewatch(kind, base), "vote_average.gte", "8", "vote_average.lte", "9", "vote_count.gte", "300")}
	}
	digital := rowDef{id: "digital", title: "Новинки в цифре", path: "discover/movie", kind: "movie",
		params: discover("with_release_type", "4", "region", "US", "release_date.gte", monthsAgo, "release_date.lte", today,
			"sort_by", "popularity.desc", "vote_count.gte", "30")}

	switch {
	case genreID != "":
		// a catalog genre: its own popular, new and best, then its themes and eras
		kind := cat
		base := discover("with_genres", genreID)
		d := dateKey(kind)
		topVotes := "1000"
		if kind == "tv" {
			topVotes = "300"
		}
		fixed = []rowDef{
			{id: "g_popular", title: "Популярное", path: "discover/" + kind, kind: kind, icon: "fire", params: with(base, "sort_by", "popularity.desc")},
			{id: "g_new", title: "Новинки", path: "discover/" + kind, kind: kind, params: with(base, d+".gte", monthsAgo, d+".lte", today,
				"sort_by", "popularity.desc", "vote_count.gte", "20")},
			{id: "g_last_year", title: "Прошлый год", path: "discover/" + kind, kind: kind, params: lastYear(kind, base)},
			{id: "g_rewatch", title: "Стоит пересмотреть", path: "discover/" + kind, kind: kind, params: rewatch(kind, base)},
			highRated(kind, base),
			{id: "g_top", title: "Лучшее", path: "discover/" + kind, kind: kind, icon: "top", params: with(base, "sort_by", "vote_average.desc", "vote_count.gte", topVotes)},
		}
		themed(kind, base)
		erasOf(kind, base, false)
	case cat == "movie":
		fixed = []rowDef{
			digital,
			{id: "now", title: "Сейчас в кино", path: "movie/now_playing", kind: "movie"},
			{id: "popular", title: "Популярное", path: "trending/movie/week", kind: "movie", icon: "fire"},
			{id: "last_year", title: "Прошлый год", path: "discover/movie", kind: "movie", params: lastYear("movie", nil)},
			{id: "rewatch", title: "Стоит пересмотреть", path: "discover/movie", kind: "movie", params: rewatch("movie", nil)},
			highRated("movie", nil),
			{id: "upcoming", title: "Смотрите в кинозалах", path: "movie/upcoming", kind: "movie", wide: true},
		}
		mix = append(mix, m.personRows(ctx, "movie")...)
		themed("movie", nil)
		genresOf("movie", movieGenres)
		erasOf("movie", nil, true)
	case cat == "tv":
		fixed = []rowDef{
			{id: "tv_new", title: "Новые сезоны", path: "tv/on_the_air", kind: "tv"},
			{id: "tv_popular", title: "Популярное", path: "trending/tv/week", kind: "tv", icon: "fire"},
			{id: "tv_fresh", title: "Новые сериалы", path: "discover/tv", kind: "tv", params: discover("first_air_date.gte", yearAgo,
				"first_air_date.lte", today, "sort_by", "popularity.desc", "vote_count.gte", "50", "without_keywords", animeKeyword)},
			{id: "tv_last_year", title: "Прошлый год", path: "discover/tv", kind: "tv", params: lastYear("tv", nil)},
			{id: "tv_rewatch", title: "Стоит пересмотреть", path: "discover/tv", kind: "tv", params: rewatch("tv", nil)},
			highRated("tv", nil),
			{id: "tv_top", title: "Топ сериалы", path: "tv/top_rated", kind: "tv", icon: "top"},
		}
		mix = append(mix, m.personRows(ctx, "tv")...)
		themed("tv", nil)
		genresOf("tv", tvGenres)
		erasOf("tv", nil, true)
	case cat == "cartoons":
		base := discover("with_genres", "16", "without_keywords", animeKeyword)
		fixed = []rowDef{
			{id: "c_new", title: "Новые мультфильмы", path: "discover/movie", kind: "movie", params: with(base, "release_date.gte", yearAgo,
				"release_date.lte", today, "sort_by", "popularity.desc", "vote_count.gte", "30")},
			{id: "c_popular", title: "Популярное", path: "discover/movie", kind: "movie", icon: "fire", params: with(base, "sort_by", "popularity.desc")},
			{id: "c_tv", title: "Мультсериалы", path: "discover/tv", kind: "tv", params: with(base, "sort_by", "popularity.desc", "vote_count.gte", "50")},
			{id: "c_family", title: "Семейные", path: "discover/movie", kind: "movie", params: with(base, "with_genres", "16,10751",
				"sort_by", "popularity.desc", "vote_count.gte", "100")},
			highRated("movie", base),
			{id: "c_top", title: "Лучшие мультфильмы", path: "discover/movie", kind: "movie", icon: "top", params: with(base,
				"sort_by", "vote_average.desc", "vote_count.gte", "2000")},
		}
		themed("movie", base)
		erasOf("movie", base, false)
	case cat == "anime":
		base := discover("with_genres", "16", "with_original_language", "ja")
		fixed = []rowDef{
			{id: "a_new", title: "Новые аниме-сериалы", path: "discover/tv", kind: "tv", params: with(base, "first_air_date.gte", yearAgo, "sort_by", "popularity.desc")},
			{id: "a_popular", title: "Популярное", path: "discover/tv", kind: "tv", icon: "fire", params: with(base, "sort_by", "popularity.desc")},
			{id: "a_movies", title: "Аниме-фильмы", path: "discover/movie", kind: "movie", params: with(base, "sort_by", "popularity.desc")},
			highRated("tv", base),
			{id: "a_top", title: "Топ сериалы", path: "discover/tv", kind: "tv", icon: "top", params: with(base, "sort_by", "vote_average.desc", "vote_count.gte", "500")},
			{id: "a_top_movies", title: "Топ фильмы", path: "discover/movie", kind: "movie", icon: "top", params: with(base, "sort_by", "vote_average.desc", "vote_count.gte", "500")},
		}
		themed("tv", base)
		erasOf("tv", base, false)
	default: // the home screen
		fixed = []rowDef{
			{id: "trending", title: "Сейчас смотрят", path: "trending/all/day", kind: ""},
			digital,
			{id: "tv_new", title: "Сериалы: новые сезоны", path: "tv/on_the_air", kind: "tv"},
			{id: "movies", title: "Популярные фильмы", path: "movie/popular", kind: "movie", icon: "fire"},
			{id: "tv", title: "Популярные сериалы", path: "trending/tv/week", kind: "tv", icon: "fire"},
			{id: "week", title: "В тренде за неделю", path: "trending/movie/week", kind: "movie"},
			{id: "upcoming", title: "Смотрите в кинозалах", path: "movie/upcoming", kind: "movie", wide: true},
			{id: "top", title: "Топ фильмы", path: "movie/top_rated", kind: "movie", icon: "top"},
			{id: "top_tv", title: "Топ сериалы", path: "tv/top_rated", kind: "tv", icon: "top"},
		}
		mix = append(mix, m.personRows(ctx, "movie")...)
		themed("movie", nil)
		genresOf("movie", movieGenres)
	}
	// the mix in a new order every day (and the same while paging through it)
	h := fnv.New64a()
	h.Write([]byte(cat + genreID + today))
	r := rand.New(rand.NewSource(int64(h.Sum64())))
	r.Shuffle(len(mix), func(i, j int) { mix[i], mix[j] = mix[j], mix[i] })
	fixedCount.Store(cat+genreID, len(fixed))
	return append(fixed, mix...)
}

// fixedCount: how many fixed rows a section starts with (the rest is the mix)
var fixedCount sync.Map

func fixedRows(cat string) int {
	n, _ := fixedCount.Load(cat)
	v, _ := n.(int)
	return v
}

// personRows: popular actors, each a row of their recent works
func (m *Module) personRows(ctx context.Context, kind string) []rowDef {
	var res struct {
		Results []struct {
			ID         int     `json:"id"`
			Name       string  `json:"name"`
			Profile    string  `json:"profile_path"`
			Department string  `json:"known_for_department"`
			Popularity float64 `json:"popularity"`
			KnownFor   []any   `json:"known_for"`
		} `json:"results"`
	}
	if err := m.call(ctx, "person/popular", nil, &res); err != nil {
		m.log.Warn("popular persons", "err", redact(err.Error()))
		return nil
	}
	sort.SliceStable(res.Results, func(i, j int) bool { return res.Results[i].Popularity > res.Results[j].Popularity })
	var out []rowDef
	for _, p := range res.Results {
		if p.Department != "Acting" || len(p.KnownFor) == 0 || p.Profile == "" {
			continue
		}
		out = append(out, rowDef{id: kind + "_p" + strconv.Itoa(p.ID), title: p.Name, path: "person/" + strconv.Itoa(p.ID) + "/" + kind + "_credits",
			kind: kind, photo: p.Profile, credits: true})
		if len(out) == 10 {
			break
		}
	}
	return out
}

// fetchRow loads one row.
func (m *Module) fetchRow(ctx context.Context, d rowDef) Row {
	row := Row{ID: d.id, Title: d.title, Icon: d.icon, Photo: d.photo, Wide: d.wide, Items: []Item{}}
	var res struct {
		Results []tmdbItem `json:"results"`
		Cast    []tmdbItem `json:"cast"`
		Pages   int        `json:"total_pages"`
	}
	if err := m.call(ctx, d.path, d.params, &res); err != nil {
		m.log.Warn("catalog row", "row", d.id, "err", redact(err.Error()))
		row.err = err
		return row
	}
	row.More = !d.credits && res.Pages > 1
	list := res.Results
	if d.credits {
		// a person's works: known ones with a picture, newest first (talk shows and news are not "works")
		list = nil
		seen := map[int]bool{}
		for _, t := range res.Cast {
			if t.BackdropPath == "" || t.VoteCount <= 20 || seen[t.ID] || hasGenre(t, 10767, 10763) {
				continue
			}
			seen[t.ID] = true
			list = append(list, t)
		}
		sort.SliceStable(list, func(i, j int) bool { return date(list[i]) > date(list[j]) })
		if len(list) <= 5 {
			return row
		}
		if len(list) > 20 {
			list = list[:20]
		}
	}
	for _, t := range list {
		if t.Adult || (t.MediaType != "" && t.MediaType != "movie" && t.MediaType != "tv") || t.PosterPath == "" || (d.wide && t.BackdropPath == "") {
			continue
		}
		row.Items = append(row.Items, t.item(d.kind))
	}
	return row
}

func hasGenre(t tmdbItem, ids ...int) bool {
	for _, g := range t.GenreIDs {
		for _, id := range ids {
			if g == id {
				return true
			}
		}
	}
	return false
}

func date(t tmdbItem) string {
	if t.ReleaseDate != "" {
		return t.ReleaseDate
	}
	return t.FirstAirDate
}

// handleHome answers a page of a section's rows: GET /m/tmdb/home?cat=&page= -> {"rows", "more"}
// sectionOf: the section and genre a request names (handleHome, handleRow) — a children's profile gets the cartoons'
// whatever it asks; ok false: the answer (400) is written
func sectionOf(w http.ResponseWriter, r *http.Request) (cat, genreID string, ok bool) {
	cat = r.URL.Query().Get("cat")
	switch cat {
	case "", "movie", "tv", "cartoons", "anime":
	default:
		core.WriteJSON(w, 400, map[string]string{"error": "unknown section"})
		return "", "", false
	}
	genreID = r.URL.Query().Get("genre")
	if genreID != "" && (genreName(cat, genreID) == "" || (cat != "movie" && cat != "tv")) {
		core.WriteJSON(w, 400, map[string]string{"error": "unknown genre"})
		return "", "", false
	}
	if kidsOf(r.Context()) {
		cat, genreID = "cartoons", "" // a children's profile: the cartoons' screen whatever is asked
	}
	return cat, genreID, true
}

// sectionDefs: a section's rows as this viewer sees them — a children's profile only the discover ones, made fit
// for their age
func (m *Module) sectionDefs(ctx context.Context, cat, genreID string) []rowDef {
	defs := m.sections(ctx, cat, genreID)
	if !kidsOf(ctx) {
		return defs
	}
	var kept []rowDef
	for _, d := range defs {
		if d.path == "discover/movie" || d.path == "discover/tv" {
			d.params = kidsParams(d.params, d.path == "discover/movie", kidsAge(ctx))
			kept = append(kept, d)
		}
	}
	return kept
}

func (m *Module) handleHome(w http.ResponseWriter, r *http.Request) {
	cat, genreID, ok := sectionOf(w, r)
	if !ok {
		return
	}
	page := pageOf(r)
	defs := m.sectionDefs(r.Context(), cat, genreID)
	from := min(page*pageRows, len(defs))
	to := min(from+pageRows, len(defs))
	part := defs[from:to]
	rows := make([]Row, len(part))
	var wg sync.WaitGroup
	for i, d := range part {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows[i] = m.fetchRow(r.Context(), d)
		}()
	}
	wg.Wait()
	// the first page with no row at all because TMDB did not give them: the screen says why (no key, no answer)
	if from == 0 && len(rows) > 0 {
		var failed error
		for _, row := range rows {
			if row.err == nil {
				failed = nil
				break
			}
			failed = row.err
		}
		if failed != nil {
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": clientErr(failed)})
			return
		}
	}
	out := []Row{}
	for i, row := range rows {
		// the mix: a theme with a handful of titles is not worth a row
		if len(row.Items) > 0 && (from+i < fixedRows(cat+genreID) || len(row.Items) >= 6) {
			out = append(out, row)
		}
	}
	for _, row := range out {
		withKinoDBPictures(r.Context(), row.Items)
	}
	w.Header().Set("Cache-Control", "no-cache")
	core.WriteJSON(w, 200, map[string]any{"rows": out, "more": to < len(defs)})
}

// handleRow: one row of a section whole, a page (TMDB's 20) at a time — the screen its «Ещё» opens. A person's row is
// one page (their works: the person's own page has them all)
func (m *Module) handleRow(w http.ResponseWriter, r *http.Request) {
	cat, genreID, ok := sectionOf(w, r)
	if !ok {
		return
	}
	id := r.URL.Query().Get("id")
	var def *rowDef
	for _, d := range m.sectionDefs(r.Context(), cat, genreID) {
		if d.id == id {
			def = &d
			break
		}
	}
	if def == nil || def.credits {
		core.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "no such row"})
		return
	}
	page := pageOf(r)
	var res struct {
		Results []tmdbItem `json:"results"`
		Pages   int        `json:"total_pages"`
	}
	if err := m.call(r.Context(), def.path, with(def.params, "page", strconv.Itoa(page+1)), &res); err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": clientErr(err)})
		return
	}
	items := []Item{}
	for _, t := range res.Results {
		if t.Adult || (t.MediaType != "" && t.MediaType != "movie" && t.MediaType != "tv") || t.PosterPath == "" {
			continue
		}
		items = append(items, t.item(def.kind))
	}
	withKinoDBPictures(r.Context(), items)
	// pages: how many there are (TMDB gives 500 at most)
	core.WriteJSON(w, 200, map[string]any{"title": def.title, "items": items, "more": page+1 < min(res.Pages, 500), "pages": min(res.Pages, 500)})
}
