package kinodb

import (
	"context"
	"testing"
)

// TestWorks: a person's titles from the credits — by TMDB's id, the Russian role first, a merged or deleted title out
func TestWorks(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 550))
	y := lnk(t, d, "kinoapi", prioKinoAPI, "tv", TMDB("tv", 1399))
	z := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 807))
	d.db.Exec(`UPDATE titles SET ru = 'Бойцовский клуб', year = 1999, votes = 900 WHERE id = ?`, x)
	d.db.Exec(`UPDATE titles SET ru = 'Сериал', votes = 100 WHERE id = ?`, y)
	pitt := Credit{TMDB: 287, Ru: "Брэд Питт", En: "Brad Pitt", Photo: "/p.jpg", Job: "actor", RoleRu: "Тайлер Дёрден", RoleEn: "Tyler Durden"}
	d.PutCredits(ctx, x, []Credit{pitt}, 100)
	d.PutCredits(ctx, y, []Credit{{TMDB: 287, Job: "Director"}, {TMDB: 287, Job: "actor", RoleEn: "Himself"}}, 100)
	d.PutCredits(ctx, z, []Credit{pitt}, 100)
	d.db.Exec(`UPDATE titles SET deleted = 1 WHERE id = ?`, z)

	card, works, ok := d.Works(ctx, 287)
	if !ok || card.Name != "Брэд Питт" || card.Photo != "/p.jpg" {
		t.Fatalf("card: %+v %v", card, ok)
	}
	if len(works) != 3 {
		t.Fatalf("works: %+v", works)
	}
	if w := works[0]; w.TMDB != 550 || w.Kind != "movie" || w.Ru != "Бойцовский клуб" || w.Year != 1999 || w.Job != "actor" || w.Role != "Тайлер Дёрден" {
		t.Fatalf("first: %+v", w)
	}
	jobs := map[string]string{}
	for _, w := range works[1:] {
		if w.TMDB != 1399 || w.Kind != "tv" {
			t.Fatalf("tv: %+v", w)
		}
		jobs[w.Job] = w.Role
	}
	if r, ok := jobs["actor"]; !ok || r != "Himself" {
		t.Fatalf("an English role when no Russian: %+v", jobs)
	}
	if _, ok := jobs["director"]; !ok {
		t.Fatalf("director: %+v", jobs)
	}
	if _, _, ok := d.Works(ctx, 1); ok {
		t.Fatal("an unknown person found")
	}
}
