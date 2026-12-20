package core

// How fast the server answers, and how fast what it asks answers it:
//
//   - every answer carries a Server-Timing header ("app;dur=12.3" — the milliseconds to its first byte; a
//     browser's network panel shows it beside the request);
//   - an answer slower than slowAnswer is logged (path, status, ms);
//   - each route's times are kept (count, median, 95th percentile, longest, slow ones), and so are the calls this
//     server makes out (NoteCall: the master database, TMDB…):
//
//	GET /api/timings     (admin) {"since", "routes": [{name, n, avg, p50, p95, max, slow}], "calls": [...]}
//	DELETE /api/timings  (admin) all of them counted afresh from now
//
// A route's name is its path with the ids starred (a segment with a digit or a long one) and cut after four
// segments, so /m/tmdb/card/movie/550 and …/551 are one.

import (
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	slowAnswer = 2 * time.Second
	slowCall   = 2 * time.Second
	timingKeep = 256  // the last durations a route keeps for its percentiles
	timingMax  = 1000 // routes kept at most (the rest counted as one)
)

type timingStat struct {
	n, slow    int64
	total, max time.Duration
	last       []time.Duration // a ring of the latest
	next       int
}

type timingSet struct {
	mu sync.Mutex
	m  map[string]*timingStat
}

func (s *timingSet) note(name string, d time.Duration, slow bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.m == nil {
		s.m = map[string]*timingStat{}
	}
	st := s.m[name]
	if st == nil {
		if len(s.m) >= timingMax {
			name = "(other)"
			st = s.m[name]
		}
		if st == nil {
			st = &timingStat{}
			s.m[name] = st
		}
	}
	st.n++
	st.total += d
	st.max = max(st.max, d)
	if slow {
		st.slow++
	}
	if len(st.last) < timingKeep {
		st.last = append(st.last, d)
	} else {
		st.last[st.next] = d
		st.next = (st.next + 1) % timingKeep
	}
}

// TimingRow: one route's (or call's) times, in milliseconds
type TimingRow struct {
	Name string  `json:"name"`
	N    int64   `json:"n"`
	Avg  float64 `json:"avg"`
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
	Max  float64 `json:"max"`
	Slow int64   `json:"slow"`
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

func (s *timingSet) rows() []TimingRow {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TimingRow, 0, len(s.m))
	for name, st := range s.m {
		l := append([]time.Duration(nil), st.last...)
		sort.Slice(l, func(i, j int) bool { return l[i] < l[j] })
		pct := func(p float64) float64 {
			if len(l) == 0 {
				return 0
			}
			return ms(l[min(len(l)-1, int(p*float64(len(l))))])
		}
		out = append(out, TimingRow{Name: name, N: st.n, Avg: ms(st.total / time.Duration(st.n)), P50: pct(0.5),
			P95: pct(0.95), Max: ms(st.max), Slow: st.slow})
	}
	// the most time spent first: what is worth making faster
	sort.Slice(out, func(i, j int) bool { return out[i].Avg*float64(out[i].N) > out[j].Avg*float64(out[j].N) })
	return out
}

var (
	timingMu    sync.Mutex // timingSince (a reset moves it)
	timingSince = time.Now()
	routeTimes  timingSet
	callTimes   timingSet
)

// NoteCall: a call this server made out (name: where to, e.g. "master rest kdb_titles", "tmdb api"), how long it
// took; a slow one is logged by the caller if it wants — here it is counted
func NoteCall(name string, d time.Duration) {
	callTimes.note(name, d, d >= slowCall)
}

// routeName: a path with its ids starred, at most four segments
func routeName(method, path string) string {
	segs := strings.Split(strings.Trim(path, "/"), "/")
	cut := len(segs) > 4
	if cut {
		segs = segs[:4]
	}
	for i, s := range segs {
		if len(s) > 24 || strings.ContainsAny(s, "0123456789") {
			segs[i] = "*"
		}
	}
	name := method + " /" + strings.Join(segs, "/")
	if cut {
		name += "/…"
	}
	return name
}

// timedWriter: sets Server-Timing as the answer's head goes out
type timedWriter struct {
	*statusWriter
	start time.Time
	sent  bool
}

func (w *timedWriter) head() {
	if !w.sent {
		w.sent = true
		w.Header().Set("Server-Timing", fmt.Sprintf("app;dur=%.1f", ms(time.Since(w.start))))
	}
}

func (w *timedWriter) WriteHeader(code int) {
	w.head()
	w.statusWriter.WriteHeader(code)
}

func (w *timedWriter) Write(b []byte) (int, error) {
	w.head()
	return w.statusWriter.Write(b)
}

func (w *timedWriter) Flush() {
	w.head()
	if f, ok := w.statusWriter.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *timedWriter) Unwrap() http.ResponseWriter { return w.statusWriter.ResponseWriter }

func (a *App) timingRoutes() {
	a.mux.HandleFunc("GET /api/timings", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		timingMu.Lock()
		since := timingSince
		timingMu.Unlock()
		WriteJSON(w, 200, map[string]any{"since": since.Unix(), "routes": routeTimes.rows(), "calls": callTimes.rows()})
	})
	// an admin's reset: the routes' and the calls' times counted afresh from now
	a.mux.HandleFunc("DELETE /api/timings", func(w http.ResponseWriter, r *http.Request) {
		if _, ok := adminOf(w, r); !ok {
			return
		}
		routeTimes.reset()
		callTimes.reset()
		timingMu.Lock()
		timingSince = time.Now()
		timingMu.Unlock()
		WriteJSON(w, 200, map[string]any{"ok": true})
	})
}

func (s *timingSet) reset() {
	s.mu.Lock()
	s.m = nil
	s.mu.Unlock()
}
