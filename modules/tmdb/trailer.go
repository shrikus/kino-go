package tmdb

// The trailer behind a card (the client's TrailerBg): of a card's trailers the first that YouTube shows wide and lets
// be embedded — a Shorts clip (taller than wide) stood in a column, a video its owner keeps off other sites showed an
// error. YouTube's oEmbed says both (its width and height; 401 or 404 for one not embeddable); its answers are kept a
// month.
//
//	GET /m/tmdb/trailer?keys=k1,k2,…&tall=1   {"key", "tall"}: the first wide embeddable one ("" — none); tall=1 (a
//	                                            phone held upright): a tall one (Shorts) first, a wide one else

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
)

var (
	ytKeyRe   = regexp.MustCompile(`^[A-Za-z0-9_-]{6,20}$`)
	oembedPol = cache.Policy{Fresh: 30 * 24 * time.Hour, Keep: 90 * 24 * time.Hour, Negative: time.Hour, Timeout: 10 * time.Second}
)

// ytShape: a video as oEmbed tells it — wide and embeddable ("wide"), tall ("tall"), not to be embedded ("no")
func (m *Module) ytShape(ctx context.Context, key string) string {
	data, _, err := m.api.Get(ctx, "oembed/"+key, oembedPol, func(ctx context.Context) ([]byte, error) {
		u := "https://www.youtube.com/oembed?format=json&url=" + url.QueryEscape("https://www.youtube.com/watch?v="+key)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("User-Agent", ua)
		resp, err := m.hc.Do(req)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusForbidden {
			return []byte(`"no"`), nil // kept: the owner does not let it be embedded, or it is gone
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("oEmbed: HTTP %d", resp.StatusCode)
		}
		var o struct{ Width, Height int }
		if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&o); err != nil {
			return nil, err
		}
		if o.Height > o.Width {
			return []byte(`"tall"`), nil
		}
		return []byte(`"wide"`), nil
	})
	if err != nil {
		return ""
	}
	var s string
	json.Unmarshal(data, &s)
	return s
}

func (m *Module) handleTrailer(w http.ResponseWriter, r *http.Request) {
	wantTall := r.URL.Query().Get("tall") == "1"
	wide, tall := "", ""
	n := 0
	for _, k := range strings.Split(r.URL.Query().Get("keys"), ",") {
		if !ytKeyRe.MatchString(k) {
			continue
		}
		if n++; n > 6 { // a few at most a card
			break
		}
		switch m.ytShape(r.Context(), k) {
		case "wide":
			if wide == "" {
				wide = k
			}
		case "tall":
			if tall == "" {
				tall = k
			}
		}
		if (wantTall && tall != "") || (!wantTall && wide != "") {
			break
		}
	}
	out := map[string]any{"key": wide, "tall": false}
	if wantTall && tall != "" {
		out = map[string]any{"key": tall, "tall": true}
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	core.WriteJSON(w, 200, out)
}
