package web

// The server's own name and logo: the owner calls the server as they like (the tab's title, the header, the login
// screen, the home-screen icon) — the product stays KinoGo («О программе»). The config's "web.brand" gives the
// defaults (a name and a logo file); what an admin saves in Settings → Администрирование → Название и логотип is kept in the module's
// store and lies over the config as a whole. The page gets them from the server as it is served (static.go): the
// <title>, the icons and window.KG_BRAND are right before any script runs; the manifest likewise.
//
//	GET  /brand.json  (anyone)  {"name", "logo"} — "logo" is the image's address, "" for the built-in one
//	GET  /brand/logo  (anyone)  the image; ?v=<its version> is cached for good
//	GET  /m/web/brand (admin)   {"name", "logo"}
//	POST /m/web/brand (admin)   {"name"?, "logo"?: "data:image/png;base64,…" | ""} — "" resets that part

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"html"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"kino-go/core"
)

// DefaultName: the product's own name, shown when the owner has set none
const DefaultName = "KinoGo"

// BrandConfig: the config's defaults
type BrandConfig struct {
	Name string `json:"name"` // the server's name ("" — KinoGo)
	Logo string `json:"logo"` // a PNG, JPEG, WebP or GIF file on the server ("" — the built-in logo)
}

// Brand: the name and logo in force
type Brand struct {
	Name     string // "" — the default
	Logo     []byte // nil — the built-in logo
	LogoType string // its Content-Type
	Version  string // a mark of the image, for the cache ("" — none)
}

const (
	brandKV     = "brand"      // {"name"}: Settings' name, over the config
	brandLogoKV = "brand/logo" // the image itself (Settings), over the config's file
	// maxName: in runes, so a name fits the header
	maxName = 32
	// maxLogo: the image, no more than this
	maxLogo = 512 << 10
)

// logoTypes: what a logo may be. No SVG: a script inside it would run on our own origin.
var logoTypes = map[string]bool{"image/png": true, "image/jpeg": true, "image/webp": true, "image/gif": true}

var spaces = regexp.MustCompile(`\s+`)

// normalizeName: one line, trimmed, the default's own name back to "", no longer than maxName
func normalizeName(s string) (string, error) {
	s = strings.TrimSpace(spaces.ReplaceAllString(s, " "))
	if s == DefaultName {
		return "", nil
	}
	if utf8.RuneCountInString(s) > maxName {
		return "", errors.New("название — не длиннее 32 знаков")
	}
	return s, nil
}

// checkLogo: an image we take, and its type as the bytes say (not as the sender says)
func checkLogo(b []byte) (string, error) {
	if len(b) == 0 {
		return "", errors.New("пустой файл")
	}
	if len(b) > maxLogo {
		return "", errors.New("картинка — не больше 512 КБ")
	}
	t := http.DetectContentType(b)
	if i := strings.IndexByte(t, ';'); i > 0 {
		t = t[:i]
	}
	if !logoTypes[t] {
		return "", errors.New("логотип — картинка PNG, JPEG, WebP или GIF (SVG не подходит)")
	}
	return t, nil
}

// withLogo: the brand with this image (its version from its bytes)
func (b Brand) withLogo(img []byte, typ string) Brand {
	b.Logo, b.LogoType = img, typ
	b.Version = ""
	if img != nil {
		sum := sha256.Sum256(img)
		b.Version = hex.EncodeToString(sum[:6])
	}
	return b
}

// shownName: the name to show
func (b Brand) shownName() string {
	if b.Name == "" {
		return DefaultName
	}
	return b.Name
}

// logoURL: the image's address ("" — the built-in one)
func (b Brand) logoURL() string {
	if b.Version == "" {
		return ""
	}
	return "/brand/logo?v=" + b.Version
}

// shown: the brand now, for the pages other modules make
var shown atomic.Pointer[Brand]

// Shown: the server's name and its logo's address, as the client's page has them
func Shown() (name, logo string) {
	var b Brand
	if p := shown.Load(); p != nil {
		b = *p
	}
	if logo = b.logoURL(); logo == "" {
		logo = "/icon-192.png"
	}
	return b.shownName(), logo
}

// custom: anything set at all
func (b Brand) custom() bool { return b.Name != "" || b.Version != "" }

// tag: a short mark of what the page shows of the brand ("" — the built-in look)
func (b Brand) tag() string {
	if !b.custom() {
		return ""
	}
	sum := sha256.Sum256([]byte(b.Name + "\x00" + b.Version))
	return hex.EncodeToString(sum[:4])
}

type brandJSON struct {
	Name string `json:"name"`
	Logo string `json:"logo"`
}

func (b Brand) public() brandJSON { return brandJSON{Name: b.shownName(), Logo: b.logoURL()} }

var (
	titleTag  = regexp.MustCompile(`(?is)<title>.*?</title>`)
	appTitle  = regexp.MustCompile(`(?i)(<meta\s+(?:name="apple-mobile-web-app-title"|property="og:(?:title|site_name)")\s+content=")[^"]*(")`)
	ogImage   = regexp.MustCompile(`(?i)(<meta\s+property="og:image"\s+content=")[^"]*(")`)
	iconLinks = regexp.MustCompile(`(?i)(<link\s+rel="(?:icon|apple-touch-icon)"[^>]*?)\s*/?>`)
	hrefAttr  = regexp.MustCompile(`(?i)\s(href|type)="[^"]*"`)
)

// brandPage: index.html as the brand has it — its title, the home-screen and preview titles, the icons and the preview's
// image, and window.KG_BRAND for
// the client (put before </head>, ahead of the client's own script)
func brandPage(page []byte, b Brand) []byte {
	if !b.custom() {
		return page
	}
	name := html.EscapeString(b.shownName())
	// literal: a «$» in the name is the name's, not a reference to a group
	page = titleTag.ReplaceAllLiteral(page, []byte("<title>"+name+"</title>"))
	page = appTitle.ReplaceAllFunc(page, func(tag []byte) []byte {
		m := appTitle.FindSubmatch(tag)
		return []byte(string(m[1]) + name + string(m[2]))
	})
	if u := b.logoURL(); u != "" {
		page = iconLinks.ReplaceAllFunc(page, func(tag []byte) []byte {
			m := iconLinks.FindSubmatch(tag)
			head := hrefAttr.ReplaceAll(m[1], nil)
			return []byte(string(head) + ` type="` + b.LogoType + `" href="` + u + `" />`)
		})
		page = ogImage.ReplaceAllFunc(page, func(tag []byte) []byte {
			m := ogImage.FindSubmatch(tag)
			return []byte(string(m[1]) + u + string(m[2]))
		})
	}
	js, _ := json.Marshal(b.public()) // escapes <, > and & — safe inside <script>
	return inject(page, "<script>window.KG_BRAND="+string(js)+"</script>")
}

// brandManifest: the web app's manifest with the server's name and logo
func brandManifest(raw []byte, b Brand) []byte {
	if !b.custom() {
		return raw
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return raw
	}
	m["name"], m["short_name"] = b.shownName(), b.shownName()
	if u := b.logoURL(); u != "" {
		m["icons"] = []map[string]string{{"src": u, "sizes": "any", "type": b.LogoType}}
	}
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return raw
	}
	return out
}

// brand: Settings over the config
func (m *Module) brand(ctx context.Context) Brand {
	c := m.cfg.Brand
	var b Brand
	if name, err := normalizeName(c.Name); err == nil {
		b.Name = name
	} else {
		m.log.Warn("web.brand.name: not used", "err", err)
	}
	if c.Logo != "" {
		img, err := os.ReadFile(c.Logo)
		var typ string
		if err == nil {
			typ, err = checkLogo(img)
		}
		if err != nil {
			m.log.Warn("web.brand.logo: not used", "file", c.Logo, "err", err)
		} else {
			b = b.withLogo(img, typ)
		}
	}
	st := m.store
	if raw, ok, _ := st.KV(ctx, brandKV); ok {
		var s struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(raw, &s) == nil {
			b.Name, _ = normalizeName(s.Name)
		}
		b = b.withLogo(nil, "")
		if img, ok, _ := st.KV(ctx, brandLogoKV); ok {
			if typ, err := checkLogo(img); err == nil {
				b = b.withLogo(img, typ)
			}
		}
	}
	return b
}

func (m *Module) handleBrandPublic(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-cache")
	core.WriteJSON(w, http.StatusOK, m.static.brand().public())
}

func (m *Module) handleLogo(w http.ResponseWriter, r *http.Request) {
	b := m.static.brand()
	if b.Version == "" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", b.LogoType)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; sandbox")
	if r.URL.Query().Get("v") == b.Version {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		w.Header().Set("Cache-Control", "no-cache")
	}
	w.Header().Set("ETag", `"`+b.Version+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(b.Logo))
}

func (m *Module) handleBrand(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	core.WriteJSON(w, http.StatusOK, m.static.brand().public())
}

func (m *Module) handleSetBrand(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	var req struct {
		Name *string `json:"name"`
		Logo *string `json:"logo"` // a data: URL, "" — the built-in logo
	}
	if json.NewDecoder(io.LimitReader(r.Body, maxLogo*2)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request (не больше 512 КБ)"})
		return
	}
	b := m.static.brand()
	if req.Name != nil {
		name, err := normalizeName(*req.Name)
		if err != nil {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		b.Name = name
	}
	if req.Logo != nil {
		if *req.Logo == "" {
			b = b.withLogo(nil, "")
		} else {
			img, err := dataURL(*req.Logo)
			var typ string
			if err == nil {
				typ, err = checkLogo(img)
			}
			if err != nil {
				core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
				return
			}
			b = b.withLogo(img, typ)
		}
	}
	ctx, st := r.Context(), m.store
	raw, _ := json.Marshal(map[string]string{"name": b.Name})
	err := st.SetKV(ctx, brandKV, raw)
	if err == nil {
		if b.Logo != nil {
			err = st.SetKV(ctx, brandLogoKV, b.Logo)
		} else {
			err = st.DeleteKV(ctx, brandLogoKV)
		}
	}
	if err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.static.setBrand(b)
	core.WriteJSON(w, http.StatusOK, b.public())
}

// dataURL: the bytes of a "data:<type>;base64,…" URL
func dataURL(s string) ([]byte, error) {
	i := strings.Index(s, ";base64,")
	if !strings.HasPrefix(s, "data:") || i < 0 {
		return nil, errors.New("логотип — файл картинки")
	}
	b, err := base64.StdEncoding.DecodeString(s[i+len(";base64,"):])
	if err != nil {
		return nil, errors.New("логотип — файл картинки")
	}
	return b, nil
}
