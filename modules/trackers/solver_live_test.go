package trackers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The server's browser passes a real Cloudflare check, and the server's own client gets in with what it hands back
// (a live test, on a server with Chromium: KINO_SOLVE_URL=https://rutracker.net/forum/tracker.php go test -run
// TestSolveLive ./modules/trackers)
func TestSolveLive(t *testing.T) {
	target := os.Getenv("KINO_SOLVE_URL")
	if target == "" {
		t.Skip("KINO_SOLVE_URL not set")
	}
	cs := newChromeSolver(slog.New(slog.NewTextHandler(os.Stderr, nil)))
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
	req, _ := http.NewRequest(http.MethodGet, target, nil)
	req.Header.Set("User-Agent", ua)
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if isChallenge(resp, body) {
		t.Fatalf("the server's client still meets the check: %d", resp.StatusCode)
	}
	t.Logf("the server's client: %d, %d bytes, check passed: %v", resp.StatusCode, len(body), !strings.Contains(string(body), "Just a moment"))
}
