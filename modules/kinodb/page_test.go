package kinodb

import (
	"context"
	"log/slog"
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

// TestPageAtOnce: a series' title, its seasons and what is recommended after it are asked at once — a card waits for the
// slowest of them, not for their sum
func TestPageAtOnce(t *testing.T) {
	const slow = 150 * time.Millisecond
	one := func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/seasons"):
			w.Write([]byte(`{"data":[{"season_number":1,"episode_count":8,"name_ru":"Сезон 1"}]}`))
		case strings.HasSuffix(r.URL.Path, "/recommendations"):
			w.Write([]byte(`{"data":[{"type":"tv","id":{"tmdb":7},"title":{"ru":"Другой"},"images":{"poster":"https://image.tmdb.org/t/p/original/a.jpg"}}]}`))
		default:
			w.Write([]byte(`{"data":{"type":"tv","id":{"tmdb":5},"title":{"ru":"Сериал"}}}`))
		}
	}
	together := apitest.Batch(one)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(slow)
		together.ServeHTTP(w, r)
	}))
	defer srv.Close()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := cache.New(db, t.TempDir(), cache.Config{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	api.Set(srv.URL, "TOKEN", c.Namespace("kinoapi"))
	defer api.Set("", "", nil)
	start := time.Now()
	p, ok := Page(context.Background(), "tv", 5)
	took := time.Since(start)
	if !ok || p.TitleRu != "Сериал" || len(p.Seasons) != 1 || len(p.Related) != 1 {
		t.Fatalf("the page: %v %+v", ok, p)
	}
	if took >= 2*slow {
		t.Fatalf("asked one after another: %v", took)
	}
}

// TestPicturesInBatches: a list of 100 titles nobody has opened takes a few full batches, not a request for every
// title or two (an ordinary key has 8 requests a second)
func TestPicturesInBatches(t *testing.T) {
	var calls atomic.Int32
	together := apitest.Batch(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"data":{"type":"movie","id":{"tmdb":5},"title":{"ru":"Фильм"},"images":{"poster":"https://image.tmdb.org/t/p/original/a.jpg"}}}`))
	})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		together.ServeHTTP(w, r)
	}))
	defer srv.Close()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c, err := cache.New(db, t.TempDir(), cache.Config{}, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	api.Set(srv.URL, "TOKEN", c.Namespace("kinoapi"))
	defer api.Set("", "", nil)
	ids := make([]int, 100)
	for i := range ids {
		ids[i] = i + 1
	}
	if got := PicturesFetch(context.Background(), "movie", ids); len(got) != 100 {
		t.Fatalf("%d pictures", len(got))
	}
	if n := calls.Load(); n > 7 {
		t.Fatalf("%d requests for 100 titles", n)
	}
}
