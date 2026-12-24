package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
	"sync"
	"time"

	"kino-go/core/cache"
	"kino-go/core/source"
)

// Version is set at build time (-ldflags "-X kino-go/core.Version=...").
var Version = "dev"

type App struct {
	cfg       *Config
	fileCache cache.Config // the config file's cache sizes (cfg.Cache has the admin's over them)
	log       *slog.Logger
	db        *sql.DB
	cacheDB   *sql.DB // the cache's own (cache/cache.db)
	cache     *cache.Cache
	sources   *source.Registry
	jobs      *Jobs
	mux       *http.ServeMux
	raw       []route
	auth      *Auth
	modules   []moduleState

	sizesMu    sync.Mutex // dataSizes: the data folder's last walk
	sizesAt    time.Time
	sizesData  int64
	sizesParts map[string]int64
}

type moduleState struct {
	Manifest Manifest `json:"manifest"`
	Status   string   `json:"status"` // ok | failed | skipped
	Error    string   `json:"error,omitempty"`
}

func NewLogger(level string) *slog.Logger {
	var lv slog.Level
	lv.UnmarshalText([]byte(level))
	opts := &slog.HandlerOptions{Level: lv}
	// journald stamps lines itself
	if os.Getenv("JOURNAL_STREAM") != "" {
		opts.ReplaceAttr = func(groups []string, a slog.Attr) slog.Attr {
			if len(groups) == 0 && a.Key == slog.TimeKey {
				return slog.Attr{}
			}
			return a
		}
	}
	return slog.New(slog.NewTextHandler(os.Stderr, opts))
}

// New opens storage and initialises the enabled modules. Module failures are logged, not fatal.
func New(ctx context.Context, cfg *Config, log *slog.Logger) (*App, error) {
	db, err := OpenDB(filepath.Join(cfg.DataDir, "kino.db"))
	if err != nil {
		return nil, fmt.Errorf("database: %w", err)
	}
	fileCache := cfg.Cache
	tuneCache(ctx, &App{cfg: cfg, db: db}) // Settings → Администрирование → Таймауты и перезапуск over the config's
	// the cache in its own database beside its files (cachedb.go: moved out of kino.db once)
	c, cacheDB, err := openCache(ctx, db, filepath.Join(cfg.DataDir, "cache"), cfg.Cache, log.With("part", "cache"))
	if err != nil {
		db.Close()
		return nil, err
	}
	a := &App{
		cfg:       cfg,
		fileCache: fileCache,
		log:       log,
		db:        db,
		cacheDB:   cacheDB,
		cache:     c,
		sources:   source.NewRegistry(),
		jobs:      &Jobs{log: log.With("part", "jobs")},
		mux:       http.NewServeMux(),
	}
	a.auth = newAuth(&Store{DB: db, Dir: cfg.DataDir, ns: "core.auth"}, log.With("part", "auth"))
	if err := a.auth.loadErr; err != nil {
		a.Close()
		return nil, fmt.Errorf("users: %w", err)
	}
	a.auth.public = cfg.PublicURL
	setOwnSite(cfg.Listen, cfg.PublicURL, a.auth.siteNames)
	a.coreRoutes()
	a.jobs.Every("cache-sweep", 10*time.Minute, time.Minute, c.Sweep)
	a.jobs.Every("auth-sweep", 6*time.Hour, 5*time.Minute, a.auth.sweep)
	a.initModules(ctx)
	return a, nil
}

func (a *App) initModules(ctx context.Context) {
	mods := map[string]Module{}
	for _, id := range registered() {
		if !a.cfg.moduleEnabled(id) {
			continue
		}
		mods[id] = registry[id]()
	}
	for id := range a.cfg.Modules {
		if _, ok := registry[id]; !ok {
			a.log.Warn("unknown module in config", "module", id)
		}
	}
	done := map[string]string{} // id -> status
	var visit func(id string, stack []string) string
	visit = func(id string, stack []string) string {
		if st, ok := done[id]; ok {
			return st
		}
		m, ok := mods[id]
		if !ok {
			return "missing"
		}
		for _, s := range stack {
			if s == id {
				return "cycle"
			}
		}
		man := m.Manifest()
		for _, dep := range man.Deps {
			if st := visit(dep, append(stack, id)); st != "ok" {
				done[id] = "skipped"
				a.modules = append(a.modules, moduleState{man, "skipped", "dependency " + dep + ": " + st})
				a.log.Error("module skipped", "module", id, "dep", dep, "dep_status", st)
				return "skipped"
			}
		}
		err := a.initModule(ctx, m)
		st := moduleState{Manifest: man, Status: "ok"}
		if err != nil {
			st.Status, st.Error = "failed", err.Error()
			a.log.Error("module failed", "module", id, "err", err)
		} else {
			a.log.Info("module ready", "module", id, "version", man.Version)
		}
		done[id] = st.Status
		a.modules = append(a.modules, st)
		return st.Status
	}
	ids := make([]string, 0, len(mods))
	for id := range mods {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		visit(id, nil)
	}
}

func (a *App) initModule(ctx context.Context, m Module) (err error) {
	man := m.Manifest()
	log := a.log.With("module", man.ID)
	dir := filepath.Join(a.cfg.DataDir, "modules", man.ID) // made by a module that keeps files there (its own database, a copy)
	h := &Host{
		id:     man.ID,
		app:    a,
		raw:    a.overlay(ctx, man.ID, a.cfg.Modules[man.ID]), // an admin's timeouts over the file (tunables.go)
		log:    log,
		router: &Router{id: man.ID},
		store:  &Store{DB: a.db, Dir: dir, ns: man.ID},
	}
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v\n%s", p, debug.Stack())
		}
	}()
	if err := m.Init(ctx, h); err != nil {
		return err
	}
	if err := h.router.mount(a.mux, log); err != nil {
		return err
	}
	for _, rt := range h.router.raw {
		a.raw = append(a.raw, route{rt.pattern, recoverer(rt.h, log)})
	}
	return nil
}

func (a *App) coreRoutes() {
	a.auth.routes(a.mux)
	a.tuneRoutes()
	a.migrationRoutes() // migrate.go
	a.timingRoutes()    // timing.go
	a.mux.HandleFunc("GET /api/health", a.handleHealth)
	a.mux.HandleFunc("GET /api/cache/stats", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok { // the server's own: an admin's (Status)
			return
		}
		rep, err := a.cache.Report(r.Context())
		if err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		for _, f := range []string{"kino.db", "kino.db-wal", "kino.db-shm"} {
			if st, err := os.Stat(filepath.Join(a.cfg.DataDir, f)); err == nil {
				rep.DBBytes += st.Size()
			}
		}
		rep.Parts = map[string]int64{"users": rep.DBBytes}
		data, parts := a.dataSizes()
		rep.DataBytes = data
		for k, v := range parts {
			rep.Parts[k] += v
		}
		rep.FreeBytes = freeSpace(a.cfg.DataDir)
		WriteJSON(w, 200, rep)
	})
}

// handleHealth: the server is up, and its version (the apps look for it) — to anyone; the modules and how they started
// are an admin's
func (a *App) handleHealth(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"version": Version}
	if v, ok := ViewerOf(r.Context()); ok && v.Admin {
		out["modules"] = a.modules
	}
	WriteJSON(w, 200, out)
}

// dataSizes: the data folder's bytes, and the cache's and each module's database's — walked at most once a minute
// (Status asks every few seconds), and not into a folder mounted there (a NAS share of pictures: thousands of files
// over the network, and not this disk's)
func (a *App) dataSizes() (int64, map[string]int64) {
	a.sizesMu.Lock()
	defer a.sizesMu.Unlock()
	if time.Since(a.sizesAt) < time.Minute {
		return a.sizesData, a.sizesParts
	}
	var total int64
	parts := map[string]int64{}
	root, rootOK := device(a.cfg.DataDir)
	filepath.WalkDir(a.cfg.DataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if dev, ok := device(p); rootOK && ok && dev != root {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		total += info.Size()
		// what it is part of: the cache's folder, or a module's own database (modules/<id>/*.db*)
		rel, _ := filepath.Rel(a.cfg.DataDir, p)
		ps := strings.Split(filepath.ToSlash(rel), "/")
		switch {
		case ps[0] == "cache":
			parts["cache"] += info.Size()
		case ps[0] == "modules" && len(ps) == 3 && strings.Contains(ps[2], ".db"):
			parts[ps[1]] += info.Size()
		}
		return nil
	})
	a.sizesData, a.sizesParts, a.sizesAt = total, parts, time.Now()
	return total, parts
}

// Handler is the full HTTP handler (also used by tests).
func (a *App) Handler() http.Handler {
	return accessLog(a.auth.wrap(&rawMux{routes: a.raw, next: a.mux}), a.log)
}

// Run serves HTTP and background jobs until ctx is cancelled, then shuts down gracefully.
func (a *App) Run(ctx context.Context) error {
	srv := &http.Server{
		Addr:              a.cfg.Listen,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    maxHeaders,
	}
	jobsCtx, stopJobs := context.WithCancel(ctx)
	defer stopJobs()
	a.jobs.start(jobsCtx)

	errc := make(chan error, 1)
	go func() {
		a.log.Info("listening", "addr", a.cfg.Listen, "version", Version)
		errc <- srv.ListenAndServe()
	}()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	a.log.Info("shutting down")
	sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := srv.Shutdown(sctx)
	stopJobs()
	a.jobs.wait()
	if errors.Is(err, http.ErrServerClosed) {
		err = nil
	}
	return err
}

func (a *App) Close() error {
	if a.cacheDB != nil {
		a.cacheDB.Close()
	}
	return a.db.Close()
}
