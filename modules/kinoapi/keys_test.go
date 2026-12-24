package kinoapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino-go/modules/kinoapi/api"
	"kino-go/modules/trackers"
)

// master: a kinoapi that answers each call with its status (none: 200 and 1); asked counts the calls
func master(t *testing.T, status map[string]int) (m *Module, asked map[string]int) {
	asked = map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fn := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		asked[fn]++
		if code := status[fn]; code != 0 {
			w.WriteHeader(code)
			io.WriteString(w, `{"error":{"message":"no"}}`)
			return
		}
		io.WriteString(w, map[string]string{"rel_counts": "{}", "submit_probe": "true"}[fn]+map[bool]string{true: "1"}[strings.HasPrefix(fn, "submit_") && fn != "submit_probe"])
	}))
	api.Set(srv.URL, "kino_live_test", nil)
	t.Cleanup(func() { api.Set("", "", nil); srv.Close() })
	return &Module{log: slog.New(slog.NewTextHandler(io.Discard, nil))}, asked
}

// a key that only reads: nothing is an error, and the master is not asked again and again
func TestKeyOnlyReads(t *testing.T) {
	for _, code := range []int{401, 402, 403} {
		m, asked := master(t, map[string]int{"submit_seeds": code, "submit_releases": code, "submit_probe": code, "tracker_codes": code})
		ctx, r := context.Background(), releases{m}
		if _, err := r.Counts(ctx); err != nil {
			t.Fatal(err)
		}
		for range 3 {
			if _, err := r.Seeds(ctx, nil); err != nil {
				t.Fatal(code, err)
			}
			if _, err := r.Releases(ctx, nil); err != nil {
				t.Fatal(code, err)
			}
			if err := m.Submit(ctx, json.RawMessage(`{}`)); err != nil {
				t.Fatal(code, err)
			}
		}
		if n := asked["submit_seeds"] + asked["submit_releases"] + asked["submit_probe"]; n != 1 {
			t.Fatalf("%d: asked %d times, want 1", code, n)
		}
		if _, err := r.Codes(ctx); err != trackers.ErrNoCall {
			t.Fatal(code, err)
		}
		if m.last.err != "" {
			t.Fatalf("%d: the master looks broken: %s", code, m.last.err)
		}
	}
}

// the own server's key hands over as before; a master that is down is an error, not a key that only reads
func TestKeyWrites(t *testing.T) {
	m, asked := master(t, map[string]int{"submit_releases": 500})
	ctx, r := context.Background(), releases{m}
	for range 2 {
		if n, err := r.Seeds(ctx, nil); err != nil || n != 1 {
			t.Fatal(n, err)
		}
		if err := m.Submit(ctx, json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		if _, err := r.Releases(ctx, nil); err == nil {
			t.Fatal("a failure passed for taken")
		}
	}
	if asked["submit_seeds"] != 2 || asked["submit_probe"] != 2 {
		t.Fatal(asked)
	}
}

// Settings says why: no subscription, a wrong key
func TestRefusalSaid(t *testing.T) {
	for code, want := range map[int]string{401: "не подошёл", 402: "подписки"} {
		m, _ := master(t, map[string]int{"rel_counts": code})
		if _, err := (releases{m}).Counts(context.Background()); err == nil || !strings.Contains(m.last.err, want) {
			t.Fatalf("%d: %v, status %q", code, err, m.last.err)
		}
	}
}
