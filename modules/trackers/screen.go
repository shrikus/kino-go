package trackers

// What the server's browser (Firefox, firefox.go) stands on: its virtual screen, the solving's one-at-a-time, the
// cookies a passed check leaves, and a session taking over what a browser got.

import (
	"bufio"
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"
)

// challengeSolver: a check in front of a page passed — the cookies it gives and the User-Agent they are bound to
type challengeSolver interface {
	solve(ctx context.Context, target string) ([]*http.Cookie, string, error)
}

// solving: one browser solving at a time on the server
var solving = make(chan struct{}, 1)

// gateCookie: the cookie Pornolab's own gate (challenge.php, Turnstile) lets a browser in with, ~2 h; gateLeftover: the
// mark an expired one leaves, which keeps the gate up whatever gate cookie comes after it
const gateCookie, gateLeftover = "pl_gate", "plg_no"

// hasClearance: the cookie a passed check leaves — Cloudflare's, or a site gate's
func hasClearance(cs []*http.Cookie) bool {
	for _, c := range cs {
		if c.Name == "cf_clearance" || c.Name == gateCookie {
			return true
		}
	}
	return false
}

// startXvfb: a virtual screen of w×h for the browser (a headless browser is seen by the sites' checks and never let
// through); "" when the server has no Xvfb (the image and install.sh bring it). Its end with ctx.
func startXvfb(ctx context.Context, w, h int) string {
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

// useBrowser: a session as a browser got it — its cookies, and its User-Agent from now on (kept like a solving's)
func (s *Session) useBrowser(ctx context.Context, ua string, cookies []*http.Cookie) {
	s.mu.Lock()
	s.ua = ua
	s.mu.Unlock()
	s.store.SetKV(ctx, "ua/"+s.key, []byte(ua))
	s.jar.SetCookies(s.Base(), cookies)
	s.saveCookies(ctx)
}
