package tmdb

import "testing"

// the card's logo: a TMDB path as it is, Kinopoisk's Yandex picture through the server, else none
func TestLogoPath(t *testing.T) {
	for in, want := range map[string]string{
		"/l.png":                       "/l.png",
		"ya:get-ott/1/2a00/orig":       "/m/kp/ya/get-ott/1/2a00/orig",
		"":                             "",
		"https://example.com/logo.png": "",
	} {
		if got := logoPath(in); got != want {
			t.Errorf("logoPath(%q) = %q, want %q", in, got, want)
		}
	}
}
