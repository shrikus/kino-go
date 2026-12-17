package trackers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"kino-go/core"
)

// the server's browsers: no more than remoteMax at once however many start together, one per person
func TestRemoteSlots(t *testing.T) {
	var got atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if reserveRemote(string(rune('a' + i))) {
				got.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if n := got.Load(); n != remoteMax {
		t.Fatalf("%d browsers started at once", n)
	}
	for i := 0; i < 20; i++ {
		releaseRemote(string(rune('a' + i)))
	}
	if !reserveRemote("ann") || reserveRemote("ann") {
		t.Fatal("one per person")
	}
	releaseRemote("ann")
}

// a children's profile changes no tracker's settings
func TestKidsTrackersRefused(t *testing.T) {
	m := &Module{}
	for _, h := range []http.HandlerFunc{m.handleSetEnabled, m.handleSetAccount} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(`{"id":"rutor","on":false}`))
		r = r.WithContext(core.WithViewer(r.Context(), core.Viewer{Name: "kid", Kids: true}))
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != http.StatusForbidden {
			t.Fatalf("kids: %d", w.Code)
		}
	}
}
