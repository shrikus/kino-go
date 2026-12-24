package gate

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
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
	n     int // open connections
	first int // the number of the first one: who came earlier
	conns map[int]conn
}

type conn struct {
	pass   string // the password's hash it was let in with
	cancel context.CancelFunc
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
		x = &watching{first: s.next + 1, conns: map[int]conn{}}
		s.m[v] = x
	}
	if x.n >= maxConns {
		return nil, "слишком много соединений на одно видео"
	}
	s.next++
	id := s.next
	x.n++
	x.conns[id] = conn{a.Pass, cancel}
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(x.conns, id)
		if x.n--; x.n == 0 {
			delete(s.m, v)
		}
	}, ""
}

// check: the streams of those who may not watch (any more) end now — gone, their term over, another password; and the
// latest ones past the limits, when these became smaller
func (s *streams) check(accs map[string]Account, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	by := map[string][]video{}
	for v, x := range s.m {
		a, ok := accs[v.login]
		left := false
		for _, c := range x.conns {
			if !ok || c.pass != a.Pass || now.Unix() >= a.Until {
				c.cancel()
			} else {
				left = true
			}
		}
		if left {
			by[v.login] = append(by[v.login], v)
		}
	}
	for login, l := range by {
		slices.SortFunc(l, func(x, y video) int { return s.m[x].first - s.m[y].first })
		a, n, ips := accs[login], 0, map[string]bool{}
		for _, v := range l {
			if (a.Streams > 0 && n >= a.Streams) || (a.IPs > 0 && !ips[v.ip] && len(ips) >= a.IPs) {
				for _, c := range s.m[v].conns {
					c.cancel()
				}
				continue
			}
			n++
			ips[v.ip] = true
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

// videos: what is watched now
func (s *streams) videos() []video {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Collect(maps.Keys(s.m))
}

// watched: somebody is watching this torrent now; but: an account not counted ("" — none)
func (s *streams) watched(hash, but string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for v := range s.m {
		if v.hash == hash && (but == "" || v.login != but) {
			return true
		}
	}
	return false
}

// small: the whole file is one of subtitles by its size, whatever part of it was asked for: parts of a film, one after
// another, would be watching without a place
func small(res *http.Response) bool {
	if res.StatusCode == http.StatusPartialContent {
		_, total, _ := strings.Cut(res.Header.Get("Content-Range"), "/")
		n, err := strconv.ParseInt(total, 10, 64)
		return err == nil && n <= subLimit
	}
	return res.ContentLength <= subLimit
}

// what one account may have going at once besides its videos
const (
	maxConns = 16 // connections to one video
	maxSub   = 6  // subtitle files, HEADs
	maxFfp   = 4  // ffprobe runs, each a process on the server for up to a minute
	maxAdd   = 3  // torrents being added
	maxAsk   = 16 // small questions: the list, the cache, a stream's state
)

// slots: how many of a kind go on now
type slots struct {
	mu sync.Mutex
	m  map[string]int
}

func (s *slots) take(kind string, most int) (done func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]int{}
	}
	if s.m[kind] >= most {
		return nil, false
	}
	s.m[kind]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.m[kind]--; s.m[kind] <= 0 {
			delete(s.m, kind)
		}
	}, true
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
		if done, ok := g.asked(w, a); ok {
			defer done()
			res, err := g.send(r, r.Method, "/stream", q, "", nil)
			if err != nil {
				g.down(w, r, err)
				return
			}
			defer res.Body.Close()
			b, err := io.ReadAll(io.LimitReader(res.Body, 32<<20))
			if err != nil {
				g.down(w, r, err)
				return
			}
			g.replyTorrent(w, res.StatusCode, b, a) // without what others wrote in it
		}
		return
	}
	for _, k := range []string{"play", "preload"} {
		if k == "preload" && (r.Method == http.MethodHead || r.URL.Path == "/stream/sub") {
			continue // it takes no place, and preloading downloads
		}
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
	} else {
		done, ok := g.busy.take(a.Login+" sub", maxSub)
		if !ok {
			fail(w, http.StatusTooManyRequests, "слишком много запросов сразу")
			return
		}
		defer done()
	}
	if hash != "" && !g.ready(ctx, w, r, a.Login, hash) {
		return
	}
	res, err := g.send(r.WithContext(ctx), r.Method, path, q, "", nil)
	if err != nil {
		g.down(w, r, err)
		return
	}
	defer res.Body.Close()
	if sub && !small(res) {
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

// the speed test: one at a time for an account, a few in speedFor; the client reads for 7 seconds and hangs up, and the
// next one may come before that is seen here
const (
	maxSpeed = 15
	speedFor = 10 * time.Minute
)

var speedWait = 3 * time.Second

// measure: a turn for a speed test, or why there is none
func (g *Gate) measure(r *http.Request, a Account) (done func(), why string) {
	if r.Method == http.MethodHead {
		return func() {}, ""
	}
	for stop := time.Now().Add(speedWait); ; {
		done, ok := g.busy.take(a.Login+" speed", 1)
		if ok {
			if !g.speed.allow(a.Login, time.Now()) {
				done()
				return nil, "слишком много замеров скорости подряд, попробуйте через несколько минут"
			}
			return done, ""
		}
		if time.Now().After(stop) {
			return nil, "скорость уже замеряют на другом устройстве, попробуйте через несколько секунд"
		}
		select {
		case <-r.Context().Done():
			return nil, "замер отменён"
		case <-time.After(50 * time.Millisecond):
		}
	}
}

// pace: when each account's last speed tests began
type pace struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

func (p *pace) allow(login string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.m == nil {
		p.m = map[string][]time.Time{}
	}
	for l, list := range p.m {
		if list = slices.DeleteFunc(list, func(t time.Time) bool { return now.Sub(t) >= speedFor }); len(list) == 0 {
			delete(p.m, l)
		} else {
			p.m[l] = list
		}
	}
	if len(p.m[login]) >= maxSpeed {
		return false
	}
	p.m[login] = append(p.m[login], now)
	return true
}

// throttle: wrong passwords from one address, 10 without a quarter of an hour between — they are not looked at for 15 minutes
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

func (t *throttle) fail(ip string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	for k, x := range t.m {
		if time.Since(x.at) >= tryPause {
			delete(t.m, k)
		}
	}
	x := t.m[ip]
	t.m[ip] = tries{x.n + 1, time.Now()}
	return x.n + 1
}
