package trackers

// The server's own solving of Cloudflare's check (RuTracker and the like): the Chromium the server already drives for
// logins (browser.go) opens the page, on a virtual screen (a headless one is seen and never let through), waits until
// Cloudflare lets it in and hands back the site's cookies (cf_clearance) with its own User-Agent. Requests then go from
// the server directly with both: the clearance is bound to the browser's User-Agent and the address, the same for the
// server's requests. Nothing is run in the page while it waits: Cloudflare sees a page polled with Runtime.evaluate and
// keeps it on its check for good, so the tab's title (Target.getTargets) tells the check from the site and the cookies
// come from the browser (Network.getCookies). The browser lives for one solving only; one solving at a time on the
// whole server (a browser is ~200 MB).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// challengeSolver: a Cloudflare check at a page passed — the cookies it gives and the User-Agent they are bound to
type challengeSolver interface {
	solve(ctx context.Context, target string) ([]*http.Cookie, string, error)
}

type chromeSolver struct {
	log *slog.Logger
}

// newChromeSolver: the server's own solver, nil when the server has no Chromium (the checks then stay unsolved)
func newChromeSolver(log *slog.Logger) challengeSolver {
	if chromePath() == "" {
		return nil
	}
	return &chromeSolver{log: log}
}

// solving: one browser solving at a time on the server
var solving = make(chan struct{}, 1)

// checkTitle: a title of Cloudflare's check page, in the languages it speaks to the browser
func checkTitle(t string) bool {
	t = strings.ToLower(t)
	for _, w := range []string{"just a moment", "один момент", "checking your browser", "attention required", "проверка"} {
		if strings.Contains(t, w) {
			return true
		}
	}
	return false
}

// pageTab: the page's tab as the browser lists it, without touching the page
func pageTab(ctx context.Context, c *cdp) (title, addr string, ok bool) {
	var list struct {
		TargetInfos []struct {
			Type, Title, URL string
		} `json:"targetInfos"`
	}
	if c.call(ctx, "", "Target.getTargets", nil, &list) != nil {
		return "", "", false
	}
	for _, ti := range list.TargetInfos {
		if ti.Type == "page" {
			return ti.Title, ti.URL, true
		}
	}
	return "", "", false
}

func (cs *chromeSolver) solve(ctx context.Context, target string) ([]*http.Cookie, string, error) {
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
	ctx, cancel := context.WithTimeout(ctx, 75*time.Second)
	defer cancel()
	ch, err := startChrome(ctx, 1280, 900)
	if err != nil {
		return nil, "", err
	}
	defer ch.stop()
	if err := ch.c.call(ctx, ch.page, "Page.navigate", map[string]any{"url": target}, nil); err != nil {
		return nil, "", err
	}
	start := time.Now()
	sawCheck := false
	var onSite time.Time // since when the tab shows the site
	for {
		select {
		case <-ctx.Done():
			if sawCheck {
				return nil, "", errors.New("Cloudflare не пропустил браузер сервера")
			}
			return nil, "", ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		title, addr, ok := pageTab(ctx, ch.c)
		if !ok {
			continue
		}
		if checkTitle(title) {
			sawCheck = true
			continue
		}
		if !strings.HasPrefix(addr, "http") || title == "" {
			continue // not yet at the site (about:blank, or the page still coming)
		}
		if onSite.IsZero() {
			onSite = time.Now()
		}
		cookies, err := ch.cookies(ctx, target)
		if err != nil {
			return nil, "", err
		}
		if !hasClearance(cookies) {
			if sawCheck && time.Since(onSite) < 4*time.Second {
				continue // the site shows, its cookie comes a moment later
			}
			if time.Since(start) < 3*time.Second {
				continue // the check may not have started yet
			}
		}
		cs.log.Info("Cloudflare passed", "host", u.Host, "took", time.Since(start).Round(100*time.Millisecond),
			"check", sawCheck, "clearance", hasClearance(cookies))
		return cookies, ch.ua, nil
	}
}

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
