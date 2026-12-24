package tmdb

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPictureWays: TMDB first; when it failed, the mirrors first and TMDB last; a failed mirror after the others
func TestPictureWays(t *testing.T) {
	t.Cleanup(func() { imgWays.directDown, imgWays.down = time.Time{}, nil })
	u := imgBase + "w342/a.jpg"
	w := pictureWays(u)
	if len(w) != len(imgMirrors)+1 || w[0] != u {
		t.Fatalf("ways: %v", w)
	}
	pictureNoted(u, u, false)
	w = pictureWays(u)
	if w[0] == u || w[len(w)-1] != u {
		t.Fatalf("TMDB down: %v", w)
	}
	bad := imgMirrors[0] + "w342/a.jpg"
	pictureNoted(u, bad, false)
	if w = pictureWays(u); w[len(w)-2] != bad {
		t.Fatalf("a mirror down: %v", w)
	}
	pictureNoted(u, u, true)
	if w = pictureWays(u); w[0] != u {
		t.Fatalf("TMDB back: %v", w)
	}
	for _, x := range pictureWays(u)[1:] {
		if !strings.HasSuffix(x, "/w342/a.jpg") {
			t.Fatalf("a mirror's address: %s", x)
		}
	}
}

func TestKPPictureHost(t *testing.T) {
	for u, ok := range map[string]bool{
		"https://avatars.mds.yandex.net/get-ott/1/2/1280x720":                  true,
		"https://kinopoiskapiunofficial.tech/images/posters/kp/1.jpg":          true,
		"https://cdnrrviubnyuntopbez5.svc.cdn.yandex.net/get-ott/1/2/1280x720": true,
		"https://kinopoiskapiunofficial.tech/api/v2.2/films/1":                 false,
		"https://avatars.mds.yandex.net:8443/x":                                false,
		"http://avatars.mds.yandex.net/x":                                      false,
		"https://127.0.0.1/x":                                                  false,
		"https://avatars.mds.yandex.net.evil.example/x":                        false,
	} {
		if kpPictureHost(u) != ok {
			t.Errorf("%s: %v", u, !ok)
		}
	}
}

// TestFetchKP: a source that refuses or fails is passed by, a missing picture is an answer; and only that is kept for long
func TestFetchKP(t *testing.T) {
	asked := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		switch r.URL.Path {
		case "/good":
			w.Write([]byte("\x89PNG\r\n\x1a\n"))
		case "/busy":
			w.WriteHeader(http.StatusTooManyRequests)
		case "/page":
			w.Write([]byte("<html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	m := &Module{hc: srv.Client()}
	for _, bad := range []string{"/busy", "/page"} {
		if data, err := m.fetchKP(context.Background(), []string{srv.URL + bad, srv.URL + "/good"}); err != nil || len(data) == 0 {
			t.Errorf("%s, then a good one: %v", bad, err)
		}
	}
	asked = 0
	_, err := m.fetchKP(context.Background(), []string{srv.URL + "/none", srv.URL + "/good"})
	if err == nil || asked != 1 || pictureNegative(err) != 0 {
		t.Errorf("a missing one: %v, asked %d", err, asked)
	}
	_, err = m.fetchKP(context.Background(), []string{srv.URL + "/busy"})
	if err == nil || pictureNegative(err) != 20*time.Second || pictureNegative(errors.New("no connection")) != 20*time.Second {
		t.Errorf("a refusal: %v", err)
	}
}
