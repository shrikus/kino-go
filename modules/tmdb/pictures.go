package tmdb

// The pictures, fetched by this server itself (kino-db keeps the data, not the pictures): TMDB's straight from TMDB,
// and when it does not answer from where the server stands (it shuts out some countries by DNS) from the public
// mirrors — TMDB again in 10 minutes. Kept in this server's cache (GET /img/{size}/{file}: catalog.go).
//
// The mirrors are picked at random each time (the load spread over them); one that fails is skipped for 5 minutes.
// Failing is not answering: no connection, a 5xx, or a 200 that is not a picture; a 404 is an answer.

import (
	"context"
	"errors"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"time"
)

var imgMirrors = []string{"https://imagetmdb.com/t/p/", "https://nl.imagetmdb.com/t/p/", "https://pl.imagetmdb.com/t/p/",
	"https://de.imagetmdb.com/t/p/", "https://lampa.byskaz.ru/tmdb/img/t/p/"}

// imgWays: how the pictures went lately
var imgWays struct {
	mu         sync.Mutex
	directDown time.Time            // TMDB did not answer: the mirrors first until then
	down       map[string]time.Time // a mirror that failed: last until then
}

// pictureWays: the addresses to try for a TMDB picture, in order
func pictureWays(upstream string) []string {
	rest, ok := strings.CutPrefix(upstream, imgBase)
	if !ok {
		return []string{upstream}
	}
	w := &imgWays
	w.mu.Lock()
	defer w.mu.Unlock()
	var up, down []string
	for _, x := range imgMirrors {
		if time.Now().After(w.down[x]) {
			up = append(up, x+rest)
		} else {
			down = append(down, x+rest)
		}
	}
	rand.Shuffle(len(up), func(i, j int) { up[i], up[j] = up[j], up[i] })
	mirrors := append(up, down...)
	if time.Now().After(w.directDown) {
		return append([]string{upstream}, mirrors...)
	}
	return append(mirrors, upstream) // the last resort: maybe it is back
}

// pictureNoted: how a way went (ok: it answered — a 404 is an answer)
func pictureNoted(upstream, way string, ok bool) {
	w := &imgWays
	w.mu.Lock()
	defer w.mu.Unlock()
	if way == upstream {
		if ok {
			w.directDown = time.Time{}
		} else {
			w.directDown = time.Now().Add(10 * time.Minute)
		}
		return
	}
	if w.down == nil {
		w.down = map[string]time.Time{}
	}
	for _, x := range imgMirrors {
		if strings.HasPrefix(way, x) {
			if ok {
				delete(w.down, x)
			} else {
				w.down[x] = time.Now().Add(5 * time.Minute)
			}
		}
	}
}

// fetchPicture: a TMDB picture — straight from TMDB, else a mirror
func (m *Module) fetchPicture(ctx context.Context, upstream string) ([]byte, error) {
	var last error
	for _, way := range pictureWays(upstream) {
		if ctx.Err() != nil {
			break
		}
		data, cut, err := m.get(ctx, way, "")
		if err == nil {
			err = checkBody(upstream, data, cut)
		}
		pictureNoted(upstream, way, answered(err))
		if err == nil || answered(err) {
			return data, err
		}
		last = err
	}
	if last == nil {
		last = ctx.Err()
	}
	return nil, last
}

// answered: an error that is an HTTP answer (a missing picture), not a way that does not work (no connection, a
// 5xx, a body that is not a picture)
func answered(err error) bool {
	var ue upstreamError
	return err == nil || (errors.As(err, &ue) && ue.status < http.StatusInternalServerError)
}
