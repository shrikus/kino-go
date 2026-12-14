package trackers

// Releases a live search found, back to the master: the master's walk gets to a tracker's old sections slowly, a
// viewer's search covers the whole tracker at once; what it found goes to the master's index (submit_releases), which
// adds the ones it lacks (and fills its rows' empty size, date…), so every KinoGo sees them. Gathered and sent every
// relsEvery, a batch of at most relsBatch; a release sent once a relsAgain. Only what the tracker shows everybody goes
// (no magnet but its info hash: a magnet may carry an account's passkey; no account's data); only the releases this
// index keeps (films and series) of a search the index learns from.

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"
)

// ReleaseRow: one release as the master takes it
type ReleaseRow struct {
	Tracker  string            `json:"tracker"`
	Ref      string            `json:"ref"`
	Title    string            `json:"title"`
	Details  string            `json:"details,omitempty"`
	InfoHash string            `json:"infohash,omitempty"`
	Cat      string            `json:"cat,omitempty"`
	Size     int64             `json:"size,omitempty"`
	Seeders  int               `json:"seeders"`
	Leechers int               `json:"leechers"`
	Grabs    int               `json:"grabs,omitempty"`
	Date     int64             `json:"date,omitempty"`
	Extra    map[string]string `json:"extra,omitempty"`
}

const (
	relsEvery = 30 * time.Second
	relsBatch = 500
	relsAgain = 24 * time.Hour
	relsMax   = 20000 // waiting at most (the master not answering: no more are kept)
)

var rels struct {
	sync.Mutex
	once    sync.Once
	pending map[string]ReleaseRow
	sent    map[string]time.Time
	log     *slog.Logger
}

// releaseRow: a release as it goes to the master
func releaseRow(tracker string, r Release) ReleaseRow {
	h := strings.ToLower(r.InfoHash)
	if h == "" && r.Magnet != "" {
		h = magnetHash(r.Magnet)
	}
	row := ReleaseRow{Tracker: tracker, Ref: r.Ref, Title: strings.TrimSpace(r.Title), Details: r.Details, InfoHash: h,
		Cat: r.Cat, Size: r.Size, Seeders: r.Seeders, Leechers: r.Leechers, Grabs: r.Grabs, Extra: r.Extra}
	if !r.Date.IsZero() {
		row.Date = r.Date.Unix()
	}
	return row
}

// noteReleases: a live search's releases (the ones the index keeps), to be sent to the master
func noteReleases(tracker string, found []Release, log *slog.Logger) {
	if theMaster() == nil || len(found) == 0 {
		return
	}
	s := &rels
	s.Lock()
	defer s.Unlock()
	if s.pending == nil {
		s.pending, s.sent, s.log = map[string]ReleaseRow{}, map[string]time.Time{}, log
	}
	now := time.Now()
	for _, r := range found {
		if r.Ref == "" || strings.TrimSpace(r.Title) == "" || len(s.pending) >= relsMax {
			continue
		}
		k := tracker + "|" + r.Ref
		if at, ok := s.sent[k]; ok && now.Sub(at) < relsAgain {
			continue
		}
		s.pending[k] = releaseRow(tracker, r)
	}
	s.once.Do(func() { go relsLoop() })
}

func relsLoop() {
	for range time.Tick(relsEvery) {
		sendReleases(context.Background())
	}
}

// sendReleases: what waits, to the master, in batches (a batch it fails: the rest wait for the next round, as long as
// the queue is not full; one it refuses — over its hourly limit — is dropped)
func sendReleases(ctx context.Context) {
	mm := theMaster()
	s := &rels
	s.Lock()
	now := time.Now()
	for k, at := range s.sent {
		if now.Sub(at) >= relsAgain {
			delete(s.sent, k)
		}
	}
	keys := make([]string, 0, len(s.pending))
	rows := make([]ReleaseRow, 0, len(s.pending))
	for k, r := range s.pending {
		keys = append(keys, k)
		rows = append(rows, r)
	}
	s.pending = map[string]ReleaseRow{}
	log := s.log
	s.Unlock()
	if mm == nil || len(rows) == 0 {
		return
	}
	added := 0
	for len(rows) > 0 {
		n := min(len(rows), relsBatch)
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		a, err := mm.Releases(c, rows[:n])
		cancel()
		if err != nil {
			if log != nil {
				log.Warn("releases to the master", "rows", n, "err", err)
			}
			// the master down: the rest back in the queue for the next round (a newer note of one wins)
			s.Lock()
			for i, k := range keys {
				if _, ok := s.pending[k]; !ok && len(s.pending) < relsMax {
					s.pending[k] = rows[i]
				}
			}
			s.Unlock()
			return
		}
		s.Lock()
		for _, k := range keys[:n] {
			s.sent[k] = now
		}
		s.Unlock()
		if a > 0 {
			added += a
		}
		rows, keys = rows[n:], keys[n:]
	}
	if log != nil && added > 0 {
		log.Info("releases to the master", "added", added)
	}
}
