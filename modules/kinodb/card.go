package kinodb

import (
	"context"
	"strings"
	"time"
)

// TitlePage: what a title's page shows from KinoDB — its card, its list's picture, a series' seasons (KinoDB's own,
// without episodes); the catalog's card is drawn from it at once, with no call to TMDB
type TitlePage struct {
	Card
	ListPoster string // the list's picture: TMDB's path, or Kinopoisk's through the server ("/m/…")
	Trailers   []Trailer
	Related    []Related
	Seasons    []Season // a series'
	Extras     Extras   // awards, distributors, Kinopoisk's relations and people (At 0 — none yet)
}

// Page: a title by TMDB's id from KinoDB; false — not here, gone, no card, or a series whose seasons are not known
// (the catalog's own source then)
func Page(ctx context.Context, kind string, tmdb int) (TitlePage, bool) {
	m := current.Load()
	if m == nil || tmdb <= 0 || (kind != "movie" && kind != "tv") {
		return TitlePage{}, false
	}
	t, err := m.resolve(ctx, TMDB(kind, tmdb))
	if err != nil || t == 0 {
		return TitlePage{}, false
	}
	x, err := m.db.Title(ctx, t)
	if err != nil || x.Deleted > 0 || x.Kind != kind {
		return TitlePage{}, false
	}
	c, ok, err := m.db.Card(ctx, t)
	if err != nil || !ok {
		return TitlePage{}, false
	}
	p := TitlePage{Card: c}
	if p.Trailers, err = m.db.Trailers(ctx, t); err != nil {
		return TitlePage{}, false
	}
	if p.Related, err = m.db.Related(ctx, t); err != nil {
		return TitlePage{}, false
	}
	if p.Extras, err = m.db.Extras(ctx, t); err != nil {
		return TitlePage{}, false
	}
	m.db.db.QueryRowContext(ctx, `SELECT poster FROM titles WHERE id = ?`, t).Scan(&p.ListPoster)
	if strings.HasPrefix(p.ListPoster, "/m/") && TMDBPath(c.Poster) != "" {
		p.ListPoster = TMDBPath(c.Poster) // Kinopoisk's through the server: TMDB's is the card's
	}
	if kind == "tv" {
		list, sat, err := m.db.Seasons(ctx, t, false)
		if err == nil && sat == 0 && ask(ctx, 4*time.Second, func(ctx context.Context, s Source) error { return s.Seasons(ctx, t) }) {
			list, _, err = m.db.Seasons(ctx, t, false) // not here yet: asked now (a few seconds at most), kept
		}
		if err != nil || len(list) == 0 {
			return TitlePage{}, false
		}
		p.Seasons = list
	}
	return p, true
}
