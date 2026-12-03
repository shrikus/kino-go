package kinodb

import (
	"context"
	"testing"
)

func TestPage(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	m := &Module{db: d}
	current.Store(m)
	defer current.Store(nil)

	film := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 603), IMDb("tt0133093"))
	ok(t, d.Names(ctx, film, "Матрица", "The Matrix", "The Matrix", 1999, 100, 1))
	putTest(t, d, film, `{"has_kinoapi":true,"has_tmdb":true,"type":"movie","tmdb":603,"title_ru":"Матрица",
"about_ru":"Жизнь Томаса Андерсона","status":"Released","poster":"/p.jpg"}`, 1, 1)
	ok(t, d.Look(ctx, film, "/m/ratings/kp/poster/301", 8.5))
	p, found := Page(ctx, "movie", 603)
	if !found || p.TitleRu != "Матрица" || p.AboutRu != "Жизнь Томаса Андерсона" || p.ListPoster != "/p.jpg" || !p.HasTMDB {
		t.Fatalf("film: %v %+v", found, p)
	}
	if _, found := Page(ctx, "tv", 603); found {
		t.Fatal("another kind's id")
	}
	if _, found := Page(ctx, "movie", 604); found {
		t.Fatal("a title not here")
	}

	// a series: its seasons from KinoDB, none known — TMDB's card
	series := lnk(t, d, "kinoapi", prioKinoAPI, "tv", TMDB("tv", 1668))
	putTest(t, d, series, `{"has_kinoapi":true,"type":"tv","status":"Ended"}`, 1, 0)
	if _, found := Page(ctx, "tv", 1668); found {
		t.Fatal("a series with no seasons")
	}
	if _, err := d.PutSeasons(ctx, series, []Season{{N: 1, NameRu: "Сезон 1", Count: 24, AirDate: "1994-09-22"}}, 1); err != nil {
		t.Fatal(err)
	}
	if p, found := Page(ctx, "tv", 1668); !found || len(p.Seasons) != 1 || p.Seasons[0].Count != 24 || p.HasTMDB {
		t.Fatalf("series: %v %+v", found, p)
	}
}
