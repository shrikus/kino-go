package core

// Compact: a database file shrunk when much of it is empty — pages left free by deleted rows (a purge, a table
// dropped) stay in the file, reused only as it grows again. Rewritten (VACUUM) when over a tenth of it and over 100 MB
// are free, and the disk has room for a copy of it; readers go on meanwhile (WAL), writers wait.

import (
	"context"
	"database/sql"
	"log/slog"
	"path/filepath"
	"time"
)

var (
	compactMinFree int64 = 100 << 20
	compactShare   int64 = 10 // a tenth of the file
)

// Compact: path's database (db) rewritten when it is loose enough; whether it was
func Compact(ctx context.Context, db *sql.DB, path string, log *slog.Logger) (bool, error) {
	var pages, free, size int64
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&pages); err != nil {
		return false, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&free); err != nil {
		return false, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return false, err
	}
	total, loose := pages*size, free*size
	if loose < compactMinFree || loose*compactShare < total {
		return false, nil
	}
	if room := freeSpace(filepath.Dir(path)); room > 0 && room < total*2 {
		if log != nil {
			log.Warn("database not compacted: too little disk for a copy", "db", filepath.Base(path), "free_mb", loose>>20, "disk_mb", room>>20)
		}
		return false, nil
	}
	start := time.Now()
	if _, err := db.ExecContext(ctx, `VACUUM`); err != nil {
		return false, err
	}
	db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if log != nil {
		log.Info("database compacted", "db", filepath.Base(path), "freed_mb", loose>>20, "seconds", int(time.Since(start).Seconds()))
	}
	return true, nil
}
