package kinodb

// What KinoDB holds, part by part — Status's KinoDB tiles.

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"time"
)

// Counts: KinoDB's parts and its file's size
type Counts struct {
	Titles   int64 `json:"titles"`   // films and series
	Persons  int64 `json:"persons"`  // people
	Credits  int64 `json:"credits"`  // titles with their people
	Seasons  int64 `json:"seasons"`  // seasons with their episodes
	Episodes int64 `json:"episodes"` // episodes
	Marks    int64 `json:"marks"`    // films and episodes with their intro's and credits' markers
	TMDB     int64 `json:"tmdb"`     // titles with TMDB's part of their card
	Calendar int64 `json:"calendar,omitempty"`
	Bytes    int64 `json:"bytes,omitempty"` // the database's file
}

// the titles with TMDB's card (a partial index)
const countTMDB = `SELECT COUNT(*) FROM title_src INDEXED BY title_src_tmdb WHERE src = 'tmdb'`

// countChecked: count, and the first query that failed (a busy database, a request gone): such numbers are not kept
func (d *DB) countChecked(ctx context.Context) (Counts, error) {
	var c Counts
	var failed error
	for _, q := range []struct {
		dst *int64
		sql string
	}{
		{&c.Titles, `SELECT COUNT(*) FROM titles WHERE merged_into = 0 AND deleted = 0`},
		{&c.Persons, `SELECT COUNT(*) FROM persons`},
		{&c.Credits, `SELECT COUNT(*) FROM titles WHERE merged_into = 0 AND credits_at > 0`},
		{&c.Seasons, `SELECT COUNT(*) FROM seasons WHERE at > 0`},
		{&c.Episodes, `SELECT COUNT(*) FROM episodes`},
		{&c.Marks, `SELECT COUNT(*) FROM markers`},
		{&c.TMDB, countTMDB},
		{&c.Calendar, `SELECT COUNT(*) FROM calendar`},
	} {
		if err := d.db.QueryRowContext(ctx, q.sql).Scan(q.dst); err != nil && failed == nil {
			failed = err
		}
	}
	return c, failed
}

var countsCache struct {
	sync.Mutex
	c       Counts
	at      time.Time
	running bool
}

// Counts: the database's parts and its file's size (counted once a minute: Status asks every few seconds; gone
// stale — counted again in the background, the last ones served meanwhile: a count takes seconds)
func (m *Module) counts(ctx context.Context) Counts {
	countsCache.Lock()
	if countsCache.at.IsZero() { // after a start: the last numbers kept, shown at once while they are counted again
		var k struct {
			C  Counts `json:"c"`
			At int64  `json:"at"`
		}
		if b, ok, _ := m.store.KV(ctx, "counts.parts"); ok && json.Unmarshal(b, &k) == nil && k.At > 0 {
			countsCache.c, countsCache.at = k.C, time.Unix(k.At, 0)
		}
	}
	c, at := countsCache.c, countsCache.at
	if !at.IsZero() {
		if time.Since(at) >= time.Minute && !countsCache.running {
			countsCache.running = true
			go func() {
				n, err := m.countNow(context.WithoutCancel(ctx))
				countsCache.Lock()
				if err == nil {
					countsCache.c, countsCache.at = n, time.Now()
					m.keepCounts("counts.parts", n)
				}
				countsCache.running = false
				countsCache.Unlock()
			}()
		}
		countsCache.Unlock()
		return c
	}
	countsCache.Unlock()
	// counted to its end even when the request is gone (a cancelled count's zeros were kept for a minute); a failed
	// one is not kept
	c, err := m.countNow(context.WithoutCancel(ctx))
	if err == nil {
		countsCache.Lock()
		countsCache.c, countsCache.at = c, time.Now()
		m.keepCounts("counts.parts", c)
		countsCache.Unlock()
	}
	return c
}

func (m *Module) countNow(ctx context.Context) (Counts, error) {
	c, err := m.db.countChecked(ctx)
	for _, f := range []string{m.path, m.path + "-wal"} {
		if st, err := os.Stat(f); err == nil {
			c.Bytes += st.Size()
		}
	}
	return c, err
}
