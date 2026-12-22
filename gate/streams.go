package gate

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// subLimit: what a subtitle file's request (/stream/sub, no place taken) may read
const subLimit = 16 << 20

// video: what one device watches — a player opens several connections for one file, they are one video
type video struct{ login, ip, hash, id string }

type watching struct {
	n      int // open connections
	cancel map[int]context.CancelFunc
}

type streams struct {
	mu   sync.Mutex
	m    map[video]*watching
	next int
	sent atomic.Int64 // bytes, all together
}

func newStreams() *streams { return &streams{m: map[video]*watching{}} }

// open takes a place for v, or says why there is none; done gives it back
func (s *streams) open(v video, a Account, cancel context.CancelFunc) (done func(), why string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.m[v]
	if x == nil {
		videos, ips := 0, map[string]bool{v.ip: true}
		for o := range s.m {
			if o.login == v.login {
				videos++
				ips[o.ip] = true
			}
		}
		if a.Streams > 0 && videos >= a.Streams {
			return nil, "на этой аренде уже идёт просмотр на всех доступных потоках"
		}
		if a.IPs > 0 && len(ips) > a.IPs {
			return nil, "на этой аренде уже смотрят из слишком многих мест"
		}
		x = &watching{cancel: map[int]context.CancelFunc{}}
		s.m[v] = x
	}
	s.next++
	id := s.next
	x.n++
	x.cancel[id] = cancel
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(x.cancel, id)
		if x.n--; x.n == 0 {
			delete(s.m, v)
		}
	}, ""
}

// stop: the streams of accounts that are gone end now
func (s *streams) stop(keep func(login string) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for v, x := range s.m {
		if !keep(v.login) {
			for _, c := range x.cancel {
				c()
			}
		}
	}
}

func (s *streams) counts() (videos, users int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	u := map[string]bool{}
	for v := range s.m {
		u[v.login] = true
	}
	return len(s.m), len(u)
}

// watched: somebody is watching this torrent now
func (s *streams) watched(hash string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for v := range s.m {
		if v.hash == hash {
			return true
		}
	}
	return false
}

// stream: /stream/<name>?link=<hash>&index=<n>&play|preload|stat — of a torrent the account added; a magnet or an
// address in link would add one past the checks (torrents add does it)
func (g *Gate) stream(w http.ResponseWriter, r *http.Request, a Account, ip string) {
	in := r.URL.Query()
	hash := strings.ToLower(in.Get("link"))
	if strings.HasPrefix(hash, "magnet:") {
		hash = magnetHash(in.Get("link"))
	}
	if !reHash.MatchString(hash) || !g.own.has(a.Login, hash) {
		fail(w, http.StatusNotFound, "нет такой раздачи: сначала её нужно добавить")
		return
	}
	q := url.Values{"link": {hash}}
	id := in.Get("index")
	if id != "" {
		if !reID.MatchString(id) {
			fail(w, http.StatusBadRequest, "index")
			return
		}
		q.Set("index", id)
	}
	if in.Has("stat") {
		q.Set("stat", "")
		g.pass(w, r, "/stream", q)
		return
	}
	for _, k := range []string{"play", "preload"} {
		if in.Has(k) {
			q.Set(k, "")
		}
	}
	if len(q) == 1 || (!q.Has("play") && !q.Has("preload")) {
		fail(w, http.StatusBadRequest, "play, preload or stat")
		return
	}
	// the name is only for the player's eyes, TorrServer takes the file by its index
	g.play(w, r, a, ip, hash, id, "/stream/file", q)
}

func (g *Gate) play(w http.ResponseWriter, r *http.Request, a Account, ip, hash, id, path string, q url.Values) {
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	sub := r.URL.Path == "/stream/sub"
	if !sub && r.Method != http.MethodHead {
		done, why := g.live.open(video{a.Login, ip, hash, id}, a, cancel)
		if why != "" {
			fail(w, http.StatusTooManyRequests, why)
			return
		}
		defer done()
	}
	res, err := g.send(r.WithContext(ctx), r.Method, path, q, "", nil)
	if err != nil {
		g.down(w, r, err)
		return
	}
	defer res.Body.Close()
	if sub && res.ContentLength > subLimit {
		fail(w, http.StatusForbidden, "файл слишком большой для субтитров")
		return
	}
	copyHeaders(w, res)
	w.WriteHeader(res.StatusCode)
	var body io.Reader = res.Body
	if sub {
		body = io.LimitReader(body, subLimit)
	}
	buf := make([]byte, 256<<10)
	rc := http.NewResponseController(w)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			// a viewer gone without a word gives the place back
			rc.SetWriteDeadline(time.Now().Add(30 * time.Minute))
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			rc.Flush()
			g.live.sent.Add(int64(n))
		}
		if err != nil {
			return
		}
	}
}

// throttle: wrong passwords from one address, 10 in a row — 15 minutes of nothing
type throttle struct {
	mu sync.Mutex
	m  map[string]tries
}

type tries struct {
	n  int
	at time.Time
}

func newThrottle() *throttle { return &throttle{m: map[string]tries{}} }

const (
	maxTries = 10
	tryPause = 15 * time.Minute
)

func (t *throttle) blocked(ip string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	x := t.m[ip]
	return x.n >= maxTries && time.Since(x.at) < tryPause
}

func (t *throttle) fail(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, x := range t.m {
		if time.Since(x.at) >= tryPause {
			delete(t.m, k)
		}
	}
	x := t.m[ip]
	t.m[ip] = tries{x.n + 1, time.Now()}
}

func (t *throttle) clear(ip string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.m, ip)
}
