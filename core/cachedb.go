package core

// The cache's own database: <data>/cache/cache.db, beside the cache's files (pictures, .torrent) — the whole cache in
// one folder, apart from kino.db (the users' data, small, backed up), and nothing lost when the folder is deleted but
// what is fetched again.
//
// A kino.db that still holds the cache's table has it moved once, at the start: its rows are copied (they say which
// files in the folder are the cache's — dropped, the files would be orphans), counted, and only then dropped from
// kino.db, which is compacted. Cut off half way, kino.db still has them: the half-made cache.db goes, the move is
// made again.

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"kino-go/core/cache"
)

// openCache opens the cache in its own database (dir/cache.db), moving its table out of main when it is still there
func openCache(ctx context.Context, main *sql.DB, dir string, cfg cache.Config, log *slog.Logger) (*cache.Cache, *sql.DB, error) {
	path := filepath.Join(dir, "cache.db")
	move, err := tableIn(ctx, main, "main", "cache")
	if err != nil {
		return nil, nil, err
	}
	if move {
		for _, f := range []string{path, path + "-wal", path + "-shm"} {
			if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
				return nil, nil, err
			}
		}
	}
	db, err := OpenDB(path)
	if err != nil {
		return nil, nil, err
	}
	c, err := cache.New(db, dir, cfg, log) // its table, empty
	if err != nil {
		db.Close()
		return nil, nil, err
	}
	if move {
		if err := moveCache(ctx, main, path, log); err != nil {
			db.Close()
			return nil, nil, fmt.Errorf("moving the cache out of kino.db: %w", err)
		}
		main.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	}
	return c, db, nil
}

func tableIn(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, schema, name string) (bool, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+schema+`.sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

func moveCache(ctx context.Context, main *sql.DB, path string, log *slog.Logger) error {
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
	cols := `ns, key, stored, expires, accessed, size, file, data`
	if _, err := conn.ExecContext(ctx, `INSERT INTO own.cache (`+cols+`) SELECT `+cols+` FROM main.cache`); err != nil {
		return err
	}
	var a, b int
	if err := conn.QueryRowContext(ctx, `SELECT (SELECT COUNT(*) FROM main.cache), (SELECT COUNT(*) FROM own.cache)`).Scan(&a, &b); err != nil {
		return err
	}
	if a != b {
		return fmt.Errorf("%d rows in kino.db, %d moved", a, b)
	}
	if _, err := conn.ExecContext(ctx, `DETACH DATABASE own`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `DROP TABLE main.cache`); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `VACUUM`); err != nil {
		log.Warn("kino.db not compacted", "err", err)
	}
	log.Info("the cache moved out of kino.db", "to", path, "rows", b, "seconds", int(time.Since(start).Seconds()))
	return nil
}
