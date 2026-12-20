package tmdb

// A title's card is drawn from the master's (kinoapi's) card of it (names, plot, genres, pictures, TMDB's rating,
// what a children's profile is judged by), its trailers and related, with its seasons and people. TMDB (through the
// master) is asked for a title the master has none of, and for one whose card came without TMDB's part (the
// client's ?src=tmdb).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"kino-go/core"
	"kino-go/modules/kinodb"
)

// keptCard: TMDB's card with what a children's profile is judged by
type keptCard struct {
	Card
	GenreIDs    []int  `json:"genre_ids,omitempty"`
	Adult       bool   `json:"adult,omitempty"`
	RuAge       int    `json:"ru_age"`                 // the Russian rating's age (-1: none)
	RelatedKids []bool `json:"related_kids,omitempty"` // each of the related: fit for children
	Released    string `json:"released,omitempty"`     // its release (a series: its first episode), "2006-01-02"
}

// card: a title's card — from KinoDB at once, from TMDB when KinoDB has none or TMDB's is asked for (fresh); an
// error's HTTP code
func (m *Module) card(ctx context.Context, kind, id string, tid int, fresh bool) (Card, int, error) {
	kids := kidsOf(ctx)
	if !fresh {
		// a children's profile: only a card with TMDB's part (its genres, its Russian rating) is judged
		if p, ok := kinodb.Page(ctx, kind, tid); ok && (p.HasTMDB || !kids) {
			k := pageCard(kind, tid, p)
			k.KP = kpInfo(ctx, p, kids)
			if kids {
				return kidsCard(ctx, k)
			}
			k.More = !p.HasTMDB
			return k.Card, 0, nil
		}
	}
	var k keptCard
	ok := false
	var err error
	if !fresh { // the cache's copy (any age)
		k, _, ok, _ = m.tmdbCard(ctx, kind, id, askCached)
	}
	if !ok {
		if k, _, ok, err = m.tmdbCard(ctx, kind, id, askThrough); !ok || err != nil {
			if err == nil {
				err = errors.New("TMDB: нет ответа")
			}
			return Card{}, http.StatusBadGateway, err
		}
	}
	if kids {
		return kidsCard(ctx, k)
	}
	return k.Card, 0, nil
}

// pageCard: a card from KinoDB's page of a title
func pageCard(kind string, id int, p kinodb.TitlePage) keptCard {
	it := Item{ID: id, Type: kind, Title: first(p.TitleRu, p.TitleEn, p.TitleOrig), Poster: p.ListPoster,
		Backdrop: kinodb.TMDBPath(p.Backdrop), Rating: round1(p.TMDBRating)}
	if p.TitleOrig != it.Title {
		it.Original = p.TitleOrig
	}
	if p.Year > 0 {
		it.Year = strconv.Itoa(p.Year)
	}
	c := Card{Item: it, Overview: first(p.AboutRu, p.AboutEn), Tagline: p.TaglineRu, Genres: p.Genres,
		Countries: p.Countries, Runtime: p.Runtime, Votes: p.TMDBVotes, IMDB: p.IMDb, Status: p.Status,
		Logo: logoPath(p.Logo)}
	for _, t := range p.Trailers {
		c.Trailers = append(c.Trailers, Trailer{t.Key, t.Name, t.Lang})
	}
	for _, s := range p.Seasons {
		if s.N > 0 && s.Count > 0 {
			name := first(s.NameRu, s.NameEn, "Сезон "+strconv.Itoa(s.N))
			c.Seasons = append(c.Seasons, Season{s.N, name, s.Count, year(s.AirDate), s.Poster})
		}
	}
	// the people: KinoDB's credits (handleCard)
	var kids []bool
	for _, r := range p.Related {
		c.Related = append(c.Related, Item{ID: r.TMDB, Type: r.Type, Title: r.Title, Original: r.Original, Year: r.Year,
			Poster: r.Poster, Backdrop: r.Backdrop, Rating: r.Rating})
		kids = append(kids, r.Kids != nil && *r.Kids)
	}
	return keptCard{Card: c, GenreIDs: p.GenreIDs, Adult: p.Adult, RuAge: p.RuAge, RelatedKids: kids, Released: p.Date}
}

// first: the first text not empty
func first(s ...string) string {
	for _, v := range s {
		if v != "" {
			return v
		}
	}
	return ""
}

// kidsCard: TMDB's card for a children's profile — by its genres and Russian rating, the related its own
func kidsCard(ctx context.Context, k keptCard) (Card, int, error) {
	if !kidsFit(k.GenreIDs, k.Adult) || k.RuAge > kidsAge(ctx) {
		return Card{}, http.StatusForbidden, errors.New("недоступно в детском профиле")
	}
	c := k.Card
	c.Related = nil
	for i, t := range k.Card.Related {
		if i < len(k.RelatedKids) && k.RelatedKids[i] {
			c.Related = append(c.Related, t)
		}
	}
	return c, 0, nil
}

// withKinoDBPictures: a TMDB list's titles with the pictures their cards show (KinoDB's), so a title looks the same in
// every row and in its card — the card keeps the poster and frame of the row it was opened from, and TMDB's lists
// carry another of TMDB's pictures than KinoDB's card
func withKinoDBPictures(ctx context.Context, items []Item) {
	ids := map[string][]int{}
	for _, it := range items {
		ids[it.Type] = append(ids[it.Type], it.ID)
	}
	kids := kidsOf(ctx)
	for kind, list := range ids {
		pics := kinodb.Pictures(ctx, kind, list, kids)
		if len(pics) == 0 {
			continue
		}
		for i := range items {
			if p, ok := pics[items[i].ID]; ok && items[i].Type == kind {
				items[i].Poster = p.Poster
				if p.Backdrop != "" {
					items[i].Backdrop = p.Backdrop
				}
			}
		}
	}
}

// handleKPCard: /m/ratings/kp/card/{id} — the card of a title the client knows by Kinopoisk's id alone ("kp-…"): the
// master's, its id the client's; one TMDB knows too is the same card as TMDB's id gives
func (m *Module) handleKPCard(w http.ResponseWriter, r *http.Request) {
	kp, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || kp <= 0 {
		http.NotFound(w, r)
		return
	}
	ctx := r.Context()
	p, ok := kinodb.PageKP(ctx, kp)
	if !ok {
		core.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "нет такого фильма"})
		return
	}
	kids := kidsOf(ctx)
	if kids && !p.HasTMDB { // a children's profile: only a card with TMDB's part (its genres, its rating) is judged
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "недоступно в детском профиле"})
		return
	}
	k := pageCard(p.Type, p.TMDB, p)
	k.KP = kpInfo(ctx, p, kids)
	c := k.Card
	if kids {
		var code int
		if c, code, err = kidsCard(ctx, k); err != nil {
			core.WriteJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
	}
	if actors, makers, ok := kinodb.People(ctx, p.Type, p.TMDB, kp, p.IMDb); ok {
		c.withKinoDBPeople(actors, makers)
	}
	// the id the client asked by (Item's id is TMDB's number)
	b, _ := json.Marshal(c)
	var out map[string]any
	json.Unmarshal(b, &out)
	if p.TMDB <= 0 {
		out["id"] = "kp-" + strconv.Itoa(kp)
	}
	core.WriteJSON(w, 200, out)
}

// handleKPSeason: /m/ratings/kp/season/{id}/{n} — a season of a series known by Kinopoisk's id, as handleSeason's
func (m *Module) handleKPSeason(w http.ResponseWriter, r *http.Request) {
	kp, err1 := strconv.Atoi(r.PathValue("id"))
	n, err2 := strconv.Atoi(r.PathValue("n"))
	if err1 != nil || err2 != nil || kp <= 0 || n < 0 {
		http.NotFound(w, r)
		return
	}
	name, list, ok := kinodb.SeasonEpisodes(r.Context(), 0, kp, n)
	if !ok {
		core.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "нет такого сезона"})
		return
	}
	eps := []Episode{}
	for _, e := range list {
		eps = append(eps, Episode{e.N, first(e.NameRu, e.NameEn), first(e.AboutRu, e.AboutEn), e.Still, e.AirDate, e.Runtime, round1(e.Rating)})
	}
	core.WriteJSON(w, 200, map[string]any{"n": n, "name": name, "episodes": eps})
}

// logoPath: a title's logo for the card — TMDB's path, or Kinopoisk's Yandex picture through this server
func logoPath(short string) string {
	if p := kinodb.TMDBPath(short); p != "" {
		return p
	}
	return yaPicture(short, "")
}
