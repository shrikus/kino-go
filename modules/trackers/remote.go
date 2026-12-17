package trackers

// A tracker's login done by a person in the server's own browser (Settings → Трекеры → «Войти в браузере»): the
// server opens the site's login page in its Chromium, the client shows the page as pictures and sends back the
// person's clicks and typing; they log in themselves — a captcha, Google's pictures — and the session the site gives
// that browser stays with the server, with the browser's User-Agent: the address and the browser the site let in
// are the ones that search afterwards. The browser keeps to the tracker's site; it closes after a few idle minutes.
//
//	POST /m/trackers/{tracker}/browser            -> {"token", "width", "height"}   a browser on the login page
//	GET  /m/trackers/{tracker}/browser/frame?token=  the page now (JPEG)
//	GET  /m/trackers/{tracker}/browser/state?token=  {"logged_in", "url"}
//	POST /m/trackers/{tracker}/browser/input      {"token", "type": click|text|key|scroll, "x", "y", "text", "key", "dy"}
//	POST /m/trackers/{tracker}/browser/done       {"token", "force"} -> the account view (the session kept) or {"error"}
//	POST /m/trackers/{tracker}/browser/close      {"token"}

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

const (
	remoteW, remoteH = 1100, 760
	remoteIdle       = 5 * time.Minute  // no frame asked for so long: closed
	remoteLife       = 15 * time.Minute // at most
	remoteMax        = 2                // browsers at once on the server
)

type remote struct {
	ch            *chrome
	tracker, user string
	site          *url.URL
	login         string
	seen          time.Time
	mu            sync.Mutex
}

var remotes = struct {
	sync.Mutex
	m        map[string]*remote
	starting map[string]bool // users whose browser is starting: their slot is held meanwhile
}{m: map[string]*remote{}, starting: map[string]bool{}}

// loginPaths: where a tracker's login form is (else the site's start page, its «Вход» a click away)
var loginPaths = map[string]string{
	"teamhd": "login.php", "rutracker": "forum/login.php", "pornolab": "forum/login.php", "tapochek": "login.php",
	"kinozal": "login.php", "noname-club": "forum/login.php", "lostfilm": "login",
}

// remoteSide: the account the asking user logs in for (as for a password: theirs, or the shared one by its owner)
func (m *Module) remoteSide(w http.ResponseWriter, r *http.Request) (*Tracker, *acct, bool) {
	t := m.byID[r.PathValue("tracker")]
	if t == nil {
		http.NotFound(w, r)
		return nil, nil, false
	}
	a := t.accountSide(r.Context()) // their own even while the server's is lent
	if !t.allowed(r.Context()) || guestOf(r.Context()) || (a == t.own && !ownerOrNobody(r.Context())) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "нельзя"})
		return nil, nil, false
	}
	return t, a, true
}

// remoteOf: the asking user's open browser for this tracker
func remoteOf(r *http.Request, t *Tracker, a *acct, token string) *remote {
	remotes.Lock()
	defer remotes.Unlock()
	x := remotes.m[token]
	if x == nil || x.tracker != t.ID() || x.user != a.user {
		return nil
	}
	x.seen = time.Now()
	return x
}

func closeRemote(token string) {
	remotes.Lock()
	x := remotes.m[token]
	delete(remotes.m, token)
	remotes.Unlock()
	if x != nil {
		x.ch.stop()
	}
}

// reapRemotes: the idle and the old ones close
func reapRemotes() {
	remotes.Lock()
	var gone []string
	for k, x := range remotes.m {
		if time.Since(x.seen) > remoteIdle {
			gone = append(gone, k)
		}
	}
	remotes.Unlock()
	for _, k := range gone {
		closeRemote(k)
	}
}

// reserveRemote: a slot for user's browser — theirs open closed first (one per person, any tracker's); the slot is
// held (counted with the open ones) until releaseRemote, by when the browser is in the list or failed: two starts at
// once never both pass the check
func reserveRemote(user string) bool {
	remotes.Lock()
	defer remotes.Unlock()
	for k, x := range remotes.m {
		if x.user == user {
			delete(remotes.m, k)
			if x.ch != nil {
				go x.ch.stop()
			}
		}
	}
	if remotes.starting[user] || len(remotes.m)+len(remotes.starting) >= remoteMax {
		return false
	}
	remotes.starting[user] = true
	return true
}

func releaseRemote(user string) {
	remotes.Lock()
	delete(remotes.starting, user)
	remotes.Unlock()
}

func (m *Module) handleRemoteStart(w http.ResponseWriter, r *http.Request) {
	t, a, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	reapRemotes()
	if !reserveRemote(a.user) {
		core.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "браузер сервера сейчас занят — попробуйте через пару минут"})
		return
	}
	defer releaseRemote(a.user)
	life, cancel := context.WithTimeout(context.Background(), remoteLife)
	ch, err := startChrome(life, remoteW, remoteH)
	if err != nil {
		cancel()
		core.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	stop := ch.stop
	var once sync.Once
	ch.stop = func() { once.Do(func() { stop(); cancel() }) }
	site := a.s.Base
	login := site.String()
	if p := loginPaths[t.ID()]; p != "" {
		login = a.s.URL(p)
	}
	ctx, done := context.WithTimeout(r.Context(), 30*time.Second)
	defer done()
	if err := ch.c.call(ctx, ch.page, "Page.navigate", map[string]any{"url": login}, nil); err != nil {
		ch.stop()
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "сайт не открылся: " + err.Error()})
		return
	}
	ch.c.waitFor(ctx, ch.page, `document.readyState === 'complete'`, 15*time.Second)
	b := make([]byte, 12)
	rand.Read(b)
	token := hex.EncodeToString(b)
	remotes.Lock()
	remotes.m[token] = &remote{ch: ch, tracker: t.ID(), user: a.user, site: site, login: login, seen: time.Now()}
	remotes.Unlock()
	go func() { <-ch.stopped; closeRemote(token) }() // its life ended: gone from the list
	t.log.Info("a browser for a login opened", "user", a.user)
	core.WriteJSON(w, 200, map[string]any{"token": token, "width": remoteW, "height": remoteH})
}

// keepOnSite: the page left the tracker's site (a link elsewhere): back to the login page
func (x *remote) keepOnSite(ctx context.Context) string {
	var href string
	x.ch.c.eval(ctx, x.ch.page, `location.href`, &href)
	u, err := url.Parse(href)
	if err != nil || href == "about:blank" {
		return href
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	site := strings.TrimPrefix(x.site.Hostname(), "www.")
	if host != site && !strings.HasSuffix(host, "."+site) {
		x.ch.c.call(ctx, x.ch.page, "Page.navigate", map[string]any{"url": x.login}, nil)
	}
	return href
}

func (m *Module) handleRemoteFrame(w http.ResponseWriter, r *http.Request) {
	t, a, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	x := remoteOf(r, t, a, r.URL.Query().Get("token"))
	if x == nil {
		http.Error(w, "закрыт", http.StatusGone)
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 15*time.Second)
	defer done()
	x.mu.Lock()
	x.keepOnSite(ctx)
	var shot struct {
		Data string `json:"data"`
	}
	err := x.ch.c.call(ctx, x.ch.page, "Page.captureScreenshot", map[string]any{"format": "jpeg", "quality": 70}, &shot)
	x.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	img, _ := base64.StdEncoding.DecodeString(shot.Data)
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(img)
}

// loggedInJS: a page of a logged-in user — a way out of the account on it (a link, or a script's: RuTracker and PornoLab
// post it from onclick) or the user's name where a guest has none
const loggedInJS = `!!document.querySelector('a[href*="logout"], a[href*="logoff"], a[href*="exit.php"], a[href*="my_logout"], ` +
	`a[onclick*="logout"], #logged-in-username')`

func (m *Module) handleRemoteState(w http.ResponseWriter, r *http.Request) {
	t, a, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	x := remoteOf(r, t, a, r.URL.Query().Get("token"))
	if x == nil {
		core.WriteJSON(w, http.StatusGone, map[string]string{"error": "браузер закрыт"})
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 10*time.Second)
	defer done()
	x.mu.Lock()
	var in bool
	x.ch.c.eval(ctx, x.ch.page, loggedInJS, &in)
	var href string
	x.ch.c.eval(ctx, x.ch.page, `location.href`, &href)
	x.mu.Unlock()
	core.WriteJSON(w, 200, map[string]any{"logged_in": in, "url": href})
}

func (m *Module) handleRemoteInput(w http.ResponseWriter, r *http.Request) {
	t, a, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	var req struct {
		Token string  `json:"token"`
		Type  string  `json:"type"`
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
		Text  string  `json:"text"`
		Key   string  `json:"key"`
		DY    float64 `json:"dy"`
	}
	if json.NewDecoder(io.LimitReader(r.Body, 8<<10)).Decode(&req) != nil {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	x := remoteOf(r, t, a, req.Token)
	if x == nil {
		core.WriteJSON(w, http.StatusGone, map[string]string{"error": "браузер закрыт"})
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 10*time.Second)
	defer done()
	c, p := x.ch.c, x.ch.page
	x.mu.Lock()
	defer x.mu.Unlock()
	switch req.Type {
	case "click":
		c.call(ctx, p, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": req.X, "y": req.Y}, nil)
		c.call(ctx, p, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": req.X, "y": req.Y, "button": "left", "clickCount": 1}, nil)
		c.call(ctx, p, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": req.X, "y": req.Y, "button": "left", "clickCount": 1}, nil)
	case "text":
		if len(req.Text) > 500 {
			req.Text = req.Text[:500]
		}
		c.call(ctx, p, "Input.insertText", map[string]any{"text": req.Text}, nil)
	case "key":
		k, ok := remoteKeys[req.Key]
		if !ok {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown key"})
			return
		}
		down := map[string]any{"type": "keyDown", "key": req.Key, "code": k.code, "windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk}
		if req.Key == "Enter" {
			down["text"] = "\r"
		}
		c.call(ctx, p, "Input.dispatchKeyEvent", down, nil)
		c.call(ctx, p, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "key": req.Key, "code": k.code, "windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk}, nil)
	case "scroll":
		c.call(ctx, p, "Input.dispatchMouseEvent", map[string]any{"type": "mouseWheel", "x": remoteW / 2, "y": remoteH / 2, "deltaX": 0, "deltaY": req.DY}, nil)
	default:
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad type"})
		return
	}
	core.WriteJSON(w, 200, map[string]any{})
}

var remoteKeys = map[string]struct {
	code string
	vk   int
}{
	"Enter": {"Enter", 13}, "Backspace": {"Backspace", 8}, "Tab": {"Tab", 9}, "Escape": {"Escape", 27},
	"ArrowLeft": {"ArrowLeft", 37}, "ArrowUp": {"ArrowUp", 38}, "ArrowRight": {"ArrowRight", 39}, "ArrowDown": {"ArrowDown", 40},
	"Delete": {"Delete", 46},
}

func (m *Module) handleRemoteDone(w http.ResponseWriter, r *http.Request) {
	t, a, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	var req struct {
		Token string
		Force bool // the person says they are in: the session kept though the page shows no sign we know
	}
	json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req)
	x := remoteOf(r, t, a, req.Token)
	if x == nil {
		core.WriteJSON(w, http.StatusGone, map[string]string{"error": "браузер закрыт — откройте снова"})
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 20*time.Second)
	defer done()
	x.mu.Lock()
	var in bool
	x.ch.c.eval(ctx, x.ch.page, loggedInJS, &in)
	cookies, err := x.ch.cookies(ctx, x.site.String())
	ua := x.ch.ua
	x.mu.Unlock()
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if (!in && !req.Force) || len(cookies) == 0 {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "сайт ещё не пустил — войдите на странице и нажмите снова"})
		return
	}
	closeRemote(req.Token)
	// the session as the browser got it, its User-Agent from now on; a cookie typed before no longer goes out over it
	a.loginMu.Lock()
	a.s.clearCookies(ctx)
	a.s.useBrowser(ctx, ua, cookies)
	acc := a.s.account()
	acc.Cookie = ""
	acc.UserAgent = ua // shown with the account: the browser its session is bound to
	a.s.setAccount(acc)
	t.saveAccount(ctx, a, acc)
	a.loginBlocked, a.loginAt, a.loginErr = time.Time{}, time.Now(), nil
	a.loginMu.Unlock()
	if a == t.own {
		t.health.loggedIn()
	}
	t.log.Info("logged in through the server's browser", "user", a.user, "cookies", len(cookies))
	core.WriteJSON(w, 200, t.accountView(r.Context()))
}

func (m *Module) handleRemoteClose(w http.ResponseWriter, r *http.Request) {
	t, a, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	var req struct{ Token string }
	json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req)
	if remoteOf(r, t, a, req.Token) != nil {
		closeRemote(req.Token)
	}
	core.WriteJSON(w, 200, map[string]any{})
}
