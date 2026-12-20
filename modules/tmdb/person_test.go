package tmdb

import (
	"testing"

	"kino-go/modules/kinodb"
)

func TestPersonName(t *testing.T) {
	for _, c := range []struct {
		tmdb       string
		card       kinodb.PersonCard
		name, orig string
	}{
		{"Al Pacino", kinodb.PersonCard{Name: "Аль Пачино", En: "Al Pacino"}, "Аль Пачино", "Al Pacino"},
		{"Аль Пачино", kinodb.PersonCard{Name: "Аль Пачино", En: "Al Pacino"}, "Аль Пачино", "Al Pacino"},
		{"Al Pacino", kinodb.PersonCard{Name: "Al Pacino", En: "Al Pacino"}, "Al Pacino", ""},
		{"Al Pacino", kinodb.PersonCard{}, "Al Pacino", ""},
		{"", kinodb.PersonCard{Name: "Аль Пачино", En: "Al Pacino"}, "Аль Пачино", "Al Pacino"},
		{"Аль Пачино", kinodb.PersonCard{}, "Аль Пачино", ""},
	} {
		if n, o := personName(c.tmdb, c.card); n != c.name || o != c.orig {
			t.Errorf("personName(%q, %+v) = %q, %q; want %q, %q", c.tmdb, c.card, n, o, c.name, c.orig)
		}
	}
}
