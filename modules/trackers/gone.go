package trackers

// Releases a tracker no longer has, and the same torrent taken from another tracker.
//
// A tracker's search and the indexes go on listing a release for a while after the site removed it, with the seeders of
// its last day: it stood first in a card and did not play. When a site says in so many words that a release is no more
// (ErrGone: its driver knows the words; an error of any other kind says nothing), the release is dropped from the index
// and is not taken back for goneFor, from the master either. What its file needs is kept (trackers_gone): whoever still
// has the release on the screen or in the history gets the same torrent, by its info hash, from a public tracker.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/text/encoding/charmap"
)

// ErrGone: the site says it has no such release (any more), or no file for it
var ErrGone = errors.New("раздача удалена с трекера")

// goneFor: how long a release its tracker said is no more is not taken back (as the master's)
const goneFor = 30 * 24 * time.Hour

const goneSchema = `
CREATE TABLE IF NOT EXISTS trackers_gone (
	tracker  TEXT    NOT NULL,
	ref      TEXT    NOT NULL,
	title    TEXT    NOT NULL DEFAULT '',
	magnet   TEXT    NOT NULL DEFAULT '',
	infohash TEXT    NOT NULL DEFAULT '',
	at       INTEGER NOT NULL,
	PRIMARY KEY (tracker, ref)
) WITHOUT ROWID;
`

// loadGone: the releases gone, into memory (every search looks there), the ones past goneFor dropped
func (x *Index) loadGone() error {
	if _, err := x.db.Exec(`DELETE FROM trackers_gone WHERE at < ?`, time.Now().Add(-goneFor).Unix()); err != nil {
		return err
	}
	rows, err := x.db.Query(`SELECT tracker, ref, at FROM trackers_gone`)
	if err != nil {
		return err
	}
	defer rows.Close()
	gone := map[string]time.Time{}
	for rows.Next() {
		var tracker, ref string
		var at int64
		if err := rows.Scan(&tracker, &ref, &at); err != nil {
			return err
		}
		gone[tracker+"|"+ref] = time.Unix(at, 0)
	}
	x.goneMu.Lock()
	x.gone = gone
	x.goneMu.Unlock()
	return rows.Err()
}

// Gone: the tracker said the release is no more, less than goneFor ago
func (x *Index) Gone(tracker, ref string) bool {
	if x == nil {
		return false
	}
	x.goneMu.RLock()
	defer x.goneMu.RUnlock()
	at, ok := x.gone[tracker+"|"+ref]
	return ok && time.Since(at) < goneFor
}

// SetGone: the tracker says the release is no more: out of the index, what its file needs kept
func (x *Index) SetGone(ctx context.Context, tracker, ref string) error {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now()
	if _, err := tx.ExecContext(ctx, `INSERT INTO trackers_gone (tracker, ref, at) VALUES (?, ?, ?)
ON CONFLICT (tracker, ref) DO UPDATE SET at = excluded.at`, tracker, ref, now.Unix()); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE trackers_gone SET title = r.title, magnet = r.magnet, infohash = r.infohash
FROM trackers_releases r WHERE r.tracker = trackers_gone.tracker AND r.ref = trackers_gone.ref
	AND trackers_gone.tracker = ? AND trackers_gone.ref = ?`, tracker, ref); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM trackers_releases WHERE tracker = ? AND ref = ?`, tracker, ref); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	x.goneMu.Lock()
	x.gone[tracker+"|"+ref] = now
	x.goneMu.Unlock()
	return nil
}

// dropGone: rels without the ones the tracker said are no more
func (x *Index) dropGone(tracker string, rels []Release) []Release {
	return slices.DeleteFunc(rels, func(r Release) bool { return x.Gone(tracker, r.Ref) })
}

// Copy: a release of another tracker with the same torrent
type Copy struct{ Tracker, Ref string }

// Copies: the other trackers' releases with the info hash, the most seeded first
func (x *Index) Copies(ctx context.Context, hash, but string) ([]Copy, error) {
	// the drivers write a hash in capitals, the master in small letters
	rows, err := x.db.QueryContext(ctx, `SELECT tracker, ref FROM trackers_releases
WHERE infohash != '' AND infohash IN (?, ?) AND tracker != ? ORDER BY seeders DESC`, strings.ToLower(hash), strings.ToUpper(hash), but)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Copy
	for rows.Next() {
		var c Copy
		if err := rows.Scan(&c.Tracker, &c.Ref); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// markGone: the site said ref is no more
func (t *Tracker) markGone(ctx context.Context, ref string) {
	if t.index == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if err := t.index.SetGone(ctx, t.info.ID, ref); err != nil {
		t.log.Warn("a release gone, not kept as such", "ref", ref, "err", err)
		return
	}
	t.log.Info("the release is no more on the tracker: out of the index", "ref", ref)
	noteGone(t.info.ID, ref, t.log)
}

// GoneRow: a release its tracker said is no more, as the master takes it
type GoneRow struct {
	Tracker string `json:"tracker"`
	Ref     string `json:"ref"`
}

const (
	goneBatch = 100
	goneMax   = 1000 // waiting at most (the master not answering: no more are kept)
)

var gones struct {
	sync.Mutex
	pending map[GoneRow]bool
	log     *slog.Logger
}

// noteGone: to be told to the master, with the seeders' round (seeds.go)
func noteGone(tracker, ref string, log *slog.Logger) {
	if theMaster() == nil {
		return
	}
	gones.Lock()
	if gones.pending == nil {
		gones.pending = map[GoneRow]bool{}
	}
	if len(gones.pending) < goneMax {
		gones.pending[GoneRow{tracker, ref}] = true
	}
	gones.log = log
	gones.Unlock()
	seeds.once.Do(func() { go seedsLoop() })
}

// sendGone: the releases gone, to the master, a batch a round; one it fails waits for the next round, one it refuses
// (over its hourly limit) or does not know of (an older master) is dropped
func sendGone(ctx context.Context) {
	mm := theMaster()
	gones.Lock()
	var rows []GoneRow
	for r := range gones.pending {
		if len(rows) == goneBatch {
			break
		}
		rows = append(rows, r)
	}
	log := gones.log
	gones.Unlock()
	if mm == nil || len(rows) == 0 {
		return
	}
	c, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	n, err := mm.Gone(c, rows)
	if err != nil && !errors.Is(err, ErrNoCall) {
		log.Warn("releases gone, to the master", "rows", len(rows), "err", err)
		return
	}
	gones.Lock()
	for _, r := range rows {
		delete(gones.pending, r)
	}
	gones.Unlock()
	log.Info("releases gone, to the master", "rows", len(rows), "dropped", n)
}

const (
	copiesAsked = 4                // copies tried for one file
	copiesTime  = 12 * time.Second // and the time for all of them
)

// elsewhere: the torrent of ref from another tracker that has the same one (nil — none has). Only from public trackers:
// a private one's file carries its account's passkey, and the viewer chose no release of it. A .torrent before a magnet.
func (t *Tracker) elsewhere(ctx context.Context, ref string) *Download {
	if t.index == nil || t.others == nil || errors.Is(ctx.Err(), context.Canceled) {
		return nil
	}
	hash := magnetHash(t.indexMagnet(ctx, ref))
	if hash == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), copiesTime)
	defer cancel()
	copies, err := t.index.Copies(ctx, hash, t.info.ID)
	if err != nil {
		t.log.Warn("the same torrent elsewhere", "ref", ref, "err", err)
		return nil
	}
	var magnet *Download
	asked := 0
	for _, c := range copies {
		o := t.others(c.Tracker)
		if o == nil || o.private() || !o.onFor(ctx) {
			continue
		}
		if asked++; asked > copiesAsked {
			break
		}
		d, err := o.file(ctx, c.Ref)
		if err != nil {
			continue // logged there
		}
		if d.Magnet != "" {
			if magnet == nil && magnetHash(d.Magnet) == hash {
				magnet = d
			}
			continue
		}
		if torrentHash(d.Torrent) != hash {
			continue // updated in place since: another torrent now
		}
		t.log.Info("the file from another tracker", "ref", ref, "from", c.Tracker, "its", c.Ref)
		return d
	}
	return magnet
}

// saysGone: a page's or a file's bytes (UTF-8 or windows-1251) with the site's words for a release it has not
func saysGone(body []byte, words string) bool {
	if strings.Contains(string(body), words) {
		return true
	}
	cp, err := charmap.Windows1251.NewEncoder().String(words)
	return err == nil && strings.Contains(string(body), cp)
}

// torrentHash: a .torrent's info hash, lower-case hex ("" — not a torrent)
func torrentHash(b []byte) string {
	if len(b) == 0 || b[0] != 'd' {
		return ""
	}
	for i := 1; i < len(b) && b[i] != 'e'; {
		k := bskip(b, i, 0)
		if k < 0 {
			return ""
		}
		end := bskip(b, k, 0)
		if end < 0 {
			return ""
		}
		if string(b[i:k]) == "4:info" {
			sum := sha1.Sum(b[k:end])
			return hex.EncodeToString(sum[:])
		}
		i = end
	}
	return ""
}

// bskip: where the bencoded value at i ends (-1: not bencode)
func bskip(b []byte, i, depth int) int {
	if i >= len(b) || depth > 100 {
		return -1
	}
	switch c := b[i]; {
	case c == 'i':
		for i++; i < len(b); i++ {
			if b[i] == 'e' {
				return i + 1
			}
		}
		return -1
	case c == 'l' || c == 'd':
		for i++; i < len(b) && b[i] != 'e'; {
			if i = bskip(b, i, depth+1); i < 0 {
				return -1
			}
		}
		if i >= len(b) {
			return -1
		}
		return i + 1
	case c >= '0' && c <= '9':
		n := 0
		for ; i < len(b) && b[i] >= '0' && b[i] <= '9'; i++ {
			if n = n*10 + int(b[i]-'0'); n > len(b) {
				return -1
			}
		}
		if i >= len(b) || b[i] != ':' || i+1+n > len(b) {
			return -1
		}
		return i + 1 + n
	}
	return -1
}
