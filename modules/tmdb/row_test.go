package tmdb

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// TestRow: a section's row whole (its «Ещё»): the row's own list asked at the page given (TMDB counts from 1), with
// whether more follow; a row the section lacks, or a person's, is not found; the home screen's rows say they have more
func TestRow(t *testing.T) {
	var mu sync.Mutex
	asked := map[string]string{} // TMDB path -> page asked
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u, _ := url.Parse(strings.TrimPrefix(r.URL.Path, "/tmdb/") + "?" + r.URL.RawQuery)
		mu.Lock()
		asked[strings.TrimPrefix(u.Path, "/3/")] = u.Query().Get("page")
		mu.Unlock()
		w.Write([]byte(`{"results":[{"id":1,"name":"A","poster_path":"/a.jpg"},{"id":2,"name":"B","poster_path":"/b.jpg"}],"total_pages":3}`))
	}))
	defer srv.Close()
	m := testModule(t, srv.URL)

	get := func(q string) (int, map[string]any) {
		w := httptest.NewRecorder()
		m.handleRow(w, httptest.NewRequest("GET", "/row?"+q, nil).WithContext(context.Background()))
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := get("cat=tv&id=tv_top&page=1")
	if code != 200 || out["title"] != "Топ сериалы" || out["more"] != true || out["pages"] != float64(3) || len(out["items"].([]any)) != 2 {
		t.Fatalf("tv_top page 1: %d %v", code, out)
	}
	if p := asked["tv/top_rated"]; p != "2" {
		t.Fatalf("tv/top_rated asked at page %q, want 2", p)
	}
	if code, out = get("cat=tv&id=tv_top&page=2"); out["more"] != false {
		t.Fatalf("the last page says more: %d %v", code, out)
	}
	if code, _ = get("cat=tv&id=nope"); code != 404 {
		t.Fatalf("an unknown row: %d", code)
	}
	if code, _ = get("cat=bad&id=tv_top"); code != 400 {
		t.Fatalf("an unknown section: %d", code)
	}
	for _, d := range m.sections(context.Background(), "", "") {
		if d.id == "top" {
			if row := m.fetchRow(context.Background(), d); !row.More {
				t.Fatalf("the home screen's «top» row does not say it has more: %+v", row)
			}
		}
	}
}
