package tmdb

// The pictures, fetched by this server itself (kino-db keeps the data, not the pictures): TMDB's straight from TMDB,
// and when it does not answer from where the server stands (it shuts out some countries by DNS) from the public
// mirrors — TMDB again in 10 minutes; Kinopoisk's from Kinopoisk's own addresses. All kept in this server's cache.
//
//	GET /img/{size}/{file}                  a TMDB picture (catalog.go)
//	GET /m/ratings/kp/poster/{id}?small=1   a Kinopoisk title's poster
//	GET /m/ratings/kp/staff/{id}            a person's photo
//	GET /m/ratings/kp/cover/{id}            a title's backdrop (its address asked of kino-db: it is in the card)
//
// The mirrors are picked at random each time (the load spread over them); one that fails is skipped for 5 minutes.
// Failing is not answering: no connection, a 5xx, or a 200 that is not a picture; a 404 is an answer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core/cache"
)

var imgMirrors = []string{"https://imagetmdb.com/t/p/", "https://nl.imagetmdb.com/t/p/", "https://pl.imagetmdb.com/t/p/",
	"https://de.imagetmdb.com/t/p/", "https://lampa.byskaz.ru/tmdb/img/t/p/"}

// kpURLPol: a backdrop's address asked of kino-db — kept as long as its picture
var kpURLPol = cache.Policy{Fresh: 30 * 24 * time.Hour, Keep: 365 * 24 * time.Hour, Negative: time.Minute, Timeout: 20 * time.Second}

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

// --- Kinopoisk's

// kpID: a path's positive Kinopoisk id
func kpID(r *http.Request) (int, bool) {
	n, err := strconv.Atoi(r.PathValue("id"))
	return n, err == nil && n > 0 && n < 1e9
}

func (m *Module) handleKPPoster(w http.ResponseWriter, r *http.Request) {
	id, ok := kpID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	dir := "kp"
	if r.URL.Query().Get("small") == "1" {
		dir = "kp_small"
	}
	m.kpPicture(w, r, "https://kinopoiskapiunofficial.tech/images/posters/"+dir+"/"+strconv.Itoa(id)+".jpg", 0)
}

// handleKPStaff: a person's photo; Kinopoisk's stub for a person without one (its logo, 2.4 KB) is none — the card
// shows an empty circle instead
func (m *Module) handleKPStaff(w http.ResponseWriter, r *http.Request) {
	id, ok := kpID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	m.kpPicture(w, r, "https://st.kp.yandex.net/images/actor_iphone/iphone360_"+strconv.Itoa(id)+".jpg", 4<<10)
}

// handleKPCover: a title's backdrop — its address is in the card kino-db holds (asked once, kept with the picture)
func (m *Module) handleKPCover(w http.ResponseWriter, r *http.Request) {
	id, ok := kpID(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	u, err := m.kpCoverURL(r.Context(), id)
	if errors.Is(err, errNoCover) {
		w.Header().Set("Cache-Control", "public, max-age=3600")
		http.NotFound(w, r)
		return
	}
	if err != nil {
		http.Error(w, clientErr(err), http.StatusBadGateway)
		return
	}
	m.kpPicture(w, r, u, 0)
}

// errNoCover: Kinopoisk has no backdrop of the title (kept as a negative answer: a minute)
var errNoCover = errors.New("Кинопоиск: фона нет")

// kpCoverURL: a title's backdrop's address, from kino-db
func (m *Module) kpCoverURL(ctx context.Context, id int) (string, error) {
	data, _, err := m.kpImg.Get(ctx, "kp-cover/"+strconv.Itoa(id), kpURLPol, func(ctx context.Context) ([]byte, error) {
		w := theMaster()
		if w == nil {
			return nil, errNoMaster
		}
		token := ""
		if w.token != nil {
			t, err := w.token(ctx)
			if err != nil {
				return nil, redactErr(err)
			}
			token = t
		}
		data, _, err := m.get(ctx, w.url+"/m/ratings/kp/cover/"+strconv.Itoa(id)+"?url=1", token)
		if err != nil {
			var ue upstreamError
			if errors.As(err, &ue) && ue.status == http.StatusNotFound {
				return nil, errNoCover
			}
			return nil, redactErr(err)
		}
		var c struct {
			URL string `json:"url"`
		}
		if json.Unmarshal(data, &c) != nil || !kpPictureHost(c.URL) {
			m.log.Warn("tmdb: kino-db's answer is no Kinopoisk picture's address", "kp", id, "answer", string(data[:min(len(data), 200)]))
			return nil, errNoCover
		}
		return []byte(c.URL), nil
	})
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// kpPictureHost: an address a Kinopoisk picture is fetched from — https on Yandex's hosts (its picture service, its
// CDN) or Kinopoisk API Unofficial's pictures only (a backdrop's address comes from elsewhere)
func kpPictureHost(u string) bool {
	p, err := url.Parse(u)
	if err != nil || p.Scheme != "https" || p.User != nil || p.Port() != "" {
		return false
	}
	h := p.Hostname()
	return strings.HasSuffix(h, ".yandex.net") || h == "kinopoiskapiunofficial.tech" && strings.HasPrefix(p.Path, "/images/")
}

// kpPicture: a Kinopoisk picture through this server's cache; one smaller than least bytes is no picture
func (m *Module) kpPicture(w http.ResponseWriter, r *http.Request, u string, least int) {
	data, _, err := m.kpImg.Get(r.Context(), u, m.imgPol, func(ctx context.Context) ([]byte, error) {
		data, cut, err := m.get(ctx, u, "")
		if err == nil && (cut || !strings.HasPrefix(http.DetectContentType(data), "image/")) {
			err = fmt.Errorf("%w: not a picture", errBadBody)
		}
		return data, err
	})
	if err != nil {
		var ue upstreamError
		if errors.As(err, &ue) && ue.status == http.StatusNotFound {
			w.Header().Set("Cache-Control", "public, max-age=86400")
			http.NotFound(w, r)
			return
		}
		http.Error(w, clientErr(err), http.StatusBadGateway)
		return
	}
	if len(data) < least {
		w.Header().Set("Cache-Control", "public, max-age=604800")
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", http.DetectContentType(data))
	w.Header().Set("Cache-Control", "public, max-age=604800")
	w.Write(data)
}
