package core

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

// TestMigrate: steps applied in order, once (a second run makes none again); a failing one rolled back, the ones after
// it waiting; one outside a transaction; two of one number refused; a column added only when missing
func TestMigrate(t *testing.T) {
	ctx := context.Background()
	db, err := OpenDB(filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var ran []int
	step := func(v int, q string) Migration {
		return Migration{Version: v, Name: "step", Up: func(ctx context.Context, x Execer) error {
			ran = append(ran, v)
			_, err := x.ExecContext(ctx, q)
			return err
		}}
	}
	steps := []Migration{
		step(2, `INSERT INTO t (v) VALUES (2)`),
		step(1, `CREATE TABLE t (v INTEGER)`),
		{Version: 3, Name: "a column", Up: func(ctx context.Context, x Execer) error {
			ran = append(ran, 3)
			if err := AddColumn(ctx, x, "t", "w", "TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
			return AddColumn(ctx, x, "t", "w", "TEXT NOT NULL DEFAULT ''") // again: nothing
		}},
		{Version: 4, Name: "outside a transaction", NoTx: true, Up: func(ctx context.Context, x Execer) error {
			ran = append(ran, 4)
			_, err := x.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
			return err
		}},
	}
	if err := Migrate(ctx, db, "m.db", "mod", steps, nil); err != nil {
		t.Fatal(err)
	}
	if fmt.Sprint(ran) != "[1 2 3 4]" {
		t.Fatalf("ran %v, want 1 2 3 4 in order", ran)
	}
	ran = nil
	if err := Migrate(ctx, db, "m.db", "mod", steps, nil); err != nil || len(ran) != 0 {
		t.Fatalf("a second run made %v (%v)", ran, err)
	}
	// a failing step: rolled back (its insert gone), the next waits, the run says which
	more := append(steps,
		Migration{Version: 5, Name: "fails", Up: func(ctx context.Context, x Execer) error {
			x.ExecContext(ctx, `INSERT INTO t (v) VALUES (5)`)
			return errors.New("boom")
		}},
		step(6, `INSERT INTO t (v) VALUES (6)`))
	err = Migrate(ctx, db, "m.db", "mod", more, nil)
	if err == nil || !strings.Contains(err.Error(), "migration 5") {
		t.Fatalf("a failing step: %v", err)
	}
	var n5, n6 int
	db.QueryRow(`SELECT COUNT(*) FROM t WHERE v = 5`).Scan(&n5)
	db.QueryRow(`SELECT COUNT(*) FROM t WHERE v = 6`).Scan(&n6)
	if n5 != 0 || n6 != 0 {
		t.Fatalf("after the failure: %d rows of 5, %d of 6", n5, n6)
	}
	if err := Migrate(ctx, db, "m.db", "mod", []Migration{step(7, `SELECT 1`), step(7, `SELECT 1`)}, nil); err == nil {
		t.Fatal("two steps of one number taken")
	}
	if rows := Migrations(ctx); len(rows) != 4 || rows[0].Version != 1 || rows[3].Name != "outside a transaction" {
		t.Fatalf("the journal: %+v", rows)
	}
}
