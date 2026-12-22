package adult

import (
	"net/url"
	"testing"

	"kino-go/modules/trackers"
)

func TestFilterOf(t *testing.T) {
	for _, c := range []struct {
		q    string
		want filter
		ok   bool
	}{
		{"", filter{}, true},
		{"cat=1823&tag=Blond+Hair", filter{"1823", "Blond Hair"}, true},
		{"cat=1823,1", filter{"1823,1", ""}, false},
		{"cat=x", filter{"x", ""}, false},
	} {
		q, _ := url.ParseQuery(c.q)
		if f, ok := filterOf(q); f != c.want || ok != c.ok {
			t.Errorf("%q: %v %v", c.q, f, ok)
		}
	}
}

func TestCatTitle(t *testing.T) {
	for id, want := range map[string]string{"1859": "Гэнг-бэнг", "1726": "MetArt & MetModels", "0": ""} {
		if got := trackers.CatTitle(tracker, id); got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
}
