package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// limited: a master that counts as kinoapi does — a window of a second from its first request, a 429 over limit+burst
func limited(limit, burst int, over *atomic.Int32) *httptest.Server {
	var mu sync.Mutex
	var start time.Time
	n := 0
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		if time.Since(start) > time.Second {
			start, n = time.Now(), 0
		}
		n++
		mine := n
		mu.Unlock()
		if mine > limit {
			over.Add(1)
		}
		if mine > limit+burst {
			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(limit))
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.Write([]byte("{}"))
	}))
}

// a burst of requests with a limited key: all are answered, and only the first moment goes over the limit
func TestPace(t *testing.T) {
	var over atomic.Int32
	srv := limited(8, 2, &over)
	defer srv.Close()
	defer Set("", "", nil)
	Set(srv.URL, "k", nil)
	burst := func(n int) {
		t.Helper()
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				method := http.MethodGet
				if i%2 == 1 {
					method = http.MethodPost
				}
				if _, err := Do(context.Background(), method, "/api/v1/x", nil, nil); err != nil {
					t.Errorf("request %d: %v", i, err)
				}
			})
		}
		wg.Wait()
	}
	burst(16)
	first := over.Load()
	if first == 0 {
		t.Fatal("the fake master limited nothing")
	}
	time.Sleep(1200 * time.Millisecond)
	burst(24)
	if n := over.Load() - first; n > 0 {
		t.Errorf("%d requests over the limit once it is known", n)
	}
}

// no limit named, or a "0": nothing waits; a ctx that ends before the turn is told at once
func TestPaceFree(t *testing.T) {
	p := &pace{}
	start := time.Now()
	for range 3000 {
		if err := p.wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	p.learn(http.Header{"X-Ratelimit-Limit": {"0"}})
	if err := p.wait(context.Background()); err != nil || time.Since(start) > time.Second {
		t.Errorf("a key with no limit waited %v, %v", time.Since(start), err)
	}
	p.learn(http.Header{"X-Ratelimit-Limit": {"1"}})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start = time.Now()
	if err := p.wait(ctx); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 100*time.Millisecond {
		t.Errorf("a turn after the deadline: %v after %v", err, time.Since(start))
	}
}

// a long Retry-After is not waited for; a closed address is told from a key that may not
func TestRefusedForLong(t *testing.T) {
	defer Set("", "", nil)
	status, code := http.StatusTooManyRequests, "RATE_LIMITED"
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Retry-After", "1800")
		w.WriteHeader(status)
		w.Write([]byte(`{"error":{"code":"` + code + `","message":"no"}}`))
	}))
	defer srv.Close()
	Set(srv.URL, "k", nil)
	if _, err := Do(context.Background(), "GET", "/x", nil, nil); err == nil || calls != 1 || Banned(err) {
		t.Errorf("a 429 for half an hour: %v after %d calls", err, calls)
	}
	status, code = http.StatusForbidden, "IP_BANNED"
	if _, err := Do(context.Background(), "GET", "/x", nil, nil); !Banned(err) {
		t.Errorf("a closed address: %v", err)
	}
	code = "FORBIDDEN"
	if _, err := Do(context.Background(), "GET", "/x", nil, nil); err == nil || Banned(err) {
		t.Errorf("a key that may not: %v", err)
	}
}

// a request ahead of a viewer goes only while less than half of the limit is taken; with no limit always
func TestPaceSpare(t *testing.T) {
	p := &pace{}
	take := func(n int) {
		for range n {
			p.wait(context.Background())
		}
	}
	take(20)
	if !p.spare() {
		t.Error("no limit: refused")
	}
	p = &pace{limit: 8}
	take(3)
	if !p.spare() {
		t.Error("3 of 8 taken: refused")
	}
	take(1)
	if p.spare() {
		t.Error("4 of 8 taken: let through")
	}
}
