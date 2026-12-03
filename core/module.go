package core

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"kino-go/core/cache"
	"kino-go/core/source"
)

// Manifest describes a module.
type Manifest struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Deps    []string `json:"deps,omitempty"` // modules that must be initialised first
}

// Module is compiled into the binary and registers itself with Register in init().
type Module interface {
	Manifest() Manifest
	Init(ctx context.Context, h *Host) error
}

var (
	regMu    sync.Mutex
	registry = map[string]func() Module{}
)

// Register adds a module constructor; called from the module package's init().
func Register(id string, f func() Module) {
	regMu.Lock()
	defer regMu.Unlock()
	if _, dup := registry[id]; dup {
		panic("core: module registered twice: " + id)
	}
	registry[id] = f
}

func registered() []string {
	regMu.Lock()
	defer regMu.Unlock()
	ids := make([]string, 0, len(registry))
	for id := range registry {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// Host is what the core gives a module.
type Host struct {
	id     string
	app    *App
	raw    json.RawMessage
	log    *slog.Logger
	router *Router
	store  *Store
}

func (h *Host) ID() string { return h.id }

// Config decodes the module's section of /etc/kino.json into v.
func (h *Host) Config(v any) error {
	if len(h.raw) == 0 {
		return nil
	}
	if err := json.Unmarshal(h.raw, v); err != nil {
		return fmt.Errorf("config modules.%s: %w", h.id, err)
	}
	return nil
}

func (h *Host) Log() *slog.Logger { return h.log }

// Store: own tables "<id>_*" in the common SQLite database, own key-value namespace and own directory.
func (h *Host) Store() *Store { return h.store }

// Cache returns a namespace of the core cache; name is appended to the module id ("trackers/search").
func (h *Host) Cache(name string) *cache.Namespace {
	ns := h.id
	if name != "" {
		ns += "/" + name
	}
	return h.app.cache.Namespace(ns)
}

// HTTP: routes under /m/<id>/ and, for compatibility APIs, at the root.
func (h *Host) HTTP() *Router { return h.router }

func (h *Host) Sources() *source.Registry { return h.app.sources }

func (h *Host) Jobs() *Jobs { return h.app.jobs }

// PublicURL is the configured external base URL ("" = derive from the request, see BaseURL).
func (h *Host) PublicURL() string { return h.app.cfg.PublicURL }
