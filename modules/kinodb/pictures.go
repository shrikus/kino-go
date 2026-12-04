package kinodb

import (
	"context"
	"strings"
)

// Picture: a title's pictures as its card shows them (Page, the catalog's pageCard)
type Picture struct {
	Poster   string // the list's poster: TMDB's path (Kinopoisk's through the server gives way to the card's TMDB one)
	Backdrop string // the card's backdrop, TMDB's path ("" — none)
}

// Pictures: the card's pictures of titles by TMDB's id, from what is here (the master database is not asked: a list
// is not held up) — a list from TMDB shows the picture the card will, not another of TMDB's (the card opened from a
// row kept the row's: one title, a different poster and frame by the row it was opened from). A title with no card
// here, gone, or of another kind is not in the answer: its card is TMDB's, as the list is. tmdbCard: only titles whose
// card has TMDB's part (a children's profile is shown TMDB's card for the others)
func Pictures(ctx context.Context, kind string, ids []int, tmdbCard bool) map[int]Picture {
	m := current.Load()
	if m == nil || len(ids) == 0 || (kind != "movie" && kind != "tv") {
		return nil
	}
	out := map[int]Picture{}
	for _, id := range ids {
		if _, seen := out[id]; seen || id <= 0 {
			continue
		}
		t, err := m.db.Resolve(ctx, TMDB(kind, id))
		if err != nil || t == 0 {
			continue
		}
		var list, poster, backdrop, k string
		var deleted int64
		var hasTMDB bool
		if m.db.db.QueryRowContext(ctx, `SELECT t.poster, t.kind, t.deleted, c.poster, c.backdrop, c.has_tmdb
			FROM titles t JOIN card c ON c.title = t.id WHERE t.id = ?`, t).Scan(&list, &k, &deleted, &poster, &backdrop, &hasTMDB) != nil {
			continue
		}
		if deleted > 0 || k != kind || (tmdbCard && !hasTMDB) {
			continue
		}
		if strings.HasPrefix(list, "/m/") && TMDBPath(poster) != "" {
			list = TMDBPath(poster) // as Page: Kinopoisk's through the server, TMDB's is the card's
		}
		if list == "" || strings.HasPrefix(list, "/m/") {
			continue // the card would show the row's (the client keeps a TMDB poster over the server's Kinopoisk one)
		}
		out[id] = Picture{Poster: list, Backdrop: TMDBPath(backdrop)}
	}
	return out
}
