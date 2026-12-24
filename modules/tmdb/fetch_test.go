package tmdb

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/kinoapi/api"
	"kino-go/modules/kinoapi/api/apitest"
)

// testModule: a module whose master (kinoapi) is at srv (no request leaves for TMDB itself), with the key "TOKEN"
func testModule(t *testing.T, srv string) *Module {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c, err := cache.New(db, t.TempDir(), cache.Config{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	m := &Module{log: slog.Default(), store: core.NewStore(db, t.TempDir(), "tmdb"),
		api: c.Namespace("api"), img: c.Namespace("img"), hc: &http.Client{Timeout: 5 * time.Second}}
	m.apiPol = cache.Policy{Fresh: time.Hour, Negative: time.Minute, Timeout: 10 * time.Second}
	m.imgPol = cache.Policy{Fresh: time.Hour, Negative: time.Minute, Timeout: 10 * time.Second}
	api.Set(srv, "TOKEN", c.Namespace("kinoapi"))
	SetMaster(api.TMDB)
	t.Cleanup(func() { SetMaster(nil); api.Set("", "", nil) })
	return m
}

// TestViaMaster: the catalog goes to the master's TMDB passthrough with the server's key, no TMDB key of ours
func TestViaMaster(t *testing.T) {
	var got atomic.Value
	srv := httptest.NewServer(apitest.Batch(func(w http.ResponseWriter, r *http.Request) {
		got.Store(r.Header.Get("X-API-Key") + " " + r.URL.String())
		w.Write([]byte(`{"id":550}`))
	}))
	defer srv.Close()
	m := testModule(t, srv.URL)
	var d struct{ ID int }
	if err := m.call(context.Background(), "movie/550", nil, &d); err != nil || d.ID != 550 {
		t.Fatalf("%v %+v", err, d)
	}
	if g := got.Load().(string); g != "TOKEN /api/v1/kinogo/tmdb/movie/550?language=ru-RU" {
		t.Fatalf("asked %q", g)
	}
	SetMaster(nil)
	if err := m.call(context.Background(), "movie/552", nil, &d); !errors.Is(err, errNoMaster) {
		t.Fatalf("no master: %v", err)
	}
}

// TestBadBody: a 200 that is not JSON (a challenge page) is not cached and not handed on as an answer
func TestBadBody(t *testing.T) {
	var html atomic.Bool
	html.Store(true)
	srv := httptest.NewServer(apitest.Batch(func(w http.ResponseWriter, r *http.Request) {
		if html.Load() {
			w.Write([]byte("<html>Just a moment...</html>"))
			return
		}
		w.Write([]byte(`{"id":550,"title":"Бойцовский клуб"}`))
	}))
	defer srv.Close()
	m := testModule(t, srv.URL)
	var d struct{ Title string }
	if err := m.call(context.Background(), "movie/550", nil, &d); err == nil {
		t.Fatal("a challenge page taken for an answer")
	}
	if _, _, ok := m.api.Peek(apiBase+"movie/550?api_key=master&language=ru-RU", m.apiPol); ok {
		t.Fatal("a challenge page cached")
	}
	html.Store(false)
	if err := m.call(context.Background(), "movie/551", nil, &d); err != nil || d.Title != "Бойцовский клуб" {
		t.Fatalf("a JSON answer: %v %+v", err, d)
	}
}

// TestKeysOut: the master failing tells nobody the token or a key (not the client, not the negative cache)
func TestKeysOut(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { // accepts and hangs up: a transport error with the whole address in it
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	defer ln.Close()
	m := testModule(t, "http://"+ln.Addr().String())
	var d struct{}
	err = m.call(context.Background(), "movie/550", nil, &d)
	if err == nil || strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("keys in the error: %v", err)
	}
	// the negative answer the cache keeps for a while is the same, keyless
	err = m.call(context.Background(), "movie/550", nil, &d)
	if err == nil || strings.Contains(err.Error(), "TOKEN") {
		t.Fatalf("keys in the cached error: %v", err)
	}
	if c := clientErr(err); c != "мастер-база не отвечает" {
		t.Fatalf("a client is told: %s", c)
	}
	if r := redact(`Get "https://x/3/a?api_key=K1&language=ru&apikey=K2": EOF`); strings.Contains(r, "K1") || strings.Contains(r, "K2") {
		t.Fatalf("redact: %s", r)
	}
}

func TestCheckBody(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	if checkBody(imgBase+"w92/a.png", png, false) != nil || checkBody(imgBase+"w92/a.jpg", []byte("<html>"), false) == nil ||
		checkBody(imgBase+"w92/a.svg", []byte(`<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg"/>`), false) != nil ||
		checkBody(apiBase+"movie/1", []byte(`{"id":1}`), false) != nil || checkBody(apiBase+"movie/1", []byte(`{"id":1}`), true) == nil {
		t.Fatal("checkBody")
	}
}

// TestAskDirect: the walk asks TMDB past the cache (its answers are kept in KinoDB, not twice), and a title TMDB has
// not is told apart from TMDB failing
func TestAskDirect(t *testing.T) {
	srv := httptest.NewServer(apitest.Batch(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/movie/404") {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"status_code":34}`))
			return
		}
		w.Write([]byte(`{"id":603,"title":"Матрица","release_date":"1999-03-31","status":"Released","genres":[{"id":28,"name":"боевик"}],
"recommendations":{"results":[{"id":604,"title":"Матрица: Перезагрузка","poster_path":"/r.jpg","genre_ids":[28]}]}}`))
	}))
	defer srv.Close()
	m := testModule(t, srv.URL)
	ctx := context.Background()
	k, at, ok, err := m.tmdbCard(ctx, "movie", "603", askDirect)
	if err != nil || !ok || at.IsZero() || k.Title != "Матрица" || k.Released != "1999-03-31" || len(k.Related) != 1 ||
		len(k.RelatedKids) != 1 || k.GenreIDs[0] != 28 {
		t.Fatalf("%v %v %+v", ok, err, k)
	}
	if _, _, ok, _ := m.tmdbCard(ctx, "movie", "603", askCached); ok {
		t.Fatal("the walk's answer went to the cache")
	}
	_, _, _, err = m.tmdbCard(ctx, "movie", "404", askDirect)
	var ue upstreamError
	if !errors.As(err, &ue) || ue.status != http.StatusNotFound {
		t.Fatalf("a title TMDB has not: %v", err)
	}
}
