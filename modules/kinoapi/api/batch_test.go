package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// burst: n reads at one moment -> each one's answer or error
func burst(n int, path string) ([]string, []error) {
	out, errs := make([]string, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			data, err := Do(context.Background(), "GET", path+strconv.Itoa(i), nil, nil)
			out[i], errs[i] = string(data), err
		})
	}
	wg.Wait()
	return out, errs
}

// one: what the fake master answers to one path
func one(path string) (int, string) {
	n := path[strings.LastIndex(path, "/")+1:]
	if n == "4" {
		return 404, `{"error":{"code":"NOT_FOUND"}}`
	}
	return 200, `{"n":` + n + `}`
}

// 30 reads of one moment go in a few requests, each gets its own answer; an answer that broke off is asked for again
// (a GET), a master without the call is an error and not "no such title"
func TestBatch(t *testing.T) {
	old := restartPauses
	restartPauses = []time.Duration{time.Millisecond}
	defer func() { restartPauses = old; Set("", "", nil) }()
	var calls atomic.Int32
	var cut atomic.Bool
	var none atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != batchPath {
			t.Errorf("%s went by itself", r.URL.Path)
		}
		if none.Load() {
			w.WriteHeader(404)
			return
		}
		var ask struct{ Paths []string }
		json.NewDecoder(r.Body).Decode(&ask)
		if n := len(ask.Paths); n < 1 || n > batchMax {
			t.Errorf("a batch of %d", n)
		}
		for i := len(ask.Paths) - 1; i >= 0; i-- { // in any order
			if cut.CompareAndSwap(true, false) {
				w.Write([]byte(`{"i":0,"sta`))
				return
			}
			status, data := one(ask.Paths[i])
			fmt.Fprintf(w, `{"i":%d,"status":%d,"body":%s}`+"\n", i, status, data)
		}
	}))
	defer srv.Close()
	Set(srv.URL, "k", nil)
	out, errs := burst(30, "/api/v1/titles/")
	for i := range out {
		if i == 4 {
			if !errors.Is(errs[i], ErrNotFound) {
				t.Errorf("a title that is not there: %v", errs[i])
			}
		} else if errs[i] != nil || out[i] != fmt.Sprintf(`{"n":%d}`, i) {
			t.Errorf("%d: %q %v", i, out[i], errs[i])
		}
	}
	if n := calls.Load(); n > 6 {
		t.Errorf("%d requests for 30 reads", n)
	}
	cut.Store(true)
	if data, err := Do(context.Background(), "GET", "/api/v1/titles/7", nil, nil); err != nil || string(data) != `{"n":7}` {
		t.Errorf("an answer that broke off: %q %v", data, err)
	}
	none.Store(true)
	if _, err := Do(context.Background(), "GET", "/api/v1/titles/7", nil, nil); err == nil || errors.Is(err, ErrNotFound) {
		t.Errorf("a master without the call: %v", err)
	}
}

// a quick answer does not wait for a slow one; a refusal of the whole batch is everybody's
func TestBatchStream(t *testing.T) {
	defer Set("", "", nil)
	refuse := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if refuse {
			w.WriteHeader(402)
			w.Write([]byte(`{"error":{"code":"SUBSCRIPTION_REQUIRED","message":"no"}}`))
			return
		}
		var ask struct{ Paths []string }
		json.NewDecoder(r.Body).Decode(&ask)
		for _, slow := range []bool{false, true} {
			for i, x := range ask.Paths {
				if strings.HasSuffix(x, "slow") == slow {
					fmt.Fprintf(w, `{"i":%d,"status":200,"body":{}}`+"\n", i)
				}
			}
			w.(http.Flusher).Flush()
			if !slow {
				time.Sleep(700 * time.Millisecond)
			}
		}
	}))
	defer srv.Close()
	Set(srv.URL, "k", nil)
	var wg sync.WaitGroup
	start := time.Now()
	for _, p := range []string{"slow", "quick"} {
		wg.Go(func() {
			_, err := Do(context.Background(), "GET", "/api/v1/titles/"+p, nil, nil)
			if d := time.Since(start); err != nil || (p == "quick") != (d < 500*time.Millisecond) {
				t.Errorf("%s: %v after %v", p, err, d)
			}
		})
	}
	wg.Wait()
	refuse = true
	_, errs := burst(4, "/api/v1/titles/")
	for _, err := range errs {
		var e Error
		if !errors.As(err, &e) || e.Status != 402 {
			t.Errorf("a refusal: %v", err)
		}
	}
}
