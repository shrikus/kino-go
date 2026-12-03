package tmdb

import (
	"context"
	"testing"

	"kino-go/core"
	"kino-go/modules/kinodb"
)

// TestPageCard: a card drawn from KinoDB's page — TMDB's paths, the trailers, the related, what a children's profile
// is judged by
func TestPageCard(t *testing.T) {
	yes := true
	p := kinodb.TitlePage{Card: kinodb.Card{HasTMDB: true, TitleRu: "Дюна", TitleOrig: "Dune", Year: 2021, AboutEn: "Sand",
		Backdrop: "https://image.tmdb.org/t/p/original/b.jpg", Logo: "https://avatars.example/l", TMDBRating: 7.84,
		GenreIDs: []int{878}, RuAge: 12, Date: "2021-09-15"},
		ListPoster: "/p.jpg", Seasons: []kinodb.Season{{N: 1, Count: 8}},
		Trailers: []kinodb.Trailer{{Key: "abc", Lang: "ru"}},
		Related:  []kinodb.Related{{TMDB: 5, Type: "movie", Title: "Дюна 2", Kids: &yes}, {TMDB: 6, Type: "tv", Title: "Пески"}}}
	k := pageCard("tv", 438631, p)
	c := k.Card
	if c.Title != "Дюна" || c.Original != "Dune" || c.Year != "2021" || c.Overview != "Sand" || c.Poster != "/p.jpg" ||
		c.Backdrop != "/b.jpg" || c.Logo != "" || c.Rating != 7.8 || len(c.Trailers) != 1 || len(c.Related) != 2 ||
		c.Related[0].ID != 5 || len(c.Seasons) != 1 || c.Seasons[0].Name != "Сезон 1" {
		t.Fatalf("card: %+v", c)
	}
	if k.RuAge != 12 || len(k.GenreIDs) != 1 || len(k.RelatedKids) != 2 || !k.RelatedKids[0] || k.RelatedKids[1] || k.Released != "2021-09-15" {
		t.Fatalf("kept: %+v", k)
	}
}

// TestKidsCard: a kept card for a children's profile — judged by its genres and Russian rating, its related only the
// children's ones
func TestKidsCard(t *testing.T) {
	kid := core.WithViewer(context.Background(), core.Viewer{Name: "kid", Kids: true, Age: 6})
	k := keptCard{Card: Card{Item: Item{ID: 1, Type: "movie"}, Related: []Item{{ID: 2}, {ID: 3}, {ID: 4}}},
		GenreIDs: []int{genreAnim}, RuAge: 6, RelatedKids: []bool{true, false}}
	c, _, err := kidsCard(kid, k)
	if err != nil || len(c.Related) != 1 || c.Related[0].ID != 2 || len(k.Related) != 3 {
		t.Fatalf("%v %+v", err, c.Related)
	}
	k.RuAge = 12
	if _, code, err := kidsCard(kid, k); err == nil || code != 403 {
		t.Fatal("a 12+ film for a 6 years' profile")
	}
	k.RuAge, k.GenreIDs = -1, []int{27}
	if _, _, err := kidsCard(kid, k); err == nil {
		t.Fatal("a horror film for a children's profile")
	}
}

// TestKinoDBPeople: KinoDB's actors and directors replace TMDB's, TMDB's writers and creators stay (the aggregator
// lists no writers)
func TestKinoDBPeople(t *testing.T) {
	kept := Card{Cast: []string{"Tim Robbins"}, Directors: []string{"Frank Darabont"},
		Actors: []Actor{{ID: 1, Name: "Tim Robbins"}},
		Makers: []Actor{{ID: 2, Name: "Frank Darabont", Role: "director"}, {ID: 2, Name: "Frank Darabont", Role: "writer"}, {ID: 3, Name: "Stephen King", Role: "writer"}}}

	c := kept
	c.withKinoDBPeople([]kinodb.Person{{TMDB: 1, Name: "Тим Роббинс", Role: "Энди"}}, []kinodb.Person{{TMDB: 2, Name: "Фрэнк Дарабонт", Role: "director"}})
	roles := ""
	for _, p := range c.Makers {
		roles += p.Name + ":" + p.Role + " "
	}
	if roles != "Фрэнк Дарабонт:director Frank Darabont:writer Stephen King:writer " {
		t.Fatalf("makers: %s", roles)
	}
	if len(c.Directors) != 1 || c.Directors[0] != "Фрэнк Дарабонт" || len(c.Actors) != 1 || c.Actors[0].Name != "Тим Роббинс" {
		t.Fatalf("card: %+v", c)
	}

	// KinoDB with writers of its own: TMDB's give way (its director stays)
	c = kept
	c.withKinoDBPeople(nil, []kinodb.Person{{TMDB: 3, Name: "Стивен Кинг", Role: "writer"}})
	if len(c.Makers) != 2 || c.Makers[0].Name != "Стивен Кинг" || c.Makers[1].Role != "director" {
		t.Fatalf("makers: %+v", c.Makers)
	}
}
