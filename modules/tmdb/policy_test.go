package tmdb

import (
	"testing"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
)

// what TMDB counts once a day is not asked every few hours; the admin's own api_fresh holds for everything
func TestPolicy(t *testing.T) {
	m := &Module{apiPol: cache.Policy{Fresh: 6 * time.Hour}}
	for path, want := range map[string]time.Duration{
		"/discover/tv": 24 * time.Hour, "tv/top_rated": 24 * time.Hour, "person/5/tv_credits": 72 * time.Hour,
		"trending/tv/week": 6 * time.Hour, "movie/upcoming": 6 * time.Hour, "movie/550": 6 * time.Hour,
	} {
		if got := m.policy(path).Fresh; got != want {
			t.Errorf("%s: %v, want %v", path, got, want)
		}
	}
	m.cfg.APIFresh = core.Duration(time.Hour)
	m.apiPol.Fresh = time.Hour
	if got := m.policy("discover/tv").Fresh; got != time.Hour {
		t.Errorf("the admin's own: %v", got)
	}
}
