// Package web serves our web client at the site root (client/ built by Vite, compiled into the binary — package
// kino-go/client).
package web

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"

	"kino-go/client"
	"kino-go/core"
)

func init() { core.Register("web", func() core.Module { return &Module{} }) }

type Config struct {
	// ClientDir: serve our client from this folder instead of the built-in one (development: client/dist as Vite
	// writes it, no server rebuild). Empty: the client built into the binary.
	ClientDir string `json:"client_dir"`
	// Client: the folder the client was installed in before it was built in (/opt/kino/web). Ignored — an old
	// config's folder would serve an old client after an update.
	Client string `json:"client"`
	// Dir, TorrServer, Init: the bundled Lampa's, which is gone — ignored
	Dir        string `json:"dir"`
	TorrServer string `json:"torrserver"`
	Init       int    `json:"init"`
	// Analytics: the counters on the client's page (analytics.go); Settings → Администрирование → Аналитика lies over them
	Analytics Analytics `json:"analytics"`
	// Brand: the server's name and logo (brand.go); Settings → Администрирование → Название и логотип lies over them
	Brand BrandConfig `json:"brand"`
}

type Module struct {
	h      *core.Host
	cfg    Config
	static *static
	store  *core.Store  // h's: the brand's code takes them so, for its tests
	log    *slog.Logger // h's
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "web", Name: "Web client", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.h, m.store, m.log = h, h.Store(), h.Log()
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	if m.cfg.Client != "" {
		h.Log().Info("web.client is not used: the client is built into kino (web.client_dir serves a folder instead)",
			"client", m.cfg.Client)
	}
	fsys, from := client.FS(), "built in"
	if m.cfg.ClientDir != "" {
		fsys, from = os.DirFS(m.cfg.ClientDir), m.cfg.ClientDir
	}
	if _, err := fs.Stat(fsys, "index.html"); err != nil {
		return fmt.Errorf("no web client (%s): build kino with ./build.sh, which builds the client first: %w", from, err)
	}
	h.Log().Info("web client", "from", from)
	m.static = newStatic(fsys, h.Log())
	m.static.setAnalytics(m.analytics(ctx))
	m.static.setBrand(m.brand(ctx))
	r := h.HTTP()
	r.HandleFunc("GET /analytics", m.handleAnalytics)
	r.HandleFunc("POST /analytics", m.handleSetAnalytics)
	r.HandleFunc("GET /brand", m.handleBrand)
	r.HandleFunc("POST /brand", m.handleSetBrand)
	r.HandleRootFunc("GET /brand.json", m.handleBrandPublic) // the login screen's too: outside /m/, open
	r.HandleRootFunc("GET /brand/logo", m.handleLogo)
	r.HandleRootFunc("GET /apk", latest("kinogo.apk")) // short enough to type with a remote (the page /apps)
	r.HandleRootFunc("GET /wgt", latest("kinogo-tizen.wgt"))
	r.HandleRootFunc("GET /ipa", latest("kinogo-appletv.ipa"))
	r.HandleRoot("GET /", m.static)
	return nil
}

// latest sends to a file of the newest KinoGo release
func latest(file string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		http.Redirect(w, r, "https://github.com/shrikus/kino-go/releases/latest/download/"+file, http.StatusFound)
	}
}
