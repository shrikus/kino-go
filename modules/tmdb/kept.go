package tmdb

// A title's card is drawn from KinoDB: the master database's card of it (names, plot, genres, pictures, TMDB's
// rating, what a children's profile is judged by), its trailers and related, with KinoDB's seasons and people. TMDB
// (through kino-db) is asked for a title KinoDB has none of, and for one whose card came without TMDB's part
// (the client's ?src=tmdb).

import (
	"context"
	"errors"
	"net/http"
	"strconv"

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
		Logo: kinodb.TMDBPath(p.Logo)}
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
