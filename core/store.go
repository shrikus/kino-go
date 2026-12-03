package core

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

// OpenDB opens (creating) the SQLite database with the core tables.
func OpenDB(path string) (*sql.DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", "file:"+path+
		"?_pragma=journal_mode(WAL)&_pragma=busy_timeout(10000)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"+
		// the WAL cut back to 64 MB at each checkpoint: a big write (a move, an index rebuilt) left it at its size
		// for good, a file as big as the database beside it
		"&_pragma=journal_size_limit(67108864)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(8)
	_, err = db.Exec(`
CREATE TABLE IF NOT EXISTS kv (
	ns      TEXT    NOT NULL,
	key     TEXT    NOT NULL,
	value   BLOB,
	updated INTEGER NOT NULL,
	PRIMARY KEY (ns, key)
) WITHOUT ROWID;`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// Store is a module's share of persistent state: the common SQLite database (module tables are named
// "<id>_*"), a key-value namespace and a directory for files (not made beforehand: a module writing there makes it).
type Store struct {
	DB  *sql.DB
	Dir string
	ns  string
}

// KV returns a value from the module's key-value namespace; ok is false when absent.
func (s *Store) KV(ctx context.Context, key string) (value []byte, ok bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT value FROM kv WHERE ns=? AND key=?`, s.ns, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	return value, err == nil, err
}

func (s *Store) SetKV(ctx context.Context, key string, value []byte) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO kv (ns, key, value, updated) VALUES (?,?,?,?)
ON CONFLICT(ns, key) DO UPDATE SET value=excluded.value, updated=excluded.updated`, s.ns, key, value, time.Now().Unix())
	return err
}

func (s *Store) DeleteKV(ctx context.Context, key string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM kv WHERE ns=? AND key=?`, s.ns, key)
	return err
}

// KVPrefix returns the keys under prefix with their values.
func (s *Store) KVPrefix(ctx context.Context, prefix string) (map[string][]byte, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT key, value FROM kv WHERE ns=? AND key >= ? AND key < ?`, s.ns, prefix, prefix+"￿")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]byte{}
	for rows.Next() {
		var k string
		var v []byte
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, rows.Err()
}

// DeletePrefix removes the keys under prefix.
func (s *Store) DeletePrefix(ctx context.Context, prefix string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM kv WHERE ns=? AND key >= ? AND key < ?`, s.ns, prefix, prefix+"￿")
	return err
}

// NewStore makes a store for namespace ns (used by tests; modules get theirs from the Host).
func NewStore(db *sql.DB, dir, ns string) *Store { return &Store{DB: db, Dir: dir, ns: ns} }
