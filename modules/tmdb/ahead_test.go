package tmdb

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// a card asked ahead of a viewer is refused while aheadMax of them are being built — before anything is asked
func TestCardAheadRefused(t *testing.T) {
	m := &Module{}
	m.ahead.Store(aheadMax)
	r := httptest.NewRequest("GET", "/m/tmdb/card/movie/550", nil)
	r.SetPathValue("kind", "movie")
	r.SetPathValue("id", "550")
	r.Header.Set("X-KinoGo-Ahead", "1")
	w := httptest.NewRecorder()
	m.handleCard(w, r)
	if w.Code != http.StatusTooManyRequests || m.ahead.Load() != aheadMax {
		t.Fatalf("code %d, running %d", w.Code, m.ahead.Load())
	}
}
