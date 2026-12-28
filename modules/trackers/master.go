package trackers

// The master: the trackers' index kept in the master (kinoapi, which walks the trackers; read through the kinoapi
// module). This server's index is a lazy replica: a search asks the master's index for that tracker and text
// (once in a while), keeps what came here and searches here as before. This server walks no catalog: the master
// crawls the trackers, softly, for everybody. Live searches go on as they were (the viewers' own accounts).

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Master: the master's index (modules/master implements it)
type Master interface {
	// Search: a tracker's releases with every word of text, the most seeded first: a JSON array of rows as the sync
	// hands them (tracker, ref, title, details, magnet, infohash, cat, size, seeders, …, first_seen, updated)
	Search(ctx context.Context, tracker, text string, limit int) (json.RawMessage, error)
	// Counts: each tracker's releases in the master's index
	Counts(ctx context.Context) (map[string]int, error)
	// Seeds: live seeders seen here, for the releases the master's index has (seeds.go) -> how many it updated
	Seeds(ctx context.Context, rows []SeedRow) (int, error)
	// Releases: the releases a live search here found (submit.go): the master adds the ones it lacks -> how many
	Releases(ctx context.Context, rows []ReleaseRow) (int, error)
	// Gone: the releases their trackers said are no more (gone.go): the master drops them -> how many
	Gone(ctx context.Context, rows []GoneRow) (int, error)
	// Codes: the trackers that asked the master's walk for a code from a picture (told to its admin's KinoGo only); ErrNoCall: an
	// older master
	Codes(ctx context.Context) ([]CodeAsked, error)
	// CodeTyped: the code is typed from this address: the master's walk goes on -> whether it waited
	CodeTyped(ctx context.Context, tracker string) (bool, error)
}

// ErrNoCall: the master (an older one) has no such call
var ErrNoCall = errors.New("the master has no such call")

// CodeAsked: a tracker the master's walk rests from until a person types the code
type CodeAsked struct {
	Tracker string `json:"tracker"`
	At      int64  `json:"at"` // when it asked, unix
}

// masterCounts: the master's counts as last asked (Status shows them; asked again after countsFresh, in the
// background: a status request never waits for the master)
var masterCounts struct {
	sync.Mutex
	n    map[string]int
	at   time.Time
	busy bool
}

const countsFresh = 10 * time.Minute

// counts: the master's count of a tracker's releases (false — not known yet)
func counts(tracker string) (int, bool) {
	mm := theMaster()
	if mm == nil {
		return 0, false
	}
	c := &masterCounts
	c.Lock()
	defer c.Unlock()
	if time.Since(c.at) > countsFresh && !c.busy {
		c.busy = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			n, err := mm.Counts(ctx)
			c.Lock()
			defer c.Unlock()
			c.busy = false
			c.at = time.Now()
			if err != nil {
				c.at = time.Now().Add(masterRetry - countsFresh) // a miss: again in a minute
				return
			}
			c.n = n
		}()
	}
	n, ok := c.n[tracker]
	return n, ok || c.n != nil
}

type masterBox struct{ r Master }

var master atomic.Pointer[masterBox]

// SetMaster: the master this index replicates (nil — none: the index fills itself)
func SetMaster(r Master) {
	if r == nil {
		master.Store(nil)
		return
	}
	master.Store(&masterBox{r})
}

func theMaster() Master {
	if b := master.Load(); b != nil {
		return b.r
	}
	return nil
}

// masterFresh: a tracker's text asked of the master is asked again after this (a miss — the master did not answer —
// after masterRetry)
const (
	masterFresh = 30 * time.Minute
	masterRetry = time.Minute
)

var asked struct {
	sync.Mutex
	at    map[string]time.Time
	swept time.Time // when the ones past their time were last dropped
}

// maxText: a longer text is no title and is not asked of the master
const maxText = 500

// fromMaster: the master's releases of a tracker for text, into the index (once in masterFresh a text)
func (x *Index) fromMaster(ctx context.Context, tracker, text string, tm *searchTimes) []syncRow {
	r := theMaster()
	if r == nil || strings.TrimSpace(text) == "" || len(text) > maxText {
		return nil
	}
	if n, known := counts(tracker); known && n == 0 {
		return nil // it has none of this tracker (or the key is not told of it)
	}
	key := tracker + "|" + searchText(strings.TrimSpace(text))
	asked.Lock()
	if asked.at == nil {
		asked.at = map[string]time.Time{}
	}
	if now := time.Now(); now.Sub(asked.swept) > masterRetry {
		asked.swept = now
		maps.DeleteFunc(asked.at, func(_ string, t time.Time) bool { return now.After(t) })
	}
	if time.Now().Before(asked.at[key]) {
		asked.Unlock()
		return nil
	}
	asked.at[key] = time.Now().Add(masterFresh)
	asked.Unlock()
	failed := func(rows int, err error) {
		if x.log != nil {
			x.log.Warn("master's releases not taken", "tracker", tracker, "text", text, "rows", rows, "err", err)
		}
		asked.Lock()
		asked.at[key] = time.Now().Add(masterRetry)
		asked.Unlock()
	}
	mctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	t0 := time.Now()
	raw, err := r.Search(mctx, tracker, text, 300)
	tm.master = time.Since(t0)
	var rows []syncRow
	if err == nil {
		err = json.Unmarshal(raw, &rows)
	}
	if err != nil {
		failed(len(rows), err)
		return nil
	}
	rows = slices.DeleteFunc(rows, func(r syncRow) bool { return x.Gone(tracker, r.Ref) }) // gone.go: not back
	for i := range rows {
		rows[i].Tracker = tracker
	}
	// into the index behind the answer: the search answers with these rows at once (Index.Search). Written before
	// it, ~30 of them in a row (one writer) held a new title's first search 1-3 s.
	go func() {
		bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if _, err := x.Import(bg, rows); err != nil {
			failed(len(rows), err)
		}
	}()
	return rows
}
