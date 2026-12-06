package tmdb

import (
	"context"
	"testing"

	"kino-go/modules/kinodb"
)

// TestKPInfo: Kinopoisk's part of a card — the frames through this server in two sizes, the age from Kinopoisk's
// (else the Russian rating's), the relations by TMDB's id or Kinopoisk's; a children's profile: no people, the
// relations judged fit only
func TestKPInfo(t *testing.T) {
	if got := yaPicture("ya:get-kinopoisk-image/1/a/orig", "300x"); got != "/m/kp/ya/get-kinopoisk-image/1/a/300x" {
		t.Fatal(got)
	}
	if yaPicture("ya:images/x.jpg", "") != "" || yaPicture("/abc.jpg", "") != "" {
		t.Fatal("not Yandex's picture service")
	}
	var p kinodb.TitlePage
	p.RuAge, p.Age = 16, "R"
	p.Stills = []string{"ya:get-kinopoisk-image/1/a/orig"}
	p.Extras.Relations = []kinodb.KPRelation{
		{Type: "SEQUEL", KP: 1, Kind: "movie", TMDB: 10, Title: "Вторая", Poster: "/p.jpg", GenreIDs: []int{16}},
		{Type: "SIMILAR", KP: 2, Title: "Только КП"},
		{Type: "SIMILAR", KP: 3, Kind: "movie", TMDB: 30, Title: "Ужасы", GenreIDs: []int{27}},
	}
	p.Extras.Staff = []kinodb.KPPerson{{KP: 5, Ru: "Актёр", Job: "VOICE_MALE", Role: "Тайлер"}}
	k := kpInfo(context.Background(), p, false)
	if k == nil || k.Age != 16 || k.MPAA != "R" || len(k.Stills) != 1 || k.Stills[0].Big != "/m/kp/ya/get-kinopoisk-image/1/a/orig" {
		t.Fatalf("%+v", k)
	}
	if len(k.Relations) != 3 || k.Relations[0].ID != 10 || k.Relations[1].ID != "kp-2" || k.Relations[1].Poster != "/m/ratings/kp/poster/2" {
		t.Fatalf("relations: %+v", k.Relations)
	}
	if len(k.Staff) != 1 || k.Staff[0].ID != "kp-5" {
		t.Fatalf("staff: %+v", k.Staff)
	}
	kids := kpInfo(context.Background(), p, true)
	if len(kids.Staff) != 0 || len(kids.Relations) != 1 || kids.Relations[0].ID != 10 {
		t.Fatalf("kids: %+v", kids)
	}
	if kpInfo(context.Background(), kinodb.TitlePage{}, false) != nil {
		t.Fatal("nothing known: none")
	}
}
