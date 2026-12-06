package kinodb

// Forgetting: a KinoGo keeps the titles its viewers open (taken from the master database as they are opened) — the
// ones nobody opened for so long (forget_days, 30 by default) go once a day: opened again, a title is taken from the
// master anew. Only a replica forgets (with no master a title gone would not come back); the release calendar's titles
// stay, and so do the bookmarks and the history (kept per user, apart: a title of theirs is taken again as it opens).

import (
	"context"
	"time"
)

// seenEvery: a title's «seen» is written at most once a day — an opening is a read, not a write
const seenEvery = 24 * time.Hour

// Seen marks a title opened now (at most once a day)
func (d *DB) Seen(ctx context.Context, t int64) {
	now := time.Now().Unix()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.db.ExecContext(ctx, `UPDATE titles SET seen = ? WHERE id = ? AND seen < ?`, now, t, now-int64(seenEvery/time.Second))
}

// titleTables: the tables a title's rows are in (its title column), besides titles itself
var titleTables = []string{"ids", "title_src", "uids", "card", "trailers", "related", "extras", "credits", "markers", "markers_asked",
	"seasons", "episodes", "schedule"}

// Forget: the titles not opened since before (and those merged into them) out, with their rows and the people left in
// no title; the release calendar's titles stay. How many went.
func (d *DB) Forget(ctx context.Context, before int64) (int, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	steps := []string{
		`CREATE TEMP TABLE IF NOT EXISTS gone (id INTEGER PRIMARY KEY)`,
		`DELETE FROM temp.gone`,
		`INSERT INTO temp.gone SELECT id FROM titles WHERE merged_into = 0 AND seen < ?
			AND id NOT IN (SELECT title FROM calendar)`,
		`INSERT OR IGNORE INTO temp.gone WITH RECURSIVE m(id) AS (SELECT id FROM temp.gone
			UNION SELECT t.id FROM titles t JOIN m ON t.merged_into = m.id) SELECT id FROM m`,
	}
	for _, t := range titleTables {
		steps = append(steps, `DELETE FROM `+t+` WHERE title IN (SELECT id FROM temp.gone)`)
	}
	steps = append(steps,
		`DELETE FROM conflicts WHERE have IN (SELECT id FROM temp.gone) OR want IN (SELECT id FROM temp.gone)`,
		`DELETE FROM titles_fts WHERE rowid IN (SELECT id FROM temp.gone)`,
		`DELETE FROM titles WHERE id IN (SELECT id FROM temp.gone)`,
		`DELETE FROM persons_fts WHERE rowid IN (SELECT id FROM persons p WHERE NOT EXISTS (SELECT 1 FROM credits c WHERE c.person = p.id))`,
		`DELETE FROM persons WHERE NOT EXISTS (SELECT 1 FROM credits c WHERE c.person = persons.id)`,
	)
	var n int
	for i, s := range steps {
		if i == 2 {
			res, err := tx.ExecContext(ctx, s, before)
			if err != nil {
				return 0, err
			}
			c, _ := res.RowsAffected()
			n = int(c)
			continue
		}
		if _, err := tx.ExecContext(ctx, s); err != nil {
			return 0, err
		}
	}
	if _, err := tx.ExecContext(ctx, `DROP TABLE temp.gone`); err != nil {
		return 0, err
	}
	return n, tx.Commit()
}
