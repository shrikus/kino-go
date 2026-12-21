package trackers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kino-go/core"
)

// The server's browser passes a real Cloudflare check, and the server's own client gets in with what it hands back
// (a live test, on a server with Chromium: KINO_SOLVE_URL=https://rutracker.net/forum/tracker.php go test -run
// TestSolveLive ./modules/trackers; Pornolab's gate: KINO_SOLVE_URL=https://pornolab.cc/forum/challenge.php
// KINO_SOLVE_CHECK=https://pornolab.cc/forum/tracker.php)
func TestSolveLive(t *testing.T) {
	target := os.Getenv("KINO_SOLVE_URL")
	if target == "" {
		t.Skip("KINO_SOLVE_URL not set")
	}
	cs := newSolver(slog.New(slog.NewTextHandler(os.Stderr, nil)))
	if cs == nil {
		t.Fatal("no Chromium")
	}
	start := time.Now()
	cookies, ua, err := cs.solve(context.Background(), target)
	if err != nil {
		t.Fatalf("solve: %v", err)
	}
	var names []string
	for _, c := range cookies {
		names = append(names, c.Name)
	}
	t.Logf("solved in %v: cookies %v, ua %q", time.Since(start).Round(time.Millisecond), names, ua)
	// the server's own client (a Session, as the trackers' requests go) with what the browser handed back
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	u, _ := url.Parse(target)
	s, err := newSession("solvetest", u.Scheme+"://"+u.Host+"/", "", 1, Account{}, core.NewStore(db, t.TempDir(), "trackers"),
		20*time.Second, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	s.useBrowser(context.Background(), ua, cookies)
	check := target // KINO_SOLVE_CHECK: a page to check with instead (a gate's own page shows the gate always)
	if c := os.Getenv("KINO_SOLVE_CHECK"); c != "" {
		check = c
	}
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet, check, nil)
	resp, body, err := s.do(req)
	if err != nil {
		t.Fatal(err)
	}
	if isChallenge(resp, body) {
		t.Fatalf("the server's client still meets the check: %d", resp.StatusCode)
	}
	t.Logf("the server's client: %d at %s, %d bytes", resp.StatusCode, resp.Request.URL, len(body))
}
