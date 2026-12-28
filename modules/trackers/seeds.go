package trackers

// Live seeders back to the master: a live search here sees a tracker's seeders now; they are sent to the master's
// index (submit_seeds), which the master's crawl refreshes far less often — every KinoGo's viewers keep it fresh for the
// others. Gathered and sent every seedsEvery, a batch of at most seedsBatch; a release sent once in seedsAgain. Only
// numbers go (tracker, ref, seeders, leechers: no account's data); the master takes them for releases it has.

import (
	"context"
	"log/slog"
	"sync"
	"time"
)

// SeedRow: one release's live numbers
type SeedRow struct {
	Tracker  string `json:"tracker"`
	Ref      string `json:"ref"`
	Seeders  int    `json:"seeders"`
	Leechers int    `json:"leechers"`
}

const (
	seedsEvery = 30 * time.Second
	seedsBatch = 1000
	seedsAgain = 10 * time.Minute
	seedsMax   = 20000 // waiting at most (the master not answering: the oldest are not kept for ever)
)

var seeds struct {
	sync.Mutex
	once    sync.Once
	pending map[string]SeedRow
	sent    map[string]time.Time
	log     *slog.Logger
}

// noteSeeds: a live search's releases, to be sent to the master (none: nothing to do)
func noteSeeds(tracker string, rels []Release, log *slog.Logger) {
	if theMaster() == nil || len(rels) == 0 {
		return
	}
	s := &seeds
	s.Lock()
	defer s.Unlock()
	if s.pending == nil {
		s.pending, s.sent, s.log = map[string]SeedRow{}, map[string]time.Time{}, log
	}
	now := time.Now()
	for _, r := range rels {
		if r.Ref == "" || len(s.pending) >= seedsMax {
			continue
		}
		k := tracker + "|" + r.Ref
		if at, ok := s.sent[k]; ok && now.Sub(at) < seedsAgain {
			continue
		}
		s.pending[k] = SeedRow{Tracker: tracker, Ref: r.Ref, Seeders: r.Seeders, Leechers: r.Leechers}
	}
	s.once.Do(func() { go seedsLoop() })
}

// noteGone: a release its tracker has no more: no seeders there, whatever its search said a moment ago (gone.go)
func noteGone(tracker, ref string, log *slog.Logger) {
	if theMaster() == nil {
		return
	}
	seeds.Lock()
	delete(seeds.sent, tracker+"|"+ref)
	seeds.Unlock()
	noteSeeds(tracker, []Release{{Ref: ref}}, log)
}

func seedsLoop() {
	for range time.Tick(seedsEvery) {
		sendSeeds(context.Background())
	}
}

// sendSeeds: what waits, to the master, in batches (a batch it refuses or fails is dropped: the next search brings
// fresher numbers anyway)
func sendSeeds(ctx context.Context) {
	mm := theMaster()
	s := &seeds
	s.Lock()
	now := time.Now()
	for k, at := range s.sent {
		if now.Sub(at) >= seedsAgain {
			delete(s.sent, k)
		}
	}
	rows := make([]SeedRow, 0, len(s.pending))
	for k, r := range s.pending {
		rows = append(rows, r)
		s.sent[k] = now
	}
	s.pending = map[string]SeedRow{}
	log := s.log
	s.Unlock()
	if mm == nil || len(rows) == 0 {
		return
	}
	updated := 0
	for len(rows) > 0 {
		n := min(len(rows), seedsBatch)
		c, cancel := context.WithTimeout(ctx, 30*time.Second)
		u, err := mm.Seeds(c, rows[:n])
		cancel()
		if err != nil {
			if log != nil {
				log.Warn("live seeders to the master", "rows", n, "err", err)
			}
			return
		}
		if u > 0 {
			updated += u
		}
		rows = rows[n:]
	}
	if log != nil && updated > 0 {
		log.Debug("live seeders to the master", "updated", updated)
	}
}
