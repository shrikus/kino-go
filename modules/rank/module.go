package rank

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"kino-go/core"
)

func init() { core.Register("rank", func() core.Module { return &module{} }) }

// module exposes the parser for debugging and for clients:
//
//	GET /m/rank/parse?title=...                                    features, badges, score without a card
//	GET /m/rank/check?release=...&title=Дюна&original_title=Dune&year=2021&serial=1&season=2&episode=3&3d=1
type module struct{}

func (module) Manifest() core.Manifest {
	return core.Manifest{ID: "rank", Name: "Release ranking", Version: "1"}
}

func (module) Init(ctx context.Context, h *core.Host) error {
	h.HTTP().HandleFunc("GET /parse", func(w http.ResponseWriter, r *http.Request) {
		f := Parse(r.URL.Query().Get("title"))
		core.WriteJSON(w, 200, map[string]any{"features": f, "score": Rate(f, Match{OK: true}, 100, 0, PrefsFrom(r))})
	})
	h.HTTP().HandleFunc("GET /check", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		f := Parse(q.Get("release"))
		c := CardFrom(r)
		m := c.Check(f, q.Get("kind"))
		seeds, _ := strconv.Atoi(q.Get("seeders"))
		core.WriteJSON(w, 200, map[string]any{"card": c, "features": f, "match": m, "score": Rate(f, m, seeds, 0, PrefsFrom(r))})
	})
	return nil
}

// CardFrom reads a card from request parameters (the names Lampa clients send): title, original_title, year,
// serial (1 / true, or is_serial=2), season, episode.
func CardFrom(r *http.Request) Card {
	q := r.URL.Query()
	c := Card{
		Year:    atoi(q.Get("year")),
		Serial:  q.Get("serial") == "1" || q.Get("serial") == "true" || q.Get("is_serial") == "2",
		Season:  atoi(q.Get("season")),
		Episode: atoi(q.Get("episode")),
	}
	for _, k := range []string{"title", "original_title", "title_original"} {
		if v := strings.TrimSpace(q.Get(k)); v != "" {
			c.Titles = append(c.Titles, v)
		}
	}
	return c
}

// PrefsFrom reads preferences from request parameters: max_res, min_seeders, original=1, 3d=1.
func PrefsFrom(r *http.Request) Prefs {
	q := r.URL.Query()
	return Prefs{
		MaxRes:     atoi(q.Get("max_res")),
		MinSeeders: atoi(q.Get("min_seeders")),
		Original:   q.Get("original") == "1",
		ThreeD:     q.Get("3d") == "1",
	}
}
