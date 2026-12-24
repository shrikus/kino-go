package trackers

import (
	"context"
	"encoding/json"
	"time"
)

// A tracker's health (its last success, its last error, failures in a row, its searches) outlives a restart: kept in
// the module's store, saved every minute when it changed, read back as the server starts. Without it the Status
// screen said «ещё не спрашивали» for every tracker after a restart until each was searched again.

const (
	healthKey       = "health"
	healthSaveEvery = time.Minute
)

// savedHealth: what is kept of a tracker's health (the login's state is not: it is the session's)
type savedHealth struct {
	LastOK    time.Time `json:"last_ok,omitzero"`
	LastErrAt time.Time `json:"last_error_at,omitzero"`
	LastErr   string    `json:"last_error,omitempty"`
	Fails     int       `json:"fails,omitempty"`
	LastMs    int64     `json:"last_ms,omitempty"`
	LastCount int       `json:"last_results,omitempty"`
	Searches  int64     `json:"searches,omitempty"`
	Errors    int64     `json:"errors,omitempty"`
	Rest      time.Time `json:"rest,omitzero"`
}

// take: the health to save, when it changed since the last take
func (h *health) take() (savedHealth, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.dirty {
		return savedHealth{}, false
	}
	h.dirty = false
	return savedHealth{LastOK: h.lastOK, LastErrAt: h.lastErrAt, LastErr: h.lastErr, Fails: h.fails, LastMs: h.lastMs,
		LastCount: h.lastCount, Searches: h.searches, Errors: h.errors, Rest: h.rest}, true
}

// restore: the saved health as the server starts (a search already made since keeps its own)
func (h *health) restore(s savedHealth) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s.Rest.After(h.rest) {
		h.rest = s.Rest
	}
	if h.searches > 0 {
		return
	}
	h.lastOK, h.lastErrAt, h.lastErr, h.fails = s.LastOK, s.LastErrAt, noURLs(s.LastErr), s.Fails
	h.lastMs, h.lastCount, h.searches, h.errors = s.LastMs, s.LastCount, s.Searches, s.Errors
}

func (m *Module) loadHealth(ctx context.Context) {
	b, ok, _ := m.h.Store().KV(ctx, healthKey)
	if !ok {
		return
	}
	var all map[string]savedHealth
	if json.Unmarshal(b, &all) != nil {
		return
	}
	for id, s := range all {
		if t := m.byID[id]; t != nil {
			t.health.restore(s)
		}
	}
}

func (m *Module) saveHealth(ctx context.Context) error {
	changed := map[string]savedHealth{}
	for _, t := range m.trackers {
		if s, ok := t.health.take(); ok {
			changed[t.info.ID] = s
		}
	}
	if len(changed) == 0 {
		return nil
	}
	all := map[string]savedHealth{}
	if b, ok, _ := m.h.Store().KV(ctx, healthKey); ok {
		json.Unmarshal(b, &all)
	}
	for id, s := range changed {
		all[id] = s
	}
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	if err := m.h.Store().SetKV(ctx, healthKey, b); err != nil {
		// not saved: kept to be saved at the next turn
		for _, t := range m.trackers {
			if _, ok := changed[t.info.ID]; ok {
				t.health.mu.Lock()
				t.health.dirty = true
				t.health.mu.Unlock()
			}
		}
		return err
	}
	return nil
}
