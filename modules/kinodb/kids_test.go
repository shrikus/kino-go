package kinodb

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"kino-go/core"
	"kino-go/core/cache"
	"kino-go/modules/kinoapi/api"
	"kino-go/modules/kinoapi/api/apitest"
)

// a children's profile finds children's titles only (genres, its age limit) and no people
func TestKidsSearch(t *testing.T) {
	srv := httptest.NewServer(apitest.Batch(func(w http.ResponseWriter, r *http.Request) {
		io := `{"data":[
			{"type":"movie","id":{"tmdb":1},"title":{"ru":"Мультик"},"genres":["мультфильм","семейный"],"release":{"year":2020,"ageRating":"6+"}},
			{"type":"movie","id":{"tmdb":2},"title":{"ru":"Ужастик"},"genres":["ужасы"],"release":{"year":2020,"ageRating":"18+"}},
			{"type":"movie","id":{"tmdb":3},"title":{"ru":"Мульт 16+"},"genres":["мультфильм"],"release":{"year":2020,"ageRating":"16+"}},
			{"type":"movie","id":{"tmdb":4},"title":{"ru":"Без жанров"},"release":{"year":2020}}]}`
		w.Write([]byte(io))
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
	m := &Module{}
	search := func(v core.Viewer, path string) []map[string]any {
		r := httptest.NewRequest("GET", path, nil)
		r = r.WithContext(core.WithViewer(r.Context(), v))
		w := httptest.NewRecorder()
		if strings.Contains(path, "people") {
			m.handlePeople(w, r)
		} else {
			m.handleSearch(w, r)
		}
		var out []map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	if n := len(search(core.Viewer{Name: "ann"}, "/search?q=x")); n != 4 {
		t.Fatalf("an adult: %d", n)
	}
	kid := search(core.Viewer{Name: "kid", Kids: true, Age: 12}, "/search?q=x")
	if len(kid) != 1 || kid[0]["ru"] != "Мультик" {
		t.Fatalf("a child of 12: %v", kid)
	}
	if out := search(core.Viewer{Name: "kid", Kids: true, Age: 12}, "/people?q=Иван+Петров"); len(out) != 0 {
		t.Fatalf("people for a child: %v", out)
	}
}

// KidsOK: a title a children's profile may have, asked of the master by its id
func TestKidsOK(t *testing.T) {
	srv := httptest.NewServer(apitest.Batch(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/tmdb/1"):
			w.Write([]byte(`{"data":{"type":"movie","id":{"tmdb":1},"genres":["мультфильм"],"release":{"ageRating":"6+"}}}`))
		case strings.HasSuffix(r.URL.Path, "/tmdb/2"):
			w.Write([]byte(`{"data":{"type":"movie","id":{"tmdb":2},"genres":["ужасы"],"release":{"ageRating":"18+"}}}`))
		default:
			w.WriteHeader(404)
		}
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
	ctx := context.Background()
	if !KidsOK(ctx, "movie", 1, 0, 12) || KidsOK(ctx, "movie", 1, 0, 0) || KidsOK(ctx, "movie", 2, 0, 16) || KidsOK(ctx, "movie", 9, 0, 16) {
		t.Fatal("KidsOK")
	}
}
