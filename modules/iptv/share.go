package iptv

// Shared playlists: an admin's playlist marked «общий» (Settings → Администрирование → Общие плейлисты ТВ) goes to the users an admin shares the TV with
// (Settings → Администрирование → Пользователи, a user's card), on every device of theirs, next to the device's own. Its address stays
// hidden from them: they get its key only, and its streams through the server (a ticket in the link: a box's player
// has no session) — the m3u8 rewritten so every part of it goes through the server too.
//
//	GET    /m/iptv/shared             an admin: [{key, name, url, epg}] the shared ones; a user it is shared with:
//	                                  [{key, name}] (opened, loaded here); anybody else: []
//	POST   /m/iptv/shared             (admin) {url, epg, name, on}  a playlist shared, or no longer
//	GET    /m/iptv/share?user=        (admin) {on}  whether the TV is shared with the user
//	POST   /m/iptv/share              (admin) {user, on}
//	GET    /m/iptv/stream/{name}?t=   a stream through the server (the ticket says which; no login)

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/modules/limit"
)

// A playlist once shared stays restricted after it is unshared (KV restricted/<key>): its key went to users, and a
// key alone was always enough for the channels — after an unshare it would hand them the provider's links. Such a key
// opens to an admin and to those who open the playlist from its address themselves.

// sharedPL: a playlist an admin shares (KV shared/<key>)
type sharedPL struct {
	Key  string `json:"key"`
	Name string `json:"name"`
	URL  string `json:"url"`
	EPG  string `json:"epg,omitempty"`
	By   string `json:"by"` // the admin who shared it
	At   int64  `json:"at"`
}

const (
	ticketLife = 12 * time.Hour // a stream's link works this long; every refetch of an m3u8 gives its parts fresh ones
	maxStreams = 64             // streams through the server at once (a ticket holder opening many: refused)
	maxList    = 2 << 20        // an m3u8 read no further
)

// streamsOf: a user's streams through the server at once (a player asks for a few pieces together, a home has a few TVs)
var streamsOf = limit.Slots{Max: 16}

// loadShares: the shared playlists and the users they go to, from the store (Init)
func (m *Module) loadShares(ctx context.Context) {
	m.shared, m.shareTo, m.restricted = map[string]sharedPL{}, map[string]bool{}, map[string]bool{}
	m.streams = make(chan struct{}, maxStreams)
	rs, _ := m.store.KVPrefix(ctx, "restricted/")
	for k := range rs {
		m.restricted[strings.TrimPrefix(k, "restricted/")] = true
	}
	all, _ := m.store.KVPrefix(ctx, "shared/")
	for _, b := range all {
		var p sharedPL
		if json.Unmarshal(b, &p) == nil && p.Key != "" {
			m.shared[p.Key] = p
		}
	}
	users, _ := m.store.KVPrefix(ctx, "shareto/")
	for k := range users {
		m.shareTo[strings.TrimPrefix(k, "shareto/")] = true
	}
}

// mayOpen: whether ctx's user may see the playlist of key — anybody unless it is shared; then an admin, a user it is
// shared with, or one who opened it from its address themselves (m.mu held)
func (m *Module) mayOpen(v core.Viewer, key string) bool {
	_, shared := m.shared[key]
	if !shared && !m.restricted[key] {
		return true
	}
	if v.Admin || (shared && v.Name != "" && !v.Guest && m.shareTo[v.Name]) {
		return true
	}
	s := m.sources[key]
	return s != nil && v.Name != "" && s.users[v.Name]
}

// hidden: whether ctx's user gets the playlist's streams through the server — a shared one, to a user who does not
// know its address (not an admin, not one who opened it themselves); m.mu held
func (m *Module) hidden(v core.Viewer, key string) bool {
	if _, ok := m.shared[key]; (!ok && !m.restricted[key]) || v.Admin {
		return false
	}
	s := m.sources[key]
	return s == nil || !s.users[v.Name]
}

func (m *Module) handleShared(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	w.Header().Set("Cache-Control", "no-store")
	m.mu.RLock()
	list := make([]sharedPL, 0, len(m.shared))
	for _, p := range m.shared {
		list = append(list, p)
	}
	to := m.shareTo[v.Name]
	m.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool { return list[i].At < list[j].At })
	type item struct {
		Key  string `json:"key"`
		Name string `json:"name"`
		URL  string `json:"url,omitempty"`
		EPG  string `json:"epg,omitempty"`
	}
	out := []item{}
	switch {
	case v.Admin:
		for _, p := range list {
			out = append(out, item{p.Key, p.Name, p.URL, p.EPG})
		}
	case !v.Guest && v.Name != "" && to:
		// opened here as the admin who shared it (the home network allowed, as for them), the address never sent
		ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
		defer cancel()
		for _, p := range list {
			if _, err := m.open(ctx, p.URL, p.EPG, opener{name: p.By, lan: true, warm: true}); err == nil {
				out = append(out, item{Key: p.Key, Name: p.Name})
			}
		}
	}
	core.WriteJSON(w, 200, out)
}

func (m *Module) handleSetShared(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	if !v.Admin {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только администратор"})
		return
	}
	var req struct {
		URL, EPG, Name string
		On             bool
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req); err != nil {
		core.WriteJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	req.URL, req.EPG, req.Name = strings.TrimSpace(req.URL), strings.TrimSpace(req.EPG), strings.TrimSpace(req.Name)
	if !validURL(req.URL) || (req.EPG != "" && !validURL(req.EPG)) {
		core.WriteJSON(w, 400, map[string]string{"error": "ссылка вида http(s)://…"})
		return
	}
	key := keyOf(req.URL, req.EPG)
	if !req.On {
		m.mu.Lock()
		delete(m.shared, key)
		m.mu.Unlock()
		m.store.DeleteKV(r.Context(), "shared/"+key)
		core.WriteJSON(w, 200, map[string]any{"key": key, "on": false})
		return
	}
	if req.Name == "" {
		req.Name = "IPTV"
	}
	p := sharedPL{Key: key, Name: req.Name, URL: req.URL, EPG: req.EPG, By: v.Name, At: time.Now().Unix()}
	b, _ := json.Marshal(p)
	if err := m.store.SetKV(r.Context(), "shared/"+key, b); err != nil {
		core.WriteJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	m.store.SetKV(r.Context(), "restricted/"+key, []byte("1")) // for good: its key goes to users now
	m.mu.Lock()
	m.shared[key] = p
	m.restricted[key] = true
	m.mu.Unlock()
	core.WriteJSON(w, 200, map[string]any{"key": key, "on": true})
}

func (m *Module) handleShare(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	if !v.Admin {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только администратор"})
		return
	}
	m.mu.RLock()
	on := m.shareTo[r.URL.Query().Get("user")]
	m.mu.RUnlock()
	core.WriteJSON(w, 200, map[string]bool{"on": on})
}

func (m *Module) handleSetShare(w http.ResponseWriter, r *http.Request) {
	v, _ := core.ViewerOf(r.Context())
	if !v.Admin {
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
		m.store.SetKV(r.Context(), "shareto/"+req.User, []byte("1"))
	} else {
		m.store.DeleteKV(r.Context(), "shareto/"+req.User)
	}
	m.mu.Lock()
	if req.On {
		m.shareTo[req.User] = true
	} else {
		delete(m.shareTo, req.User)
	}
	m.mu.Unlock()
	core.WriteJSON(w, 200, map[string]bool{"on": req.On})
}

// shareForget / shareRename: a removed user's sharing goes, a renamed one's follows
func (m *Module) shareForget(ctx context.Context, user string) {
	m.store.DeleteKV(ctx, "shareto/"+user)
	m.mu.Lock()
	delete(m.shareTo, user)
	m.mu.Unlock()
}

func (m *Module) shareRename(ctx context.Context, from, to string) {
	m.mu.Lock()
	on := m.shareTo[from]
	delete(m.shareTo, from)
	if on {
		m.shareTo[to] = true
	}
	m.mu.Unlock()
	if on {
		m.store.DeleteKV(ctx, "shareto/"+from)
		m.store.SetKV(ctx, "shareto/"+to, []byte("1"))
	}
}

// --- tickets: a stream's address sealed (AES-GCM with the server's own key), the link it travels in says nothing

type ticket struct {
	U string `json:"u"`           // the provider's address
	E int64  `json:"e"`           // valid until (unix)
	L bool   `json:"l,omitempty"` // the home network allowed: the admin's own playlist points there (its host only)
	K string `json:"k"`           // the shared playlist's key and the user it was given to: checked at every request,
	N string `json:"n"`           // so unsharing or taking the TV from the user stops their links at once
}

// sealer: the key, made once and kept (links survive a restart)
func (m *Module) sealer(ctx context.Context) (cipher.AEAD, error) {
	m.sealMu.Lock()
	defer m.sealMu.Unlock()
	if m.aead != nil {
		return m.aead, nil
	}
	key, ok, _ := m.store.KV(ctx, "ticketkey")
	if !ok || len(key) != 32 {
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		if err := m.store.SetKV(ctx, "ticketkey", key); err != nil {
			return nil, err
		}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	m.aead, err = cipher.NewGCM(block)
	return m.aead, err
}

func (m *Module) seal(ctx context.Context, t ticket) (string, error) {
	a, err := m.sealer(ctx)
	if err != nil {
		return "", err
	}
	plain, _ := json.Marshal(t)
	nonce := make([]byte, a.NonceSize())
	rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(a.Seal(nonce, nonce, plain, nil)), nil
}

func (m *Module) unseal(ctx context.Context, s string) (ticket, bool) {
	var t ticket
	a, err := m.sealer(ctx)
	if err != nil {
		return t, false
	}
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || len(b) < a.NonceSize() {
		return t, false
	}
	plain, err := a.Open(nil, b[:a.NonceSize()], b[a.NonceSize():], nil)
	if err != nil || json.Unmarshal(plain, &t) != nil || !validURL(t.U) || time.Now().Unix() > t.E {
		return t, false
	}
	return t, true
}

// streamLink: the server's link to a stream — its name keeps the address's extension (a player tells HLS by it)
func (m *Module) streamLink(ctx context.Context, base string, t ticket) (string, error) {
	u := t.U
	t.E = time.Now().Add(ticketLife).Unix()
	tok, err := m.seal(ctx, t)
	if err != nil {
		return "", err
	}
	name := "s"
	if p, err := url.Parse(u); err == nil {
		if ext := strings.ToLower(path.Ext(p.Path)); len(ext) > 1 && len(ext) <= 5 {
			name += ext
		}
	}
	return strings.TrimRight(base, "/") + "/m/iptv/stream/" + name + "?t=" + tok, nil
}

var uriAttr = regexp.MustCompile(`URI="([^"]+)"`)

// rewrite: an m3u8 with every address in it (the media lines, URI="…" of its tags) made the server's link, resolved
// against where the list came from. The home network stays allowed only for the same host as the list's (an address
// the provider's answer names elsewhere never reaches it); an address that cannot be made a link is dropped, never
// handed on as it is
func (m *Module) rewrite(ctx context.Context, body []byte, from *url.URL, base string, t ticket) []byte {
	link := func(ref string) string {
		r, err := url.Parse(strings.TrimSpace(ref))
		if err != nil {
			return ""
		}
		abs := from.ResolveReference(r)
		c := t
		c.U = abs.String()
		c.L = t.L && strings.EqualFold(abs.Host, from.Host)
		l, err := m.streamLink(ctx, base, c)
		if err != nil {
			return ""
		}
		return l
	}
	var out bytes.Buffer
	for _, line := range strings.Split(strings.ReplaceAll(string(body), "\r\n", "\n"), "\n") {
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			out.WriteString(line)
		case strings.HasPrefix(t, "#"):
			out.WriteString(uriAttr.ReplaceAllStringFunc(line, func(x string) string {
				return `URI="` + link(uriAttr.FindStringSubmatch(x)[1]) + `"`
			}))
		default:
			out.WriteString(link(t))
		}
		out.WriteByte('\n')
	}
	return out.Bytes()
}

// streamClient: the way to providers for a stream — the source's (the home network only for an admin's playlist),
// with no time limit on the whole answer (a live channel runs for hours), but on its first byte
func (m *Module) streamClient(lan bool) *http.Client {
	c := m.client(lan)
	tr := c.Transport
	if t, ok := tr.(*http.Transport); ok {
		t = t.Clone()
		t.ResponseHeaderTimeout = 20 * time.Second
		tr = t
	}
	return &http.Client{Transport: tr, CheckRedirect: c.CheckRedirect}
}

// mediaType: what a stream's answer may say it is — media, a list, subtitles; anything else (a page, a script)
// goes as bytes, never run on KinoGo's own site
func mediaType(ct string) string {
	l := strings.ToLower(strings.TrimSpace(ct))
	for _, p := range []string{"video/", "audio/", "application/vnd.apple.mpegurl", "application/x-mpegurl", "application/mp2t",
		"application/octet-stream", "text/vtt", "application/mp4"} {
		if strings.HasPrefix(l, p) {
			return ct
		}
	}
	return "application/octet-stream"
}

func (m *Module) handleStream(w http.ResponseWriter, r *http.Request) {
	t, ok := m.unseal(r.Context(), r.URL.Query().Get("t"))
	if ok {
		// still theirs: the playlist still shared, and with them
		m.mu.RLock()
		_, shared := m.shared[t.K]
		ok = shared && m.shareTo[t.N]
		m.mu.RUnlock()
	}
	if !ok {
		http.Error(w, "link expired", http.StatusForbidden)
		return
	}
	leave, ok := streamsOf.Take(t.N)
	if !ok {
		http.Error(w, "too many streams", http.StatusTooManyRequests)
		return
	}
	defer leave()
	select {
	case m.streams <- struct{}{}:
		defer func() { <-m.streams }()
	default:
		http.Error(w, "too many streams", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox")
	m.hush(2 * time.Minute) // the subscription's connections go to the stream, not to frames
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, t.U, nil)
	if err != nil {
		http.Error(w, "bad link", http.StatusBadRequest)
		return
	}
	req.Header.Set("User-Agent", userAgent)
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	resp, err := m.streamClient(t.L).Do(req)
	if err != nil {
		http.Error(w, "the provider does not answer", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	head, _ := br.Peek(64)
	head = bytes.TrimLeft(bytes.TrimPrefix(head, []byte("\xef\xbb\xbf")), " \t\r\n")
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	list := strings.Contains(ct, "mpegurl") || strings.HasSuffix(strings.ToLower(resp.Request.URL.Path), ".m3u8") ||
		bytes.HasPrefix(head, []byte("#EXTM3U"))
	if list && resp.StatusCode != http.StatusOK { // a list's error page: not handed on (it may name addresses)
		http.Error(w, "the provider refused", http.StatusBadGateway)
		return
	}
	if list {
		body, err := io.ReadAll(io.LimitReader(br, maxList))
		if err != nil {
			http.Error(w, "the provider broke off", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Header().Set("Cache-Control", "no-store")
		w.Write(m.rewrite(r.Context(), body, resp.Request.URL, core.BaseURL("", r), t))
		return
	}
	for _, h := range []string{"Content-Length", "Content-Range", "Accept-Ranges"} {
		if x := resp.Header.Get(h); x != "" {
			w.Header().Set(h, x)
		}
	}
	w.Header().Set("Content-Type", mediaType(resp.Header.Get("Content-Type")))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, br)
}
