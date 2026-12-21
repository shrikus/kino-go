package web

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"kino-go/core"
)

const brandTestPage = `<!doctype html><html><head><title>KinoGo</title>
<link rel="icon" type="image/png" href="/favicon.png" />
<link rel="apple-touch-icon" href="/icon-192.png" />
<link rel="manifest" href="/manifest.webmanifest" />
<meta name="apple-mobile-web-app-title" content="KinoGo" />
<meta property="og:site_name" content="KinoGo" />
<meta property="og:title" content="KinoGo" />
<meta property="og:image" content="/icon-512.png" />
</head><body><div id=app></div></body></html>`

const testManifest = `{"name": "KinoGo", "short_name": "KinoGo", "start_url": "/",
 "icons": [{"src": "/icon-192.png", "sizes": "192x192", "type": "image/png"}]}`

func brandStatic() *static {
	fsys := fstest.MapFS{
		"index.html":           {Data: []byte(brandTestPage)},
		"manifest.webmanifest": {Data: []byte(testManifest)},
	}
	return newStatic(fsys, slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func testPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{255, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestNormalizeName(t *testing.T) {
	for in, want := range map[string]string{"  KinoM \n": "KinoM", "KinoGo": "", "": "", "Кино  на   диване": "Кино на диване"} {
		if got, err := normalizeName(in); err != nil || got != want {
			t.Errorf("%q: got %q, %v", in, got, err)
		}
	}
	if _, err := normalizeName(strings.Repeat("я", 33)); err == nil {
		t.Error("a 33-letter name is taken")
	}
	if got, err := normalizeName(strings.Repeat("я", 32)); err != nil || got == "" {
		t.Errorf("a 32-letter name: %q, %v", got, err)
	}
}

func TestCheckLogo(t *testing.T) {
	if typ, err := checkLogo(testPNG(t)); err != nil || typ != "image/png" {
		t.Fatalf("png: %q, %v", typ, err)
	}
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)
	for name, b := range map[string][]byte{"svg": svg, "html": []byte("<html><script>x</script>"), "empty": nil,
		"big": append(testPNG(t), make([]byte, maxLogo)...)} {
		if _, err := checkLogo(b); err == nil {
			t.Errorf("%s is taken as a logo", name)
		}
	}
}

func TestBrandPage(t *testing.T) {
	if got := brandPage([]byte(brandTestPage), Brand{}); string(got) != brandTestPage {
		t.Fatalf("no brand changed the page: %s", got)
	}
	b := Brand{Name: `Kino<M> & "co"`}.withLogo(testPNG(t), "image/png")
	got := string(brandPage([]byte(brandTestPage), b))
	for _, want := range []string{
		"<title>Kino&lt;M&gt; &amp; &#34;co&#34;</title>",
		`content="Kino&lt;M&gt; &amp; &#34;co&#34;"`,
		`<link rel="icon" type="image/png" href="/brand/logo?v=` + b.Version + `" />`,
		`<link rel="apple-touch-icon" type="image/png" href="/brand/logo?v=` + b.Version + `" />`,
		`<link rel="manifest" href="/manifest.webmanifest" />`,
		`<meta property="og:site_name" content="Kino&lt;M&gt; &amp; &#34;co&#34;" />`,
		`<meta property="og:title" content="Kino&lt;M&gt; &amp; &#34;co&#34;" />`,
		`<meta property="og:image" content="/brand/logo?v=` + b.Version + `" />`,
		"window.KG_BRAND=" + kgBrand(t, b) + "</script></head>",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("page lacks %s\n%s", want, got)
		}
	}
	if strings.Contains(got, "favicon.png") || strings.Contains(got, "icon-192.png") || strings.Contains(got, "icon-512.png") {
		t.Errorf("the built-in icons stayed: %s", got)
	}
	// a name only: the built-in icons stay
	got = string(brandPage([]byte(brandTestPage), Brand{Name: "KinoM"}))
	if !strings.Contains(got, `href="/favicon.png"`) || !strings.Contains(got, `"logo":""`) || !strings.Contains(got, "<title>KinoM</title>") ||
		!strings.Contains(got, `<meta property="og:title" content="KinoM" />`) || !strings.Contains(got, `content="/icon-512.png"`) {
		t.Errorf("name only: %s", got)
	}
	// a «$» is the name's own: no regexp group reference expanded
	got = string(brandPage([]byte(brandTestPage), Brand{Name: "Кино $1 за $5"}))
	if !strings.Contains(got, "<title>Кино $1 за $5</title>") || !strings.Contains(got, `content="Кино $1 за $5"`) {
		t.Errorf("dollars: %s", got)
	}
}

// kgBrand: window.KG_BRAND's value as the server writes it
func kgBrand(t *testing.T, b Brand) string {
	t.Helper()
	js, err := json.Marshal(b.public())
	if err != nil || bytes.ContainsAny(js, "<>&") {
		t.Fatalf("KG_BRAND %s, %v: not safe inside <script>", js, err)
	}
	return string(js)
}

func TestServedVariants(t *testing.T) {
	s := brandStatic()
	plain, etag0 := get(t, s, "/", true)
	if plain != brandTestPage {
		t.Fatalf("unbranded page changed: %s", plain)
	}
	s.setBrand(Brand{Name: "KinoM"}.withLogo(testPNG(t), "image/png"))
	page, etag1 := get(t, s, "/movie/1", true)
	if !strings.Contains(page, "<title>KinoM</title>") || etag1 == etag0 {
		t.Fatalf("branded page: etag %s→%s\n%s", etag0, etag1, page)
	}
	man, _ := get(t, s, "/manifest.webmanifest", false)
	var m struct {
		Name      string `json:"name"`
		ShortName string `json:"short_name"`
		Icons     []struct{ Src, Type string }
	}
	if err := json.Unmarshal([]byte(man), &m); err != nil {
		t.Fatalf("manifest: %v\n%s", err, man)
	}
	if m.Name != "KinoM" || m.ShortName != "KinoM" || len(m.Icons) != 1 ||
		!strings.HasPrefix(m.Icons[0].Src, "/brand/logo?v=") || m.Icons[0].Type != "image/png" {
		t.Errorf("manifest: %s", man)
	}
	// with analytics as well: both, and a reset gives the page back
	s.setAnalytics(Analytics{Yandex: "987654"})
	page, _ = get(t, s, "/", false)
	if !strings.Contains(page, `ym(987654`) || !strings.Contains(page, "<title>KinoM</title>") {
		t.Errorf("analytics and brand: %s", page)
	}
	s.setAnalytics(Analytics{})
	s.setBrand(Brand{})
	if page, etag := get(t, s, "/", true); page != brandTestPage || etag != etag0 {
		t.Errorf("reset: etag %s (was %s)\n%s", etag, etag0, page)
	}
}

// testModule: the web module over a fresh store, its routes behind a stand-in for the auth (who: "" — nobody)
func testModule(t *testing.T) *Module {
	t.Helper()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := &Module{store: core.NewStore(db, t.TempDir(), "web"), log: slog.New(slog.NewTextHandler(io.Discard, nil)), static: brandStatic()}
	m.static.setBrand(m.brand(t.Context()))
	return m
}

func call(t *testing.T, h http.HandlerFunc, method, path, who string, body any) (int, map[string]string) {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req := httptest.NewRequest(method, path, rd)
	if who != "" {
		req = req.WithContext(core.WithViewer(req.Context(), core.Viewer{Name: who, Admin: who == "admin"}))
	}
	rec := httptest.NewRecorder()
	h(rec, req)
	out := map[string]string{}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestBrandEndpoints(t *testing.T) {
	m := testModule(t)
	if code, _ := call(t, m.handleSetBrand, "POST", "/m/web/brand", "", map[string]string{"name": "X"}); code != 403 {
		t.Errorf("nobody's change: %d", code)
	}
	if code, _ := call(t, m.handleSetBrand, "POST", "/m/web/brand", "anna", map[string]string{"name": "X"}); code != 403 {
		t.Errorf("a viewer's change: %d", code)
	}
	if code, _ := call(t, m.handleBrand, "GET", "/m/web/brand", "anna", nil); code != 403 {
		t.Errorf("a viewer's read: %d", code)
	}
	if code, out := call(t, m.handleBrandPublic, "GET", "/brand.json", "", nil); code != 200 || out["name"] != "KinoGo" || out["logo"] != "" {
		t.Errorf("public, unset: %d %v", code, out)
	}
	logo := "data:image/png;base64," + base64.StdEncoding.EncodeToString(testPNG(t))
	code, out := call(t, m.handleSetBrand, "POST", "/m/web/brand", "admin", map[string]string{"name": " KinoM ", "logo": logo})
	if code != 200 || out["name"] != "KinoM" || !strings.HasPrefix(out["logo"], "/brand/logo?v=") {
		t.Fatalf("admin's change: %d %v", code, out)
	}
	if code, out := call(t, m.handleSetBrand, "POST", "/m/web/brand", "admin",
		map[string]string{"logo": "data:image/svg+xml;base64," + base64.StdEncoding.EncodeToString([]byte(`<svg><script>alert(1)</script></svg>`))}); code != 400 {
		t.Errorf("svg taken: %d %v", code, out)
	}
	// the image: its type, cached for good by version, a stale version revalidated
	req := httptest.NewRequest("GET", out["logo"], nil)
	rec := httptest.NewRecorder()
	m.handleLogo(rec, req)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/png" || !strings.Contains(rec.Header().Get("Cache-Control"), "immutable") ||
		rec.Header().Get("X-Content-Type-Options") != "nosniff" || !bytes.Equal(rec.Body.Bytes(), testPNG(t)) {
		t.Errorf("logo: %d %v", rec.Code, rec.Header())
	}
	rec = httptest.NewRecorder()
	m.handleLogo(rec, httptest.NewRequest("GET", "/brand/logo?v=old", nil))
	if rec.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("stale version cached: %v", rec.Header())
	}
	// it survives a restart (the store), and a reset of the logo keeps the name
	m2 := &Module{store: m.store, log: m.log, static: brandStatic()}
	m2.static.setBrand(m2.brand(t.Context()))
	if b := m2.static.brand(); b.Name != "KinoM" || b.Version == "" {
		t.Errorf("after a restart: %+v", b)
	}
	if code, out := call(t, m2.handleSetBrand, "POST", "/m/web/brand", "admin", map[string]string{"logo": ""}); code != 200 || out["name"] != "KinoM" || out["logo"] != "" {
		t.Errorf("logo reset: %d %v", code, out)
	}
	rec = httptest.NewRecorder()
	m2.handleLogo(rec, httptest.NewRequest("GET", "/brand/logo", nil))
	if rec.Code != 404 {
		t.Errorf("no logo, served: %d", rec.Code)
	}
}
