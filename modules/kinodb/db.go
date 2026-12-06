package kinodb

// KinoDB's own database: one record a film or a series, whatever catalog it came from. It lives in a file of its own
// (kinodb.db in the module's folder), not in the server's kino.db: a million titles are gigabytes, and they can be
// fetched again — the users' state stays small and its backups light.
//
// A title has KinoDB's own id (16 letters and digits, made once: the same on every server that has it — servers syncing
// KinoDB hand it on; the client knows titles by the other systems' ids, KinoDB finds its own by them); inside, a title is the set of its ids in the other systems
// (TMDB's film or series, Kinopoisk, IMDb) — ids.go. A title asked for that is not here yet
// is made at once from the source that knows it. Each source's own data about it is kept as it came (title_src), and
// the fields the client is shown are merged from them.

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"

	"kino-go/core"
)

const schemaTitles = `
CREATE TABLE IF NOT EXISTS titles (
	id          INTEGER PRIMARY KEY,
	kind        TEXT    NOT NULL DEFAULT '' CHECK (kind IN ('', 'movie', 'tv')),  -- '' — not known yet
	ru          TEXT    NOT NULL DEFAULT '',  -- the names searched and shown in lists
	en          TEXT    NOT NULL DEFAULT '',
	orig        TEXT    NOT NULL DEFAULT '',
	year        INTEGER NOT NULL DEFAULT 0,
	votes       INTEGER NOT NULL DEFAULT 0,   -- the most votes of any rating: popularity for ordering
	poster      TEXT    NOT NULL DEFAULT '',  -- a list's picture: TMDB's path (/abc.jpg), or the server's (Kinopoisk's)
	rating      REAL    NOT NULL DEFAULT 0,   -- a list's rating: Kinopoisk's, else IMDb's, else TMDB's
	uid         TEXT    NOT NULL UNIQUE CHECK (length(uid) = 16),  -- KinoDB's own id (inside it and between servers)
	merged_into INTEGER NOT NULL DEFAULT 0 CHECK (merged_into != id),  -- another title it turned out to be: its old ids lead there
	missing     INTEGER NOT NULL DEFAULT 0,   -- when a source first answered "no such title" (unix; 0 — it did not)
	deleted     INTEGER NOT NULL DEFAULT 0,   -- when it was found gone for good: kept for bookmarks, out of lists
	updated     INTEGER NOT NULL DEFAULT 0
);
`

const schemaUIDs = `
-- KinoDB's own ids of a title: the one it was made with, and those of titles merged into it (another server's, an
-- older one) — each opens it
CREATE TABLE IF NOT EXISTS uids (
	uid   TEXT    PRIMARY KEY CHECK (length(uid) = 16),
	title INTEGER NOT NULL REFERENCES titles(id)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS uids_title ON uids(title);
`

const schema = schemaTitles + schemaUIDs + `
-- the ids: a system's id of a title (sys: tmdb:movie, tmdb:tv, kp, imdb; kdb — a release page's, gone since step 4); prio — how sure the link is (the
-- source's rank), src — which source made it
CREATE TABLE IF NOT EXISTS ids (
	sys   TEXT    NOT NULL CHECK (sys IN ('tmdb:movie', 'tmdb:tv', 'kp', 'imdb', 'kdb')),
	val   TEXT    NOT NULL CHECK (val != ''),
	title INTEGER NOT NULL REFERENCES titles(id),
	prio  INTEGER NOT NULL,
	src   TEXT    NOT NULL,
	PRIMARY KEY (sys, val)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS ids_title ON ids(title);
-- each source's own data about a title, gzipped JSON as it came
CREATE TABLE IF NOT EXISTS title_src (
	title   INTEGER NOT NULL REFERENCES titles(id),
	src     TEXT    NOT NULL,
	data    BLOB    NOT NULL,
	updated INTEGER NOT NULL,
	PRIMARY KEY (title, src)
) WITHOUT ROWID;
-- links a source asked for and that were not made: shown to an admin (Status)
CREATE TABLE IF NOT EXISTS conflicts (
	at    INTEGER NOT NULL,
	sys   TEXT    NOT NULL,
	val   TEXT    NOT NULL,
	have  INTEGER NOT NULL,  -- the title the id is with
	want  INTEGER NOT NULL,  -- the title the source wanted it with
	src   TEXT    NOT NULL,
	why   TEXT    NOT NULL
);
CREATE VIRTUAL TABLE IF NOT EXISTS titles_fts USING fts5(ru, en, orig, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
`

// DB: KinoDB's database. Its writes go one at a time (mu): two asking at once for a title not here yet (the fill and
// a viewer opening its card) would each find none and make one — a duplicate. Only this server's process writes it.
type DB struct {
	db *sql.DB
	mu sync.Mutex
}

// Open opens (creating) KinoDB's database at path, its migrations applied (log: what they did; nil — nothing said)
func Open(path string, log *slog.Logger) (*DB, error) {
	db, err := core.OpenDB(path)
	if err != nil {
		return nil, err
	}
	if err := core.Migrate(context.Background(), db, "kinodb.db", "kinodb", migrations, log); err != nil {
		db.Close()
		return nil, err
	}
	return &DB{db: db}, nil
}

// migrations: KinoDB's database, step by step (core/migrate.go: never renumbered or edited once released — a change
// is a new step; each changes nothing when its change is there, for a database made before the steps were noted)
var migrations = []core.Migration{
	{Version: 1, Name: "titles, their ids and sources, the search, the conflicts", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, schema)
		return err
	}},
	{Version: 2, Name: "a title's list picture and rating", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "poster", "TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		return core.AddColumn(ctx, q, "titles", "rating", "REAL NOT NULL DEFAULT 0")
	}},
	{Version: 3, Name: "KinoDB's own ids made short (16 characters, UUIDs before)", NoTx: true, Up: func(ctx context.Context, q core.Execer) error {
		return shortenUIDs(ctx, q.(*sql.Conn))
	}},
	{Version: 4, Name: "the releases' pages gone: their ids, sources, pictures and the titles they alone knew", Up: dropReleases},
	{Version: 5, Name: "a title's last change, kept by triggers: the sync's cursor", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "changed", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, syncSchema)
		return err
	}},
	{Version: 6, Name: "the merges another server handed before the title they lead to", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS sync_pending (
	uid    TEXT    PRIMARY KEY,  -- a merged title's KinoDB id
	merged TEXT    NOT NULL,     -- the one it leads to, not here yet
	kind   TEXT    NOT NULL DEFAULT '',
	at     INTEGER NOT NULL
) WITHOUT ROWID`)
		return err
	}},
	{Version: 7, Name: "a list's picture and rating from the cards kept before step 2", Up: func(ctx context.Context, q core.Execer) error {
		return nil // the cards are the master's now, with the titles' pictures and ratings (step 28)
	}},
	{Version: 8, Name: "a title's last edit (its names, picture, rating, kind, deletion), kept by triggers: the sync's newer", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "edited", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `UPDATE titles SET edited = MAX(changed, updated) WHERE edited = 0`); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, editedSchema)
		return err
	}},
	{Version: 9, Name: "people: persons, a title's credits, their search", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "credits_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, personsSchema); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, `CREATE TRIGGER IF NOT EXISTS titles_credits_changed AFTER UPDATE OF credits_at ON titles
WHEN NEW.credits_at != OLD.credits_at BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.id;
END`)
		return err
	}},
	{Version: 10, Name: "a series' seasons and episodes", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "seasons_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, seasonsSchema)
		return err
	}},
	{Version: 11, Name: "where a film's or an episode's intro, recap and credits are", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, markersSchema)
		return err
	}},
	{Version: 12, Name: "markers kept as milliseconds made seconds (the aggregator's are seconds)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `UPDATE markers SET intro_s = intro_s * 1000, intro_e = intro_e * 1000, recap_s = recap_s * 1000,
	recap_e = recap_e * 1000, credits_s = credits_s * 1000, credits_e = credits_e * 1000, preview_s = preview_s * 1000,
	preview_e = preview_e * 1000`)
		return err
	}},
	{Version: 13, Name: "the old release pages' guesses dropped where the catalog knows the title", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `DELETE FROM ids WHERE src = 'kdb' AND prio = 1
	AND EXISTS (SELECT 1 FROM title_src WHERE title = ids.title AND src = 'kinoapi')`)
		return err
	}},
	{Version: 14, Name: "the release calendar and the series' schedules", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "schedule_at", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, scheduleSchema)
		return err
	}},
	{Version: 15, Name: "the titles with their credits, indexed (a sync's page counts them)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS titles_credits ON titles(credits_at) WHERE credits_at > 0`)
		return err
	}},
	{Version: 16, Name: "a series' seasons asked for their markers (a week before again)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS markers_asked (
	title  INTEGER NOT NULL REFERENCES titles(id),
	season INTEGER NOT NULL,
	at     INTEGER NOT NULL,
	PRIMARY KEY (title, season)
) WITHOUT ROWID`)
		return err
	}},
	{Version: 17, Name: "the titles lacking their credits or seasons, by votes (the walks: the most voted first)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS titles_need_credits ON titles(votes DESC)
	WHERE credits_at = 0 AND merged_into = 0 AND deleted = 0;
CREATE INDEX IF NOT EXISTS titles_need_seasons ON titles(votes DESC)
	WHERE kind = 'tv' AND seasons_at = 0 AND merged_into = 0 AND deleted = 0`)
		return err
	}},
	{Version: 18, Name: "a KinoDB id added to a title (another server's) no change to hand on", Up: func(ctx context.Context, q core.Execer) error {
		// another server's id of a title came with its sync: noted as the title's change, the whole catalog went back
		// to it once (a first sync both ways). The id goes on with the title when it changes for a reason of its own.
		_, err := q.ExecContext(ctx, `DROP TRIGGER IF EXISTS uids_new_changed; DROP TRIGGER IF EXISTS uids_moved_changed`)
		return err
	}},
	{Version: 19, Name: "Kinopoisk's facts and bloopers of a title (facts.go)", Up: func(ctx context.Context, q core.Execer) error {
		return nil // its table is dropped (step 26): the facts and ratings come from kino-db as a card opens
	}},
	{Version: 20, Name: "other sites' ratings of a title (ratings.go)", Up: func(ctx context.Context, q core.Execer) error {
		return nil // its table is dropped (step 26): the facts and ratings come from kino-db as a card opens
	}},
	{Version: 21, Name: "TMDB's cards counted at once (Status: «Пиры»)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, tmdbIndex)
		return err
	}},
	{Version: 22, Name: "the live titles by votes (the TMDB walk: the most voted first)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, titlesByVotes)
		return err
	}},
	{Version: 23, Name: "Kinopoisk's facts of a person (facts.go)", Up: func(ctx context.Context, q core.Execer) error {
		return nil // its table is dropped (step 26): the facts and ratings come from kino-db as a card opens
	}},
	{Version: 24, Name: "when a person's facts were written here (their sync between servers: personsync.go)", Up: func(ctx context.Context, q core.Execer) error {
		return nil // its table is dropped (step 26): the facts and ratings come from kino-db as a card opens
	}},
	{Version: 25, Name: "the cards, facts and ratings laid out in tables, no JSON kept (layout.go)", NoTx: true, Up: func(ctx context.Context, q core.Execer) error {
		return layout(ctx, q.(*sql.Conn))
	}},
	{Version: 26, Name: "no facts or ratings kept here: kino-db answers them (/m/ratings/)", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, `DROP TABLE IF EXISTS facts_items; DROP TABLE IF EXISTS person_facts_items;
DROP TABLE IF EXISTS facts; DROP TABLE IF EXISTS person_facts; DROP TABLE IF EXISTS ratings`)
		return err
	}},
	{Version: 27, Name: "when a title was last opened: the ones nobody opens are forgotten (forget.go)", Up: func(ctx context.Context, q core.Execer) error {
		if err := core.AddColumn(ctx, q, "titles", "seen", "INTEGER NOT NULL DEFAULT 0"); err != nil {
			return err
		}
		// the titles kept before: as if opened now — none is forgotten before its time
		_, err := q.ExecContext(ctx, `UPDATE titles SET seen = unixepoch() WHERE seen = 0`)
		return err
	}},
	{Version: 28, Name: "a title's card in the master's own format (step 29); the sources' tables dropped", Up: func(ctx context.Context, q core.Execer) error {
		for _, tb := range []string{"card_kinoapi", "card_kinoapi_lists", "card_kinoapi_trailers", "card_kinoapi_omdb",
			"card_tmdb", "card_tmdb_lists", "card_tmdb_genre_ids", "card_tmdb_people", "card_tmdb_related", "card_tmdb_seasons",
			"card_tmdb_trailers"} {
			if _, err := q.ExecContext(ctx, `DROP TABLE IF EXISTS `+tb); err != nil {
				return err
			}
		}
		// the cards taken again from the master as their titles open
		_, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE src IN ('kinoapi', 'tmdb')`)
		return err
	}},
	{Version: 29, Name: "a title's card, its trailers and its related a table each, no lists of things in JSON (cards.go)", Up: func(ctx context.Context, q core.Execer) error {
		if _, err := q.ExecContext(ctx, `DROP TABLE IF EXISTS card`); err != nil { // step 28's, with JSON lists: taken again
			return err
		}
		if _, err := q.ExecContext(ctx, cardSchema()); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE src IN ('kinoapi', 'tmdb')`)
		return err
	}},
	{Version: 30, Name: "a card's pictures short (TMDB's paths, ya:, kpu:), the Kinopoisk preview and cover no columns of their own", Up: func(ctx context.Context, q core.Execer) error {
		if _, err := q.ExecContext(ctx, `DROP TABLE IF EXISTS card`); err != nil { // the cards taken again, in the new form
			return err
		}
		if _, err := q.ExecContext(ctx, cardSchema()); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE src IN ('kinoapi', 'tmdb')`)
		return err
	}},
	{Version: 31, Name: "Kinopoisk's in the card (its age, IMAX, 3D, the critics, the frames, the money, the premieres); a title's extras (extras.go)", Up: func(ctx context.Context, q core.Execer) error {
		if _, err := q.ExecContext(ctx, `DROP TABLE IF EXISTS card`); err != nil { // the cards taken again, with the new fields
			return err
		}
		if _, err := q.ExecContext(ctx, cardSchema()); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, extrasSchema); err != nil {
			return err
		}
		_, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE src IN ('kinoapi', 'tmdb')`)
		return err
	}},
}

// dropReleases: what the trackers' release pages brought, out — their ids ("kdb"), their source rows, the pictures
// the server kept of them, and the titles only they knew (with the titles merged into those: no id leads there)
func dropReleases(ctx context.Context, q core.Execer) error {
	for _, s := range []string{
		`CREATE TEMP TABLE IF NOT EXISTS gone (id INTEGER PRIMARY KEY)`,
		`DELETE FROM temp.gone`,
		`INSERT INTO temp.gone SELECT DISTINCT title FROM ids i WHERE sys = 'kdb'
			AND NOT EXISTS (SELECT 1 FROM ids o WHERE o.title = i.title AND o.sys != 'kdb')`,
		`INSERT OR IGNORE INTO temp.gone WITH RECURSIVE m(id) AS (SELECT id FROM temp.gone
			UNION SELECT t.id FROM titles t JOIN m ON t.merged_into = m.id) SELECT id FROM m`,
		`DELETE FROM ids WHERE sys = 'kdb' OR title IN (SELECT id FROM temp.gone)`,
		`DELETE FROM title_src WHERE src = 'kdb' OR title IN (SELECT id FROM temp.gone)`,
		`DELETE FROM uids WHERE title IN (SELECT id FROM temp.gone)`,
		`DELETE FROM conflicts WHERE src = 'kdb' OR sys = 'kdb' OR have IN (SELECT id FROM temp.gone) OR want IN (SELECT id FROM temp.gone)`,
		`DELETE FROM titles_fts WHERE rowid IN (SELECT id FROM temp.gone)`,
		`UPDATE titles SET merged_into = 0 WHERE merged_into IN (SELECT id FROM temp.gone) AND id NOT IN (SELECT id FROM temp.gone)`,
		`DELETE FROM titles WHERE id IN (SELECT id FROM temp.gone)`,
		`UPDATE titles SET poster = '' WHERE poster LIKE '/m/trackers/kinodb/%'`,
		`DROP TABLE temp.gone`,
	} {
		if _, err := q.ExecContext(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) Close() error { return d.db.Close() }

// searchText: lower case, ё -> е (as the index of releases: FTS5 leaves Cyrillic ё alone)
func searchText(s string) string {
	return strings.NewReplacer("ё", "е").Replace(strings.ToLower(s))
}

// PutCard keeps a title's card (the master's JSON) with its trailers and related, its parts taken at cardAt (the
// aggregator's) and tmdbAt (TMDB's): when a part is newer than the kept one; true — kept (a broken card: not)
func (d *DB) PutCard(ctx context.Context, title int64, raw []byte, trailers []Trailer, related []Related, cardAt, tmdbAt int64) (bool, error) {
	c, ok := parseCard(raw)
	if !ok {
		return false, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	if ok, err = putCard(ctx, tx, title, c, trailers, related, cardAt, tmdbAt); err != nil || !ok {
		return false, err
	}
	return true, tx.Commit()
}

// Card: a title's card (false — none)
func (d *DB) Card(ctx context.Context, title int64) (Card, bool, error) {
	return card(ctx, d.db, title)
}

// Trailers: a title's trailers
func (d *DB) Trailers(ctx context.Context, title int64) ([]Trailer, error) {
	return trailersOf(ctx, d.db, title)
}

// Related: the titles related to a title
func (d *DB) Related(ctx context.Context, title int64) ([]Related, error) {
	return relatedOf(ctx, d.db, title)
}

// Look sets a title's picture and rating for lists (an empty one keeps the kept one)
func (d *DB) Look(ctx context.Context, title int64, poster string, rating float64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, err := d.db.ExecContext(ctx, `UPDATE titles SET poster = CASE WHEN ? != '' THEN ? ELSE poster END,
	rating = CASE WHEN ? > 0 THEN ? ELSE rating END WHERE id = ?`, poster, poster, rating, rating, title)
	return err
}

// Names sets what lists and the search show of a title (a source's best names, its year and votes); an empty field
// keeps the kept one
func (d *DB) Names(ctx context.Context, title int64, ru, en, orig string, year, votes int, updated int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oru, oen, oorig string
	if err := tx.QueryRowContext(ctx, `SELECT ru, en, orig FROM titles WHERE id = ?`, title).Scan(&oru, &oen, &oorig); err != nil {
		return err
	}
	keep := func(n, o string) string {
		if strings.TrimSpace(n) == "" {
			return o
		}
		return strings.TrimSpace(n)
	}
	ru, en, orig = keep(ru, oru), keep(en, oen), keep(orig, oorig)
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET ru = ?, en = ?, orig = ?, year = CASE WHEN ? > 0 THEN ? ELSE year END,
	votes = MAX(votes, ?), updated = MAX(updated, ?) WHERE id = ?`, ru, en, orig, year, year, votes, updated, title); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM titles_fts WHERE rowid = ?`, title); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO titles_fts (rowid, ru, en, orig) VALUES (?,?,?,?)`, title,
		searchText(ru), searchText(en), searchText(orig)); err != nil {
		return err
	}
	return tx.Commit()
}

// shortenUIDs: a database whose titles carry UUIDs (made before the ids were made short) — its titles table made
// again with a short id each (the ids were KinoDB's own alone: nobody outside knew them), the KinoDB ids' table
// with them. One transaction on the step's connection, the foreign keys checked after.
func shortenUIDs(ctx context.Context, conn *sql.Conn) error {
	var ddl string
	if err := conn.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'titles'`).Scan(&ddl); err == sql.ErrNoRows {
		return nil // a new database
	} else if err != nil {
		return err
	}
	if !strings.Contains(ddl, "length(uid) = 36") {
		return nil
	}
	// the tables pointing at titles keep pointing at it by name (not rewritten to the one renamed), unchecked meanwhile
	for _, q := range []string{`PRAGMA foreign_keys = OFF`, `PRAGMA legacy_alter_table = ON`} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return err
		}
	}
	defer conn.ExecContext(ctx, `PRAGMA legacy_alter_table = OFF`)
	defer conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	newTable := strings.Replace(schemaTitles, "IF NOT EXISTS titles", "titles_new", 1)
	if _, err := tx.ExecContext(ctx, newTable); err != nil {
		return err
	}
	cols := `id, kind, ru, en, orig, year, votes, poster, rating, merged_into, missing, deleted, updated`
	rows, err := tx.QueryContext(ctx, `SELECT id FROM titles ORDER BY id`)
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	st, err := tx.PrepareContext(ctx, `INSERT INTO titles_new (`+cols+`, uid) SELECT `+cols+`, ? FROM titles WHERE id = ?`)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err := st.ExecContext(ctx, newUID(), id); err != nil {
			st.Close()
			return err
		}
	}
	st.Close()
	for _, q := range []string{
		`DROP TABLE titles`,
		`ALTER TABLE titles_new RENAME TO titles`,
		`DROP TABLE IF EXISTS uids`,
		schemaUIDs,
		`INSERT INTO uids (uid, title) SELECT uid, id FROM titles`,
	} {
		if _, err := tx.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("%.40s: %w", q, err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	var bad int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&bad); err != nil {
		return err
	}
	if bad > 0 {
		return fmt.Errorf("%d rows point at no title after the ids were made short", bad)
	}
	return nil
}
