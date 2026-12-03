package trackers

// The trackers' own database: the index of releases — over a
// million rows, most of the server's data, and all of it can be had again (the master database). It
// lives in a file of its own, trackers.db in the module's folder, apart from kino.db: the users, their settings,
// bookmarks and history stay a small file, backed up in a moment.
//
// A server whose kino.db still holds them moves them once, at the start: the rows copied into trackers.db (its search
// filled as they come), counted, and only then dropped from kino.db and the file compacted. Cut off half way, kino.db
// still has them all: the half-made trackers.db is thrown away and the move made again at the next start. Nothing of
// the users' is touched.

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"kino-go/core"
)

// ownTables: what moves (a table, with its search index's virtual table: their triggers and indexes go with them)
var ownTables = []struct{ table, fts string }{
	{"trackers_releases", "trackers_releases_fts"},
}

// goneTables: what an older kino.db may hold that is read no more (the release pages' details, the old KinoDB):
// dropped from it with the move, not moved
var goneTables = []string{"kinodb_details", "kinodb_fts"}

// openOwnDB opens the trackers' database (dir/trackers.db), moving the tables out of main (kino.db) when they are
// still there
func openOwnDB(ctx context.Context, main *sql.DB, dir string, log *slog.Logger) (*sql.DB, error) {
	path := filepath.Join(dir, "trackers.db")
	move, err := hasTable(ctx, main, "main", ownTables[0].table)
	if err != nil {
		return nil, err
	}
	if move {
		// a move cut off before: kino.db still has it all, the half-made file goes
		for _, f := range []string{path, path + "-wal", path + "-shm"} {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
		}
	}
	db, err := core.OpenDB(path)
	if err != nil {
		return nil, err
	}
	if err := core.Migrate(ctx, db, "trackers.db", "trackers", ownMigrations, log); err != nil {
		db.Close()
		return nil, err
	}
	// the index's table, empty, as the index makes it (its columns added later too: a copy of the base schema alone
	// left them out, and their values with them)
	if _, err := openIndex(db); err != nil {
		db.Close()
		return nil, err
	}
	if move {
		if err := moveOut(ctx, main, path, log); err != nil {
			db.Close()
			return nil, fmt.Errorf("moving the index out of kino.db: %w", err)
		}
	}
	// the WAL a move or a rebuilt search index left as big as the database: written in and cut
	db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return db, nil
}

func hasTable(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, schema, name string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+schema+`.sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

// moveOut: the tables copied from kino.db into trackers.db (path), counted, dropped from kino.db; kino.db compacted
func moveOut(ctx context.Context, main *sql.DB, path string, log *slog.Logger) error {
	start := time.Now()
	conn, err := main.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS own`, path); err != nil {
		return err
	}
	defer conn.ExecContext(context.Background(), `DETACH DATABASE own`)

	for _, t := range ownTables {
		ok, err := hasTable(ctx, conn, "main", t.table)
		if err != nil {
			return err
		}
		if !ok {
			continue
		}
		cols, err := sharedColumns(ctx, conn, t.table)
		if err != nil {
			return err
		}
		log.Info("moving out of kino.db", "table", t.table)
		list := strings.Join(cols, ", ")
		// the rowid kept: the sync's cursors (updated, rowid) on the other servers stay right
		if _, err := conn.ExecContext(ctx, `INSERT INTO own.`+t.table+` (rowid, `+list+`) SELECT rowid, `+list+` FROM main.`+t.table); err != nil {
			return err
		}
		var a, b int
		if err := conn.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM main.`+t.table+`), (SELECT COUNT(*) FROM own.`+t.table+`)`).Scan(&a, &b); err != nil {
			return err
		}
		if a != b {
			return fmt.Errorf("%s: %d rows in kino.db, %d moved", t.table, a, b)
		}
	}
	if _, err := conn.ExecContext(ctx, `DETACH DATABASE own`); err != nil {
		return err
	}
	// all there: out of kino.db (a table's triggers and indexes go with it; then its search's virtual table)
	for _, t := range ownTables {
		for _, q := range []string{`DROP TABLE IF EXISTS main.` + t.table, `DROP TABLE IF EXISTS main.` + t.fts} {
			if _, err := conn.ExecContext(ctx, q); err != nil {
				return err
			}
		}
	}
	for _, t := range goneTables {
		if _, err := conn.ExecContext(ctx, `DROP TABLE IF EXISTS main.`+t); err != nil {
			return err
		}
	}
	if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
		log.Warn("kino.db not compacted (it will be smaller after a VACUUM)", "err", err)
	}
	log.Info("the index moved out of kino.db", "to", path, "seconds", int(time.Since(start).Seconds()))
	return nil
}

// sharedColumns: the columns a table has in both databases (an older kino.db may lack a newer one)
func sharedColumns(ctx context.Context, conn *sql.Conn, table string) ([]string, error) {
	cols := func(schema string) (map[string]bool, []string, error) {
		rows, err := conn.QueryContext(ctx, `SELECT name FROM pragma_table_info(?, ?)`, table, schema)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		set := map[string]bool{}
		var order []string
		for rows.Next() {
			var n string
			if err := rows.Scan(&n); err != nil {
				return nil, nil, err
			}
			set[n] = true
			order = append(order, n)
		}
		return set, order, rows.Err()
	}
	own, _, err := cols("own")
	if err != nil {
		return nil, err
	}
	_, mainOrder, err := cols("main")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, c := range mainOrder {
		if own[c] {
			out = append(out, `"`+c+`"`)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: no columns in common", table)
	}
	return out, nil
}

// ownMigrations: trackers.db, step by step (core/migrate.go: never renumbered or edited once released — a change is a
// new step; each changes nothing when its change is there, for a database made before the steps were noted). The
// index's and KinoDB's own opening (openIndex, openKinoDB) still make their tables when missing and put right what
// they find (a search index out of step with its rows).
var ownMigrations = []core.Migration{
	{Version: 1, Name: "the index of releases and its search", Up: func(ctx context.Context, q core.Execer) error {
		_, err := q.ExecContext(ctx, indexSchema)
		return err
	}},
	// 2 and 3 made the release pages' details (the old KinoDB), read no more: empty now, 4 drops what they made
	{Version: 2, Name: "the release pages' details", Up: func(ctx context.Context, q core.Execer) error { return nil }},
	{Version: 3, Name: "the details' search text and origin, their search index", Up: func(ctx context.Context, q core.Execer) error { return nil }},
	{Version: 4, Name: "the release pages' details dropped (the old KinoDB: KinoDB's catalog has it all)", Up: func(ctx context.Context, q core.Execer) error {
		for _, stmt := range []string{
			`DROP TRIGGER IF EXISTS kinodb_ai`, `DROP TRIGGER IF EXISTS kinodb_ad`, `DROP TRIGGER IF EXISTS kinodb_au`,
			`DROP TABLE IF EXISTS kinodb_fts`, `DROP TABLE IF EXISTS kinodb_details`,
			`DROP INDEX IF EXISTS trackers_releases_walk`, // the details walk's: releases by tracker and date
		} {
			if _, err := q.ExecContext(ctx, stmt); err != nil {
				return err
			}
		}
		return nil
	}},
}
