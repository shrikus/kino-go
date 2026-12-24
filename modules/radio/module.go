// Package radio: internet radio — a list of stations an admin loads once (Settings → Администрирование → Радио сервера: a JSON file, Radio
// Record's own list or a plain one), the same for every user of the server. The server keeps the list, hands its
// stations' logos from its cache, and passes an http stream through itself: a page on https may not play http. A
// station's stream is passed only for a station on the list (the server is no open proxy).
//
//	GET    /m/radio/stations          {"stations": [{id, title, tooltip, genres, logo, stream}], "genres": [names]}
//	POST   /m/radio/stations          the file (JSON, up to 8 MB; admins) -> {"count"}
//	DELETE /m/radio/stations          the list gone (admins)
//	GET    /m/radio/logo/{id}         a station's logo (cached a month)
//	GET    /m/radio/stream/{id}       a station's http stream, through the server
//	GET    /m/radio/share?user=       (admin) {on}  whether the user has the radio (everybody unless switched off;
//	                                  the guest login: user "guest")
//	POST   /m/radio/share             (admin) {user, on}
//
// A user the radio is switched off for gets no stations ({"stations": [], "off": true}), no logos and no streams.
// Formats: Radio Record's ({"result": {"stations": [...]}} or {"stations": [...]}: title, tooltip, genre[].name,
// stream_320 / stream_128 / stream_64 / stream_hls, icon_fill_white / icon_fill_colored / icon_gray), or a plain
// list [{"title"|"name", "stream"|"url", "logo"|"icon"|"image", "genre"|"genres"}].
package radio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io"
	"mime"
	"net/http"
	"net/netip"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/limit"
)

func init() { core.Register("radio", func() core.Module { return &Module{} }) }

const ua = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

const kvKey = "stations"

// Station: a station as the server keeps it
type Station struct {
	ID      string   `json:"id"`
	Title   string   `json:"title"`
	Tooltip string   `json:"tooltip,omitempty"`
	Genres  []string `json:"genres,omitempty"`
	Logo    string   `json:"logo,omitempty"`    // its address upstream
	Streams []string `json:"streams,omitempty"` // best first: the highest bit rate, then lower, then HLS
}

type Module struct {
	h     *core.Host
	logos *cache.Namespace
	pol   cache.Policy
	// the stations' addresses are not ours: logos and streams go out only to public addresses (redirects followed,
	// each checked) — a station the admin listed by a home address (http://192.168.1.5:8000/…) may reach the home
	// network, never the server itself (loopback, link-local)
	client, clientHome *http.Client // logos
	stream, streamHome *http.Client // streams: no time limit, a stream runs for hours
}

// via: the client for a station's address u — the home one only for an address given as a home network's
func via(public, home *http.Client, u string) *http.Client {
	if p, err := url.Parse(u); err == nil {
		if ip, err := netip.ParseAddr(p.Hostname()); err == nil && ip.Unmap().IsPrivate() {
			return home
		}
	}
	return public
}

// streamTypes: what a station's answer may be served as; anything else (a page, an SVG) goes as audio/mpeg
func streamType(ct string) string {
	mt, _, _ := mime.ParseMediaType(ct)
	switch {
	case strings.HasPrefix(mt, "audio/") && !strings.Contains(mt, "html") && !strings.Contains(mt, "xml"),
		mt == "application/ogg", mt == "application/vnd.apple.mpegurl", mt == "application/x-mpegurl",
		mt == "video/mp2t", mt == "audio/aac":
		return mt
	}
	return "audio/mpeg"
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "radio", Name: "Radio", Version: "1"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	m.h = h
	m.logos = h.Cache("logo")
	m.pol = cache.Policy{Fresh: 30 * 24 * time.Hour, Keep: 365 * 24 * time.Hour, Negative: time.Hour, Timeout: 15 * time.Second}
	m.client, m.clientHome = core.OutboundFollow(false, 15*time.Second), core.OutboundFollow(true, 15*time.Second)
	m.stream, m.streamHome = core.OutboundFollow(false, 0), core.OutboundFollow(true, 0)
	r := h.HTTP()
	r.HandleFunc("GET /stations", m.handleList)
	r.HandleFunc("POST /stations", m.handleLoad)
	r.HandleFunc("DELETE /stations", m.handleClear)
	r.HandleFunc("GET /logo/{id}", m.handleLogo)
	r.HandleFunc("GET /stream/{id}", m.handleStream)
	r.HandleFunc("GET /share", m.handleShare)
	r.HandleFunc("POST /share", m.handleSetShare)
	core.OnUserRemoved(func(ctx context.Context, user string) { h.Store().DeleteKV(ctx, "off/"+user) })
	core.OnUserRenamed(func(ctx context.Context, from, to string) {
		if _, off, _ := h.Store().KV(ctx, "off/"+from); off {
			h.Store().DeleteKV(ctx, "off/"+from)
			h.Store().SetKV(ctx, "off/"+to, []byte("1"))
		}
	})
	return nil
}

// on: whether ctx's user has the radio — an admin always, anybody else unless an admin switched it off for them
func (m *Module) on(ctx context.Context) bool {
	v, ok := core.ViewerOf(ctx)
	if !ok {
		return false
	}
	if v.Admin {
		return true
	}
	_, off, _ := m.h.Store().KV(ctx, "off/"+v.Name)
	return !off
}

func (m *Module) handleShare(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только администратор"})
		return
	}
	_, off, _ := m.h.Store().KV(r.Context(), "off/"+r.URL.Query().Get("user"))
	core.WriteJSON(w, 200, map[string]bool{"on": !off})
}

func (m *Module) handleSetShare(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только администратор"})
		return
	}
	var req struct {
		User string
		On   bool
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req); err != nil || req.User == "" {
		core.WriteJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	if req.On {
		m.h.Store().DeleteKV(r.Context(), "off/"+req.User)
	} else {
		m.h.Store().SetKV(r.Context(), "off/"+req.User, []byte("1"))
	}
	core.WriteJSON(w, 200, map[string]bool{"on": req.On})
}

func (m *Module) stations(ctx context.Context) []Station {
	data, ok, _ := m.h.Store().KV(ctx, kvKey)
	if !ok {
		return nil
	}
	var list []Station
	json.Unmarshal(data, &list)
	return list
}

func (m *Module) station(ctx context.Context, id string) (Station, bool) {
	for _, s := range m.stations(ctx) {
		if s.ID == id {
			return s, true
		}
	}
	return Station{}, false
}

func admin(r *http.Request) bool {
	v, ok := core.ViewerOf(r.Context())
	return ok && v.Admin
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	type out struct {
		ID      string   `json:"id"`
		Title   string   `json:"title"`
		Tooltip string   `json:"tooltip,omitempty"`
		Genres  []string `json:"genres,omitempty"`
		Logo    string   `json:"logo,omitempty"`
		Stream  string   `json:"stream"`
	}
	list := []out{}
	if !m.on(r.Context()) { // switched off for this user (Settings → Администрирование → Пользователи)
		w.Header().Set("Cache-Control", "no-store")
		core.WriteJSON(w, 200, map[string]any{"stations": list, "genres": []string{}, "off": true})
		return
	}
	seen := map[string]bool{}
	var genres []string
	for _, s := range m.stations(r.Context()) {
		if len(s.Streams) == 0 {
			continue
		}
		o := out{ID: s.ID, Title: s.Title, Tooltip: s.Tooltip, Genres: s.Genres, Stream: s.Streams[0]}
		if s.Logo != "" { // its source in the address: a new list's logo is a new address (the browser keeps them a day)
			h := fnv.New32a()
			h.Write([]byte(s.Logo))
			o.Logo = "/m/radio/logo/" + url.PathEscape(s.ID) + "?v=" + strconv.FormatUint(uint64(h.Sum32()), 36)
		}
		if strings.HasPrefix(s.Streams[0], "http://") { // a page on https may not play it: through the server
			o.Stream = "/m/radio/stream/" + url.PathEscape(s.ID)
		}
		list = append(list, o)
		for _, g := range s.Genres {
			if !seen[g] {
				seen[g] = true
				genres = append(genres, g)
			}
		}
	}
	sort.Strings(genres)
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, map[string]any{"stations": list, "genres": genres})
}

func (m *Module) handleLoad(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "список станций загружает администратор"})
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 8<<20))
	if err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	list, err := parse(body)
	if err != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	data, _ := json.Marshal(list)
	if err := m.h.Store().SetKV(r.Context(), kvKey, data); err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	m.h.Log().Info("stations loaded", "count", len(list))
	core.WriteJSON(w, 200, map[string]int{"count": len(list)})
}

func (m *Module) handleClear(w http.ResponseWriter, r *http.Request) {
	if !admin(r) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "нельзя"})
		return
	}
	m.h.Store().DeleteKV(r.Context(), kvKey)
	core.WriteJSON(w, 200, map[string]int{"count": 0})
}

func (m *Module) handleLogo(w http.ResponseWriter, r *http.Request) {
	s, ok := m.station(r.Context(), r.PathValue("id"))
	if !ok || s.Logo == "" || !m.on(r.Context()) {
		http.NotFound(w, r)
		return
	}
	data, _, err := m.logos.Get(r.Context(), s.Logo, m.pol, func(ctx context.Context) ([]byte, error) { return m.fetch(ctx, s.Logo) })
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	ct := http.DetectContentType(data)
	if strings.Contains(strings.ToLower(s.Logo), ".svg") || strings.HasPrefix(strings.TrimSpace(string(data[:min(len(data), 64)])), "<svg") {
		ct = "image/svg+xml"
	}
	if !strings.HasPrefix(ct, "image/") {
		http.NotFound(w, r) // a station's "logo" that is a page or a script: not served as anything
		return
	}
	core.Untrusted(w)
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(data)
}

func (m *Module) fetch(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", ua)
	resp, err := via(m.client, m.clientHome, u).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 4<<20))
}

// listening: the streams of one listener at once (a home's devices; a station switched before the last one closed)
var listening = limit.Slots{Max: 6}

// handleStream passes a station's stream on as it comes (an ICY stream too: its metadata is not asked for)
func (m *Module) handleStream(w http.ResponseWriter, r *http.Request) {
	s, ok := m.station(r.Context(), r.PathValue("id"))
	if !ok || len(s.Streams) == 0 || !m.on(r.Context()) {
		http.NotFound(w, r)
		return
	}
	leave, ok := listening.Take(limit.Who(r))
	if !ok {
		http.Error(w, "слишком много потоков сразу", http.StatusTooManyRequests)
		return
	}
	defer leave()
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, s.Streams[0], nil)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	req.Header.Set("User-Agent", ua)
	resp, err := via(m.stream, m.streamHome, s.Streams[0]).Do(req)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		http.Error(w, "HTTP "+strconv.Itoa(resp.StatusCode), http.StatusBadGateway)
		return
	}
	core.Untrusted(w) // the bytes are the station's: opened by themselves on this origin they run nothing
	w.Header().Set("Content-Type", streamType(resp.Header.Get("Content-Type")))
	w.Header().Set("Cache-Control", "no-store")
	fl, _ := w.(http.Flusher)
	buf := make([]byte, 32<<10)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if fl != nil {
				fl.Flush()
			}
		}
		if err != nil {
			return
		}
	}
}

// parse reads a stations file: Radio Record's list or a plain one
func parse(body []byte) ([]Station, error) {
	var raw any
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("не JSON: %v", err)
	}
	items := find(raw)
	if items == nil {
		return nil, errors.New("в файле нет списка станций")
	}
	var out []Station
	ids := map[string]bool{}
	for i, it := range items {
		o, ok := it.(map[string]any)
		if !ok {
			continue
		}
		s := Station{
			Title:   first(o, "title", "name", "short_title"),
			Tooltip: first(o, "tooltip", "description"),
			Logo:    absURL(first(o, "icon_fill_white", "icon_fill_colored", "logo", "icon", "image", "favicon", "icon_gray")), // white: one look on the dark screen
		}
		for _, k := range []string{"stream_320", "stream_128", "stream_64", "stream", "url", "url_resolved", "stream_hls"} {
			if u := absURL(str(o[k])); u != "" && !contains(s.Streams, u) {
				s.Streams = append(s.Streams, u)
			}
		}
		s.Genres = genres(o["genre"])
		if len(s.Genres) == 0 {
			s.Genres = genres(o["genres"])
		}
		if s.Title == "" || len(s.Streams) == 0 {
			continue
		}
		id := first(o, "prefix", "id", "stationuuid")
		if id == "" || ids[id] {
			id = strconv.Itoa(i + 1)
		}
		ids[id] = true
		s.ID = id
		out = append(out, s)
	}
	if len(out) == 0 {
		return nil, errors.New("в файле нет станций с потоком")
	}
	return out, nil
}

// find: the list of stations — the value itself, or under "stations" (possibly inside "result")
func find(v any) []any {
	switch x := v.(type) {
	case []any:
		return x
	case map[string]any:
		if s, ok := x["stations"].([]any); ok {
			return s
		}
		if r, ok := x["result"]; ok {
			return find(r)
		}
	}
	return nil
}

func genres(v any) []string {
	var out []string
	switch x := v.(type) {
	case []any:
		for _, g := range x {
			switch y := g.(type) {
			case string:
				out = append(out, strings.TrimSpace(y))
			case map[string]any:
				if n := str(y["name"]); n != "" {
					out = append(out, n)
				}
			}
		}
	case string:
		for _, g := range strings.Split(x, ",") {
			if g = strings.TrimSpace(g); g != "" {
				out = append(out, g)
			}
		}
	}
	return out
}

func first(o map[string]any, keys ...string) string {
	for _, k := range keys {
		if s := str(o[k]); s != "" {
			return s
		}
	}
	return ""
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

// absURL: an http(s) address, or "" (a page's own path is no stream or logo of ours)
func absURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	return u.String()
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
