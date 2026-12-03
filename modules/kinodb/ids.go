package kinodb

// Who a title is. A title is the set of its ids in other systems; a source says which ids belong together, and how
// sure it is depends on the source:
//
//	prioTMDB, prioKinoAPI  the catalogs: their links merge two titles found to be one (TMDB's external ids, the
//	                       aggregator's mapping of TMDB, Kinopoisk and IMDb)
//	prioKP                 Kinopoisk API Unofficial: a Kinopoisk title's IMDb id; it ties ids to a title, and never
//	                       merges two titles
//
// The traps: Kinopoisk keeps some series as an entry a season — several Kinopoisk ids of one TMDB series are fine;
// an id is never both a film's and a series' (the kinds differ: not linked, a conflict noted); a link that disagrees
// with one made by a surer source is not made (a conflict noted). Two titles found to be one: the survivor keeps all
// the ids, the other points to it (merged_into) — an old id in a bookmark opens the same card. A title a source says
// is gone twice, an hour apart, is deleted: kept (a bookmark still opens it), out of lists and the search.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// newUID: KinoDB's own id of a new title — 16 of [0-9a-z] without i, l, o, u (Crockford's base32 of 10 bytes: the
// time it was made, in milliseconds, then 4 random bytes): in the order made (the index grows at its end), no two
// servers making the same one but by the same millisecond and 1 in 4 billion
func newUID() string {
	var b [10]byte
	ms := uint64(time.Now().UnixMilli())
	for i := 5; i >= 0; i-- {
		b[i] = byte(ms)
		ms >>= 8
	}
	rand.Read(b[6:])
	const abc = "0123456789abcdefghjkmnpqrstvwxyz"
	var out [16]byte
	var acc uint64
	bits, n := 0, 0
	for _, x := range b {
		acc = acc<<8 | uint64(x)
		bits += 8
		for bits >= 5 {
			bits -= 5
			out[n] = abc[(acc>>bits)&31]
			n++
		}
	}
	return string(out[:])
}

// isUID: the form of KinoDB's own id
func isUID(s string) bool {
	if len(s) != 16 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdefghjkmnpqrstvwxyz", c) {
			return false
		}
	}
	return true
}

const (
	prioKP      = 2
	prioKinoAPI = 3
	prioTMDB    = 4
)

// ID: a title's id in another system — Sys: tmdb:movie, tmdb:tv, kp, imdb
type ID struct{ Sys, Val string }

func TMDB(kind string, id int) ID { return ID{"tmdb:" + kind, strconv.Itoa(id)} }
func KP(id int) ID                { return ID{"kp", strconv.Itoa(id)} }
func IMDb(id string) ID           { return ID{"imdb", strings.ToLower(strings.TrimSpace(id))} }

// kindOf: the kind an id says (TMDB's ids are a film's or a series'); "" — it does not say
func (i ID) kindOf() string {
	if k, ok := strings.CutPrefix(i.Sys, "tmdb:"); ok {
		return k
	}
	return ""
}

func (i ID) ok() bool {
	if i.Val == "" || i.Val == "0" {
		return false
	}
	switch i.Sys {
	case "tmdb:movie", "tmdb:tv", "kp":
		n, err := strconv.Atoi(i.Val)
		return err == nil && n > 0
	case "imdb":
		return strings.HasPrefix(i.Val, "tt") && len(i.Val) > 2
	}
	return false
}

type link struct {
	title int64
	prio  int
}

// Link: the source src (of rank prio) says these ids are one title of kind ("" — it does not know); the title they
// are now (made when none was), after any merge. uid: KinoDB's own id the source knows it by (another server's
// KinoDB: kept, an alias when the title has another), "" — none.
func (d *DB) Link(ctx context.Context, src string, prio int, kind string, ids []ID) (int64, error) {
	return d.LinkUID(ctx, src, prio, kind, "", ids)
}

func (d *DB) LinkUID(ctx context.Context, src string, prio int, kind, uid string, ids []ID) (int64, error) {
	var clean []ID
	seen := map[ID]bool{}
	for _, i := range ids {
		if i.ok() && !seen[i] {
			seen[i] = true
			clean = append(clean, i)
			if k := i.kindOf(); k != "" && kind == "" {
				kind = k
			}
		}
	}
	if len(clean) == 0 && !isUID(uid) {
		return 0, errors.New("no id")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now().Unix()

	// the titles the ids are with now (followed to where they were merged)
	have := map[ID]link{}
	var titles []int64
	for _, i := range clean {
		var l link
		err := tx.QueryRowContext(ctx, `SELECT title, prio FROM ids WHERE sys = ? AND val = ?`, i.Sys, i.Val).Scan(&l.title, &l.prio)
		if err == sql.ErrNoRows {
			continue
		}
		if err != nil {
			return 0, err
		}
		if l.title, err = live(ctx, tx, l.title); err != nil {
			return 0, err
		}
		have[i] = l
		if !contains(titles, l.title) {
			titles = append(titles, l.title)
		}
	}
	// KinoDB's own id from another server: the title it already is here
	if isUID(uid) {
		var ut int64
		err := tx.QueryRowContext(ctx, `SELECT title FROM uids WHERE uid = ?`, uid).Scan(&ut)
		if err != nil && err != sql.ErrNoRows {
			return 0, err
		}
		if ut != 0 {
			if ut, err = live(ctx, tx, ut); err != nil {
				return 0, err
			}
			if !contains(titles, ut) {
				titles = append(titles, ut)
			}
		}
	}
	conflict := func(i ID, have, want int64, why string) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO conflicts (at, sys, val, have, want, src, why) VALUES (?,?,?,?,?,?,?)`,
			now, i.Sys, i.Val, have, want, src, why)
		return err
	}
	// a TMDB id is the surest of all: the ids go with its title, never with another TMDB title (two films of one
	// name glued by a source's mistyped id) — those keep their ids, a conflict noted
	for _, i := range clean {
		if i.kindOf() == "" {
			continue
		}
		var keep []int64
		for _, x := range titles {
			other, err := otherTMDB(ctx, tx, x, i)
			if err != nil {
				return 0, err
			}
			// a title of the other kind is not it either (a film's id never a series')
			if k := kindOfTitle(ctx, tx, x); !other && (k == "" || k == i.kindOf()) {
				keep = append(keep, x)
			}
		}
		titles = keep
		break
	}

	// the title: the one they are with; several — merged into one when a catalog says so and the kinds agree, else
	// the one the surest of them is with (the others' ids stay where they are: a conflict noted)
	var t int64
	switch {
	case len(titles) == 0:
		own := uid
		if isUID(own) {
			var n int
			tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM uids WHERE uid = ?`, own).Scan(&n)
			if n > 0 { // another TMDB title's: this one is not it
				own = ""
			}
		}
		if !isUID(own) {
			own = newUID()
		}
		res, err := tx.ExecContext(ctx, `INSERT INTO titles (kind, uid, updated) VALUES (?, ?, ?)`, kind, own, now)
		if err != nil {
			return 0, err
		}
		if t, err = res.LastInsertId(); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO uids (uid, title) VALUES (?, ?)`, own, t); err != nil {
			return 0, err
		}
	case len(titles) == 1:
		t = titles[0]
	default:
		t = surest(clean, have)
		if prio >= prioKinoAPI {
			kinds := map[string]bool{}
			for _, x := range titles {
				if k := kindOfTitle(ctx, tx, x); k != "" {
					kinds[k] = true
				}
			}
			if kind != "" {
				kinds[kind] = true
			}
			withTMDB := 0 // two live titles each with TMDB ids are two of TMDB's: not one
			for _, x := range titles {
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM ids JOIN titles t ON t.id = ids.title
	WHERE ids.title = ? AND ids.sys LIKE 'tmdb:%' AND t.deleted = 0`, x).Scan(&n); err != nil {
					return 0, err
				}
				if n > 0 {
					withTMDB++
				}
			}
			if len(kinds) <= 1 && withTMDB <= 1 {
				if t, err = merge(ctx, tx, titles); err != nil {
					return 0, err
				}
				break
			}
		}
	}
	// the ids with a title it is not (now, after any merge): a surer source than the one that put them there takes
	// them to its title (a guess of the old release pages', a weaker catalog's); else left there, a conflict noted
	moved := map[ID]bool{}
	for _, i := range clean {
		if l, ok := have[i]; ok {
			lt, err := live(ctx, tx, l.title)
			if err != nil {
				return 0, err
			}
			if lt != t && prio > l.prio && i.kindOf() == "" {
				moved[i] = true
				continue
			}
			if lt != t {
				if err := conflict(i, lt, t, "the ids are with different titles"); err != nil {
					return 0, err
				}
			}
		}
	}

	// the title's kind: set once known; a source that says another kind links nothing new to it
	tk := kindOfTitle(ctx, tx, t)
	if kind != "" && tk != "" && kind != tk {
		for _, i := range clean {
			if _, ok := have[i]; !ok {
				if err := conflict(i, t, 0, "a "+kind+"'s id for a "+tk); err != nil {
					return 0, err
				}
			}
		}
		return t, tx.Commit()
	}
	if kind != "" && tk == "" {
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET kind = ? WHERE id = ?`, kind, t); err != nil {
			return 0, err
		}
	}

	for _, i := range clean {
		l, ok := have[i]
		switch {
		case moved[i]:
			if _, err := tx.ExecContext(ctx, `UPDATE ids SET title = ?, prio = ?, src = ? WHERE sys = ? AND val = ?`, t, prio, src, i.Sys, i.Val); err != nil {
				return 0, err
			}
		case !ok:
			if _, err := tx.ExecContext(ctx, `INSERT INTO ids (sys, val, title, prio, src) VALUES (?,?,?,?,?)`, i.Sys, i.Val, t, prio, src); err != nil {
				return 0, err
			}
		case l.title == t && prio > l.prio:
			if _, err := tx.ExecContext(ctx, `UPDATE ids SET prio = ?, src = ? WHERE sys = ? AND val = ?`, prio, src, i.Sys, i.Val); err != nil {
				return 0, err
			}
		}
	}
	if isUID(uid) {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO uids (uid, title) VALUES (?, ?)`, uid, t); err != nil {
			return 0, err
		}
	}
	// a title a source just named is not gone; a catalog naming a deleted one again brings it back (its names put
	// back in the search by the card's save)
	back := prio >= prioKinoAPI && src != "sync"
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET missing = 0, deleted = CASE WHEN ? THEN 0 ELSE deleted END
WHERE id = ? AND (deleted = 0 OR ?)`, back, t, back); err != nil {
		return 0, err
	}
	return t, tx.Commit()
}

// otherTMDB: title x is another TMDB title than id i's (it has a TMDB id of i's kind, and not i) — and alive: one
// deleted (TMDB merged its id into another) may be found to be i's
func otherTMDB(ctx context.Context, tx *sql.Tx, x int64, i ID) (bool, error) {
	var other, same int
	err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FILTER (WHERE val != ?), COUNT(*) FILTER (WHERE val = ?)
	FROM ids WHERE title = ? AND sys = ? AND NOT EXISTS (SELECT 1 FROM titles WHERE id = ? AND deleted > 0)`,
		i.Val, i.Val, x, i.Sys, x).Scan(&other, &same)
	return other > 0 && same == 0, err
}

// surest: the title the surest of the ids is with (a TMDB id before the others, then the higher priority)
func surest(ids []ID, have map[ID]link) int64 {
	var best link
	bestTMDB := false
	for _, i := range ids {
		l, ok := have[i]
		if !ok {
			continue
		}
		isTMDB := i.kindOf() != ""
		if best.title == 0 || (isTMDB && !bestTMDB) || (isTMDB == bestTMDB && l.prio > best.prio) {
			best, bestTMDB = l, isTMDB
		}
	}
	return best.title
}

// merge: titles found to be one — the survivor (not deleted, with a TMDB id, with any id at all, the oldest) takes the others' ids and sources; the others point to it
func merge(ctx context.Context, tx *sql.Tx, titles []int64) (int64, error) {
	score := func(t int64) (int, error) {
		var deleted int64
		var tmdb, catalog int
		if err := tx.QueryRowContext(ctx, `SELECT deleted, (SELECT COUNT(*) FROM ids WHERE title = titles.id AND sys LIKE 'tmdb:%'),
	(SELECT COUNT(*) FROM ids WHERE title = titles.id) FROM titles WHERE id = ?`, t).Scan(&deleted, &tmdb, &catalog); err != nil {
			return 0, err
		}
		s := 0
		if deleted == 0 {
			s += 4
		}
		if tmdb > 0 {
			s += 2
		}
		if catalog > 0 {
			s++
		}
		return s, nil
	}
	survivor, best := titles[0], -1
	for _, t := range titles {
		s, err := score(t)
		if err != nil {
			return 0, err
		}
		if s > best || (s == best && t < survivor) {
			survivor, best = t, s
		}
	}
	for _, t := range titles {
		if t == survivor {
			continue
		}
		stmts := []string{
			`UPDATE ids SET title = ? WHERE title = ?`,
			`UPDATE uids SET title = ? WHERE title = ?`,
			`UPDATE OR IGNORE credits SET title = ? WHERE title = ?`, // its people too (the survivor's own kept)
			`UPDATE OR IGNORE seasons SET title = ? WHERE title = ?`, // and its seasons
			`UPDATE OR IGNORE episodes SET title = ? WHERE title = ?`,
			`UPDATE OR IGNORE markers SET title = ? WHERE title = ?`,
			`UPDATE OR IGNORE markers_asked SET title = ? WHERE title = ?`,
			`UPDATE OR IGNORE calendar SET title = ? WHERE title = ?`,
			`UPDATE OR IGNORE schedule SET title = ? WHERE title = ?`,
		}
		for _, q := range stmts {
			if _, err := tx.ExecContext(ctx, q, survivor, t); err != nil {
				return 0, err
			}
		}
		if err := moveCards(ctx, tx, t, survivor); err != nil {
			return 0, err
		}
		for _, q := range []string{`DELETE FROM credits WHERE title = ?`, `DELETE FROM seasons WHERE title = ?`, `DELETE FROM episodes WHERE title = ?`, `DELETE FROM markers WHERE title = ?`, `DELETE FROM markers_asked WHERE title = ?`,
			`DELETE FROM calendar WHERE title = ?`, `DELETE FROM schedule WHERE title = ?`} {
			if _, err := tx.ExecContext(ctx, q, t); err != nil {
				return 0, err
			}
		}
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET credits_at = MAX(credits_at, (SELECT credits_at FROM titles WHERE id = ?)),
	seasons_at = MAX(seasons_at, (SELECT seasons_at FROM titles WHERE id = ?)) WHERE id = ?`, t, t, survivor); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET merged_into = ? WHERE id = ?`, survivor, t); err != nil {
			return 0, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM titles_fts WHERE rowid = ?`, t); err != nil {
			return 0, err
		}
		// the survivor is alive again if a merged one was (a «deleted» title found under another id)
		if _, err := tx.ExecContext(ctx, `UPDATE titles SET deleted = 0, missing = 0 WHERE id = ? AND
	EXISTS (SELECT 1 FROM titles WHERE id = ? AND deleted = 0)`, survivor, t); err != nil {
			return 0, err
		}
	}
	return survivor, nil
}

func kindOfTitle(ctx context.Context, tx *sql.Tx, t int64) string {
	var k string
	tx.QueryRowContext(ctx, `SELECT kind FROM titles WHERE id = ?`, t).Scan(&k)
	return k
}

// live: where a title is now (followed through merges)
func live(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, t int64) (int64, error) {
	for range 16 { // a chain of merges, never a loop
		var next int64
		if err := q.QueryRowContext(ctx, `SELECT merged_into FROM titles WHERE id = ?`, t).Scan(&next); err != nil {
			return 0, err
		}
		if next == 0 {
			return t, nil
		}
		t = next
	}
	return t, nil
}

func contains(l []int64, t int64) bool {
	for _, x := range l {
		if x == t {
			return true
		}
	}
	return false
}

// Resolve: the title an id is (followed through merges); 0 — none
func (d *DB) Resolve(ctx context.Context, i ID) (int64, error) {
	var t int64
	err := d.db.QueryRowContext(ctx, `SELECT title FROM ids WHERE sys = ? AND val = ?`, i.Sys, i.Val).Scan(&t)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return live(ctx, d.db, t)
}

// UID: KinoDB's own id of a title — what the client knows it by (followed through merges)
func (d *DB) UID(ctx context.Context, t int64) (string, error) {
	t, err := live(ctx, d.db, t)
	if err != nil {
		return "", err
	}
	var uid string
	err = d.db.QueryRowContext(ctx, `SELECT uid FROM titles WHERE id = ?`, t).Scan(&uid)
	return uid, err
}

// ByUID: the title one of KinoDB's own ids is (its own, or one merged into it); 0 — none
func (d *DB) ByUID(ctx context.Context, uid string) (int64, error) {
	var t int64
	err := d.db.QueryRowContext(ctx, `SELECT title FROM uids WHERE uid = ?`, uid).Scan(&t)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return live(ctx, d.db, t)
}

// Legacy: the id an older client kept a title by (a bookmark, the history) as another system's — a number is
// TMDB's (of kind), "kp-…" Kinopoisk's, "tt…" IMDb's; ok false — not one of them
func Legacy(id, kind string) (ID, bool) {
	switch {
	case strings.HasPrefix(id, "kp-"):
		n, err := strconv.Atoi(id[3:])
		return KP(n), err == nil && n > 0
	case strings.HasPrefix(id, "tt"):
		i := IMDb(id)
		return i, i.ok()
	}
	n, err := strconv.Atoi(id)
	if err != nil || n <= 0 || (kind != "movie" && kind != "tv") {
		return ID{}, false
	}
	return TMDB(kind, n), true
}

// IDs: a title's ids in the other systems (the client's card carries them: «references» to the rest)
func (d *DB) IDs(ctx context.Context, t int64) ([]ID, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT sys, val FROM ids WHERE title = ? ORDER BY sys, prio DESC, val`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ID
	for rows.Next() {
		var i ID
		if err := rows.Scan(&i.Sys, &i.Val); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// Missing: a source says a title is not there (it answered 404). The first time is only noted; again an hour later
// or more, the title is deleted — a failure for a moment deletes nothing.
func (d *DB) Missing(ctx context.Context, i ID) error {
	t, err := d.Resolve(ctx, i)
	if err != nil || t == 0 {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	now := time.Now().Unix()
	_, err = d.db.ExecContext(ctx, `UPDATE titles SET
	deleted = CASE WHEN missing > 0 AND ? - missing >= 3600 AND deleted = 0 THEN ? ELSE deleted END,
	missing = CASE WHEN missing = 0 THEN ? ELSE missing END
WHERE id = ?`, now, now, now, t)
	if err != nil {
		return err
	}
	_, err = d.db.ExecContext(ctx, `DELETE FROM titles_fts WHERE rowid = ? AND (SELECT deleted FROM titles WHERE id = ?) > 0`, t, t)
	return err
}

// Title: a title's state — its kind, whether (and when) it was deleted
type Title struct {
	ID      int64
	Kind    string
	Deleted int64
	Ru, En  string
	Orig    string
	Year    int
}

func (d *DB) Title(ctx context.Context, t int64) (Title, error) {
	x := Title{ID: t}
	err := d.db.QueryRowContext(ctx, `SELECT kind, deleted, ru, en, orig, year FROM titles WHERE id = ?`, t).
		Scan(&x.Kind, &x.Deleted, &x.Ru, &x.En, &x.Orig, &x.Year)
	return x, err
}
