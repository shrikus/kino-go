package kinodb

import (
	"encoding/json"
	"testing"
)

// the card's logo: the TMDB logo kinoapi keeps when there is one, else Kinopoisk's
func TestCardLogo(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{`{"logo":"https://avatars.mds.yandex.net/get-ott/1/2/orig","tmdbLogo":"https://image.tmdb.org/t/p/original/l.png"}`, "/l.png"},
		{`{"logo":"https://avatars.mds.yandex.net/get-ott/1/2/orig"}`, "ya:get-ott/1/2/orig"},
		{`{"tmdbLogo":"https://image.tmdb.org/t/p/original/l.png"}`, "/l.png"},
		{`{}`, ""},
	} {
		var x apiTitle
		if err := json.Unmarshal([]byte(`{"type":"movie","id":{"tmdb":1},"images":`+c.in+`}`), &x); err != nil {
			t.Fatal(err)
		}
		if got := x.card().Logo; got != c.want {
			t.Errorf("%s: logo %q, want %q", c.in, got, c.want)
		}
	}
}
