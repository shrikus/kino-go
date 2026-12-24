package trackers

// The server's own solving of a check in front of a site — Cloudflare's («Один момент…», RuTracker's) and a site's own
// Turnstile gate (Pornolab's challenge.php) — in Firefox, the way a person passes it: Firefox is started with the page
// on a virtual screen (Xvfb) and nothing drives it. No browser protocol is opened (Turnstile tells a browser under
// DevTools or WebDriver and answers 600010 to its click, a real mouse's or not), no script runs in the page: the
// screen is read through the X server (xtest.go), Turnstile's box is found on it by its look and ticked with the X
// server's mouse, and the cookies the site sets are read from the profile's own cookie file. Firefox lives for one
// solving only; one at a time on the whole server.

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// firefoxPath: a Firefox on this server — KINO_FIREFOX, the system's (the Docker image's, install.sh's)
func firefoxPath() string {
	for _, p := range []string{os.Getenv("KINO_FIREFOX"), "/usr/bin/firefox-esr", "/usr/bin/firefox"} {
		if p == "" {
			continue
		}
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

type firefoxSolver struct {
	path string
	ua   string // Firefox's own User-Agent, set as its override so the server's requests carry exactly it
	log  *slog.Logger
}

// serverFirefox: the server's Firefox and its User-Agent, looked up once; ok false when it has no Firefox or no Xvfb
var serverFirefox = sync.OnceValues(func() (firefoxInfo, bool) {
	p := firefoxPath()
	if p == "" {
		return firefoxInfo{}, false
	}
	if _, err := exec.LookPath("Xvfb"); err != nil {
		return firefoxInfo{}, false
	}
	ua, err := firefoxUA(p)
	if err != nil {
		slog.Warn("Firefox found, its version not", "path", p, "err", err)
		return firefoxInfo{}, false
	}
	return firefoxInfo{path: p, ua: ua}, true
})

type firefoxInfo struct{ path, ua string }

// hasFirefox: the server can open its browser (to log in by hand, to pass the checks)
func hasFirefox() bool {
	_, ok := serverFirefox()
	return ok
}

// newSolver: the server's solver of the checks in front of the sites, nil when the server has no Firefox (the checks
// then stay unsolved)
func newSolver(log *slog.Logger) challengeSolver {
	ff, ok := serverFirefox()
	if !ok {
		return nil
	}
	return &firefoxSolver{path: ff.path, ua: ff.ua, log: log}
}

// errNoBrowser: what a check or a login in the browser meets on a server without one
var errNoBrowser = errors.New("нужен браузер на сервере — Firefox и Xvfb (они есть в образе Docker и ставятся install.sh; или укажите путь в KINO_FIREFOX)")

var firefoxVersion = regexp.MustCompile(`Firefox (\d+)\.`)

// firefoxUA: the User-Agent this Firefox has of itself on Linux (its major version in both places)
func firefoxUA(path string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "--version").Output()
	if err != nil {
		return "", err
	}
	m := firefoxVersion.FindSubmatch(out)
	if m == nil {
		return "", fmt.Errorf("version %q", bytes.TrimSpace(out))
	}
	v := string(m[1]) + ".0"
	return "Mozilla/5.0 (X11; Linux x86_64; rv:" + v + ") Gecko/20100101 Firefox/" + v, nil
}

// firefoxPrefs: a profile's settings — out only through egress (public addresses only, loopback included; no QUIC,
// no WebRTC of its own), Russian first, none of a first start's pages, no telemetry or updates of its own
func firefoxPrefs(proxy, ua string) string {
	host, port, _ := net.SplitHostPort(proxy)
	prefs := [][2]string{
		{"network.proxy.type", "1"}, {"network.proxy.http", q(host)}, {"network.proxy.http_port", port},
		{"network.proxy.ssl", q(host)}, {"network.proxy.ssl_port", port}, {"network.proxy.no_proxies_on", `""`},
		{"network.proxy.allow_hijacking_localhost", "true"}, {"network.http.http3.enable", "false"},
		{"media.peerconnection.ice.proxy_only", "true"}, {"network.dns.disablePrefetch", "true"},
		{"general.useragent.override", q(ua)}, {"intl.accept_languages", `"ru-RU, ru, en-US, en"`},
		{"browser.shell.checkDefaultBrowser", "false"}, {"browser.startup.homepage_override.mstone", `"ignore"`},
		{"browser.aboutwelcome.enabled", "false"}, {"startup.homepage_welcome_url", `""`},
		{"browser.startup.firstrunSkipsHomepage", "true"}, {"datareporting.policy.dataSubmissionEnabled", "false"},
		{"datareporting.healthreport.uploadEnabled", "false"}, {"toolkit.telemetry.reportingpolicy.firstRun", "false"},
		{"app.update.auto", "false"}, {"app.normandy.enabled", "false"}, {"browser.sessionstore.resume_from_crash", "false"},
		{"network.captive-portal-service.enabled", "false"}, {"network.connectivity-service.enabled", "false"},
		{"browser.safebrowsing.malware.enabled", "false"}, {"browser.safebrowsing.phishing.enabled", "false"},
		{"extensions.pocket.enabled", "false"}, {"browser.newtabpage.enabled", "false"},
		{"browser.sessionstore.interval", "1000"},
		{"browser.sessionstore.resume_session_once", "false"},
		// no file dialogs: Firefox runs as KinoGo does and could be told to upload the database (Firefox 124+)
		{"widget.disable_file_pickers", "true"},
		// a page's new window opens as a tab, one asked for as a popup too: keepOnSite closes tabs
		{"browser.link.open_newwindow", "3"}, {"browser.link.open_newwindow.restriction", "0"},
		{"browser.tabs.closeWindowWithLastTab", "false"}, // a Ctrl+W on the last tab never ends the browser
	}
	var b strings.Builder
	for _, p := range prefs {
		fmt.Fprintf(&b, "user_pref(%q, %s);\n", p[0], p[1])
	}
	return b.String()
}

func q(s string) string { return fmt.Sprintf("%q", s) }

func (fs *firefoxSolver) solve(ctx context.Context, target string) ([]*http.Cookie, string, error) {
	u, err := url.Parse(target)
	if err != nil {
		return nil, "", err
	}
	select {
	case solving <- struct{}{}:
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	defer func() { <-solving }()
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	fx, err := startFirefox(ctx, fs.path, fs.ua, 1280, 900, target, "")
	if err != nil {
		return nil, "", err
	}
	defer fx.stop()
	dir, display, exited := fx.dir, fx.display, fx.exited
	start := time.Now()
	var clicked time.Time
	clicks, sawBox := 0, false
	for {
		select {
		case <-ctx.Done():
			if sawBox {
				return nil, "", fmt.Errorf("проверка не пропустила браузер сервера (%d клик.)", clicks)
			}
			return nil, "", errors.New("проверка не пройдена за 90 с")
		case <-exited:
			return nil, "", errors.New("Firefox закрылся сам")
		case <-time.After(time.Second):
		}
		cookies := profileCookies(ctx, dir, u.Hostname())
		if hasClearance(cookies) {
			time.Sleep(1500 * time.Millisecond) // the site's other cookies come with the page after the check
			if more := profileCookies(ctx, dir, u.Hostname()); len(more) >= len(cookies) {
				cookies = more
			}
			fs.log.Info("challenge passed", "host", u.Host, "took", time.Since(start).Round(100*time.Millisecond),
				"clicks", clicks, "browser", "firefox")
			return cookies, fs.ua, nil
		}
		if !sawBox && time.Since(start) > 30*time.Second {
			return nil, "", errors.New("проверка не прошла сама и не показала галочку")
		}
		// Turnstile's box when it shows one, ticked; again after a while (the widget answers a click within seconds)
		if time.Since(start) < 3*time.Second || time.Since(clicked) < 6*time.Second || clicks >= 5 {
			continue
		}
		x, err := dialX(display)
		if err != nil {
			continue
		}
		img, err := x.shot()
		if err == nil {
			if bx, by, ok := turnstileCheckbox(img); ok {
				sawBox = true
				if err := humanClick(x, float64(bx), float64(by)); err == nil {
					clicked, clicks = time.Now(), clicks+1
					fs.log.Info("challenge: the box ticked", "host", u.Host, "try", clicks)
				}
			}
		}
		x.Close()
	}
}

// firefox: a Firefox on its own virtual screen with its own profile, nothing driving it
type firefox struct {
	dir, display, ua string
	exited           chan struct{}
	stop             func() // closes it (its content processes too), its screen and its profile
}

// startFirefox: Firefox on a new virtual screen of w×h, the page alone on it (kiosk: no bars), at addr; its end with
// ctx or stop. ca: the site's own certificates file (certs.go), known to the profile
func startFirefox(ctx context.Context, path, ua string, w, h int, addr, ca string) (*firefox, error) {
	proxy := egressAddr()
	if proxy == "" {
		return nil, errors.New("браузер: нет выхода в сеть")
	}
	ctx, cancel := context.WithCancel(ctx)
	dir, err := os.MkdirTemp("", "kino-firefox-")
	if err != nil {
		cancel()
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "user.js"), []byte(firefoxPrefs(proxy, ua)), 0o600); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, err
	}
	if ca != "" {
		if err := profileCerts(ctx, dir, ca); err != nil {
			slog.Warn("the browser goes without the site's certificates", "module", "trackers", "err", err)
		}
	}
	display := startXvfb(ctx, w, h)
	if display == "" {
		cancel()
		os.RemoveAll(dir)
		return nil, errors.New("нет виртуального экрана (Xvfb) для браузера")
	}
	cmd := exec.Command(path, "--no-remote", "--profile", dir, "--width", fmt.Sprint(w), "--height", fmt.Sprint(h),
		"--kiosk", addr)
	cmd.Env = append(os.Environ(), "DISPLAY="+display, "HOME="+dir, "XDG_CACHE_HOME="+filepath.Join(dir, "cache"),
		"MOZ_CRASHREPORTER_DISABLE=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} // Firefox and its content processes, ended together
	if err := cmd.Start(); err != nil {
		cancel()
		os.RemoveAll(dir)
		return nil, fmt.Errorf("Firefox не запустился: %w", err)
	}
	fx := &firefox{dir: dir, display: display, ua: ua, exited: make(chan struct{})}
	go func() { cmd.Wait(); close(fx.exited) }()
	var once sync.Once
	fx.stop = func() {
		once.Do(func() {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM)
			select {
			case <-fx.exited:
			case <-time.After(5 * time.Second):
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-fx.exited
			}
			cancel() // the screen
			os.RemoveAll(dir)
		})
	}
	go func() {
		select {
		case <-ctx.Done():
			fx.stop()
		case <-fx.exited:
			fx.stop()
		}
	}()
	return fx, nil
}

// pages: the addresses open now, every window's and tab's ("" — a tab with none yet), from the session Firefox keeps of
// itself (written each second: browser.sessionstore.interval); false: not read (before the first write)
func (fx *firefox) pages() ([]string, bool) {
	b, err := os.ReadFile(filepath.Join(fx.dir, "sessionstore-backups", "recovery.jsonlz4"))
	if err != nil {
		return nil, false
	}
	data, err := mozLz4(b)
	if err != nil {
		return nil, false
	}
	var st struct {
		Windows []struct {
			Tabs []struct {
				Index   int `json:"index"`
				Entries []struct {
					URL string `json:"url"`
				} `json:"entries"`
			} `json:"tabs"`
		} `json:"windows"`
	}
	if json.Unmarshal(data, &st) != nil {
		return nil, false
	}
	var out []string
	for _, w := range st.Windows {
		for _, t := range w.Tabs {
			href := ""
			if n := len(t.Entries); n > 0 { // no index, or a wrong one: the last page
				if t.Index < 1 || t.Index > n {
					t.Index = n
				}
				href = t.Entries[t.Index-1].URL
			}
			out = append(out, href)
		}
	}
	return out, len(out) > 0
}

// mozLz4: Firefox's compressed JSON — "mozLz40\0", the size unpacked (4 bytes), one LZ4 block
func mozLz4(b []byte) ([]byte, error) {
	if len(b) < 12 || string(b[:8]) != "mozLz40\x00" {
		return nil, errors.New("not mozlz4")
	}
	size := int(binary.LittleEndian.Uint32(b[8:]))
	if size > 64<<20 {
		return nil, errors.New("mozlz4: too large")
	}
	return lz4Block(b[12:], size)
}

// lz4Block: one LZ4 block unpacked (literals and back-references, as the format has them)
func lz4Block(src []byte, size int) ([]byte, error) {
	dst := make([]byte, 0, size)
	i := 0
	for i < len(src) {
		token := src[i]
		i++
		lit := int(token >> 4)
		if lit == 15 {
			for i < len(src) {
				b := src[i]
				i++
				lit += int(b)
				if b != 255 {
					break
				}
			}
		}
		if i+lit > len(src) {
			return nil, errors.New("lz4: literals past the end")
		}
		dst = append(dst, src[i:i+lit]...)
		i += lit
		if i >= len(src) {
			break // the last sequence has literals only
		}
		if i+2 > len(src) {
			return nil, errors.New("lz4: no offset")
		}
		off := int(src[i]) | int(src[i+1])<<8
		i += 2
		if off == 0 || off > len(dst) {
			return nil, errors.New("lz4: a bad offset")
		}
		n := int(token & 15)
		if n == 15 {
			for i < len(src) {
				b := src[i]
				i++
				n += int(b)
				if b != 255 {
					break
				}
			}
		}
		n += 4
		if len(dst)+n > size {
			return nil, errors.New("lz4: longer than said")
		}
		from := len(dst) - off
		for k := 0; k < n; k++ { // byte by byte: a match may overlap what it writes
			dst = append(dst, dst[from+k])
		}
	}
	return dst, nil
}

// profileCookies: a Firefox profile's cookies of a host and its parent domains, read from a copy of its cookie file
// (the running Firefox holds the file locked; its newest writes are in the -wal beside it, copied too)
func profileCookies(ctx context.Context, profile, host string) []*http.Cookie {
	snap, err := os.MkdirTemp("", "kino-cookies-")
	if err != nil {
		return nil
	}
	defer os.RemoveAll(snap)
	for _, f := range []string{"cookies.sqlite", "cookies.sqlite-wal"} {
		b, err := os.ReadFile(filepath.Join(profile, f))
		if err != nil {
			if f == "cookies.sqlite" {
				return nil // no cookie yet
			}
			continue
		}
		os.WriteFile(filepath.Join(snap, f), b, 0o600)
	}
	db, err := sql.Open("sqlite", "file:"+filepath.Join(snap, "cookies.sqlite"))
	if err != nil {
		return nil
	}
	defer db.Close()
	rows, err := db.QueryContext(ctx, `SELECT name, value, host FROM moz_cookies`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*http.Cookie
	for rows.Next() {
		var name, value, h string
		if rows.Scan(&name, &value, &h) != nil {
			continue
		}
		d := strings.TrimPrefix(h, ".")
		if host == d || strings.HasSuffix(host, "."+d) {
			out = append(out, &http.Cookie{Name: name, Value: value, Path: "/"})
		}
	}
	return out
}

// turnstileCheckbox: where Turnstile's check box is on a screen, when the widget shows it (not while it checks or
// once it is done): the widget is a light box ~300×65 with a 1 px grey border (#d9d9d9 on its straight edges), the
// box a 24 px square with a dark grey frame (#4a4a4a) ~9 px in from the widget's left edge, at half its height.
func turnstileCheckbox(img *image.RGBA) (int, int, bool) {
	b := img.Bounds()
	grey := func(x, y int, lo, hi uint8) bool {
		i := img.PixOffset(x, y)
		r, g, bl := img.Pix[i], img.Pix[i+1], img.Pix[i+2]
		d := max(r, g, bl) - min(r, g, bl)
		return d <= 6 && r >= lo && r <= hi
	}
	border := func(x, y int) bool { return grey(x, y, 0xcf, 0xe3) }
	for y := b.Min.Y; y < b.Max.Y-60; y++ {
		run := 0
		for x := b.Min.X; x < b.Max.X; x++ {
			if border(x, y) {
				run++
				continue
			}
			if run >= 250 && run <= 340 {
				left := x - run - 1 // the corners are lighter: the left edge is a pixel before the run
				if wy, ok := widgetBottom(left+5, y, b.Max.Y, border); ok {
					if cx, cy, ok := checkbox(left, y, wy, grey); ok {
						return cx, cy, true
					}
				}
			}
			run = 0
		}
	}
	return 0, 0, false
}

// widgetBottom: the widget's lower edge under its top edge at x — the same grey 55 to 80 px lower
func widgetBottom(x, top, maxY int, border func(int, int) bool) (int, bool) {
	for y := top + 55; y <= top+80 && y < maxY; y++ {
		if border(x, y) && border(x+40, y) && border(x+120, y) {
			return y, true
		}
	}
	return 0, false
}

// checkbox: the dark square's centre in the widget's left part, on its middle row
func checkbox(left, top, bottom int, grey func(int, int, uint8, uint8) bool) (int, int, bool) {
	mid := (top + bottom) / 2
	dark := func(x, y int) bool { return grey(x, y, 0x30, 0x60) }
	for x := left + 3; x < left+30; x++ {
		if !dark(x, mid) {
			continue
		}
		// the frame's other side 18-26 px further, white between, the frame above and below the middle too
		for w := 18; w <= 26; w++ {
			if !dark(x+w, mid) || !grey(x+w/2, mid, 0xf0, 0xff) {
				continue
			}
			up, down := false, false
			for d := w/2 - 3; d <= w/2+3; d++ {
				up = up || dark(x+w/2, mid-d)
				down = down || dark(x+w/2, mid+d)
			}
			if up && down {
				return x + w/2, mid, true
			}
		}
		return 0, 0, false
	}
	return 0, 0, false
}

// humanClick: a person's click at x, y — the X server's mouse comes from below left along a curve (a quadratic
// Bézier through a point off the straight line), slower near the end, with a pixel's tremble, rests, then clicks
func humanClick(x *xScreen, tx, ty float64) error {
	tx += rand.Float64()*6 - 3
	ty += rand.Float64()*6 - 3
	from := [2]float64{tx - 200 - rand.Float64()*150, ty + 120 + rand.Float64()*120}
	mid := [2]float64{(from[0]+tx)/2 + (rand.Float64()-0.5)*160, (from[1]+ty)/2 - 40 - rand.Float64()*80}
	steps := 35 + rand.IntN(20)
	for i := 1; i <= steps; i++ {
		k := float64(i) / float64(steps)
		k = 1 - (1-k)*(1-k)*(1-k)
		px := (1-k)*(1-k)*from[0] + 2*(1-k)*k*mid[0] + k*k*tx
		py := (1-k)*(1-k)*from[1] + 2*(1-k)*k*mid[1] + k*k*ty
		if i < steps {
			px, py = px+rand.Float64()*1.4-0.7, py+rand.Float64()*1.4-0.7
		}
		if err := x.move(px, py); err != nil {
			return err
		}
		time.Sleep(time.Duration(12+rand.IntN(18)) * time.Millisecond)
	}
	time.Sleep(time.Duration(150+rand.IntN(250)) * time.Millisecond)
	if err := x.down(); err != nil {
		return err
	}
	time.Sleep(time.Duration(60+rand.IntN(60)) * time.Millisecond)
	return x.up()
}
