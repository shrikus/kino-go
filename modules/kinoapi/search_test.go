package kinoapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"kino-go/modules/kinoapi/api"
)

// a search of 7 trackers by two names is one call, each question gets its own rows; a refusal is everybody's
func TestSearchMany(t *testing.T) {
	var asked atomic.Int32
	var refuse atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if refuse.Load() {
			w.WriteHeader(402)
			return
		}
		var a struct {
			Trackers []string `json:"p_trackers"`
			Texts    []string `json:"p_texts"`
			Limit    int      `json:"p_limit"`
		}
		json.NewDecoder(r.Body).Decode(&a)
		if !strings.HasSuffix(r.URL.Path, "/rel_search_many") || len(a.Trackers) > manyTrackers || len(a.Texts) > manyTexts || a.Limit != 300 {
			t.Errorf("%s: %+v", r.URL.Path, a)
		}
		var out []string
		for _, text := range a.Texts {
			for _, tracker := range a.Trackers {
				out = append(out, fmt.Sprintf(`{"tracker":%q,"text":%q,"rows":[{"title":%q}]}`, tracker, text, tracker+" "+text))
			}
		}
		io.WriteString(w, "["+strings.Join(out, ",")+"]")
	}))
	api.Set(srv.URL, "k", nil)
	defer func() { api.Set("", "", nil); srv.Close() }()
	r := releases{&Module{log: slog.New(slog.NewTextHandler(io.Discard, nil))}}
	search := func(trackers, texts int, ok bool) {
		var wg sync.WaitGroup
		for i := range trackers {
			for j := range texts {
				wg.Go(func() {
					tracker, text := fmt.Sprint("t", i), fmt.Sprint("фильм ", j)
					rows, err := r.Search(context.Background(), tracker, text, 300)
					if want := fmt.Sprintf(`[{"title":%q}]`, tracker+" "+text); (err == nil) != ok || ok && string(rows) != want {
						t.Errorf("%s, %s: %s %v", tracker, text, rows, err)
					}
				})
			}
		}
		wg.Wait()
	}
	search(7, 2, true)
	if n := asked.Load(); n > 2 { // one, or two on a machine too slow for the window
		t.Errorf("%d calls for one search", n)
	}
	search(25, 7, true)
	refuse.Store(true)
	search(3, 2, false)
	if r.m.last.err == "" {
		t.Error("no subscription: not said in Settings")
	}
}
