// Package tmdb: the catalog (TMDB's lists, cards, people) for the client, asked through the master (master.go), and the
// pictures (TMDB's, Kinopoisk's), fetched here (pictures.go); all kept in the core cache: API answers for hours
// (stale-while-revalidate), pictures on disk for a long time.
package tmdb

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/kinoapi/api"
)

func init() { core.Register("tmdb", func() core.Module { return &Module{} }) }

const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

type Config struct {
	APIFresh core.Duration `json:"api_fresh"` // default 6h; then served and refreshed in the background for 2 days
	// PicturesDir: a folder (a disk, a NAS share) TMDB's pictures are kept in for good (picdir.go); "" — the cache
	PicturesDir string        `json:"pictures_dir"`
	Timeout     core.Duration `json:"timeout"` // an answer (the master's, a picture's), default 8s
}

type Module struct {
	cfg    Config
	log    *slog.Logger
	api    *cache.Namespace
	img    *cache.Namespace
	kpImg  *cache.Namespace // Kinopoisk's pictures (pictures.go)
	hc     *http.Client
	ahead  atomic.Int32 // the cards being built ahead of a viewer (aheadMax)
	store  *core.Store
	apiPol cache.Policy
	imgPol cache.Policy
	pics   *picDir // the pictures' folder; nil — the cache
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "tmdb", Name: "Каталог", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.log = h.Log()
	m.api = h.Cache("api")
	m.img = h.Cache("img")
	m.kpImg = h.Cache("kpimg")
	m.store = h.Store()
	m.hc = &http.Client{Timeout: 2 * time.Minute}
	m.apiPol = cache.Policy{Fresh: m.cfg.APIFresh.Or(6 * time.Hour), Stale: 48 * time.Hour, Keep: 30 * 24 * time.Hour,
		Negative: 30 * time.Second, Timeout: 25 * time.Second}
	// a TMDB picture never changes (a new one is a new name): never stale, kept while the cache has room
	m.imgPol = cache.Policy{Fresh: 100 * 365 * 24 * time.Hour, Keep: 100 * 365 * 24 * time.Hour,
		Negative: time.Hour, NegativeOf: pictureNegative, Timeout: 30 * time.Second, File: true}
	if dir := strings.TrimSpace(m.cfg.PicturesDir); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		m.pics = &picDir{dir: dir}
		// the pictures kept in the cache before the folder came: the folder holds them now (one copy, not two)
		go func() {
			if err := m.img.Drop(); err != nil {
				m.log.Warn("tmdb: the pictures' cache not dropped", "err", err)
			}
		}()
	}
	r := h.HTTP()
	r.HandleFunc("GET /home", m.handleHome)
	r.HandleFunc("GET /row", m.handleRow) // sections.go: one row whole, its «Ещё»
	r.HandleFunc("GET /card/{kind}/{id}", m.handleCard)
	r.HandleFunc("GET /trailer", m.handleTrailer) // trailer.go: the one for a card's background
	r.HandleFunc("GET /next", m.handleNext)
	r.HandleFunc("GET /season/{id}/{n}", m.handleSeason)
	r.HandleFunc("GET /discover/{kind}", m.handleDiscover)
	r.HandleFunc("GET /persons", m.handlePersons)
	r.HandleFunc("GET /person/{id}", m.handlePerson)
	r.HandleFunc("GET /genres", m.handleGenres)
	r.HandleRootFunc("GET /img/{size}/{file}", m.handleImage)
	// Kinopoisk's pictures (the rest of /m/ratings/ is modules/kinoapi's)
	r.HandleRootFunc("GET /m/ratings/kp/poster/{id}", m.handleKPPoster)
	r.HandleRootFunc("GET /m/ratings/kp/card/{id}", m.handleKPCard)         // kept.go: a title Kinopoisk alone knows
	r.HandleRootFunc("GET /m/ratings/kp/season/{id}/{n}", m.handleKPSeason) // catalog.go: its season
	r.HandleRootFunc("GET /m/ratings/kp/staff/{id}", m.handleKPStaff)
	r.HandleRootFunc("GET /m/ratings/kp/cover/{id}", m.handleKPCover)
	r.HandleRootFunc("GET /m/kp/ya/{path...}", m.handleKPYa) // kpextras.go: the frames, the awards' pictures
	return nil
}

// fetch: a TMDB address through the master (its TMDB passage); its errors carry no keys (they are kept as the
// cache's negative answers too)
func (m *Module) fetch(ctx context.Context, upstream string) ([]byte, error) {
	w := theMaster()
	if w == nil {
		return nil, errNoMaster
	}
	ctx, cancel := context.WithTimeout(ctx, m.cfg.Timeout.Or(8*time.Second))
	defer cancel()
	start := time.Now()
	data, err := (*w)(ctx, upstream)
	core.NoteCall("tmdb via master", time.Since(start))
	if errors.Is(err, api.ErrNotFound) { // TMDB has no such thing (the master hands its 404 on)
		err = upstreamError{http.StatusNotFound}
	}
	if err == nil {
		err = checkBody(upstream, data, false)
	}
	return data, redactErr(err)
}

const maxBody = 20 << 20

// get GETs one address (no curl/Go User-Agent going out); cut — the body was longer than maxBody (and is not whole).
// Its errors carry no keys.
func (m *Module) get(ctx context.Context, upstream, token string) (data []byte, cut bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, m.cfg.Timeout.Or(8*time.Second))
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstream, nil)
	if err != nil {
		return nil, false, redactErr(err)
	}
	req.Header.Set("User-Agent", ua)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	start := time.Now()
	resp, err := m.hc.Do(req)
	if err != nil {
		return nil, false, redactErr(err)
	}
	defer resp.Body.Close()
	defer func() { core.NoteCall(callName(upstream), time.Since(start)) }()
	if resp.StatusCode != http.StatusOK {
		return nil, false, upstreamError{resp.StatusCode}
	}
	data, err = io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, false, redactErr(err)
	}
	if len(data) > maxBody {
		return nil, true, nil
	}
	return data, false, nil
}

type upstreamError struct{ status int }

func (e upstreamError) Error() string { return fmt.Sprintf("TMDB: HTTP %d", e.status) }

// callName: where a fetch went, for the timings — the host, and the master's TMDB passthrough or a picture told apart
func callName(upstream string) string {
	u, err := url.Parse(upstream)
	if err != nil {
		return "tmdb ?"
	}
	switch {
	case strings.Contains(u.Path, "/tmdb/"):
		return "tmdb via master " + u.Host
	case strings.Contains(u.Path, "/t/p/"):
		return "picture " + u.Host
	}
	return "tmdb " + u.Host
}
