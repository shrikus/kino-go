package trackers

// A release as the index hands it on (syncRow): the master hands its releases so (its rel_search),
// and a KinoGo keeps what its searches find there (Import, master.go). A row keeps the time it last
// changed and replaces ours only when newer.

import (
	"context"
	"net/url"
	"strings"
	"time"
)

// syncRow: a release as the master database hands it
type syncRow struct {
	Tracker   string `json:"tracker"`
	Ref       string `json:"ref"`
	Title     string `json:"title"`
	Details   string `json:"details,omitempty"`
	Magnet    string `json:"magnet,omitempty"`
	InfoHash  string `json:"infohash,omitempty"`
	Cat       string `json:"cat,omitempty"`
	Size      int64  `json:"size,omitempty"`
	Seeders   int    `json:"seeders,omitempty"`
	Leechers  int    `json:"leechers,omitempty"`
	Grabs     int    `json:"grabs,omitempty"`
	Date      int64  `json:"date,omitempty"`
	Extra     string `json:"extra,omitempty"`
	FirstSeen int64  `json:"first_seen"`
	Updated   int64  `json:"updated"`
}

// bareMagnet: a magnet link with its info hash and name only — the trackers in it may carry somebody's passkey
func bareMagnet(m string) string {
	if !strings.HasPrefix(m, "magnet:?") {
		return ""
	}
	q, err := url.ParseQuery(strings.TrimPrefix(m, "magnet:?"))
	if err != nil || q.Get("xt") == "" {
		return ""
	}
	out := "magnet:?xt=" + q.Get("xt")
	if dn := q.Get("dn"); dn != "" {
		out += "&dn=" + url.QueryEscape(dn)
	}
	return out
}

// Import: releases from the master database — a new one added, a known one replaced only when the master's is newer.
// 500 a transaction: a long one would hold the index's writes (a live search's) on a locked database.
func (x *Index) Import(ctx context.Context, rows []syncRow) (int, error) {
	return x.importTimed(ctx, rows, nil)
}

// importTimed: Import, its time waiting for the writes before it and writing added to tm (when given)
func (x *Index) importTimed(ctx context.Context, rows []syncRow, tm *searchTimes) (int, error) {
	n := 0
	for i := 0; i < len(rows); i += 500 {
		c, err := x.importChunk(ctx, rows[i:min(i+500, len(rows))], tm)
		n += c
		if err != nil {
			return n, err
		}
	}
	return n, nil
}

func (x *Index) importChunk(ctx context.Context, rows []syncRow, tm *searchTimes) (int, error) {
	if len(rows) == 0 {
		return 0, nil
	}
	t0 := time.Now()
	x.wmu.Lock() // one write at a time (Index.wmu)
	defer x.wmu.Unlock()
	if tm != nil {
		t1 := time.Now()
		tm.wait += t1.Sub(t0)
		defer func() { tm.write += time.Since(t1) }()
	}
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	st, err := tx.PrepareContext(ctx, `INSERT INTO trackers_releases
	(tracker, ref, title, search, details, magnet, infohash, cat, size, seeders, leechers, grabs, date, extra, first_seen, updated)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(tracker, ref) DO UPDATE SET
	title    = excluded.title,
	search   = excluded.search,
	details  = CASE WHEN excluded.details  != '' THEN excluded.details  ELSE details  END,
	magnet   = CASE WHEN excluded.magnet   != '' THEN excluded.magnet   ELSE magnet   END,
	infohash = CASE WHEN excluded.infohash != '' THEN excluded.infohash ELSE infohash END,
	cat      = CASE WHEN excluded.cat      != '' THEN excluded.cat      ELSE cat      END,
	size     = CASE WHEN excluded.size > 0 THEN excluded.size ELSE size END,
	seeders  = excluded.seeders,
	leechers = excluded.leechers,
	grabs    = MAX(excluded.grabs, grabs),
	date     = CASE WHEN excluded.date > 0 THEN excluded.date ELSE date END,
	extra    = CASE WHEN excluded.extra != '' THEN excluded.extra ELSE extra END,
	first_seen = MIN(first_seen, excluded.first_seen),
	updated  = excluded.updated
WHERE excluded.updated > trackers_releases.updated`)
	if err != nil {
		return 0, err
	}
	defer st.Close()
	n := 0
	for _, r := range rows {
		if r.Tracker == "" || r.Ref == "" || r.Title == "" {
			continue
		}
		res, err := st.ExecContext(ctx, r.Tracker, r.Ref, r.Title, searchText(r.Title), r.Details, bareMagnet(r.Magnet), r.InfoHash,
			r.Cat, r.Size, r.Seeders, r.Leechers, r.Grabs, r.Date, r.Extra, r.FirstSeen, r.Updated)
		if err != nil {
			return n, err
		}
		if c, _ := res.RowsAffected(); c > 0 {
			n++
		}
	}
	return n, tx.Commit()
}
