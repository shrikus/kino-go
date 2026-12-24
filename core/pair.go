package core

// Pairing: a device logs in without typing a password (a TV's remote) — it shows a code and a QR code with it; a
// user logged in elsewhere (a phone) confirms the code, and the device is logged in as them, optionally with another
// of their devices' settings (its TorrServer, IPTV playlists, player…). A code lives 10 minutes and is used once.
//
//	POST /api/auth/pair            -> {"code", "token", "expires"}  the new device asks (no session needed; from a
//	                               children's profile: {"pin"}); one live code per device (a new one replaces it),
//	                               10 per client address (IPv6: per /64 network), 500 in all
//	GET  /api/auth/pair/{token}    -> {"state": "wait" | "ok" | "gone"}  it waits; on "ok" it is logged in
//	GET  /api/pair/{code}          {"auto", "kind", "ip", "age"}  what asks: shown before confirming (a code someone
//	                               else's device shows would say so)
//	POST /api/pair                 {"code", "from"?, "as"?}  a logged-in user confirms (from: a device of theirs to
//	                               copy; as: an admin logs the device in as another user — a parent's new box)

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"math/big"
	"net/http"
	"strings"
	"sync"
	"time"
)

type pairing struct {
	token   string
	device  string // the device that asked
	created time.Time
	auto    string // what it is: its name, its kind, its address (shown to whoever confirms)
	kind    string
	ip      string
	user    string // set when confirmed
	from    string // a device whose settings it takes
	kidsOK  bool   // asked from a children's profile with the parents' PIN: it may replace that session
}

type pairings struct {
	mu     sync.Mutex
	byCode map[string]*pairing
}

const (
	pairLife  = 10 * time.Minute
	pairPerIP = 10  // live codes per client address (AddrGroup): a home, an office or a mobile network is one address for many
	pairMax   = 500 // live codes in all
)

func (p *pairings) gc() {
	for c, x := range p.byCode {
		if time.Since(x.created) > pairLife {
			delete(p.byCode, c)
		}
	}
}

// drop: the codes confirmed for user log nobody in any more (their password changed, they were removed)
func (p *pairings) drop(user string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for c, x := range p.byCode {
		if x.user == user {
			delete(p.byCode, c)
		}
	}
}

func digitsOf(s string) string {
	return strings.Map(func(c rune) rune {
		if c >= '0' && c <= '9' {
			return c
		}
		return -1
	}, s)
}

func (a *Auth) pairRoutes(mux *http.ServeMux) {
	p := &a.pairs
	p.byCode = map[string]*pairing{}
	mux.HandleFunc("POST /api/auth/pair", func(w http.ResponseWriter, r *http.Request) {
		if a.throttled(ClientIP(r)) {
			WriteJSON(w, 429, map[string]string{"error": "слишком много попыток, подождите 15 минут"})
			return
		}
		// from a children's profile: logging the device in as somebody else is leaving it
		kids := kidsLocked(r)
		if !a.kidsLeave(w, r) {
			return
		}
		dev := ensureDevice(w, r)
		b := make([]byte, 24)
		rand.Read(b)
		x := &pairing{token: base64.RawURLEncoding.EncodeToString(b), device: dev, created: time.Now(),
			auto: autoName(r.UserAgent()), kind: kindOf(r.UserAgent()), ip: ClientIP(r), kidsOK: kids}
		p.mu.Lock()
		p.gc()
		// a device has one live code: a new one (the login screen again, a code about to expire) replaces it
		perIP := 0
		for c, y := range p.byCode {
			switch {
			case y.device == dev && y.user == "":
				delete(p.byCode, c)
			case AddrGroup(y.ip) == AddrGroup(x.ip):
				perIP++
			}
		}
		// no session is needed to ask: codes are capped per address (a script without cookies is a new device
		// each time) and in all, so nobody fills the six digits for the others
		if perIP >= pairPerIP || len(p.byCode) >= pairMax {
			p.mu.Unlock()
			WriteJSON(w, 429, map[string]string{"error": "QR-код для входа появится через несколько минут. Пока можно войти другим способом"})
			return
		}
		code := ""
		for code == "" || p.byCode[code] != nil {
			n, _ := rand.Int(rand.Reader, big.NewInt(1_000_000))
			code = fmt.Sprintf("%06d", n.Int64())
		}
		p.byCode[code] = x
		p.mu.Unlock()
		WriteJSON(w, 200, map[string]any{"code": code, "token": x.token, "expires": x.created.Add(pairLife).Unix()})
	})
	mux.HandleFunc("GET /api/auth/pair/{token}", func(w http.ResponseWriter, r *http.Request) {
		tok := r.PathValue("token")
		p.mu.Lock()
		p.gc()
		var x *pairing
		var code string
		for c, y := range p.byCode {
			if y.token == tok {
				x, code = y, c
			}
		}
		// a children's profile logged in here since the code was asked: the code does not take it over
		if x == nil || x.device != deviceOf(r) || (kidsLocked(r) && !x.kidsOK) {
			p.mu.Unlock()
			WriteJSON(w, 200, map[string]string{"state": "gone"})
			return
		}
		if x.user == "" {
			p.mu.Unlock()
			w.Header().Set("Cache-Control", "no-store")
			WriteJSON(w, 200, map[string]string{"state": "wait"})
			return
		}
		delete(p.byCode, code)
		p.mu.Unlock()
		if a.user(x.user) == nil {
			WriteJSON(w, 200, map[string]string{"state": "gone"})
			return
		}
		if x.from != "" {
			if src := a.device(x.from); src != nil && src.Settings != nil && a.settingsDevices(x.user) < maxDevicesWithSettings {
				a.changeDevice(r.Context(), x.device, func(d *Device) { d.Settings = src.Settings })
			}
		}
		if err := a.login(w, r, x.user); err != nil {
			WriteJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		a.log.Info("auth: device paired", "user", x.user, "device", x.device, "from", x.from, "ip", ClientIP(r))
		WriteJSON(w, 200, map[string]string{"state": "ok"})
	})
	mux.HandleFunc("GET /api/pair/{code}", func(w http.ResponseWriter, r *http.Request) {
		v, _ := ViewerOf(r.Context())
		ip := ClientIP(r)
		if v.Guest || v.Name == "" || !a.attempt(ip) {
			WriteJSON(w, 403, map[string]string{"error": "нельзя"})
			return
		}
		code := digitsOf(r.PathValue("code"))
		p.mu.Lock()
		p.gc()
		x := p.byCode[code]
		var out map[string]any
		if x != nil && x.user == "" {
			out = map[string]any{"auto": x.auto, "kind": x.kind, "ip": x.ip, "age": int(time.Since(x.created).Seconds())}
		}
		p.mu.Unlock()
		if out == nil {
			a.failed(ip) // guessing codes is throttled as logins are
			WriteJSON(w, 404, map[string]string{"error": "нет такого кода (или он устарел)"})
			return
		}
		a.undo(ip)
		w.Header().Set("Cache-Control", "no-store")
		WriteJSON(w, 200, out)
	})
	mux.HandleFunc("POST /api/pair", func(w http.ResponseWriter, r *http.Request) {
		v, _ := ViewerOf(r.Context())
		ip := ClientIP(r)
		if v.Guest || v.Name == "" {
			WriteJSON(w, 403, map[string]string{"error": "войдите своим именем"})
			return
		}
		if v.Kids {
			WriteJSON(w, 403, map[string]string{"error": "из детского профиля нельзя"})
			return
		}
		if !a.attempt(ip) {
			WriteJSON(w, 429, map[string]string{"error": "слишком много попыток, подождите 15 минут"})
			return
		}
		var req struct{ Code, From, As string }
		readJSON(r, &req)
		as := v.Name
		if req.As != "" && req.As != v.Name {
			if !v.Admin || a.user(req.As) == nil {
				WriteJSON(w, 403, map[string]string{"error": "войти за другого может только администратор"})
				return
			}
			as = req.As
		}
		code := digitsOf(req.Code)
		p.mu.Lock()
		p.gc()
		x := p.byCode[code]
		if x == nil || x.user != "" {
			p.mu.Unlock()
			a.failed(ip)
			WriteJSON(w, 404, map[string]string{"error": "нет такого кода (или он устарел)"})
			return
		}
		if req.From != "" {
			if src := a.device(req.From); src == nil || (src.Users[v.Name] == 0 && !v.Admin) {
				p.mu.Unlock()
				WriteJSON(w, 404, map[string]string{"error": "нет такого устройства"})
				return
			}
		}
		x.user, x.from = as, req.From
		p.mu.Unlock()
		a.undo(ip)
		WriteJSON(w, 200, map[string]any{})
	})
}
