package kinodb

// A title as KinoDB hands it on (syncTitle): kino-db publishes its titles so into the master database (Export,
// master/publish), and a KinoGo keeps the ones its viewers open (Import, remote.go). A title goes as KinoDB holds
// it — its own id, the other systems' ids, its card (cards.go), its names, its people, seasons and markers (the facts
// and ratings kino-db answers itself: /m/ratings/); the taking side finds it by any of them (Link: the same rules
// as a source's — a TMDB title never glued to another), its KinoDB id kept as an alias when it has one of its own
// already.
//
// What changes nothing here is not written: a title taken again equal changes nothing (a card only when newer, the
// ids that are there already). Export's cursor is a title's «changed» (set by triggers on every change of it, its ids,
// its card) and id.

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"time"
)

// syncTitle: a title as one server hands it to another
type syncTitle struct {
	UID       string          `json:"uid"`
	Kind      string          `json:"kind,omitempty"`
	Ru        string          `json:"ru,omitempty"`
	En        string          `json:"en,omitempty"`
	Orig      string          `json:"orig,omitempty"`
	Year      int             `json:"year,omitempty"`
	Votes     int             `json:"votes,omitempty"`
	Poster    string          `json:"poster,omitempty"`
	Rating    float64         `json:"rating,omitempty"`
	Deleted   int64           `json:"deleted,omitempty"`
	Edited    int64           `json:"edited,omitempty"` // its last edit there: the newer one wins (0 — a server before it)
	Merged    string          `json:"merged,omitempty"` // KinoDB's id of the title it turned out to be
	UIDs      []string        `json:"uids,omitempty"`   // its other KinoDB ids (titles merged into it, other servers')
	IDs       []syncID        `json:"ids,omitempty"`
	Card      json.RawMessage `json:"card,omitempty"`     // its card (cards.go), the aggregator's part taken at CardAt
	CardAt    int64           `json:"card_at,omitempty"`  // and TMDB's at TMDBAt
	Trailers  []Trailer       `json:"trailers,omitempty"` // with its card
	Related   []Related       `json:"related,omitempty"`
	Credits   []Credit        `json:"credits,omitempty"` // its people (persons.go), fetched at CreditsAt (0 — not yet)
	CreditsAt int64           `json:"credits_at,omitempty"`
	Seasons   []Season        `json:"seasons,omitempty"` // a series' seasons (seasons.go), the list fetched at SeasonsAt
	SeasonsAt int64           `json:"seasons_at,omitempty"`
	Marks     []Marks         `json:"marks,omitempty"` // its intro's and credits' markers (markers.go)
	TMDBAt    int64           `json:"tmdb_at,omitempty"`
	// its extras (extras.go), asked at ExtrasAt (0 — not yet)
	ExtrasAt     int64         `json:"extras_at,omitempty"`
	Awards       []Award       `json:"awards,omitempty"`
	Distributors []Distributor `json:"distributors,omitempty"`
	KPRelations  []KPRelation  `json:"kp_relations,omitempty"`
	KPStaff      []KPPerson    `json:"kp_staff,omitempty"`
}

type syncID struct {
	Sys  string `json:"sys"`
	Val  string `json:"val"`
	Prio int    `json:"prio"`
}

// syncMigration: the cursor's column, kept by triggers (step 5)
const syncSchema = `
CREATE INDEX IF NOT EXISTS titles_changed ON titles(changed);
CREATE TRIGGER IF NOT EXISTS titles_new_changed AFTER INSERT ON titles BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS titles_changed AFTER UPDATE OF kind, ru, en, orig, year, poster, rating, merged_into, deleted ON titles
WHEN NEW.kind IS NOT OLD.kind OR NEW.ru IS NOT OLD.ru OR NEW.en IS NOT OLD.en OR NEW.orig IS NOT OLD.orig
	OR NEW.year IS NOT OLD.year OR NEW.poster IS NOT OLD.poster OR NEW.rating IS NOT OLD.rating
	OR NEW.merged_into IS NOT OLD.merged_into OR NEW.deleted IS NOT OLD.deleted BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS ids_new_changed AFTER INSERT ON ids BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
CREATE TRIGGER IF NOT EXISTS ids_moved_changed AFTER UPDATE OF title ON ids WHEN NEW.title != OLD.title BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id IN (NEW.title, OLD.title);
END;
CREATE TRIGGER IF NOT EXISTS ids_gone_changed AFTER DELETE ON ids BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = OLD.title;
END;
CREATE TRIGGER IF NOT EXISTS src_new_changed AFTER INSERT ON title_src BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
CREATE TRIGGER IF NOT EXISTS src_changed AFTER UPDATE ON title_src WHEN NEW.updated != OLD.updated OR NEW.title != OLD.title BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
CREATE TRIGGER IF NOT EXISTS uids_new_changed AFTER INSERT ON uids BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
CREATE TRIGGER IF NOT EXISTS uids_moved_changed AFTER UPDATE OF title ON uids WHEN NEW.title != OLD.title BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
`

// editedSchema: a title's last edit — what it says of itself changed here (a source's card, a check's fix, a step);
// an import sets it to the other server's own edit's time, and the trigger leaves that be (step 8)
const editedSchema = `
CREATE TRIGGER IF NOT EXISTS titles_new_edited AFTER INSERT ON titles WHEN NEW.edited = 0 BEGIN
	UPDATE titles SET edited = unixepoch() WHERE id = NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS titles_edited AFTER UPDATE OF kind, ru, en, orig, year, poster, rating, deleted ON titles
WHEN NEW.edited = OLD.edited AND (NEW.kind IS NOT OLD.kind OR NEW.ru IS NOT OLD.ru OR NEW.en IS NOT OLD.en
	OR NEW.orig IS NOT OLD.orig OR NEW.year IS NOT OLD.year OR NEW.poster IS NOT OLD.poster OR NEW.rating IS NOT OLD.rating
	OR NEW.deleted IS NOT OLD.deleted) BEGIN
	UPDATE titles SET edited = unixepoch() WHERE id = NEW.id;
END;
`

// Import: titles from the master database (remote.go); the ones that changed something here
func (d *DB) Import(ctx context.Context, list []syncTitle) (int, error) {
	n := 0
	// the merged ones after the rest: the title they lead to may be in the same page
	for pass := 0; pass < 2; pass++ {
		for _, x := range list {
			if (x.Merged != "") != (pass == 1) || !isUID(x.UID) {
				continue
			}
			changed, err := d.importOne(ctx, x)
			if err != nil {
				return n, err
			}
			if changed {
				n++
			}
		}
	}
	// the merges kept waiting for their title: those whose title came now
	m, err := d.pending(ctx)
	return n + m, err
}

// pending: the merges waiting (sync_pending) whose title is here now made; a month's wait — given up
func (d *DB) pending(ctx context.Context) (int, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT uid, merged, kind FROM sync_pending`)
	if err != nil {
		return 0, err
	}
	var list []syncTitle
	for rows.Next() {
		var x syncTitle
		if rows.Scan(&x.UID, &x.Merged, &x.Kind) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	n := 0
	for _, x := range list {
		if to, _ := d.ByUID(ctx, x.Merged); to == 0 {
			continue
		}
		changed, err := d.importOne(ctx, x)
		if err != nil {
			return n, err
		}
		if changed {
			n++
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err = d.db.ExecContext(ctx, `DELETE FROM sync_pending WHERE at < ?`, time.Now().AddDate(0, -1, 0).Unix())
	return n, err
}

func (d *DB) importOne(ctx context.Context, x syncTitle) (bool, error) {
	// a title here already no older in any part than the one handed (an echo, a take over again): nothing to do —
	// one query, not the whole import
	if x.Merged == "" && d.upToDate(ctx, x) {
		return false, nil
	}
	t0, sig0 := d.whereNow(ctx, x)
	changed := func() bool {
		t1, sig1 := d.whereNow(ctx, x)
		return t1 != t0 || sig1 != sig0
	}
	if x.Merged != "" { // its KinoDB id leads to the title it turned out to be
		to, err := d.ByUID(ctx, x.Merged)
		if err != nil {
			return false, err
		}
		d.mu.Lock()
		if to == 0 { // not here yet (a later page, a later take): kept till it comes
			_, err = d.db.ExecContext(ctx, `INSERT INTO sync_pending (uid, merged, kind, at) VALUES (?, ?, ?, ?)
ON CONFLICT(uid) DO UPDATE SET merged = excluded.merged`, x.UID, x.Merged, x.Kind, time.Now().Unix())
		} else {
			_, err = d.db.ExecContext(ctx, `DELETE FROM sync_pending WHERE uid = ?`, x.UID)
		}
		d.mu.Unlock()
		if err != nil || to == 0 {
			return false, err
		}
		ids, err := d.IDs(ctx, to)
		if err != nil {
			return false, err
		}
		if _, err := d.LinkUID(ctx, "sync", prioKinoAPI, x.Kind, x.UID, ids); err != nil && err.Error() != "no id" {
			return false, err
		}
		return changed(), nil
	}
	// a time ahead of ours (a server's clock wrong): its card and deletion not believed — they would win over ours for
	// good
	now := time.Now().Unix()
	if x.CardAt > now+3600 {
		x.CardAt = 0
	}
	if x.TMDBAt > now+3600 {
		x.TMDBAt = 0
	}
	if x.Deleted > now+3600 {
		x.Deleted = 0
	}
	var ids []ID
	prio := prioKP
	for _, i := range x.IDs {
		id := ID{i.Sys, i.Val}
		if !id.ok() {
			continue
		}
		ids = append(ids, id)
		if i.Prio >= prioKinoAPI {
			prio = prioKinoAPI // a catalog's link there: one here too (never above the aggregator's)
		}
	}
	if len(ids) == 0 {
		return false, nil
	}
	kind := x.Kind
	if kind != "movie" && kind != "tv" {
		kind = ""
	}
	t, err := d.LinkUID(ctx, "sync", prio, kind, x.UID, ids)
	if err != nil {
		return false, err
	}
	d.mu.Lock()
	for _, u := range x.UIDs {
		if isUID(u) {
			d.db.ExecContext(ctx, `INSERT OR IGNORE INTO uids (uid, title) VALUES (?, ?)`, u, t)
		}
	}
	d.mu.Unlock()
	// the card: only a newer one than ours (an equal one is ours come back; a broken one: not kept)
	if len(x.Card) > 0 && (x.CardAt > 0 || x.TMDBAt > 0) {
		if _, err := d.PutCard(ctx, t, x.Card, x.Trailers, x.Related, x.CardAt, x.TMDBAt); err != nil {
			return false, err
		}
	}
	// its people: a newer fetch than ours, whole
	if x.CreditsAt > 0 && x.CreditsAt <= now+3600 {
		if _, err := d.PutCredits(ctx, t, x.Credits, x.CreditsAt); err != nil {
			return false, err
		}
	}
	// its seasons: the list when newer than ours, each season's episodes when newer
	if x.SeasonsAt > 0 && x.SeasonsAt <= now+3600 {
		if _, err := d.PutSeasons(ctx, t, x.Seasons, x.SeasonsAt); err != nil {
			return false, err
		}
	}
	for _, sn := range x.Seasons {
		if sn.At > 0 && sn.At <= now+3600 {
			if _, err := d.PutEpisodes(ctx, t, sn.N, sn.Episodes, sn.At); err != nil {
				return false, err
			}
		}
	}
	// its extras: a newer ask than ours, whole
	if x.ExtrasAt > 0 && x.ExtrasAt <= now+3600 {
		if _, err := d.PutExtras(ctx, t, Extras{At: x.ExtrasAt, Awards: x.Awards, Distributors: x.Distributors,
			Relations: x.KPRelations, Staff: x.KPStaff}); err != nil {
			return false, err
		}
	}
	for _, k := range x.Marks { // markers asked later than ours
		if k.At > 0 && k.At <= now+3600 {
			if _, err := d.PutMarks(ctx, t, k); err != nil {
				return false, err
			}
		}
	}
	// what the title says of itself — names, year, picture, rating, deletion: the later edit wins (a server before
	// «edited»: its card's time); an older one only fills what we lack
	edited := x.Edited
	if edited == 0 {
		edited = x.CardAt
	}
	if edited > now+3600 {
		edited = 0
	}
	var ours int64
	if err := d.db.QueryRowContext(ctx, `SELECT edited FROM titles WHERE id = ?`, t).Scan(&ours); err != nil {
		return false, err
	}
	// newer: its edit later than ours, or the title made here by this import (its own time is the import's)
	if err := d.applyEdit(ctx, t, x, edited, edited > ours || t0 == 0); err != nil {
		return false, err
	}
	return changed(), nil
}

// applyEdit: the other server's title over ours (newer: its edit), else only what ours lacks (its picture, rating) and
// more votes (with their rating)
func (d *DB) applyEdit(ctx context.Context, t int64, x syncTitle, edited int64, newer bool) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if newer {
		if _, err := d.db.ExecContext(ctx, `UPDATE titles SET
	ru = CASE WHEN ? != '' THEN ? ELSE ru END, en = CASE WHEN ? != '' THEN ? ELSE en END,
	orig = CASE WHEN ? != '' THEN ? ELSE orig END, year = CASE WHEN ? > 0 THEN ? ELSE year END, votes = MAX(votes, ?),
	poster = CASE WHEN ? != '' THEN ? ELSE poster END, rating = CASE WHEN ? > 0 THEN ? ELSE rating END,
	deleted = ?, missing = CASE WHEN ? > 0 THEN missing ELSE 0 END, edited = ? WHERE id = ?`,
			x.Ru, x.Ru, x.En, x.En, x.Orig, x.Orig, x.Year, x.Year, x.Votes, x.Poster, x.Poster, x.Rating, x.Rating,
			x.Deleted, x.Deleted, edited, t); err != nil {
			return err
		}
		// the search as the title is now: its names, or none when deleted
		var ru, en, orig string
		var deleted int64
		if err := d.db.QueryRowContext(ctx, `SELECT ru, en, orig, deleted FROM titles WHERE id = ?`, t).Scan(&ru, &en, &orig, &deleted); err != nil {
			return err
		}
		if _, err := d.db.ExecContext(ctx, `DELETE FROM titles_fts WHERE rowid = ?`, t); err != nil {
			return err
		}
		if deleted == 0 {
			if _, err := d.db.ExecContext(ctx, `INSERT INTO titles_fts (rowid, ru, en, orig) VALUES (?,?,?,?)`, t,
				searchText(ru), searchText(en), searchText(orig)); err != nil {
				return err
			}
		}
	} else if _, err := d.db.ExecContext(ctx, `UPDATE titles SET poster = CASE WHEN poster = '' THEN ? ELSE poster END,
	rating = CASE WHEN ? > 0 AND (rating = 0 OR ? > votes) THEN ? ELSE rating END, votes = MAX(votes, ?)
WHERE id = ? AND ((poster = '' AND ? != '') OR (rating = 0 AND ? > 0) OR ? > votes)`,
		x.Poster, x.Rating, x.Votes, x.Rating, x.Votes, t, x.Poster, x.Rating, x.Votes); err != nil {
		return err
	}
	return nil
}

// upToDate: the synced title is here by its KinoDB id with every id and KinoDB id it names, and no part of it is older
// here than there (its edit, card, credits, seasons, markers; a picture or rating it has that we lack, or more votes: not
// up to date)
func (d *DB) upToDate(ctx context.Context, x syncTitle) bool {
	t, err := d.ByUID(ctx, x.UID)
	if err != nil || t == 0 {
		return false
	}
	var edited, credits, seasons, card, seasonAt, markAt, tmdbAt, extrasAt, votes int64
	var poster string
	var rating float64
	if d.db.QueryRowContext(ctx, `SELECT edited, credits_at, seasons_at, poster, rating, votes,
	COALESCE((SELECT updated FROM title_src WHERE title = t.id AND src = 'kinoapi'), 0),
	COALESCE((SELECT MAX(at) FROM seasons WHERE title = t.id), 0), COALESCE((SELECT MAX(at) FROM markers WHERE title = t.id), 0),
	COALESCE((SELECT updated FROM title_src WHERE title = t.id AND src = 'tmdb'), 0),
	COALESCE((SELECT at FROM extras WHERE title = t.id), 0)
FROM titles t WHERE id = ?`, t).Scan(&edited, &credits, &seasons, &poster, &rating, &votes, &card, &seasonAt, &markAt,
		&tmdbAt, &extrasAt) != nil {
		return false
	}
	ed := x.Edited
	if ed == 0 {
		ed = x.CardAt
	}
	// a TMDB card stamped ahead of our clock is not kept (import): it does not make the title new
	soon := time.Now().Unix() + 3600
	if ed > edited || x.CardAt > card || x.CreditsAt > credits || x.SeasonsAt > seasons ||
		(x.TMDBAt > tmdbAt && x.TMDBAt <= soon) || (x.ExtrasAt > extrasAt && x.ExtrasAt <= soon) ||
		(x.Poster != "" && poster == "") || (x.Rating > 0 && rating == 0) || int64(x.Votes) > votes {
		return false
	}
	for _, s := range x.Seasons {
		if s.At > seasonAt {
			return false
		}
	}
	for _, k := range x.Marks {
		if k.At > markAt {
			return false
		}
	}
	for _, i := range x.IDs {
		if r, err := d.Resolve(ctx, ID{i.Sys, i.Val}); err != nil || (r != t && ID{i.Sys, i.Val}.ok()) {
			return false
		}
	}
	for _, u := range x.UIDs {
		if r, err := d.ByUID(ctx, u); err != nil || (r != t && isUID(u)) {
			return false
		}
	}
	return true
}

// whereNow: the title a synced one is here (by its KinoDB id, else its ids) and all of it a sync may change, as one
// string — the same before and after an import: it changed nothing
func (d *DB) whereNow(ctx context.Context, x syncTitle) (int64, string) {
	t, _ := d.ByUID(ctx, x.UID)
	for _, i := range x.IDs {
		if t != 0 {
			break
		}
		t, _ = d.Resolve(ctx, ID{i.Sys, i.Val})
	}
	if t == 0 {
		return 0, ""
	}
	var sig string
	d.db.QueryRowContext(ctx, `SELECT kind || '|' || ru || '|' || en || '|' || orig || '|' || year || '|' || poster || '|' ||
	rating || '|' || deleted || '|' || merged_into || '|' ||
	COALESCE((SELECT group_concat(sys || ':' || val || ':' || prio) FROM (SELECT * FROM ids WHERE title = t.id ORDER BY sys, val)), '') || '|' ||
	COALESCE((SELECT group_concat(uid) FROM (SELECT uid FROM uids WHERE title = t.id ORDER BY uid)), '') || '|' ||
	COALESCE((SELECT updated FROM title_src WHERE title = t.id AND src = 'kinoapi'), 0) || '|' || t.credits_at || '|' || t.seasons_at || '|' ||
	COALESCE((SELECT group_concat(n || ':' || at) FROM (SELECT n, at FROM seasons WHERE title = t.id ORDER BY n)), '') || '|' ||
	COALESCE((SELECT group_concat(season || ':' || episode || ':' || at) FROM (SELECT season, episode, at FROM markers WHERE title = t.id ORDER BY season, episode)), '') || '|' ||
	COALESCE((SELECT updated FROM title_src WHERE title = t.id AND src = 'tmdb'), 0) || '|' ||
	COALESCE((SELECT at FROM extras WHERE title = t.id), 0)
FROM titles t WHERE id = ?`, t).Scan(&sig)
	return t, sig
}

// --- for the other modules

var current atomic.Pointer[Module]

// Names: what KinoDB knows a title by — for another module (Watch: the names releases may carry)
type Names struct {
	Kind         string
	Ru, En, Orig string
	Year         int
}

// Lookup: the title of these ids (TMDB's of kind, Kinopoisk's, IMDb's — whichever are known), its names; false — KinoDB
// off, or no such title here
func Lookup(ctx context.Context, kind string, tmdb, kp int, imdb string) (Names, bool) {
	m := current.Load()
	if m == nil {
		return Names{}, false
	}
	var ids []ID
	if tmdb > 0 && (kind == "movie" || kind == "tv") {
		ids = append(ids, TMDB(kind, tmdb))
	}
	if kp > 0 {
		ids = append(ids, KP(kp))
	}
	if i := IMDb(imdb); i.ok() {
		ids = append(ids, i)
	}
	for _, i := range ids {
		t, err := m.resolve(ctx, i)
		if err != nil || t == 0 {
			continue
		}
		x, err := m.db.Title(ctx, t)
		if err != nil || x.Deleted > 0 {
			return Names{}, false
		}
		return Names{Kind: x.Kind, Ru: x.Ru, En: x.En, Orig: x.Orig, Year: x.Year}, true
	}
	return Names{}, false
}
