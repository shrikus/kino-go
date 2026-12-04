package kinodb

import (
	"context"
	"testing"
)

func TestPictures(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	m := &Module{db: d}
	current.Store(m)
	defer current.Store(nil)

	// a film whose list picture is Kinopoisk's through the server: the card's TMDB poster in its place
	film := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 603))
	ok(t, d.Names(ctx, film, "Матрица", "The Matrix", "The Matrix", 1999, 100, 1))
	putTest(t, d, film, `{"has_kinoapi":true,"has_tmdb":true,"type":"movie","tmdb":603,"poster":"/p.jpg","backdrop":"/b.jpg"}`, 1, 1)
	ok(t, d.Look(ctx, film, "/m/ratings/kp/poster/301", 8.5))
	// a series with its own list picture and no TMDB part
	series := lnk(t, d, "kinoapi", prioKinoAPI, "tv", TMDB("tv", 1668))
	ok(t, d.Names(ctx, series, "Друзья", "Friends", "Friends", 1994, 100, 1))
	putTest(t, d, series, `{"has_kinoapi":true,"type":"tv","poster":"/s.jpg"}`, 1, 0)
	ok(t, d.Look(ctx, series, "/list.jpg", 8.8))

	got := Pictures(ctx, "movie", []int{603, 604}, false)
	if len(got) != 1 || got[603] != (Picture{Poster: "/p.jpg", Backdrop: "/b.jpg"}) {
		t.Fatalf("films: %+v", got)
	}
	if got := Pictures(ctx, "tv", []int{1668, 603}, false); len(got) != 1 || got[1668] != (Picture{Poster: "/list.jpg"}) {
		t.Fatalf("series: %+v", got)
	}
	if got := Pictures(ctx, "tv", []int{1668}, true); len(got) != 0 {
		t.Fatalf("a children's profile, no TMDB part: %+v", got)
	}
}
