package kinodb

// A title as the master (kinoapi) answers it, laid as the catalog's card.

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/modules/kinoapi/api"
)

// cardInclude: what a card is asked with (its money, premieres, awards, Kinopoisk's relations, videos and people)
const cardInclude = "images,economics,premieres,awards,relations,videos,staff"

type apiRating struct {
	Value float64 `json:"value"`
	Votes int     `json:"votes"`
}

// apiTitle: kinoapi's title (lib/types.ts titleResource, with lib/rich-metadata.ts's extras)
type apiTitle struct {
	ID struct {
		TMDB      int    `json:"tmdb"`
		Kinopoisk int    `json:"kinopoisk"`
		IMDb      string `json:"imdb"`
		Shikimori int    `json:"shikimori"`
		MAL       int    `json:"myAnimeList"`
	} `json:"id"`
	Type        string            `json:"type"`
	Title       map[string]string `json:"title"`
	Description map[string]string `json:"description"`
	Tagline     map[string]string `json:"tagline"`
	Trailers    map[string]string `json:"trailers"`
	Release     struct {
		Year       int    `json:"year"`
		Date       string `json:"date"`
		Status     string `json:"status"`
		Runtime    int    `json:"runtimeMinutes"`
		AgeRating  string `json:"ageRating"`
		YearKP     int    `json:"yearKinopoisk"`
		DateKP     string `json:"dateKinopoisk"`
		MPAA       string `json:"mpaa"`
		AgeRatingK string `json:"ageRatingKinopoisk"`
		IMAX       bool   `json:"hasImax"`
		ThreeD     bool   `json:"has3D"`
		EndYear    int    `json:"endYear"`
	} `json:"release"`
	Genres    []string `json:"genres"`
	Countries []string `json:"countries"`
	Ratings   struct {
		TMDB      *apiRating `json:"tmdb"`
		Kinopoisk *apiRating `json:"kinopoisk"`
		IMDb      *apiRating `json:"imdb"`
		Shikimori float64    `json:"shikimori"`
		MAL       float64    `json:"myAnimeList"`
		RFCritics *apiRating `json:"rfCritics"`
		Good      *apiRating `json:"goodReview"`
		Reviews   int        `json:"reviewsCount"`
		OMDb      []struct {
			Source string `json:"Source"`
			Value  string `json:"Value"`
		} `json:"omdb"`
	} `json:"ratings"`
	Images struct {
		Poster    string   `json:"poster"`
		Backdrop  string   `json:"backdrop"`
		Cover     string   `json:"cover"`
		Logo      string   `json:"logo"`
		TMDBLogo  string   `json:"tmdbLogo"`
		Posters   []string `json:"posters"`
		Backdrops []string `json:"backdrops"`
		Kinopoisk struct {
			Poster string `json:"poster"`
			Logo   string `json:"logo"`
			Cover  string `json:"cover"`
		} `json:"kinopoisk"`
		Stills []struct {
			URL string `json:"url"`
		} `json:"stills"`
	} `json:"images"`
	Voiceovers []string `json:"voiceovers"`
	Anime      *struct {
		Genres  []string `json:"genres"`
		Studios []string `json:"studios"`
	} `json:"anime"`
	UpdatedAt string `json:"updatedAt"`
	Economics *struct {
		BoxOffice []struct {
			Type     string      `json:"type"`
			Amount   json.Number `json:"amount"`
			Currency string      `json:"currencyCode"`
		} `json:"boxOffice"`
		Budget  json.Number `json:"budget"`
		Revenue json.Number `json:"revenue"`
	} `json:"economics"`
	Premieres *struct {
		World        string        `json:"world"`
		Russia       string        `json:"russia"`
		Digital      string        `json:"digital"`
		DVD          string        `json:"dvd"`
		Bluray       string        `json:"bluray"`
		Distributors []Distributor `json:"distributors"`
	} `json:"premieres"`
	Awards []struct {
		Name       string `json:"name"`
		Nomination string `json:"nominationName"`
		Year       int    `json:"year"`
		Win        bool   `json:"win"`
		Image      string `json:"imageUrl"`
		Persons    []struct {
			KP int    `json:"kinopoiskId"`
			Ru string `json:"nameRu"`
			En string `json:"nameEn"`
		} `json:"persons"`
	} `json:"awards"`
	Relations []struct {
		Type   string `json:"relationType"`
		KP     int    `json:"kinopoiskId"`
		TMDB   int    `json:"tmdbId"`
		IMDb   string `json:"imdbId"`
		Ru     string `json:"nameRu"`
		En     string `json:"nameEn"`
		Orig   string `json:"nameOriginal"`
		Poster string `json:"posterUrl"`
	} `json:"relations"`
	Videos []struct {
		URL  string `json:"url"`
		Name string `json:"name"`
		Site string `json:"site"`
	} `json:"videos"`
	Staff []struct {
		KP     int    `json:"staffId"`
		Ru     string `json:"nameRu"`
		En     string `json:"nameEn"`
		Photo  string `json:"posterUrl"`
		Job    string `json:"professionKey"`
		Role   string `json:"description"`
		Source string `json:"source"`
	} `json:"staff"`
}

// name: the title's name, Russian first
func (t *apiTitle) name() string { return first(t.Title["ru"], t.Title["en"], t.Title["original"]) }

func first(s ...string) string {
	for _, x := range s {
		if x = strings.TrimSpace(x); x != "" {
			return x
		}
	}
	return ""
}

var (
	tmdbImg   = regexp.MustCompile(`^https?://(image\.tmdb\.org|imagetmdb\.com)/t/p/[^/]+`)
	yandexImg = regexp.MustCompile(`^https?://[^/]*yandex\.net/get-`)
	yandexPfx = regexp.MustCompile(`^https?://[^/]+/`)
)

const kpuPosters = "https://kinopoiskapiunofficial.tech/images/posters/"

// img: a picture's address short (TMDB's path, "ya:" a Yandex one, "kpu:" kinopoiskapiunofficial's poster, else whole)
func img(u string) string {
	u = strings.TrimSpace(u)
	switch {
	case u == "":
		return ""
	case tmdbImg.MatchString(u):
		return tmdbImg.ReplaceAllString(u, "")
	case yandexImg.MatchString(u):
		return "ya:" + yandexPfx.ReplaceAllString(u, "")
	case strings.HasPrefix(u, kpuPosters):
		return "kpu:" + strings.TrimPrefix(u, kpuPosters)
	}
	return u
}

var ageRe = regexp.MustCompile(`^(\d{1,2})\+?$`)

// age: an age rating as years ("18+" -> 18; -1 — none)
func age(v string) int {
	if m := ageRe.FindStringSubmatch(strings.TrimSpace(v)); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return -1
}

func cyrillic(s string) bool {
	for _, c := range s {
		if c >= 'а' && c <= 'я' || c >= 'А' && c <= 'Я' || c == 'ё' || c == 'Ё' {
			return true
		}
	}
	return false
}

// genreIDs: TMDB's genre ids of the master's Russian genre names (TMDB's own; a children's profile goes by the ids)
var genreIDs = map[string]int{"боевик": 28, "приключения": 12, "мультфильм": 16, "комедия": 35, "криминал": 80,
	"документальный": 99, "драма": 18, "семейный": 10751, "фэнтези": 14, "история": 36, "ужасы": 27, "музыка": 10402,
	"детектив": 9648, "мелодрама": 10749, "фантастика": 878, "телевизионный фильм": 10770, "триллер": 53, "военный": 10752,
	"вестерн": 37, "боевик и приключения": 10759, "детский": 10762, "новости": 10763, "реалити-шоу": 10764,
	"нф и фэнтези": 10765, "мыльная опера": 10766, "ток-шоу": 10767, "война и политика": 10768}

func genreIDsOf(names []string) []int {
	var out []int
	for _, g := range names {
		if id, ok := genreIDs[strings.ToLower(strings.TrimSpace(g))]; ok {
			out = append(out, id)
		}
	}
	return out
}

func adultOf(names []string) bool {
	for _, g := range names {
		if strings.EqualFold(strings.TrimSpace(g), "для взрослых") {
			return true
		}
	}
	return false
}

// kidsFit: fit for a children's profile by its genres (modules/tmdb kidsFit): animation or family; no horror,
// thriller, crime or war; nothing adult
func kidsFit(genres []int, adult bool) bool {
	if adult {
		return false
	}
	ok := false
	for _, g := range genres {
		switch g {
		case 27, 53, 80, 10752:
			return false
		case 16, 10751:
			ok = true
		}
	}
	return ok
}

func amount(n json.Number) int64 {
	if f, err := n.Float64(); err == nil && f > 0 {
		return int64(f)
	}
	return 0
}

var youtubeRe = regexp.MustCompile(`(?:youtube\.com/(?:watch\?v=|embed/|shorts/|v/)|youtu\.be/)([A-Za-z0-9_-]{11})`)

// card: the master's title laid as the catalog's card
func (t *apiTitle) card() Card {
	c := Card{HasKinoapi: true, HasTMDB: t.ID.TMDB > 0, Type: t.Type, TMDB: max(t.ID.TMDB, 0), Kinopoisk: t.ID.Kinopoisk,
		IMDb: t.ID.IMDb, Shikimori: t.ID.Shikimori, MAL: t.ID.MAL,
		TitleRu: strings.TrimSpace(t.Title["ru"]), TitleEn: strings.TrimSpace(t.Title["en"]), TitleOrig: strings.TrimSpace(t.Title["original"]),
		AboutRu: strings.TrimSpace(t.Description["ru"]), AboutEn: strings.TrimSpace(t.Description["en"]),
		AboutShort: strings.TrimSpace(t.Description["short"]), TaglineEn: strings.TrimSpace(t.Tagline["en"]),
		Year: t.Release.Year, YearKP: t.Release.YearKP, Date: t.Release.Date, DateKP: t.Release.DateKP, Status: t.Release.Status,
		Runtime: max(t.Release.Runtime, 0), RuAge: age(t.Release.AgeRating), IMAX: t.Release.IMAX, ThreeD: t.Release.ThreeD,
		YearEnd: t.Release.EndYear, Reviews: t.Ratings.Reviews, Genres: t.Genres, Countries: t.Countries,
		Voiceovers: t.Voiceovers, UpdatedAt: t.UpdatedAt}
	if cyrillic(t.Tagline["ru"]) { // its Russian slogan only when Russian (the original's stands there where none)
		c.TaglineRu = strings.TrimSpace(t.Tagline["ru"])
	}
	c.Age = strings.TrimSpace(t.Release.MPAA)
	if c.Age == "" && age(t.Release.AgeRating) < 0 {
		c.Age = strings.TrimSpace(t.Release.AgeRating)
	}
	c.KPAge = age(t.Release.AgeRatingK)
	if c.KPAge < 0 && c.Kinopoisk > 0 {
		c.KPAge = age(t.Release.AgeRating)
	}
	c.KPAge = max(c.KPAge, 0)
	c.GenreIDs, c.Adult = genreIDsOf(t.Genres), adultOf(t.Genres)
	im := t.Images
	// TMDB's logo first (kinoapi keeps it: the card does not wait on TMDB for it), in its colours as people put it up;
	// Kinopoisk's, white and all alike, only for a title TMDB has none of
	c.Poster, c.Backdrop, c.Logo = img(im.Poster), img(im.Backdrop), img(first(im.TMDBLogo, im.Logo))
	c.Cover = img(first(im.Cover, im.Kinopoisk.Cover))
	c.KPPoster, c.KPLogo = img(im.Kinopoisk.Poster), img(im.Kinopoisk.Logo)
	for _, p := range im.Posters {
		c.Posters = append(c.Posters, img(p))
	}
	for _, p := range im.Backdrops {
		c.Backdrops = append(c.Backdrops, img(p))
	}
	seen := map[string]bool{}
	for _, s := range im.Stills {
		if u := img(s.URL); u != "" && !seen[u] {
			seen[u] = true
			c.Stills = append(c.Stills, u)
		}
	}
	r := t.Ratings
	if r.TMDB != nil && r.TMDB.Value > 0 {
		c.TMDBRating, c.TMDBVotes = r.TMDB.Value, r.TMDB.Votes
	}
	if r.Kinopoisk != nil && r.Kinopoisk.Value > 0 {
		c.KPRating, c.KPVotes = r.Kinopoisk.Value, r.Kinopoisk.Votes
	}
	if r.IMDb != nil && r.IMDb.Value > 0 {
		c.IMDbRating, c.IMDbVotes = r.IMDb.Value, r.IMDb.Votes
	}
	c.MALRating, c.ShikimoriRating = r.MAL, r.Shikimori
	if r.RFCritics != nil {
		c.RFCritics, c.RFCriticsVotes = r.RFCritics.Value, r.RFCritics.Votes
	}
	if r.Good != nil {
		c.GoodReview, c.GoodReviewVotes = int(r.Good.Value+0.5), r.Good.Votes
	}
	if t.Anime != nil {
		c.Anime, c.AnimeGenres, c.AnimeStudios = true, t.Anime.Genres, t.Anime.Studios
	}
	if e := t.Economics; e != nil {
		for _, b := range e.BoxOffice {
			a := amount(b.Amount)
			if a <= 0 {
				continue
			}
			switch b.Type {
			case "BUDGET":
				if c.Budget == 0 {
					c.Budget, c.BudgetCur = a, b.Currency
				}
			case "WORLD":
				if c.GrossWorld == 0 {
					c.GrossWorld, c.GrossCur = a, b.Currency
				}
			case "USA":
				if c.GrossUS == 0 {
					c.GrossUS = a
					if c.GrossCur == "" {
						c.GrossCur = b.Currency
					}
				}
			case "RUS":
				if c.GrossRU == 0 {
					c.GrossRU = a
					if c.GrossCur == "" {
						c.GrossCur = b.Currency
					}
				}
			}
		}
		if c.Budget == 0 && amount(e.Budget) > 0 {
			c.Budget, c.BudgetCur = amount(e.Budget), "USD"
		}
		if c.GrossWorld == 0 && amount(e.Revenue) > 0 {
			c.GrossWorld, c.GrossCur = amount(e.Revenue), "USD"
		}
	}
	if p := t.Premieres; p != nil {
		c.PremWorld, c.PremRU, c.PremDigital, c.PremDVD, c.PremBluray = p.World, p.Russia, p.Digital, p.DVD, p.Bluray
	}
	return c
}

// trailers: its trailers (Russian, English), then Kinopoisk's YouTube videos
func (t *apiTitle) trailers() []Trailer {
	var out []Trailer
	seen := map[string]bool{}
	add := func(key, name, lang string) {
		if key = strings.TrimSpace(key); key != "" && !seen[key] {
			seen[key] = true
			out = append(out, Trailer{Key: key, Name: name, Lang: lang})
		}
	}
	add(t.Trailers["ru"], "", "ru")
	add(t.Trailers["en"], "", "en")
	for _, v := range t.Videos {
		if strings.EqualFold(v.Site, "YOUTUBE") {
			if m := youtubeRe.FindStringSubmatch(v.URL); m != nil {
				add(m[1], v.Name, "")
			}
		}
	}
	return out
}

var watchable = regexp.MustCompile(`^(REFERENCES|SPOOF|EDITED|FEATURE)`)

// extras: its Kinopoisk extras
func (t *apiTitle) extras() Extras {
	var x Extras
	if at, err := time.Parse(time.RFC3339, t.UpdatedAt); err == nil {
		x.At = at.Unix()
	}
	for _, a := range t.Awards {
		if strings.TrimSpace(a.Name) == "" {
			continue
		}
		w := Award{Name: a.Name, Nomination: a.Nomination, Year: a.Year, Win: a.Win, Image: img(a.Image)}
		for _, p := range a.Persons {
			w.People = append(w.People, AwardPerson{KP: p.KP, Ru: p.Ru, En: p.En})
		}
		x.Awards = append(x.Awards, w)
	}
	if t.Premieres != nil {
		for _, d := range t.Premieres.Distributors {
			if strings.TrimSpace(d.Name) != "" {
				x.Distributors = append(x.Distributors, d)
			}
		}
	}
	for _, r := range t.Relations {
		if r.KP <= 0 || r.Type == "" || watchable.MatchString(r.Type) || r.KP == t.ID.Kinopoisk {
			continue
		}
		poster := img(r.Poster)
		if strings.Contains(r.Poster, "no-poster") {
			poster = ""
		}
		x.Relations = append(x.Relations, KPRelation{Type: r.Type, KP: r.KP, TMDB: max(r.TMDB, 0), IMDb: r.IMDb,
			Title: first(r.Ru, r.En, r.Orig), Original: r.Orig, Poster: poster})
	}
	for i, s := range t.Staff {
		if s.KP <= 0 || s.Job == "" || s.Source == "tmdb" || i >= 400 {
			continue
		}
		x.Staff = append(x.Staff, KPPerson{KP: s.KP, Ru: s.Ru, En: s.En, Photo: img(s.Photo), Job: s.Job, Role: s.Role})
	}
	return x
}

// ref: a title's address on the master: TMDB's id and kind, or Kinopoisk's id
type ref struct {
	kind string
	tmdb int
	kp   int
}

func (r ref) path() string {
	if r.tmdb > 0 {
		return "/titles/by/tmdb/" + strconv.Itoa(r.tmdb)
	}
	return "/titles/by/kinopoisk/" + strconv.Itoa(r.kp)
}

func (r ref) query(include string) url.Values {
	q := url.Values{}
	if r.tmdb > 0 {
		q.Set("type", r.kind)
	}
	if include != "" {
		q.Set("include", include)
	}
	return q
}

func (r ref) ok() bool { return r.tmdb > 0 && (r.kind == "movie" || r.kind == "tv") || r.kp > 0 }

// title: a title from the master, with its extras (false — none, or the master off)
func title(ctx context.Context, r ref) (*apiTitle, bool) {
	if !r.ok() {
		return nil, false
	}
	var out struct {
		Data *apiTitle `json:"data"`
	}
	if err := api.Get(ctx, r.path(), r.query(cardInclude), api.Card, &out); err != nil || out.Data == nil {
		return nil, false
	}
	if r.tmdb > 0 && out.Data.Type != r.kind {
		return nil, false
	}
	return out.Data, true
}

// peekTitle: a title as the cache holds it (any age), the master not asked
func peekTitle(r ref) (*apiTitle, bool) {
	var out struct {
		Data *apiTitle `json:"data"`
	}
	if !r.ok() || !api.Peek(r.path(), r.query(cardInclude), api.Card, &out) || out.Data == nil {
		return nil, false
	}
	return out.Data, true
}

// listItem: a title as the client's lists show it (TMDB's id, else Kinopoisk's "kp-…"); nil — no id or no name
func (t *apiTitle) listItem() map[string]any {
	var id any
	poster := TMDBPath(img(t.Images.Poster))
	switch {
	case t.ID.TMDB > 0:
		id = t.ID.TMDB
	case t.ID.Kinopoisk > 0:
		id = "kp-" + strconv.Itoa(t.ID.Kinopoisk)
	}
	if poster == "" && t.ID.Kinopoisk > 0 {
		poster = "/m/ratings/kp/poster/" + strconv.Itoa(t.ID.Kinopoisk)
	}
	name := first(t.Title["ru"], t.Title["en"], t.Title["original"])
	if id == nil || name == "" || (t.Type != "movie" && t.Type != "tv") {
		return nil
	}
	it := map[string]any{"id": id, "type": t.Type, "title": name}
	if o := strings.TrimSpace(t.Title["original"]); o != "" && o != name {
		it["original"] = o
	}
	if t.Release.Year > 0 {
		it["year"] = strconv.Itoa(t.Release.Year)
	}
	if poster != "" {
		it["poster"] = poster
	}
	if r := t.rating(); r > 0 {
		it["rating"] = r
	}
	return it
}

// rating: the one a list shows — Kinopoisk's, else IMDb's, else TMDB's
func (t *apiTitle) rating() float64 {
	for _, r := range []*apiRating{t.Ratings.Kinopoisk, t.Ratings.IMDb, t.Ratings.TMDB} {
		if r != nil && r.Value > 0 {
			return float64(int(r.Value*10+0.5)) / 10
		}
	}
	return 0
}

// --- for the other modules

// Page: a title by TMDB's id; false — the master has none (or is off), or a series whose seasons it has not
func Page(ctx context.Context, kind string, tmdb int) (TitlePage, bool) {
	return page(ctx, ref{kind: kind, tmdb: tmdb})
}

// PageKP: a title by Kinopoisk's id (one TMDB does not know)
func PageKP(ctx context.Context, kp int) (TitlePage, bool) {
	return page(ctx, ref{kp: kp})
}

// page: the title, the titles after it and a series' seasons — by TMDB's id all asked at once (they go to the master
// together: api/batch.go), by Kinopoisk's the rest waits for the title, which says what it is
func page(ctx context.Context, r ref) (TitlePage, bool) {
	var recs []Related
	var parts []Season
	var wg sync.WaitGroup
	rest := func(kind string, tmdb int) {
		if tmdb > 0 {
			wg.Go(func() { recs = related(ctx, kind, tmdb) })
		}
		if kind == "tv" {
			wg.Go(func() { parts = seasons(ctx, r) })
		}
	}
	if r.tmdb > 0 {
		rest(r.kind, r.tmdb)
	}
	t, ok := title(ctx, r)
	if ok && r.tmdb <= 0 {
		rest(t.Type, t.ID.TMDB)
	}
	wg.Wait()
	if !ok {
		return TitlePage{}, false
	}
	p := TitlePage{Card: t.card(), Trailers: t.trailers(), Extras: t.extras()}
	p.ListPoster = TMDBPath(p.Poster)
	if p.ListPoster == "" && t.ID.Kinopoisk > 0 {
		p.ListPoster = "/m/ratings/kp/poster/" + strconv.Itoa(t.ID.Kinopoisk)
	}
	p.Related = recs
	if t.Type == "tv" {
		p.Seasons = parts
		if len(p.Seasons) == 0 {
			return TitlePage{}, false
		}
	}
	return p, true
}

// related: the titles the master recommends after this one (those with TMDB's poster)
func related(ctx context.Context, kind string, tmdb int) []Related {
	var out struct {
		Data []apiTitle `json:"data"`
	}
	q := url.Values{"limit": {"20"}}
	if api.Get(ctx, "/titles/"+kind+"/"+strconv.Itoa(tmdb)+"/recommendations", q, api.Card, &out) != nil {
		return nil
	}
	var list []Related
	for i := range out.Data {
		x := &out.Data[i]
		poster := TMDBPath(img(x.Images.Poster))
		if x.ID.TMDB <= 0 || poster == "" {
			continue
		}
		kids := kidsFit(genreIDsOf(x.Genres), adultOf(x.Genres))
		r := Related{TMDB: x.ID.TMDB, Type: x.Type, Title: x.name(), Poster: poster, Backdrop: TMDBPath(img(x.Images.Backdrop)), Kids: &kids}
		if o := strings.TrimSpace(x.Title["original"]); o != r.Title {
			r.Original = o
		}
		if x.Release.Year > 0 {
			r.Year = strconv.Itoa(x.Release.Year)
		}
		if x.Ratings.TMDB != nil {
			r.Rating = x.Ratings.TMDB.Value
		}
		list = append(list, r)
	}
	return list
}

type apiSeason struct {
	N       int    `json:"season_number"`
	NameRu  string `json:"name_ru"`
	NameEn  string `json:"name_en"`
	AboutRu string `json:"overview_ru"`
	AboutEn string `json:"overview_en"`
	Count   int    `json:"episode_count"`
	AirDate string `json:"air_date"`
	Poster  string `json:"poster_path"`
}

func seriesPath(r ref) string {
	if r.tmdb > 0 {
		return "/tv/by/tmdb/" + strconv.Itoa(r.tmdb)
	}
	return "/tv/by/kinopoisk/" + strconv.Itoa(r.kp)
}

// seasons: a series' seasons from the master
func seasons(ctx context.Context, r ref) []Season {
	var out struct {
		Data []apiSeason `json:"data"`
	}
	if api.Get(ctx, seriesPath(r)+"/seasons", nil, api.Card, &out) != nil {
		return nil
	}
	list := make([]Season, 0, len(out.Data))
	for _, s := range out.Data {
		x := Season{N: s.N, NameEn: s.NameEn, AboutEn: s.AboutEn, Count: s.Count, AirDate: s.AirDate, Poster: TMDBPath(img(s.Poster))}
		if cyrillic(s.NameRu) {
			x.NameRu = s.NameRu
		}
		if cyrillic(s.AboutRu) {
			x.AboutRu = s.AboutRu
		}
		list = append(list, x)
	}
	return list
}

// SeasonEpisodes: a season of a series by TMDB's or Kinopoisk's id; false — the master has it not
func SeasonEpisodes(ctx context.Context, tmdb, kp, n int) (name string, eps []Episode, ok bool) {
	r := ref{kind: "tv", tmdb: tmdb, kp: kp}
	if !r.ok() {
		return "", nil, false
	}
	var out struct {
		Data []struct {
			N       int     `json:"episode_number"`
			NameRu  string  `json:"name_ru"`
			NameEn  string  `json:"name_en"`
			AboutRu string  `json:"overview_ru"`
			AboutEn string  `json:"overview_en"`
			AirDate string  `json:"air_date"`
			Runtime int     `json:"runtime"`
			Still   string  `json:"still_path"`
			Rating  float64 `json:"rating_tmdb"`
		} `json:"data"`
	}
	// kept briefly: the master fills in the plots and frames of fresh episodes every 3 hours
	if api.Get(ctx, seriesPath(r)+"/seasons/"+strconv.Itoa(n)+"/episodes", nil, api.Short, &out) != nil || len(out.Data) == 0 {
		return "", nil, false
	}
	for _, e := range out.Data {
		x := Episode{N: e.N, NameEn: e.NameEn, AboutEn: e.AboutEn, AirDate: e.AirDate, Runtime: e.Runtime, Still: TMDBPath(img(e.Still)), Rating: e.Rating}
		if cyrillic(e.NameRu) {
			x.NameRu = e.NameRu
		}
		if cyrillic(e.AboutRu) {
			x.AboutRu = e.AboutRu
		}
		eps = append(eps, x)
	}
	for _, s := range seasons(ctx, r) {
		if s.N == n {
			name = first(s.NameRu, s.NameEn)
		}
	}
	if name == "" {
		name = "Сезон " + strconv.Itoa(n)
	}
	return name, eps, true
}

// People: a title's actors (20 at most) and directors; false — the master has none
func People(ctx context.Context, kind string, tmdb, kp int, imdb string) (actors, makers []Person, ok bool) {
	r := ref{kind: kind, tmdb: tmdb, kp: kp}
	if !r.ok() {
		return nil, nil, false
	}
	var out struct {
		Data []struct {
			TMDB   int    `json:"id"`
			Ru     string `json:"name_ru"`
			En     string `json:"name_en"`
			Photo  string `json:"profile_path"`
			Job    string `json:"profession"`
			RoleRu string `json:"character_ru"`
			RoleEn string `json:"character_en"`
			Source string `json:"source"`
		} `json:"data"`
	}
	if api.Get(ctx, r.path()+"/credits", r.query(""), api.Card, &out) != nil {
		return nil, nil, false
	}
	seen := map[string]bool{}
	for _, c := range out.Data {
		if c.TMDB <= 0 {
			continue
		}
		name := first(c.Ru, c.En)
		switch job := strings.ToLower(c.Job); job {
		case "actor":
			if len(actors) < 20 {
				actors = append(actors, Person{c.TMDB, name, TMDBPath(img(c.Photo)), first(c.RoleRu, c.RoleEn)})
			}
		case "director", "writer", "creator":
			if k := job + strconv.Itoa(c.TMDB); !seen[k] {
				seen[k] = true
				makers = append(makers, Person{c.TMDB, name, TMDBPath(img(c.Photo)), job})
			}
		}
	}
	return actors, makers, len(actors)+len(makers) > 0
}

// Works: a person's titles by their TMDB id; false — the master off, or no such person there
func Works(ctx context.Context, tmdb int) (PersonCard, []Work, bool) {
	if tmdb <= 0 {
		return PersonCard{}, nil, false
	}
	var p struct {
		Data struct {
			Ru    string `json:"name_ru"`
			En    string `json:"name_en"`
			Photo string `json:"profile_path"`
			Birth string `json:"birth_date"`
			Died  string `json:"death_date"`
			Place string `json:"place_of_birth"`
		} `json:"data"`
	}
	var f struct {
		Data []struct {
			apiTitle
			Credit struct {
				Job  string `json:"profession"`
				Role string `json:"character"`
			} `json:"credit"`
		} `json:"data"`
	}
	// the person and the works at once (one trip to the master)
	works := make(chan error, 1)
	go func() {
		works <- api.Get(ctx, "/people/"+strconv.Itoa(tmdb)+"/filmography", url.Values{"limit": {"500"}}, api.Card, &f)
	}()
	perr, ferr := api.Get(ctx, "/people/"+strconv.Itoa(tmdb), nil, api.Card, &p), <-works
	if perr != nil {
		return PersonCard{}, nil, false
	}
	card := PersonCard{Name: first(p.Data.Ru, p.Data.En), Photo: TMDBPath(img(p.Data.Photo)), Birth: p.Data.Birth,
		En: strings.TrimSpace(p.Data.En), Died: p.Data.Died, Place: strings.TrimSpace(p.Data.Place)}
	if ferr != nil {
		return card, nil, true
	}
	out := []Work{}
	seen := map[string]bool{}
	for _, x := range f.Data {
		job := strings.ToLower(x.Credit.Job)
		key := job + "/" + x.Type + "/" + strconv.Itoa(x.ID.TMDB)
		if x.ID.TMDB <= 0 || seen[key] || (x.Type != "movie" && x.Type != "tv") {
			continue
		}
		seen[key] = true
		w := Work{Kind: x.Type, TMDB: x.ID.TMDB, Ru: strings.TrimSpace(x.Title["ru"]), En: strings.TrimSpace(x.Title["en"]),
			Orig: strings.TrimSpace(x.Title["original"]), Year: x.Release.Year, Poster: TMDBPath(img(x.Images.Poster)),
			Rating: x.rating(), Job: job, Role: strings.TrimSpace(x.Credit.Role)}
		if r := x.Ratings.TMDB; r != nil {
			w.Votes = r.Votes
		}
		out = append(out, w)
	}
	return card, out, true
}

// Lookup: what a title is known by (TMDB's id of kind, else Kinopoisk's); false — the master has none
func Lookup(ctx context.Context, kind string, tmdb, kp int, imdb string) (Names, bool) {
	t, ok := title(ctx, ref{kind: kind, tmdb: tmdb})
	if !ok && kp > 0 {
		t, ok = title(ctx, ref{kp: kp})
	}
	if !ok {
		return Names{}, false
	}
	return Names{Kind: t.Type, Ru: strings.TrimSpace(t.Title["ru"]), En: strings.TrimSpace(t.Title["en"]),
		Orig: strings.TrimSpace(t.Title["original"]), Year: t.Release.Year}, true
}

// KidsOK: a children's profile with that age limit may have this title (by TMDB's id of kind, else Kinopoisk's) —
// its genres are children's and its Russian rating is within the limit; unknown to the master: no
func KidsOK(ctx context.Context, kind string, tmdb, kp, limit int) bool {
	var t *apiTitle
	ok := false
	if tmdb > 0 {
		t, ok = title(ctx, ref{kind: kind, tmdb: tmdb})
	}
	if !ok && kp > 0 {
		t, ok = title(ctx, ref{kp: kp})
	}
	return ok && t != nil && kidsTitle(t, limit)
}

// Pictures: the card's pictures of titles by TMDB's id, from the cards this server holds (the master is not asked: a
// list is not held up) — a list shows the picture the card will. tmdbCard: only cards with TMDB's part.
func Pictures(ctx context.Context, kind string, ids []int, tmdbCard bool) map[int]Picture {
	if len(ids) == 0 || (kind != "movie" && kind != "tv") {
		return nil
	}
	out := map[int]Picture{}
	for _, id := range ids {
		if _, seen := out[id]; seen || id <= 0 {
			continue
		}
		t, ok := peekTitle(ref{kind: kind, tmdb: id})
		if !ok || t.Type != kind || (tmdbCard && t.ID.TMDB <= 0) {
			continue
		}
		if p := TMDBPath(img(t.Images.Poster)); p != "" {
			out[id] = Picture{Poster: p, Backdrop: TMDBPath(img(t.Images.Backdrop))}
		}
	}
	return out
}

// PicturesFetch: Pictures, the titles the server does not hold yet asked of the master (3 s at most)
// — a list shows the card's picture from its first showing, not Kinopoisk's until somebody opens the card
func PicturesFetch(ctx context.Context, kind string, ids []int) map[int]Picture {
	out := Pictures(ctx, kind, ids, false)
	if out == nil {
		return nil
	}
	var miss []int
	seen := map[int]bool{}
	for _, id := range ids {
		if _, ok := out[id]; !ok && id > 0 && !seen[id] {
			seen[id] = true
			miss = append(miss, id)
		}
	}
	if len(miss) == 0 {
		return out
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var mu sync.Mutex
	api.Waves(len(miss), func(i int) {
		if ctx.Err() != nil {
			return
		}
		t, ok := title(ctx, ref{kind: kind, tmdb: miss[i]})
		if !ok || t.Type != kind {
			return
		}
		if p := TMDBPath(img(t.Images.Poster)); p != "" {
			mu.Lock()
			out[miss[i]] = Picture{Poster: p, Backdrop: TMDBPath(img(t.Images.Backdrop))}
			mu.Unlock()
		}
	})
	return out
}

// errNoCover: the master knows no backdrop of Kinopoisk's for the title
var errNoCover = errors.New("Кинопоиск: фона нет")

// KPCover: a title's Kinopoisk backdrop, its whole address (by Kinopoisk's id)
func KPCover(ctx context.Context, kp int) (string, error) {
	t, ok := title(ctx, ref{kp: kp})
	if !ok {
		return "", errNoCover
	}
	if u := first(t.Images.Cover, t.Images.Kinopoisk.Cover); u != "" {
		return u, nil
	}
	return "", errNoCover
}

// RatingsOf: a title's other sites' ratings as the client's ratings.ts takes them (false — the master has none)
func RatingsOf(ctx context.Context, kind string, tmdb, kp int) (map[string]any, bool) {
	t, ok := title(ctx, ref{kind: kind, tmdb: tmdb, kp: kp})
	if !ok {
		return nil, false
	}
	out := map[string]any{}
	if t.ID.Kinopoisk > 0 {
		out["kp_id"] = t.ID.Kinopoisk
	}
	if r := t.Ratings.Kinopoisk; r != nil && r.Value > 0 {
		out["kp"], out["kp_votes"] = r.Value, r.Votes
	}
	if r := t.Ratings.IMDb; r != nil && r.Value > 0 {
		out["imdb"], out["imdb_votes"] = r.Value, r.Votes
	}
	for _, o := range t.Ratings.OMDb {
		v := strings.TrimSpace(o.Value)
		switch o.Source {
		case "Rotten Tomatoes":
			if n, err := strconv.Atoi(strings.TrimSuffix(v, "%")); err == nil {
				out["rt"] = n
				out["rt_fresh"] = n >= 60
			}
		case "Metacritic":
			if a, _, ok := strings.Cut(v, "/"); ok {
				if n, err := strconv.Atoi(a); err == nil {
					out["mc"] = n
				}
			}
		}
	}
	return out, true
}
