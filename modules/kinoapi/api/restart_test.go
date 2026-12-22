package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// a GET waits a restart of the master out (the proxy's own 502); its own refusals and a POST are not repeated
func TestRestart(t *testing.T) {
	old := restartPauses
	restartPauses = []time.Duration{time.Millisecond, time.Millisecond}
	defer func() { restartPauses = old; Set("", "", nil) }()
	for _, c := range []struct {
		name, method, page string
		status, bad, calls int
		ok                 bool
	}{
		{"a restart", "GET", "<html>Bad Gateway</html>", 502, 2, 3, true},
		{"a master that is down", "GET", "", 502, 9, 3, false},
		{"kinoapi's own 502", "GET", `{"error":{"message":"ThePornDB не ответил."}}`, 502, 9, 1, false},
		{"a 429", "GET", "", 429, 9, 1, false},
		{"a POST", "POST", "", 502, 9, 1, false},
	} {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if calls++; calls <= c.bad {
				w.WriteHeader(c.status)
				w.Write([]byte(c.page))
				return
			}
			w.Write([]byte("{}"))
		}))
		Set(srv.URL, "k", nil)
		_, err := Do(context.Background(), c.method, "/api/v1/x", nil, nil)
		if (err == nil) != c.ok || calls != c.calls {
			t.Errorf("%s: %v after %d calls", c.name, err, calls)
		}
		srv.Close()
	}
	// nobody at the address at all
	srv := httptest.NewServer(http.NotFoundHandler())
	Set(srv.URL, "k", nil)
	srv.Close()
	if _, err := Do(context.Background(), "GET", "/x", nil, nil); !restarting(err) {
		t.Errorf("a refused connection is not taken for a restart: %v", err)
	}
}
