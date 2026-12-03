package core

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompact(t *testing.T) {
	defer func(a, b int64) { compactMinFree, compactShare = a, b }(compactMinFree, compactShare)
	compactMinFree = 1 << 10
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "x.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`CREATE TABLE a (v TEXT)`)
	for i := 0; i < 200; i++ {
		db.Exec(`INSERT INTO a VALUES (?)`, strings.Repeat("x", 4000))
	}
	if done, err := Compact(ctx, db, path, nil); err != nil || done {
		t.Fatalf("a full file compacted: %v %v", done, err)
	}
	db.Exec(`DELETE FROM a`)
	if done, err := Compact(ctx, db, path, nil); err != nil || !done {
		t.Fatalf("an empty one not: %v %v", done, err)
	}
	var free int
	db.QueryRow(`PRAGMA freelist_count`).Scan(&free)
	if free != 0 {
		t.Fatalf("still %d free pages", free)
	}
}
