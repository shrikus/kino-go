package kinodb

import (
	"context"
	"encoding/json"
	"testing"
)

// TestExtrasSync: a title's extras and Kinopoisk's card fields come with it from the master (kino.title_json's form);
// an older ask does not go over a newer one, the same title again changes nothing, the page shows them
func TestExtrasSync(t *testing.T) {
	ctx := context.Background()
	b := testDB(t)
	raw := `{"uid":"k0000000000000ab","kind":"movie","ru":"Бойцовский клуб","year":1999,
"ids":[{"sys":"tmdb:movie","val":"550","prio":100},{"sys":"kp","val":"361","prio":100}],
"card":{"has_kinoapi":true,"type":"movie","tmdb":550,"kinopoisk":361,"title_ru":"Бойцовский клуб","age":"R","kp_age":18,
	"stills":["ya:get-kinopoisk-image/1/a/orig"],"budget":63000000,"budget_cur":"USD","prem_ru":"2000-01-13","year_end":0},
"card_at":100,"extras_at":200,
"awards":[{"name":"Оскар","nomination":"Лучший звук","year":2000,"people":[{"kp":1,"ru":"Кто-то"}]}],
"distributors":[{"name":"Двадцатый Век Фокс СНГ","role":"DVD"}],
"kp_relations":[{"type":"SIMILAR","kp":397667,"title":"Остров проклятых","kind":"movie","tmdb":11324,"poster":"/x.jpg"}],
"kp_staff":[{"kp":2944,"ru":"Дэвид Финчер","job":"DIRECTOR"},{"kp":5,"ru":"Всеволод Кузнецов","job":"VOICE_MALE","role":"Tyler Durden"}]}`
	var x syncTitle
	ok(t, json.Unmarshal([]byte(raw), &x))
	if n, err := b.Import(ctx, []syncTitle{x}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	p, found := func() (TitlePage, bool) {
		m := &Module{db: b}
		current.Store(m)
		defer current.CompareAndSwap(m, nil)
		return Page(ctx, "movie", 550)
	}()
	if !found || p.KPAge != 18 || p.Age != "R" || len(p.Stills) != 1 || p.Budget != 63000000 || p.PremRU != "2000-01-13" {
		t.Fatalf("card: %+v %v", p.Card, found)
	}
	if p.Extras.At != 200 || len(p.Extras.Awards) != 1 || p.Extras.Awards[0].People[0].Ru != "Кто-то" ||
		len(p.Extras.Distributors) != 1 || len(p.Extras.Relations) != 1 || len(p.Extras.Staff) != 2 || p.Extras.Staff[1].Role != "Tyler Durden" {
		t.Fatalf("extras: %+v", p.Extras)
	}
	// the same again: nothing changes
	if n, _ := b.Import(ctx, []syncTitle{x}); n != 0 {
		t.Fatalf("the same title again changed %d", n)
	}
	// an older ask does not go over; a newer one does
	old := x
	old.ExtrasAt, old.Awards = 150, nil
	b.Import(ctx, []syncTitle{old})
	tt := res(t, b, KP(361))
	if e, _ := b.Extras(ctx, tt); e.At != 200 || len(e.Awards) != 1 {
		t.Fatalf("an older ask went over: %+v", e)
	}
	nw := x
	nw.ExtrasAt, nw.Awards = 300, nil
	if n, _ := b.Import(ctx, []syncTitle{nw}); n != 1 {
		t.Fatal("a newer ask not taken")
	}
	if e, _ := b.Extras(ctx, tt); e.At != 300 || len(e.Awards) != 0 {
		t.Fatalf("a newer ask: %+v", e)
	}
}
