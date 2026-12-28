package trackers

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Index is our own copy of the trackers' catalogs: filled by the background
// crawler and by every live search, searched with SQLite FTS5. Search is instant and keeps working while a
// tracker is down; live search stays on top of it for the freshest seeders.
type Index struct {
	db *sql.DB
	// wmu: one write at a time, queued here. SQLite takes one writer; a search writes the master's releases for every
	// tracker and title at once (~30), and the ones waiting in SQLite's busy wait held connections of the pool (8),
	// so the searches' reads queued behind them: 6-15 s a search, "database is locked" past the busy timeout
	wmu sync.Mutex
	log *slog.Logger // nil: no log (tests)

	goneMu sync.RWMutex
	gone   map[string]time.Time // "tracker|ref": said to be no more, when (gone.go)
}

// searchTimes: where an index search's time went (a slow one is logged with them)
type searchTimes struct {
	master, read time.Duration
}

const indexSchema = `
CREATE TABLE IF NOT EXISTS trackers_releases (
	tracker    TEXT    NOT NULL,
	ref        TEXT    NOT NULL,
	title      TEXT    NOT NULL,
	search     TEXT    NOT NULL DEFAULT '', -- title for full-text search: lower case, ё -> е
	details    TEXT    NOT NULL DEFAULT '',
	magnet     TEXT    NOT NULL DEFAULT '',
	infohash   TEXT    NOT NULL DEFAULT '',
	cat        TEXT    NOT NULL DEFAULT '',
	size       INTEGER NOT NULL DEFAULT 0,
	seeders    INTEGER NOT NULL DEFAULT 0,
	leechers   INTEGER NOT NULL DEFAULT 0,
	grabs      INTEGER NOT NULL DEFAULT 0,
	date       INTEGER NOT NULL DEFAULT 0,
	extra      TEXT    NOT NULL DEFAULT '',
	first_seen INTEGER NOT NULL,
	updated    INTEGER NOT NULL,
	UNIQUE (tracker, ref)
);
CREATE INDEX IF NOT EXISTS trackers_releases_infohash ON trackers_releases(infohash) WHERE infohash != '';
CREATE INDEX IF NOT EXISTS trackers_releases_updated ON trackers_releases(updated); -- sync.go: changed since
CREATE VIRTUAL TABLE IF NOT EXISTS trackers_releases_fts USING fts5(
	search, content='trackers_releases', content_rowid='rowid', tokenize='unicode61 remove_diacritics 2'
);
CREATE TRIGGER IF NOT EXISTS trackers_releases_ai AFTER INSERT ON trackers_releases BEGIN
	INSERT INTO trackers_releases_fts(rowid, search) VALUES (new.rowid, new.search);
END;
CREATE TRIGGER IF NOT EXISTS trackers_releases_ad AFTER DELETE ON trackers_releases BEGIN
	INSERT INTO trackers_releases_fts(trackers_releases_fts, rowid, search) VALUES ('delete', old.rowid, old.search);
END;
CREATE TRIGGER IF NOT EXISTS trackers_releases_au AFTER UPDATE OF search ON trackers_releases BEGIN
	INSERT INTO trackers_releases_fts(trackers_releases_fts, rowid, search) VALUES ('delete', old.rowid, old.search);
	INSERT INTO trackers_releases_fts(rowid, search) VALUES (new.rowid, new.search);
END;
`

func openIndex(db *sql.DB) (*Index, error) {
	// the index is a rebuildable copy of the catalogs: an outdated schema is dropped, not migrated
	if _, err := db.Exec(`SELECT search FROM trackers_releases LIMIT 0`); err != nil && strings.Contains(err.Error(), "no such column") {
		db.Exec(`DROP TRIGGER IF EXISTS trackers_releases_ai; DROP TRIGGER IF EXISTS trackers_releases_ad;
DROP TRIGGER IF EXISTS trackers_releases_au; DROP TABLE IF EXISTS trackers_releases_fts; DROP TABLE IF EXISTS trackers_releases;`)
	}
	if _, err := db.Exec(indexSchema + goneSchema); err != nil {
		return nil, fmt.Errorf("index schema: %w", err)
	}
	x := &Index{db: db}
	if err := x.loadGone(); err != nil {
		return nil, fmt.Errorf("the releases gone: %w", err)
	}
	return x, nil
}

// Upsert stores releases. What a source doesn't know doesn't erase what we know: an empty magnet, category,
// size or date keeps the stored one (search pages of some sites lack categories, forum listings lack dates).
func (x *Index) Upsert(ctx context.Context, tracker string, rels []Release) error {
	if len(rels) == 0 {
		return nil
	}
	x.wmu.Lock()
	defer x.wmu.Unlock()
	tx, err := x.db.BeginTx(ctx, nil)
	if err != nil {
		return err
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
	updated  = excluded.updated`)
	if err != nil {
		return err
	}
	defer st.Close()
	now := time.Now().Unix()
	for _, r := range rels {
		if r.Ref == "" || r.Title == "" {
			continue
		}
		var date int64
		if !r.Date.IsZero() {
			date = r.Date.Unix()
		}
		extra := ""
		if len(r.Extra) > 0 {
			b, _ := json.Marshal(r.Extra)
			extra = string(b)
		}
		if _, err := st.ExecContext(ctx, tracker, r.Ref, r.Title, searchText(r.Title), r.Details, r.Magnet, r.InfoHash, r.Cat, r.Size,
			r.Seeders, r.Leechers, r.Grabs, date, extra, now, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var ftsWord = regexp.MustCompile(`[\p{L}\p{N}]+`)

// searchText normalises text for the full-text index and queries: lower case, ё -> е
// (FTS5's remove_diacritics leaves Cyrillic ё alone).
func searchText(s string) string {
	return strings.NewReplacer("ё", "е").Replace(strings.ToLower(s))
}

// ftsQuery turns free text into an FTS5 query: every word must be present, as a word prefix
// ("сопрано" also finds "Сопрано»"; "дюна" finds "Дюна:").
func ftsQuery(text string) string {
	var parts []string
	for _, w := range ftsWord.FindAllString(searchText(text), -1) {
		parts = append(parts, `"`+w+`"*`)
	}
	return strings.Join(parts, " ")
}

// Search finds a tracker's releases whose title has all the words of text, most seeded first.
func (x *Index) Search(ctx context.Context, tracker, text string, limit int) ([]Release, error) {
	q := ftsQuery(text)
	if q == "" {
		return nil, nil
	}
	start := time.Now()
	var tm searchTimes
	fresh := x.fromMaster(ctx, tracker, text, &tm) // with a master: the master's releases for the text (master.go)
	read := time.Now()
	defer func() {
		tm.read = time.Since(read)
		if d := time.Since(start); d >= 2*time.Second && x.log != nil {
			x.log.Warn("slow index search", "tracker", tracker, "text", text, "ms", d.Milliseconds(),
				"master_ms", tm.master.Milliseconds(), "read_ms", tm.read.Milliseconds(), "err", ctx.Err())
		}
	}()
	rows, err := x.db.QueryContext(ctx, `SELECT r.ref, r.title, r.details, r.magnet, r.infohash, r.cat, r.size,
	r.seeders, r.leechers, r.grabs, r.date, r.extra
FROM trackers_releases_fts f JOIN trackers_releases r ON r.rowid = f.rowid
WHERE trackers_releases_fts MATCH ? AND r.tracker = ?
ORDER BY r.seeders DESC LIMIT ?`, q, tracker, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Release
	for rows.Next() {
		var r Release
		var date int64
		var extra string
		if err := rows.Scan(&r.Ref, &r.Title, &r.Details, &r.Magnet, &r.InfoHash, &r.Cat, &r.Size,
			&r.Seeders, &r.Leechers, &r.Grabs, &date, &extra); err != nil {
			return nil, err
		}
		if date > 0 {
			r.Date = time.Unix(date, 0).In(msk)
		}
		if extra != "" {
			json.Unmarshal([]byte(extra), &r.Extra)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return withMaster(out, fresh, limit), nil
}

// withMaster: the index's releases and, beside them, the master's ones it does not hold yet (being written behind),
// most seeded first, limit of them
func withMaster(local []Release, master []syncRow, limit int) []Release {
	if len(master) == 0 {
		return local
	}
	have := make(map[string]bool, len(local))
	for _, r := range local {
		have[r.Ref] = true
	}
	out := local
	for _, m := range master {
		if m.Ref == "" || m.Title == "" || have[m.Ref] {
			continue
		}
		have[m.Ref] = true
		r := Release{Ref: m.Ref, Title: m.Title, Details: m.Details, Magnet: bareMagnet(m.Magnet), InfoHash: m.InfoHash,
			Cat: m.Cat, Size: m.Size, Seeders: m.Seeders, Leechers: m.Leechers, Grabs: m.Grabs}
		if m.Date > 0 {
			r.Date = time.Unix(m.Date, 0).In(msk)
		}
		if m.Extra != "" {
			json.Unmarshal([]byte(m.Extra), &r.Extra)
		}
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Seeders > out[j].Seeders })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// Count returns how many releases of the tracker are indexed.
// Clear drops every release (the full-text table follows by its trigger), then gives the space back.
func (x *Index) Clear(ctx context.Context) error {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	if _, err := x.db.ExecContext(ctx, `DELETE FROM trackers_releases`); err != nil {
		return err
	}
	_, err := x.db.ExecContext(ctx, `INSERT INTO trackers_releases_fts(trackers_releases_fts) VALUES('optimize')`)
	return err
}

// Title: a release's title as the index has it now ("" — not known). A tracker updating a release in place (a
// series' new episode) changes its title, and so the file behind the same ref.
func (x *Index) Title(ctx context.Context, tracker, ref string) string {
	var t string
	x.db.QueryRowContext(ctx, `SELECT title FROM trackers_releases WHERE tracker = ?1 AND ref = ?2
UNION ALL SELECT title FROM trackers_gone WHERE tracker = ?1 AND ref = ?2 LIMIT 1`, tracker, ref).Scan(&t)
	return t
}

// Magnet: a release's magnet as the index has it (made of its info hash when it keeps only that), "" when neither
func (x *Index) Magnet(ctx context.Context, tracker, ref string) string {
	var magnet, hash string
	x.db.QueryRowContext(ctx, `SELECT magnet, infohash FROM trackers_releases WHERE tracker = ?1 AND ref = ?2
UNION ALL SELECT magnet, infohash FROM trackers_gone WHERE tracker = ?1 AND ref = ?2 LIMIT 1`, tracker, ref).Scan(&magnet, &hash)
	if magnet == "" && hash != "" {
		magnet = "magnet:?xt=urn:btih:" + strings.ToLower(hash)
	}
	return magnet
}

func (x *Index) Count(ctx context.Context, tracker string) int {
	var n int
	x.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM trackers_releases WHERE tracker = ?`, tracker).Scan(&n)
	return n
}

// mergeReleases: live results first (fresh seeders), then index hits the live search didn't return.
// A live release without a category takes the indexed one (search pages of RuTor/Megapeer have none).
func mergeReleases(live, indexed []Release) []Release {
	byRef := make(map[string]int, len(indexed))
	for i, r := range indexed {
		byRef[r.Ref] = i
	}
	seen := make(map[string]bool, len(live))
	out := make([]Release, 0, len(live)+len(indexed))
	for _, r := range live {
		if i, ok := byRef[r.Ref]; ok {
			ix := indexed[i]
			if r.Cat == "" {
				r.Cat = ix.Cat
			}
			if r.Date.IsZero() {
				r.Date = ix.Date
			}
			if r.Extra == nil {
				r.Extra = ix.Extra
			}
		}
		seen[r.Ref] = true
		out = append(out, r)
	}
	for _, r := range indexed {
		if !seen[r.Ref] {
			out = append(out, r)
		}
	}
	return out
}

// Known: how many of refs the index has of the tracker already (a fresh page all new: more came than a page holds)
func (x *Index) Known(ctx context.Context, tracker string, refs []string) (int, error) {
	if len(refs) == 0 {
		return 0, nil
	}
	args := make([]any, 0, len(refs)+1)
	args = append(args, tracker)
	for _, r := range refs {
		args = append(args, r)
	}
	var n int
	err := x.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM trackers_releases WHERE tracker = ? AND ref IN (?`+
		strings.Repeat(",?", len(refs)-1)+`)`, args...).Scan(&n)
	return n, err
}
