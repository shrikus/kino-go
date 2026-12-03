package kinodb

// Check: KinoDB's integrity, looked at on a schedule and shown in Status. What can be put right safely is (Fix), the
// rest is reported:
//
//	orphans      titles with no id at all and not merged (nothing could ever find them) — reported
//	loops        a merge leading back to itself — broken (the title is its own again), reported
//	merged_ids   a merged title still holding ids, KinoDB ids or sources — moved to where it was merged
//	search       the search finding a deleted or merged title — dropped from the search
//	dead_uids    a KinoDB id leading nowhere — dropped
//	tmdb_dups    a title with two TMDB ids of its kind (two films glued by a source's mistyped id) — taken apart by the
//	             module (Glued, Unglue: each TMDB id's card fetched again)
//	db           SQLite's own integrity check of the file

import (
	"context"
	"fmt"
	"slices"
)

// Report: what a check found (and what it put right)
type Report struct {
	Orphans   int    `json:"orphans"`
	Loops     int    `json:"loops"`
	MergedIDs int    `json:"merged_ids"`
	Search    int    `json:"search"`
	DeadUIDs  int    `json:"dead_uids"`
	TMDBDups  int    `json:"tmdb_dups"`
	DB        string `json:"db"`
	Fixed     int    `json:"fixed"`
	At        int64  `json:"at"`
}

// OK: nothing found that needs a person
func (r Report) OK() bool { return r.Orphans == 0 && r.Loops == 0 && r.TMDBDups == 0 && r.DB == "ok" }

// Check looks KinoDB over; fix — put right what can be safely
func (d *DB) Check(ctx context.Context, fix bool) (Report, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	var r Report
	count := func(dst *int, q string) error {
		return d.db.QueryRowContext(ctx, q).Scan(dst)
	}
	steps := []struct {
		dst *int
		q   string
	}{
		{&r.Orphans, `SELECT COUNT(*) FROM titles t WHERE merged_into = 0 AND NOT EXISTS (SELECT 1 FROM ids WHERE title = t.id)`},
		{&r.MergedIDs, `SELECT (SELECT COUNT(*) FROM ids JOIN titles t ON t.id = ids.title WHERE t.merged_into > 0) +
	(SELECT COUNT(*) FROM title_src s JOIN titles t ON t.id = s.title WHERE t.merged_into > 0)`},
		{&r.Search, `SELECT COUNT(*) FROM titles_fts f JOIN titles t ON t.id = f.rowid WHERE t.deleted > 0 OR t.merged_into > 0`},
		{&r.DeadUIDs, `SELECT COUNT(*) FROM uids u WHERE NOT EXISTS (SELECT 1 FROM titles WHERE id = u.title)`},
		{&r.TMDBDups, `SELECT COUNT(*) FROM (SELECT title FROM ids WHERE sys LIKE 'tmdb:%' GROUP BY title HAVING COUNT(*) > 1)`},
	}
	for _, s := range steps {
		if err := count(s.dst, s.q); err != nil {
			return r, err
		}
	}
	// merge loops: a title whose chain of merges comes back to it
	rows, err := d.db.QueryContext(ctx, `SELECT id, merged_into FROM titles WHERE merged_into > 0`)
	if err != nil {
		return r, err
	}
	next := map[int64]int64{}
	for rows.Next() {
		var a, b int64
		if err := rows.Scan(&a, &b); err != nil {
			rows.Close()
			return r, err
		}
		next[a] = b
	}
	rows.Close()
	var loops []int64
	for start := range next {
		seen := map[int64]bool{start: true}
		for t := next[start]; t != 0; t = next[t] {
			if seen[t] {
				loops = append(loops, start)
				break
			}
			seen[t] = true
		}
	}
	r.Loops = len(loops)
	if err := d.db.QueryRowContext(ctx, `PRAGMA quick_check`).Scan(&r.DB); err != nil {
		return r, err
	}

	if fix {
		tx, err := d.db.BeginTx(ctx, nil)
		if err != nil {
			return r, err
		}
		defer tx.Rollback()
		exec := func(q string, args ...any) error {
			res, err := tx.ExecContext(ctx, q, args...)
			if err != nil {
				return fmt.Errorf("%s: %w", q, err)
			}
			n, _ := res.RowsAffected()
			r.Fixed += int(n)
			return nil
		}
		for _, t := range loops {
			if err := exec(`UPDATE titles SET merged_into = 0 WHERE id = ?`, t); err != nil {
				return r, err
			}
		}
		// a merged title's leftovers go where it was merged (one step: a chain is followed on the next check)
		fixes := []string{
			`UPDATE OR IGNORE ids SET title = (SELECT merged_into FROM titles WHERE id = ids.title)
	WHERE title IN (SELECT id FROM titles WHERE merged_into > 0)`,
			`UPDATE OR IGNORE uids SET title = (SELECT merged_into FROM titles WHERE id = uids.title)
	WHERE title IN (SELECT id FROM titles WHERE merged_into > 0)`,
			`DELETE FROM titles_fts WHERE rowid IN (SELECT id FROM titles WHERE deleted > 0 OR merged_into > 0)`,
			`DELETE FROM uids WHERE NOT EXISTS (SELECT 1 FROM titles WHERE id = uids.title)`,
		}
		for _, q := range fixes {
			if err := exec(q); err != nil {
				return r, err
			}
		}
		var moves [][2]int64 // and its cards
		rows, err := tx.QueryContext(ctx, `SELECT DISTINCT t.id, t.merged_into FROM title_src s JOIN titles t ON t.id = s.title WHERE t.merged_into > 0`)
		if err != nil {
			return r, err
		}
		for rows.Next() {
			var m [2]int64
			if rows.Scan(&m[0], &m[1]) == nil {
				moves = append(moves, m)
			}
		}
		rows.Close()
		for _, m := range moves {
			if err := moveCards(ctx, tx, m[0], m[1]); err != nil {
				return r, err
			}
			r.Fixed++
		}
		if err := tx.Commit(); err != nil {
			return r, err
		}
	}
	return r, nil
}

// Glued: the live titles holding two TMDB ids of one kind — two of TMDB's films glued by a source's mistyped id
// (before Link kept TMDB titles apart)
func (d *DB) Glued(ctx context.Context) ([]int64, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT i.title FROM ids i JOIN titles t ON t.id = i.title
WHERE i.sys LIKE 'tmdb:%' AND t.merged_into = 0 GROUP BY i.title, i.sys HAVING COUNT(*) > 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var t int64
		if rows.Scan(&t) == nil && !contains(out, t) {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

// Unglue: a glued title keeps only what its own card says (its TMDB id, Kinopoisk's and IMDb's; no card — its surest
// TMDB id alone); the other ids are let go, to be linked again by their own cards. keep: the TMDB id it stays; gone: the TMDB ids let go.
func (d *DB) Unglue(ctx context.Context, t int64) (keep ID, gone []ID, err error) {
	c, has, err := d.Card(ctx, t)
	if err != nil {
		return keep, nil, err
	}
	ids, err := d.IDs(ctx, t)
	if err != nil {
		return keep, nil, err
	}
	own := map[ID]bool{}
	if has {
		for _, i := range c.ids() {
			if slices.Contains(ids, i) {
				own[i] = true
				if i.kindOf() != "" {
					keep = i
				}
			}
		}
	}
	if keep.Sys == "" { // no card of its own here: the TMDB id linked surest
		d.mu.Lock()
		err := d.db.QueryRowContext(ctx, `SELECT sys, val FROM ids WHERE title = ? AND sys LIKE 'tmdb:%'
ORDER BY prio DESC, CAST(val AS INTEGER) LIMIT 1`, t).Scan(&keep.Sys, &keep.Val)
		d.mu.Unlock()
		if err != nil {
			return keep, nil, err
		}
		own = map[ID]bool{keep: true}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return keep, nil, err
	}
	defer tx.Rollback()
	// its people were two films': asked again
	if _, err := tx.ExecContext(ctx, `DELETE FROM credits WHERE title = ?`, t); err != nil {
		return keep, nil, err
	}
	for _, q := range []string{`DELETE FROM seasons WHERE title = ?`, `DELETE FROM episodes WHERE title = ?`} {
		if _, err := tx.ExecContext(ctx, q, t); err != nil {
			return keep, nil, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET credits_at = 0, seasons_at = 0 WHERE id = ?`, t); err != nil {
		return keep, nil, err
	}
	for _, i := range ids {
		if own[i] {
			continue
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM ids WHERE sys = ? AND val = ? AND title = ?`, i.Sys, i.Val, t); err != nil {
			return keep, nil, err
		}
		if i.kindOf() != "" {
			gone = append(gone, i)
		}
	}
	return keep, gone, tx.Commit()
}
