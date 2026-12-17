package trackers

// browserLogin: a site's login done in a real browser — the Chromium that comes with FlareSolverr — for a site whose
// form wants Google's «Я не робот» (TeamHD): the browser fills the form, ticks the box (Google lets a browser at a
// home address through without pictures, mostly), sends it, and hands back the session's cookies and its own
// User-Agent; the server then searches with both, so the site sees the same browser it let in. FlareSolverr's API
// clicks nothing, so the browser is driven directly, over --remote-debugging-pipe (no port opened).

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// chromePath: a Chromium on this server — KINO_CHROME, FlareSolverr's own (install.sh), the Docker image's
func chromePath() string {
	for _, p := range []string{os.Getenv("KINO_CHROME"), "/opt/flaresolverr/_internal/chrome/chrome", "/usr/bin/chromium",
		"/usr/bin/chromium-browser", "/usr/bin/google-chrome", "/usr/bin/google-chrome-stable"} {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// startXvfb: a screen of w×h for a browser that is not headless (Cloudflare's and Google's checks see a headless one and
// never let it through, a person's clicks or not); "" when the server has no Xvfb (FlareSolverr's installs bring it) or
// KINO_CHROME_HEADLESS=1. Its end with ctx.
func startXvfb(ctx context.Context, w, h int) string {
	if os.Getenv("KINO_CHROME_HEADLESS") == "1" {
		return ""
	}
	path, err := exec.LookPath("Xvfb")
	if err != nil {
		return ""
	}
	pr, pw, err := os.Pipe()
	if err != nil {
		return ""
	}
	defer pr.Close()
	// -displayfd: it picks a free display itself and writes its number to fd 3
	cmd := exec.CommandContext(ctx, path, "-displayfd", "3", "-screen", "0", fmt.Sprintf("%dx%dx24", w, h), "-nolisten", "tcp")
	cmd.ExtraFiles = []*os.File{pw}
	if err := cmd.Start(); err != nil {
		pw.Close()
		return ""
	}
	pw.Close()
	go cmd.Wait()
	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(pr).ReadString('\n')
		got <- strings.TrimSpace(line)
	}()
	select {
	case n := <-got:
		if n == "" {
			return ""
		}
		return ":" + n
	case <-time.After(5 * time.Second):
		cmd.Process.Kill()
		return ""
	}
}

var errNoChrome = errors.New("для входа нужен браузер на сервере — он ставится вместе с FlareSolverr (или укажите путь в KINO_CHROME)")

// errCaptchaPictures: Google asked for pictures — a person's work
var errCaptchaPictures = errors.New("Google попросил выбрать картинки («Я не робот») — войдите позже или задайте cookie из браузера")

// browserForm: a login page and how to fill it
type browserForm struct {
	URL      string // the login page
	User     string // the login field (a CSS selector)
	Pass     string // the password field
	LoggedIn string // a CSS selector present on a page only when logged in
}

type cdpMsg struct {
	ID        int             `json:"id"`
	Method    string          `json:"method"`
	SessionID string          `json:"sessionId"`
	Result    json.RawMessage `json:"result"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type cdp struct {
	mu   sync.Mutex // one command at a time (a remote browser's frames and clicks come together)
	in   io.Writer
	msgs chan cdpMsg
	id   int
}

// call: one DevTools command (session "" — the browser itself) and its answer
func (c *cdp) call(ctx context.Context, session, method string, params, out any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.id++
	m := map[string]any{"id": c.id, "method": method}
	if params != nil {
		m["params"] = params
	}
	if session != "" {
		m["sessionId"] = session
	}
	b, _ := json.Marshal(m)
	if _, err := c.in.Write(append(b, 0)); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case r, ok := <-c.msgs:
			if !ok {
				return errors.New("браузер закрылся")
			}
			if r.ID != c.id {
				continue // an event, or an older answer
			}
			if r.Error != nil {
				return fmt.Errorf("%s: %s", method, r.Error.Message)
			}
			if out != nil {
				return json.Unmarshal(r.Result, out)
			}
			return nil
		}
	}
}

// eval: a script's value in the page
func (c *cdp) eval(ctx context.Context, session, js string, out any) error {
	var r struct {
		Result struct {
			Value json.RawMessage `json:"value"`
		} `json:"result"`
		ExceptionDetails *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := c.call(ctx, session, "Runtime.evaluate", map[string]any{"expression": js, "returnByValue": true, "awaitPromise": true}, &r); err != nil {
		return err
	}
	if r.ExceptionDetails != nil {
		return errors.New("script: " + r.ExceptionDetails.Text)
	}
	if out != nil && len(r.Result.Value) > 0 {
		return json.Unmarshal(r.Result.Value, out)
	}
	return nil
}

// waitFor: a script turns true within d
func (c *cdp) waitFor(ctx context.Context, session, js string, d time.Duration) bool {
	end := time.Now().Add(d)
	for time.Now().Before(end) {
		var ok bool
		if c.eval(ctx, session, "!!("+js+")", &ok) == nil && ok {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(400 * time.Millisecond):
		}
	}
	return false
}

// chrome: a browser on the server with one page, driven over its pipe
type chrome struct {
	c       *cdp
	page    string // the page's DevTools session
	ua      string // its User-Agent as a browser's, not a headless one's
	stop    func()
	dir     string
	stopped chan struct{}
}

// startChrome: a browser for ctx's lifetime (its end closes it), a page of w×h with a browser's own User-Agent
func startChrome(ctx context.Context, w, h int) (*chrome, error) {
	path := chromePath()
	if path == "" {
		return nil, errNoChrome
	}
	proxy := egressAddr()
	if proxy == "" {
		return nil, errors.New("браузер: нет выхода в сеть")
	}
	ctx, cancel := context.WithCancel(ctx)
	dir, err := os.MkdirTemp("", "kino-browser-")
	if err != nil {
		cancel()
		return nil, err
	}
	// fd 3: what the browser reads, fd 4: what it writes (--remote-debugging-pipe)
	toChrome, ourIn, err := os.Pipe()
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	ourOut, fromChrome, err := os.Pipe()
	if err != nil {
		cancel()
		os.RemoveAll(dir)
		toChrome.Close()
		ourIn.Close()
		return nil, err
	}
	args := []string{"--no-sandbox", "--disable-gpu", "--disable-dev-shm-usage", "--no-first-run", "--no-default-browser-check",
		"--mute-audio", fmt.Sprintf("--window-size=%d,%d", w, h), "--window-position=0,0", "--lang=ru-RU", "--accept-lang=ru-RU,ru",
		"--disable-blink-features=AutomationControlled", "--user-data-dir=" + dir, "--remote-debugging-pipe",
		// out only through egress (public addresses only), loopback included; no UDP of its own (WebRTC, QUIC)
		"--proxy-server=http://" + proxy, "--proxy-bypass-list=<-loopback>",
		"--force-webrtc-ip-handling-policy=disable_non_proxied_udp", "--disable-quic"}
	display := startXvfb(ctx, w, h)
	if display == "" {
		args = append(args, "--headless=new", "about:blank")
	} else {
		args = append(args, "--test-type", "--app=about:blank") // a window of the page alone: no toolbar, no warning bar
	}
	cmd := exec.CommandContext(ctx, path, args...)
	if display != "" {
		cmd.Env = append(os.Environ(), "DISPLAY="+display)
	}
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		toChrome.Close()
		fromChrome.Close()
		ourIn.Close()
		ourOut.Close()
		return nil, fmt.Errorf("браузер не запустился: %w", err)
	}
	toChrome.Close()
	fromChrome.Close()
	ch := &chrome{c: &cdp{in: ourIn, msgs: make(chan cdpMsg, 64)}, dir: dir, stopped: make(chan struct{})}
	var once sync.Once
	ch.stop = func() {
		once.Do(func() {
			cancel()
			ourIn.Close()
			cmd.Wait()
			ourOut.Close()
			os.RemoveAll(dir)
		})
	}
	go func() {
		<-ctx.Done()
		select {
		case <-ch.stopped:
		default:
			close(ch.stopped)
		}
	}()
	go func() {
		r := bufio.NewReaderSize(ourOut, 4<<20)
		for {
			b, err := r.ReadBytes(0)
			if err != nil {
				close(ch.c.msgs)
				return
			}
			var m cdpMsg
			if json.Unmarshal(b[:len(b)-1], &m) != nil {
				continue
			}
			if m.ID != 0 {
				ch.c.msgs <- m // an answer: somebody waits for it
				continue
			}
			select {
			case ch.c.msgs <- m:
			default: // an event nobody waits for
			}
		}
	}()
	c := ch.c
	var ver struct {
		UserAgent string `json:"userAgent"`
	}
	if err := c.call(ctx, "", "Browser.getVersion", nil, &ver); err != nil {
		ch.stop()
		return nil, err
	}
	headless := strings.Contains(ver.UserAgent, "HeadlessChrome/")
	ch.ua = strings.Replace(ver.UserAgent, "HeadlessChrome/", "Chrome/", 1)
	// the page the browser opened with (a window's own: a new one would be another window); a new one if none yet
	var tgt struct {
		TargetID string `json:"targetId"`
	}
	for i := 0; i < 10 && tgt.TargetID == ""; i++ {
		var list struct {
			TargetInfos []struct {
				TargetID string `json:"targetId"`
				Type     string `json:"type"`
			} `json:"targetInfos"`
		}
		c.call(ctx, "", "Target.getTargets", nil, &list)
		for _, t := range list.TargetInfos {
			if t.Type == "page" {
				tgt.TargetID = t.TargetID
				break
			}
		}
		if tgt.TargetID == "" {
			time.Sleep(100 * time.Millisecond)
		}
	}
	if tgt.TargetID == "" {
		if err := c.call(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, &tgt); err != nil {
			ch.stop()
			return nil, err
		}
	}
	var att struct {
		SessionID string `json:"sessionId"`
	}
	if err := c.call(ctx, "", "Target.attachToTarget", map[string]any{"targetId": tgt.TargetID, "flatten": true}, &att); err != nil {
		ch.stop()
		return nil, err
	}
	ch.page = att.SessionID
	if headless { // a browser's name, not a headless one's (a page on a screen says its own)
		c.call(ctx, ch.page, "Emulation.setUserAgentOverride", map[string]any{"userAgent": ch.ua, "acceptLanguage": "ru-RU,ru;q=0.9"}, nil)
	}
	c.call(ctx, ch.page, "Emulation.setDeviceMetricsOverride", map[string]any{"width": w, "height": h, "deviceScaleFactor": 1, "mobile": false}, nil)
	return ch, nil
}

// cookies: the browser's cookies for a site
func (ch *chrome) cookies(ctx context.Context, site string) ([]*http.Cookie, error) {
	var got struct {
		Cookies []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"cookies"`
	}
	if err := ch.c.call(ctx, ch.page, "Network.getCookies", map[string]any{"urls": []string{site}}, &got); err != nil {
		return nil, err
	}
	var out []*http.Cookie
	for _, ck := range got.Cookies {
		out = append(out, &http.Cookie{Name: ck.Name, Value: ck.Value, Path: "/"})
	}
	return out, nil
}

func browserLogin(ctx context.Context, f browserForm, user, pass string) ([]*http.Cookie, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	ch, err := startChrome(ctx, 1280, 900)
	if err != nil {
		return nil, "", err
	}
	defer ch.stop()
	c, s, ua := ch.c, ch.page, ch.ua
	if err := c.call(ctx, s, "Page.navigate", map[string]any{"url": f.URL}, nil); err != nil {
		return nil, "", err
	}
	if !c.waitFor(ctx, s, `document.querySelector(`+jsq(f.Pass)+`)`, 30*time.Second) {
		return nil, "", errors.New("страница входа не открылась")
	}
	fill := `(() => { const set = (sel, v) => { const e = document.querySelector(sel); e.focus(); e.value = v;
		e.dispatchEvent(new Event('input', {bubbles: true})); e.dispatchEvent(new Event('change', {bubbles: true})) };
		set(` + jsq(f.User) + `, ` + jsq(user) + `); set(` + jsq(f.Pass) + `, ` + jsq(pass) + `); return true })()`
	if err := c.eval(ctx, s, fill, nil); err != nil {
		return nil, "", err
	}
	// «Я не робот»: the box sits 28×39 px into reCAPTCHA's frame
	if c.waitFor(ctx, s, `document.querySelector('iframe[title*="reCAPTCHA"]')`, 15*time.Second) {
		var r []float64
		c.eval(ctx, s, `(() => { const b = document.querySelector('iframe[title*="reCAPTCHA"]').getBoundingClientRect(); return [b.left, b.top] })()`, &r)
		if len(r) == 2 {
			x, y := r[0]+28, r[1]+39
			c.call(ctx, s, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x - 40, "y": y - 20}, nil)
			time.Sleep(300 * time.Millisecond)
			c.call(ctx, s, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil)
			c.call(ctx, s, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": 1}, nil)
			c.call(ctx, s, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": 1}, nil)
		}
		if !c.waitFor(ctx, s, `(document.getElementById('g-recaptcha-response') || {}).value`, 20*time.Second) {
			return nil, "", errCaptchaPictures
		}
	}
	if err := c.eval(ctx, s, `document.querySelector(`+jsq(f.Pass)+`).form.submit()`, nil); err != nil {
		return nil, "", err
	}
	if !c.waitFor(ctx, s, `document.readyState === 'complete' && document.querySelector(`+jsq(f.LoggedIn)+`)`, 30*time.Second) {
		var why string
		c.eval(ctx, s, `(document.querySelector('.alert, .alert-danger, .error, td.text') || document.body || {}).innerText || document.title`, &why)
		why = strings.TrimSpace(why)
		if len(why) > 200 {
			why = why[:200]
		}
		if why == "" {
			why = "сайт не пустил"
		}
		return nil, "", errors.New("вход не удался: " + why)
	}
	out, err := ch.cookies(ctx, f.URL)
	if err != nil {
		return nil, "", err
	}
	if len(out) == 0 {
		return nil, "", errors.New("вход прошёл, но сайт не дал cookies")
	}
	return out, ua, nil
}

// jsq: a string as a JavaScript literal
func jsq(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// useBrowser: a session as a browser got it — its cookies, and its User-Agent from now on (kept like FlareSolverr's)
func (s *Session) useBrowser(ctx context.Context, ua string, cookies []*http.Cookie) {
	s.mu.Lock()
	s.ua = ua
	s.mu.Unlock()
	s.store.SetKV(ctx, "ua/"+s.key, []byte(ua))
	s.jar.SetCookies(s.Base, cookies)
	s.saveCookies(ctx)
}
