package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

const testPage = "<!doctype html><html><HEAD><title>KinoGo</title></HEAD><body><div id=app></div></body></html>"

func testStatic() *static {
	fsys := fstest.MapFS{
		"index.html":         {Data: []byte(testPage)},
		"assets/app-1a2b.js": {Data: []byte("console.log('</head>')")},
	}
	return newStatic(fsys, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func get(t *testing.T, s *static, path string, gz bool) (body, etag string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if gz {
		req.Header.Set("Accept-Encoding", "gzip")
	}
	rec := httptest.NewRecorder()
	s.ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%s: status %d", path, rec.Code)
	}
	b := rec.Body.Bytes()
	if rec.Header().Get("Content-Encoding") == "gzip" {
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		b, _ = io.ReadAll(zr)
	}
	return string(b), rec.Header().Get("ETag")
}

func TestNormalize(t *testing.T) {
	a, err := Analytics{Google: " g-abc123def ", Yandex: " 12345678 "}.normalize()
	if err != nil || a.Google != "G-ABC123DEF" || a.Yandex != "12345678" {
		t.Fatalf("got %+v, %v", a, err)
	}
	for _, bad := range []Analytics{{Google: "UA-1234-1"}, {Google: "G-<x>"}, {Yandex: "12a"}, {Yandex: "1);alert(1"},
		{HeadHTML: strings.Repeat("x", maxHeadHTML+1)}} {
		if _, err := bad.normalize(); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}

func TestSnippet(t *testing.T) {
	if s := (Analytics{}).snippet(); s != "" {
		t.Fatalf("empty settings give %q", s)
	}
	s := Analytics{Google: "G-TEST1234", Yandex: "987654", HeadHTML: "<meta name=x>"}.snippet()
	for _, want := range []string{"gtag/js?id=G-TEST1234", "gtag('config','G-TEST1234',{page_location:", "mc.yandex.ru/metrika/tag.js",
		`ym(987654,"init"`, "<meta name=x>"} {
		if !strings.Contains(s, want) {
			t.Errorf("snippet lacks %q", want)
		}
	}
	if strings.Contains(s, "webvisor") {
		t.Errorf("webvisor is on without being asked: %q", s)
	}
	// the one-time pairing code leaves the address before any counter reads it
	if !strings.HasPrefix(s, scrub) || strings.Index(s, "KG_PAIR") > strings.Index(s, "gtag/js") {
		t.Errorf("no scrub ahead of the counters: %q", s)
	}
	if s := (Analytics{HeadHTML: "<meta name=x>"}).snippet(); !strings.HasPrefix(s, scrub) {
		t.Errorf("own code without the scrub ahead: %q", s)
	}
	if s := (Analytics{Yandex: "987654", Webvisor: true}).snippet(); !strings.Contains(s, ",webvisor:true}") {
		t.Errorf("webvisor asked but not in %q", s)
	}
	if s := (Analytics{Webvisor: true}).snippet(); s != "" {
		t.Errorf("webvisor alone, no counter, gives %q", s)
	}
}

func TestInject(t *testing.T) {
	got := string(inject([]byte(testPage), "<X>"))
	if !strings.Contains(got, "<title>KinoGo</title><X></HEAD>") {
		t.Fatalf("got %s", got)
	}
	if got := string(inject([]byte("<p>no head</p>"), "<X>")); got != "<p>no head</p>" {
		t.Fatalf("a page without </head> changed: %s", got)
	}
}

func TestServeWithAnalytics(t *testing.T) {
	s := testStatic()
	plain, etag0 := get(t, s, "/", false)
	if plain != testPage {
		t.Fatalf("no analytics: the page changed: %s", plain)
	}

	s.setAnalytics(Analytics{Google: "G-TEST1234"})
	for _, gz := range []bool{false, true} {
		body, etag := get(t, s, "/some/screen", gz)
		if !strings.Contains(body, "gtag('config','G-TEST1234',{page_location:location.origin+location.pathname+location.search});</script></HEAD>") {
			t.Fatalf("gzip %v: no snippet before </head>: %s", gz, body)
		}
		if etag == etag0 || etag == "" {
			t.Fatalf("gzip %v: the ETag did not change: %s", gz, etag)
		}
	}
	_, etag1 := get(t, s, "/", false)

	s.setAnalytics(Analytics{Yandex: "987654"})
	body, etag2 := get(t, s, "/", false)
	if strings.Contains(body, "gtag") || !strings.Contains(body, "ym(987654") || etag2 == etag1 {
		t.Fatalf("a changed setting is not served: etag %s / %s, %s", etag1, etag2, body)
	}

	js, _ := get(t, s, "/assets/app-1a2b.js", true)
	if js != "console.log('</head>')" {
		t.Fatalf("an asset changed: %s", js)
	}

	s.setAnalytics(Analytics{})
	if body, etag := get(t, s, "/", false); body != testPage || etag != etag0 {
		t.Fatalf("cleared: the page is not the original: %s %s", etag, body)
	}
}

// a letter whose lower case has another length (a server named with one) does not move the snippet
func TestInjectPlace(t *testing.T) {
	page := "<html><head><title>KİNO ȺȺȺ</title></HEAD><body></body></html>"
	if got, want := string(inject([]byte(page), "<X>")), strings.Replace(page, "</HEAD>", "<X></HEAD>", 1); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestNosniff(t *testing.T) {
	s := testStatic()
	for _, p := range []string{"/", "/assets/app-1a2b.js", "/api/none", "/none.png"} {
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, p, nil))
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: no nosniff", p)
		}
		if p == "/assets/app-1a2b.js" && !strings.Contains(rec.Header().Get("Content-Type"), "javascript") {
			t.Errorf("a script served as %q", rec.Header().Get("Content-Type"))
		}
	}
}
