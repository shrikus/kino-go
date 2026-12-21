package trackers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"kino-go/core"
)

// challengeSite: a site behind a Cloudflare challenge (passed with the cf_clearance cookie) and a solver that takes
// solveTook to hand out that cookie
func challengeSite(t *testing.T, solveTook time.Duration) *Session {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie("cf_clearance"); err != nil || c.Value != "ok" {
			w.WriteHeader(http.StatusForbidden)
			w.Write([]byte("<html><title>Just a moment...</title></html>"))
			return
		}
		w.Write([]byte("<html><body>found</body></html>"))
	}))
	t.Cleanup(site.Close)
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := newSession("cf", site.URL, "", 2, Account{}, core.NewStore(db, t.TempDir(), "trackers"), 10*time.Second,
		fakeSolver{took: solveTook}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// fakeSolver: the browser's solving, as long as took
type fakeSolver struct{ took time.Duration }

func (f fakeSolver) solve(ctx context.Context, _ string) ([]*http.Cookie, string, error) {
	select {
	case <-time.After(f.took):
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	return []*http.Cookie{{Name: "cf_clearance", Value: "ok", Path: "/"}}, "Mozilla/5.0 test", nil
}

func get(ctx context.Context, s *Session) (int, error) {
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, s.URL("/"), nil)
	resp, _, err := s.Do(req)
	if resp == nil {
		return 0, err
	}
	return resp.StatusCode, err
}

// A viewer's search does not wait for a challenge's solving: it fails at once, the challenge is solved behind it and
// the next search gets through
func TestQuickRequestSolvesBehind(t *testing.T) {
	s := challengeSite(t, 500*time.Millisecond)
	start := time.Now()
	_, err := get(withQuick(context.Background()), s)
	if !errors.Is(err, ErrSolving) {
		t.Fatalf("err = %v, want ErrSolving", err)
	}
	if d := time.Since(start); d > 300*time.Millisecond {
		t.Fatalf("a quick request waited %v", d)
	}
	_, err = get(withQuick(context.Background()), s) // while solving: no second solving, the same answer
	if !errors.Is(err, ErrSolving) {
		t.Fatalf("err while solving = %v, want ErrSolving", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for s.solving.Load() && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if code, err := get(withQuick(context.Background()), s); err != nil || code != 200 {
		t.Fatalf("after solving: %d %v", code, err)
	}
}

// Anything else (a login, a download, the walks) still waits for the solving and gets its page
func TestRequestWaitsForSolving(t *testing.T) {
	s := challengeSite(t, 200*time.Millisecond)
	if code, err := get(context.Background(), s); err != nil || code != 200 {
		t.Fatalf("got %d %v", code, err)
	}
	// a login inside a search is not quick: it waits too
	ctx := context.WithValue(withQuick(context.Background()), quickKey{}, false)
	if isQuick(ctx) {
		t.Fatal("a login's context is still quick")
	}
}
