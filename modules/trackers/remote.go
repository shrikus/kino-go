package trackers

// A tracker's login done by a person in the server's own browser (Settings → Трекеры → «Войти в браузере»): the
// server opens the site's login page in its Firefox (firefox.go), the client shows the screen as pictures and sends
// back the person's clicks and typing — as the X server's own mouse and keyboard (xtest.go), nothing drives the page;
// they log in themselves — a captcha, Google's pictures — and the session the site gives that browser stays with the
// server, with the browser's User-Agent: the address and the browser the site let in are the ones that search
// afterwards. Whether they are in is asked of the site by the server itself, with the browser's cookies, each time
// they change. The browser keeps to the tracker's site; it closes after a few idle minutes.
//
// The same browser serves a public tracker that asks this server's address for a code from a picture (Torrent.by): an
// admin reads and types it, "done" asks the site whether it still wants one and ends the tracker's rest.
//
//	POST /m/trackers/{tracker}/browser            -> {"token", "width", "height"}   a browser on the login page
//	GET  /m/trackers/{tracker}/browser/frame?token=  the page now (JPEG)
//	GET  /m/trackers/{tracker}/browser/state?token=  {"logged_in", "url"}
//	POST /m/trackers/{tracker}/browser/input      {"token", "type": click|text|key|scroll, "x", "y", "text", "key", "dy"}
//	POST /m/trackers/{tracker}/browser/done       {"token", "force"} -> the account view (the session kept) or {"error"}
//	POST /m/trackers/{tracker}/browser/close      {"token"}

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image/jpeg"
	"io"
	"log/slog"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

const (
	remoteW, remoteH = 1280, 720        // a wide screen's shape: on a laptop the page shrinks least
	remoteIdle       = 10 * time.Minute // no frame asked for so long: closed
	remoteLife       = 15 * time.Minute // at most
	remoteMax        = 2                // browsers at once on the server
)

type remote struct {
	fx            *firefox
	x             *xScreen // its screen, dialled at the first need
	a             *acct
	tracker, user string
	site          *url.URL
	login         string
	seen          time.Time
	mu            sync.Mutex
	cookieSig     string    // the browser's cookies as last asked about
	in            bool      // the site's answer then: logged in
	backAt        time.Time // when keepOnSite last sent the page back: the session file is a second late
	on            bool      // what keepOnSite last read, and when
	readAt        time.Time
}

// screen: the browser's screen (under x.mu)
func (x *remote) screen() (*xScreen, error) {
	if x.x == nil {
		s, err := dialX(x.fx.display)
		if err != nil {
			return nil, err
		}
		x.x = s
	}
	return x.x, nil
}

var remotes = struct {
	sync.Mutex
	m        map[string]*remote
	starting map[string]bool // users whose browser is starting: their slot is held meanwhile
}{m: map[string]*remote{}, starting: map[string]bool{}}

// loginPaths: where a tracker's login form is (else the site's start page, its «Вход» a click away)
var loginPaths = map[string]string{
	"teamhd": "login.php", "rutracker": "forum/login.php", "pornolab": "forum/login.php", "tapochek": "login.php",
	"kinozal": "login.php", "noname-club": "forum/login.php", "lostfilm": "login", "torrentby": "films/", // the page AsksCode asks
}

// remoteSide: the account the asking user logs in for (as for a password: theirs, or the shared one by its owner; a
// code from a picture: any admin)
func (m *Module) remoteSide(w http.ResponseWriter, r *http.Request) (*Tracker, *acct, bool) {
	if kidsRefused(w, r) {
		return nil, nil, false
	}
	t := m.byID[r.PathValue("tracker")]
	if t == nil {
		http.NotFound(w, r)
		return nil, nil, false
	}
	a := t.accountSide(r.Context()) // their own even while the server's is lent
	if !t.allowed(r.Context()) || guestOf(r.Context()) || (a == t.own && !t.mayBrowse(r.Context())) {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "нельзя"})
		return nil, nil, false
	}
	if a.unread {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": errUnread.Error()})
		return nil, nil, false
	}
	return t, a, true
}

// remoteUser: whose browser it is ("" the owner's): the person's, not the account's — admins type a code for one account
func remoteUser(ctx context.Context) string {
	v, owner := ownerOf(ctx)
	if owner {
		return ""
	}
	return v.Name
}

// remoteOf: the asking user's open browser for this tracker
func remoteOf(r *http.Request, t *Tracker, token string) *remote {
	remotes.Lock()
	defer remotes.Unlock()
	x := remotes.m[token]
	if x == nil || x.tracker != t.ID() || x.user != remoteUser(r.Context()) {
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
		x.close()
	}
}

func (x *remote) close() {
	x.mu.Lock()
	if x.x != nil {
		x.x.Close()
	}
	x.mu.Unlock()
	x.fx.stop()
}

var reaping sync.Once // the idle ones closed each minute, from the first browser on

// reapRemotes: the idle and the old ones close
func reapRemotes() {
	remotes.Lock()
	var gone []string
	for k, x := range remotes.m {
		if time.Since(x.seen) > remoteIdle {
			slog.Info("the login browser closed", "module", "trackers", "tracker", x.tracker, "user", x.user, "why", "idle")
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
			go x.close()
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
	reaping.Do(func() {
		go func() {
			for range time.Tick(time.Minute) {
				reapRemotes()
			}
		}()
	})
	user := remoteUser(r.Context())
	if !reserveRemote(user) {
		core.WriteJSON(w, http.StatusTooManyRequests, map[string]string{"error": "браузер сервера сейчас занят — попробуйте через пару минут"})
		return
	}
	defer releaseRemote(user)
	ff, ok := serverFirefox()
	if !ok {
		core.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": errNoBrowser.Error()})
		return
	}
	site := a.s.Base()
	login := site.String()
	if p := loginPaths[t.ID()]; p != "" {
		login = a.s.URL(p)
	}
	life, cancel := context.WithTimeout(context.Background(), remoteLife)
	fx, err := startFirefox(life, ff.path, ff.ua, remoteW, remoteH, login, t.info.CA)
	if err != nil {
		cancel()
		core.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
		return
	}
	stop := fx.stop
	var once sync.Once
	fx.stop = func() { once.Do(func() { stop(); cancel() }) }
	b := make([]byte, 12)
	rand.Read(b)
	token := hex.EncodeToString(b)
	x := &remote{fx: fx, a: a, tracker: t.ID(), user: user, site: site, login: login, seen: time.Now()}
	remotes.Lock()
	remotes.m[token] = x
	remotes.Unlock()
	go func() { // its life ended: gone from the list
		<-fx.exited
		remotes.Lock()
		_, open := remotes.m[token]
		remotes.Unlock()
		if open { // not closed by us: Firefox went away by itself, or its time ran out
			why := "Firefox exited"
			if life.Err() != nil {
				why = "its time ran out"
			}
			t.log.Info("the login browser closed", "user", user, "why", why)
		}
		closeRemote(token)
	}()
	go x.watchSite()
	t.log.Info("a browser for a login opened", "user", user)
	core.WriteJSON(w, 200, map[string]any{"token": token, "width": remoteW, "height": remoteH})
}

// keepOnSite: a page left the tracker's site (a link elsewhere): back (a new tab closed, else the browser's Back) —
// every tab's address read from the session Firefox keeps of itself (under x.mu). Not known where the browser is (the
// session not written yet, or not read for a while): not on the site, nothing is typed there.
func (x *remote) keepOnSite() (on bool) {
	pages, ok := x.fx.pages()
	if !ok { // the file is replaced as it is written: what was read last holds a few seconds
		return x.on && time.Since(x.readAt) < 5*time.Second
	}
	x.on, x.readAt = true, time.Now()
	for _, href := range pages {
		x.on = x.on && x.onSite(href)
	}
	if x.on {
		return true
	}
	if time.Since(x.backAt) < 3*time.Second {
		return false
	}
	x.backAt = time.Now()
	if s, err := x.screen(); err == nil {
		if len(pages) > 1 {
			s.chord(xKeyControl, 'w')
		} else {
			s.chord(xKeyAlt, xKeyLeft)
		}
	}
	return false
}

// onSite: the page is the tracker's (or none yet)
func (x *remote) onSite(href string) bool {
	if href == "" || href == "about:blank" {
		return true
	}
	u, err := url.Parse(href)
	if err != nil {
		return false
	}
	host := strings.TrimPrefix(u.Hostname(), "www.")
	site := strings.TrimPrefix(x.site.Hostname(), "www.")
	return host == site || strings.HasSuffix(host, "."+site)
}

// watchSite keeps the browser on the site for as long as it lives, whether or not anybody asks for its frames
func (x *remote) watchSite() {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-x.fx.exited:
			return
		case <-t.C:
			x.mu.Lock()
			x.keepOnSite()
			x.mu.Unlock()
		}
	}
}

func (m *Module) handleRemoteFrame(w http.ResponseWriter, r *http.Request) {
	t, _, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	x := remoteOf(r, t, r.URL.Query().Get("token"))
	if x == nil {
		http.Error(w, "закрыт", http.StatusGone)
		return
	}
	x.mu.Lock()
	x.keepOnSite()
	var img bytes.Buffer
	scr, err := x.screen()
	if err == nil {
		shot, e := scr.shot()
		if err = e; err == nil {
			err = jpeg.Encode(&img, shot, &jpeg.Options{Quality: 70})
		}
	}
	x.mu.Unlock()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(img.Bytes())
}

// loggedInHTML: a page of a logged-in user — a way out of the account on it (a link, or a script's: RuTracker and
// PornoLab post it from onclick) or the user's name where a guest has none
var loggedInHTML = regexp.MustCompile(`(?i)href="[^"]*(logout|logoff|exit\.php|my_logout)|onclick="[^"]*logout|id="logged-in-username"`)

// loggedIn: whether the browser's session is a logged-in one — asked of the site by the server itself (a session of
// its own with the browser's cookies and User-Agent), again only when the cookies changed (under x.mu)
func (x *remote) loggedIn(ctx context.Context) ([]*http.Cookie, bool) {
	cookies := profileCookies(ctx, x.fx.dir, x.site.Hostname())
	h := sha256.New()
	for _, c := range cookies {
		io.WriteString(h, c.Name+"="+c.Value+";")
	}
	sig := hex.EncodeToString(h.Sum(nil))
	if sig == x.cookieSig || len(cookies) == 0 {
		return cookies, x.in
	}
	x.cookieSig = sig
	probe := x.a.s.forUser("browser-login", Account{UserAgent: x.fx.ua})
	probe.jar.SetCookies(x.site, cookies)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, x.site.String(), nil)
	if err != nil {
		return cookies, false
	}
	_, body, err := probe.do(req)
	x.in = err == nil && loggedInHTML.Match(body)
	return cookies, x.in
}

func (m *Module) handleRemoteState(w http.ResponseWriter, r *http.Request) {
	t, _, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	x := remoteOf(r, t, r.URL.Query().Get("token"))
	if x == nil {
		core.WriteJSON(w, http.StatusGone, map[string]string{"error": "браузер закрыт"})
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 15*time.Second)
	defer done()
	x.mu.Lock()
	in := false
	if !t.mayAskCode() { // a code typed: the person says when (each question to the site may change its picture)
		_, in = x.loggedIn(ctx)
	}
	href := ""
	if pages, _ := x.fx.pages(); len(pages) > 0 {
		href = pages[0]
	}
	x.mu.Unlock()
	core.WriteJSON(w, 200, map[string]any{"logged_in": in, "url": href})
}

func (m *Module) handleRemoteInput(w http.ResponseWriter, r *http.Request) {
	t, _, ok := m.remoteSide(w, r)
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
	x := remoteOf(r, t, req.Token)
	if x == nil {
		core.WriteJSON(w, http.StatusGone, map[string]string{"error": "браузер закрыт"})
		return
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if !x.keepOnSite() { // no clicks and no typing on somebody else's page
		core.WriteJSON(w, http.StatusConflict, map[string]string{"error": "страница ещё открывается или это уже не сайт трекера — попробуйте через пару секунд"})
		return
	}
	scr, err := x.screen()
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	switch req.Type {
	case "click":
		if req.X < 0 || req.Y < 0 || req.X >= remoteW || req.Y >= remoteH {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "мимо страницы"})
			return
		}
		err = scr.move(req.X, req.Y)
		if err == nil {
			time.Sleep(30 * time.Millisecond)
			if err = scr.down(); err == nil {
				time.Sleep(60 * time.Millisecond)
				err = scr.up()
			}
		}
		if err == nil {
			err = scr.sync()
		}
	case "text":
		if len(req.Text) > 500 {
			req.Text = req.Text[:500]
		}
		err = scr.typeText(req.Text)
	case "key":
		ks, ok := xKeys[req.Key]
		if !ok {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "unknown key"})
			return
		}
		err = scr.typeSym(ks)
	case "scroll":
		n := min(max(int(math.Abs(req.DY))/100, 1), 15)
		err = scr.wheel(req.DY > 0, n)
	default:
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad type"})
		return
	}
	if err != nil {
		core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	core.WriteJSON(w, 200, map[string]any{})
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
	x := remoteOf(r, t, req.Token)
	if x == nil {
		core.WriteJSON(w, http.StatusGone, map[string]string{"error": "браузер закрыт — откройте снова"})
		return
	}
	ctx, done := context.WithTimeout(r.Context(), 20*time.Second)
	defer done()
	if t.mayAskCode() {
		asks, err := t.drv.(codeAsker).AsksCode(ctx, t.own.s)
		if err != nil {
			core.WriteJSON(w, http.StatusBadGateway, map[string]string{"error": "сайт не ответил: " + err.Error()})
			return
		}
		if asks {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "сайт всё ещё просит код — введите его на странице и нажмите снова"})
			return
		}
		closeRemote(req.Token)
		t.health.reset()
		t.noteTyped()
		t.log.Info("the code typed in the server's browser: the rest ended", "user", x.user)
		m.codeTyped(ctx, t)
		core.WriteJSON(w, 200, t.accountView(r.Context()))
		return
	}
	x.mu.Lock()
	x.cookieSig = "" // asked again now, whatever was answered before
	cookies, in := x.loggedIn(ctx)
	ua := x.fx.ua
	x.mu.Unlock()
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
	a.lost.Store(false)
	a.loginMu.Unlock()
	if a == t.own {
		t.health.loggedIn()
	}
	t.log.Info("logged in through the server's browser", "user", a.user, "cookies", len(cookies))
	core.WriteJSON(w, 200, t.accountView(r.Context()))
}

func (m *Module) handleRemoteClose(w http.ResponseWriter, r *http.Request) {
	t, _, ok := m.remoteSide(w, r)
	if !ok {
		return
	}
	var req struct{ Token string }
	json.NewDecoder(io.LimitReader(r.Body, 1<<10)).Decode(&req)
	if remoteOf(r, t, req.Token) != nil {
		closeRemote(req.Token)
	}
	core.WriteJSON(w, 200, map[string]any{})
}
