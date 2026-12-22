package web

import (
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

// /apps and /torrserver are their own pages, with the brand and the counters as the client's page has them
func TestAppsPage(t *testing.T) {
	s := newStatic(fstest.MapFS{
		"index.html":      {Data: []byte(testPage)},
		"apps.html":       {Data: []byte("<html><head><title>KinoGo</title></head><body>guide</body></html>")},
		"torrserver.html": {Data: []byte("<html><head><title>KinoGo</title></head><body>guide</body></html>")},
	}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	s.setAnalytics(Analytics{Google: "G-TEST1234"})
	s.setBrand(Brand{Name: "My TV"})
	for _, p := range []string{"/apps", "/apps/", "/torrserver"} {
		body, _ := get(t, s, p, true)
		for _, want := range []string{"guide", "<title>My TV</title>", "G-TEST1234", "KG_BRAND"} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %q: %s", p, want, body)
			}
		}
	}
	if body, _ := get(t, s, "/", false); strings.Contains(body, "guide") {
		t.Errorf("the client's page became the guide")
	}
}

func TestLatest(t *testing.T) {
	rec := httptest.NewRecorder()
	latest("kinogo.apk")(rec, httptest.NewRequest("GET", "/apk", nil))
	if to := rec.Header().Get("Location"); rec.Code != 302 || !strings.HasSuffix(to, "/releases/latest/download/kinogo.apk") {
		t.Fatalf("got %d %q", rec.Code, to)
	}
}
