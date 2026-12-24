package trackers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// pages come back in their order, one that failed is left out; all failed — an error; none asked — nothing
func TestAtOnce(t *testing.T) {
	bad := errors.New("down")
	got, err := atOnce(3, func(i int) ([]Release, error) {
		time.Sleep(time.Duration(3-i) * 10 * time.Millisecond)
		if i == 1 {
			return nil, bad
		}
		return []Release{{Ref: fmt.Sprint(i)}}, nil
	})
	if err != nil || len(got) != 2 || got[0].Ref != "0" || got[1].Ref != "2" {
		t.Errorf("%v %v", got, err)
	}
	if _, err := atOnce(2, func(int) ([]Release, error) { return nil, bad }); !errors.Is(err, bad) {
		t.Errorf("all failed: %v", err)
	}
	if got, err := atOnce(-1, nil); got != nil || err != nil {
		t.Errorf("no pages: %v %v", got, err)
	}
}

// a search of 25 results reads its three pages, one of 10 only the first
func TestSelezenPages(t *testing.T) {
	for found, want := range map[int]int{0: 1, 10: 1, 11: 2, 25: 3, 90: 3} {
		var mu sync.Mutex
		seen := map[string]bool{}
		s := testSession(t, selezen{}, func(r *http.Request) []byte {
			mu.Lock()
			defer mu.Unlock()
			n := r.URL.Query().Get("search_start")
			seen[n] = true
			return fmt.Appendf(nil, `найдено %d ответов<div class="card overflow-hidden"><a href="https://x/%d-a.html"><h4 class="card-title">Фильм %s</h4>`, found, len(seen), n)
		})
		rels, err := selezen{}.Search(context.Background(), s, Query{Text: "фильм"})
		if err != nil || len(rels) != want || len(seen) != want {
			t.Errorf("%d found: %d releases, %d pages, %v", found, len(rels), len(seen), err)
		}
	}
}
