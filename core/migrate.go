package core

// Migrations: a database's changes in order, each made once. A module lists its steps by number — never renumbered,
// never edited once released: a change is a new step — and Migrate applies those not applied yet, in order, each in a
// transaction of its own (a step that needs a PRAGMA outside one says so: NoTx), noting it in the database's own
// table «migrations» (module, version, name, when). A step fails: it is rolled back, the ones after it wait, the
// error said — the server does not run that module on a half-changed database.
//
// A database changed before its steps were noted (made by an older KinoGo) is no different: each step is written to
// change nothing when its change is there already (a column added only when missing, a table made IF NOT EXISTS), so
// at its first run it is only noted.
//
//	GET /api/migrations   (admin) what each database has applied: [{"db", "module", "version", "name", "at"}]

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"sort"
	"sync"
	"time"
)

// Migration: one step of a module's database
type Migration struct {
	Version int
	Name    string // what it does, in a few words (English)
	Up      func(ctx context.Context, q Execer) error
	NoTx    bool // made outside a transaction (on one connection: a PRAGMA such as foreign_keys works only there)
}

// Execer: what a step runs its statements on (a transaction, or one connection)
type Execer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

const migrationsTable = `CREATE TABLE IF NOT EXISTS migrations (
	module  TEXT    NOT NULL,
	version INTEGER NOT NULL,
	name    TEXT    NOT NULL,
	at      INTEGER NOT NULL,
	PRIMARY KEY (module, version)
) WITHOUT ROWID`

// applied: the databases opened with Migrate, for /api/migrations (the db's name -> it)
var (
	appliedMu sync.Mutex
	appliedDB = map[string]*sql.DB{}
)

// Migrate applies the module's steps a database (named for Status: "kino.db", "trackers.db") has not made yet
func Migrate(ctx context.Context, db *sql.DB, dbName, module string, steps []Migration, log *slog.Logger) error {
	if _, err := db.ExecContext(ctx, migrationsTable); err != nil {
		return err
	}
	appliedMu.Lock()
	appliedDB[dbName] = db
	appliedMu.Unlock()
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].Version < steps[j].Version })
	for i := 1; i < len(steps); i++ { // checked before any is applied
		if steps[i].Version == steps[i-1].Version {
			return fmt.Errorf("%s: two migrations numbered %d", module, steps[i].Version)
		}
	}
	done := map[int]bool{}
	rows, err := db.QueryContext(ctx, `SELECT version FROM migrations WHERE module = ?`, module)
	if err != nil {
		return err
	}
	for rows.Next() {
		var v int
		if rows.Scan(&v) == nil {
			done[v] = true
		}
	}
	rows.Close()
	for _, s := range steps {
		if done[s.Version] {
			continue
		}
		start := time.Now()
		if err := runStep(ctx, db, module, s); err != nil {
			return fmt.Errorf("%s migration %d (%s): %w", module, s.Version, s.Name, err)
		}
		if log != nil {
			log.Info("migration applied", "db", dbName, "module", module, "version", s.Version, "name", s.Name,
				"ms", time.Since(start).Milliseconds())
		}
	}
	return nil
}

func runStep(ctx context.Context, db *sql.DB, module string, s Migration) error {
	note := func(q Execer) error {
		_, err := q.ExecContext(ctx, `INSERT INTO migrations (module, version, name, at) VALUES (?, ?, ?, ?)`,
			module, s.Version, s.Name, time.Now().Unix())
		return err
	}
	if s.NoTx {
		conn, err := db.Conn(ctx)
		if err != nil {
			return err
		}
		defer conn.Close()
		if err := s.Up(ctx, conn); err != nil {
			return err
		}
		return note(conn)
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := s.Up(ctx, tx); err != nil {
		return err
	}
	if err := note(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// AddColumn: a step's helper — a column added to a table unless it has one of that name already
func AddColumn(ctx context.Context, q Execer, table, column, def string) error {
	var n int
	if err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`, table, column).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	_, err := q.ExecContext(ctx, `ALTER TABLE `+table+` ADD COLUMN `+column+` `+def)
	return err
}

// MigrationRow: a step a database has made
type MigrationRow struct {
	DB      string `json:"db"`
	Module  string `json:"module"`
	Version int    `json:"version"`
	Name    string `json:"name"`
	At      int64  `json:"at"`
}

// Migrations: every step the databases opened with Migrate have made, by database, module and number
func Migrations(ctx context.Context) []MigrationRow {
	appliedMu.Lock()
	dbs := make(map[string]*sql.DB, len(appliedDB))
	for k, v := range appliedDB {
		dbs[k] = v
	}
	appliedMu.Unlock()
	var out []MigrationRow
	for name, db := range dbs {
		rows, err := db.QueryContext(ctx, `SELECT module, version, name, at FROM migrations ORDER BY module, version`)
		if err != nil {
			continue
		}
		for rows.Next() {
			r := MigrationRow{DB: name}
			if rows.Scan(&r.Module, &r.Version, &r.Name, &r.At) == nil {
				out = append(out, r)
			}
		}
		rows.Close()
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DB != out[j].DB {
			return out[i].DB < out[j].DB
		}
		if out[i].Module != out[j].Module {
			return out[i].Module < out[j].Module
		}
		return out[i].Version < out[j].Version
	})
	return out
}

func (a *App) migrationRoutes() {
	a.mux.HandleFunc("GET /api/migrations", func(w http.ResponseWriter, r *http.Request) {
		if v, ok := ViewerOf(r.Context()); !ok || !v.Admin {
			WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
			return
		}
		out := Migrations(r.Context())
		if out == nil {
			out = []MigrationRow{}
		}
		WriteJSON(w, 200, out)
	})
}
