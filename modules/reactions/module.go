// Package reactions: what viewers think of a title, in five reactions — fire (Супер), nice (Неплохо), think
// (Смотрибельно), bore (Скука), shit (Плохо) — CUB's (everybody who uses CUB). The server reads them: asked once
// when a card opens, kept 6 hours; when CUB does not answer, not asked for 2 minutes. A viewer's own reaction goes
// to CUB through this server too (client/src/ui/reactions.tsx): CUB is blocked where many viewers are, a device would
// not reach it. Guests do not react; "cub": "off" — no reactions at all.
//
//	GET  /m/reactions/{kind}/{id}          {"cub": {type: n}, "send": CUB's address ("" — no reacting: a guest, or off)}
//	POST /m/reactions/{kind}/{id}/{type}   {"uid"}: the viewer's reaction, to CUB -> {"ok": true}
package reactions

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

func init() { core.Register("reactions", func() core.Module { return &Module{} }) }

const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// Types: the reactions, in their order
var Types = []string{"fire", "nice", "think", "bore", "shit"}

type Config struct {
	CUB string `json:"cub"` // CUB's address, default https://cub.red; "off" — our users' reactions only
}

type Module struct {
	cfg   Config
	h     *core.Host
	store *core.Store
	http  *http.Client

	mu      sync.Mutex
	cubDown time.Time // CUB did not answer: not asked until then (a card would wait for it every time)
}

const cubPause = 2 * time.Minute

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "reactions", Name: "Reactions", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.h, m.store = h, h.Store()
	m.http = &http.Client{Timeout: 5 * time.Second}
	r := h.HTTP()
	r.HandleFunc("GET /{kind}/{id}", m.handleGet)
	r.HandleFunc("POST /{kind}/{id}/{type}", m.handleAdd)
	// our users' own reactions were kept here once: they are no more
	if old, _ := m.store.KVPrefix(ctx, "u/"); len(old) > 0 {
		for k := range old {
			m.store.DeleteKV(ctx, k)
		}
	}
	return nil
}

// title: "movie:550" from the path (ok false: not a title); another catalog's id has its prefix ("tv:kp-123")
func title(r *http.Request) (string, bool) {
	kind, id := r.PathValue("kind"), r.PathValue("id")
	return kind + ":" + id, idRe.MatchString(id) && (kind == "movie" || kind == "tv")
}

var idRe = regexp.MustCompile(`^([a-z]{2,8}-)?[1-9][0-9]{0,9}$|^[a-z]{2,8}-[a-z0-9-]{1,24}\.[0-9A-Za-z_-]{1,24}$`)

func valid(t string) bool {
	for _, x := range Types {
		if x == t {
			return true
		}
	}
	return false
}

type cubKept struct {
	Counts map[string]int `json:"counts"`
	At     int64          `json:"at"`
}

// base: CUB's address ("" — off)
func (m *Module) base() string {
	switch m.cfg.CUB {
	case "off":
		return ""
	case "":
		return "https://cub.red"
	}
	return strings.TrimRight(m.cfg.CUB, "/")
}

// cub: CUB's reactions to a title — kept 6 hours; when CUB does not answer, what was kept (or none)
func (m *Module) cub(ctx context.Context, t string) map[string]int {
	base := m.cfg.CUB
	if base == "off" {
		return map[string]int{}
	}
	if base == "" {
		base = "https://cub.red"
	}
	var k cubKept
	if b, ok, _ := m.store.KV(ctx, "cub/"+t); ok && json.Unmarshal(b, &k) == nil && time.Since(time.Unix(k.At, 0)) < 6*time.Hour {
		return k.Counts
	}
	m.mu.Lock()
	down := time.Now().Before(m.cubDown)
	m.mu.Unlock()
	if down {
		return k.Counts
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+"/api/reactions/get/"+strings.Replace(t, ":", "_", 1), nil)
	req.Header.Set("User-Agent", ua)
	resp, err := m.http.Do(req)
	if err != nil {
		if ctx.Err() == nil { // not the viewer gone: CUB itself
			m.pause()
		}
		return k.Counts
	}
	defer resp.Body.Close()
	var body struct {
		Result []struct {
			Type    string `json:"type"`
			Counter int    `json:"counter"`
		} `json:"result"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body) != nil {
		if resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusOK {
			m.pause() // down, overloaded, or a page that is not its answer (a challenge)
		}
		return k.Counts
	}
	counts := map[string]int{}
	for _, r := range body.Result {
		if valid(r.Type) && r.Counter > 0 {
			counts[r.Type] = r.Counter
		}
	}
	b, _ := json.Marshal(cubKept{Counts: counts, At: time.Now().Unix()})
	m.store.SetKV(ctx, "cub/"+t, b)
	return counts
}

// pause: CUB is not asked for a while
func (m *Module) pause() {
	m.mu.Lock()
	m.cubDown = time.Now().Add(cubPause)
	m.mu.Unlock()
}

func (m *Module) handleGet(w http.ResponseWriter, r *http.Request) {
	t, ok := title(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	cub := m.cub(r.Context(), t)
	if cub == nil {
		cub = map[string]int{}
	}
	send := m.base()
	if v, _ := core.ViewerOf(r.Context()); v.Guest || v.Name == "" {
		send = "" // a guest does not react
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]any{"cub": cub, "send": send})
}

var uidRe = regexp.MustCompile(`^[a-z0-9]{8,64}$`)

// handleAdd: a viewer's reaction, to CUB with their own CUB id (CUB keeps one reaction of a uid a title)
func (m *Module) handleAdd(w http.ResponseWriter, r *http.Request) {
	t, ok := title(r)
	typ := r.PathValue("type")
	if !ok || !valid(typ) {
		http.NotFound(w, r)
		return
	}
	if v, _ := core.ViewerOf(r.Context()); v.Guest || v.Name == "" {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "гостю реакции недоступны"})
		return
	}
	var body struct {
		UID string `json:"uid"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&body) != nil || !uidRe.MatchString(body.UID) {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "нет uid"})
		return
	}
	base := m.base()
	if base == "" {
		core.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "реакции выключены"})
		return
	}
	u := base + "/api/reactions/add/" + strings.Replace(t, ":", "_", 1) + "/" + typ + "?uid=" + url.QueryEscape(body.UID)
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodGet, u, nil)
	req.Header.Set("User-Agent", ua)
	resp, err := m.http.Do(req)
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "CUB не ответил"})
		return
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "CUB: HTTP " + strconv.Itoa(resp.StatusCode)})
		return
	}
	// the kept counts with it (kept until they were due anyway): the card shows it at once; none kept — CUB's next read
	var k cubKept
	if b, ok, _ := m.store.KV(r.Context(), "cub/"+t); ok && json.Unmarshal(b, &k) == nil && k.Counts != nil {
		k.Counts[typ]++
		if b, err := json.Marshal(k); err == nil {
			m.store.SetKV(r.Context(), "cub/"+t, b)
		}
	}
	core.WriteJSON(w, 200, map[string]any{"ok": true})
}
