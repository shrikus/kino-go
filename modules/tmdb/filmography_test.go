package tmdb

import (
	"testing"

	"kino-go/modules/kinodb"
)

// TestFilmographyKinoDB: KinoDB's acting first with its Russian character and rating, TMDB's episodes added to it, a
// title KinoDB lacks taken from TMDB, a role KinoDB has none of (a writer) from TMDB alone
func TestFilmographyKinoDB(t *testing.T) {
	var d personDetails
	d.Department = "Acting"
	show := tmdbItem{ID: 1399, Name: "Game of Thrones", FirstAirDate: "2011-04-17", PosterPath: "/got.jpg"}
	film := tmdbItem{ID: 550, Title: "Fight Club", ReleaseDate: "1999-10-15", PosterPath: "/fc.jpg"}
	d.TV.Cast = append(d.TV.Cast, struct {
		tmdbItem
		Character string `json:"character"`
		Episodes  int    `json:"episode_count"`
	}{show, "Jon Snow", 62})
	d.Movies.Cast = append(d.Movies.Cast, struct {
		tmdbItem
		Character string `json:"character"`
		Episodes  int    `json:"episode_count"`
	}{film, "Tyler", 0})
	d.Movies.Crew = append(d.Movies.Crew, struct {
		tmdbItem
		Job string `json:"job"`
	}{film, "Screenplay"})
	kdb := []kinodb.Work{{Kind: "tv", TMDB: 1399, Ru: "Игра престолов", Orig: "Game of Thrones", Year: 2011, Poster: "/got.jpg", Rating: 9.04, Job: "actor", Role: "Джон Сноу"}}
	rows := filmography(d, kdb)
	if len(rows) != 2 || rows[0].ID != "acting" || rows[1].ID != "writer" {
		t.Fatalf("roles: %+v", rows)
	}
	acting := rows[0].Items
	if len(acting) != 2 || acting[0].ID != 1399 || acting[0].Title != "Игра престолов" || acting[0].Role != "Джон Сноу · 62 эп." || acting[0].Rating != 9 {
		t.Fatalf("acting: %+v", acting)
	}
	if acting[1].ID != 550 || acting[1].Role != "Tyler" {
		t.Fatalf("TMDB's own: %+v", acting[1])
	}
	if w := rows[1].Items; len(w) != 1 || w[0].Role != "Сценарий" {
		t.Fatalf("writer: %+v", w)
	}
}
