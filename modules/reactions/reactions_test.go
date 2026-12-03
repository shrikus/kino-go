package reactions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kino-go/core"
)

func TestReactions(t *testing.T) {
	cub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/reactions/get/movie_550" {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"secuses":true,"result":[{"type":"fire","counter":1418},{"type":"shit","counter":91},{"type":"odd","counter":5}]}`))
	}))
	defer cub.Close()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{cfg: Config{CUB: cub.URL}, store: core.NewStore(db, t.TempDir(), "reactions"), http: cub.Client()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{kind}/{id}", m.handleGet)
	do := func(user, method, body string) string {
		r := httptest.NewRequest(method, "/movie/550", strings.NewReader(body))
		r = r.WithContext(core.WithViewer(context.Background(), core.Viewer{Name: user, Guest: user == "guest"}))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Body.String()
	}
	if b := do("anna", "GET", ""); !strings.Contains(b, `"cub":{"fire":1418,"shit":91}`) || !strings.Contains(b, `"send":"`+cub.URL+`"`) {
		t.Fatalf("get: %s", b)
	}
	if b := do("guest", "GET", ""); !strings.Contains(b, `"send":""`) {
		t.Fatalf("a guest may react: %s", b)
	}
}

// TestCUBDown: CUB not answering is not asked again for a while (a card does not wait for it every time)
func TestCUBDown(t *testing.T) {
	var calls atomic.Int32
	cub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		http.Error(w, "down", http.StatusBadGateway)
	}))
	defer cub.Close()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{cfg: Config{CUB: cub.URL}, store: core.NewStore(db, t.TempDir(), "reactions"), http: cub.Client()}
	ctx := context.Background()
	m.cub(ctx, "movie:550")
	m.cub(ctx, "movie:551")
	if calls.Load() != 1 {
		t.Fatalf("CUB asked %d times while down", calls.Load())
	}
	m.cubDown = time.Now().Add(-time.Second) // the pause is over
	m.cub(ctx, "movie:552")
	if calls.Load() != 2 {
		t.Fatalf("CUB not asked after the pause: %d", calls.Load())
	}
}
