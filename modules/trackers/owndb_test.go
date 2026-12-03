package trackers

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"kino-go/core"
)

// TestMoveOut: a kino.db with the index and the release pages' details in it (as before) — moved into trackers.db
// once: the rows with their rowids, the search working there, kino.db left with the users' own; a move cut off half
// way made again
func TestMoveOut(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	main, err := core.OpenDB(filepath.Join(dir, "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	// the old layout: everything in kino.db, a user's data beside it
	old, err := openIndex(main)
	if err != nil {
		t.Fatal(err)
	}
	ok := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	ok(old.Upsert(ctx, "rutor", []Release{{Ref: "1", Title: "Дюна / Dune (2021) 2160p"}, {Ref: "2", Title: "Матрица / The Matrix (1999)"}}))
	ok(old.Upsert(ctx, "kinozal", []Release{{Ref: "9", Title: "Чужой / Alien (1979)"}}))
	// the release pages' details an older kino.db held (the old KinoDB): dropped with the move, not moved
	_, err = main.Exec(`CREATE TABLE kinodb_details (tracker TEXT, ref TEXT, data TEXT); INSERT INTO kinodb_details VALUES ('rutor', '1', '{}');
CREATE VIRTUAL TABLE kinodb_fts USING fts5(search)`)
	ok(err)
	users := core.NewStore(main, dir, "core.auth")
	ok(users.SetKV(ctx, "user/anna", []byte(`{"name":"anna"}`)))
	var rowid int64
	ok(main.QueryRow(`SELECT rowid FROM trackers_releases WHERE tracker = 'kinozal' AND ref = '9'`).Scan(&rowid))

	// a move cut off before: a half-made trackers.db lies there, kino.db still has it all
	ok(os.WriteFile(filepath.Join(dir, "trackers.db"), []byte("half"), 0o644))

	own, err := openOwnDB(ctx, main, dir, log)
	ok(err)
	defer own.Close()
	x, err := openIndex(own)
	ok(err)
	if n := x.Count(ctx, "rutor"); n != 2 {
		t.Fatalf("rutor: %d releases moved", n)
	}
	got, err := x.Search(ctx, "rutor", "дюна", 5)
	ok(err)
	if len(got) != 1 || got[0].Ref != "1" {
		t.Fatalf("search in trackers.db: %+v", got)
	}
	var moved int64
	ok(own.QueryRow(`SELECT rowid FROM trackers_releases WHERE tracker = 'kinozal' AND ref = '9'`).Scan(&moved))
	if moved != rowid {
		t.Fatalf("rowid %d became %d (the sync's cursors)", rowid, moved)
	}
	if has, _ := hasTable(ctx, own, "main", "kinodb_details"); has {
		t.Fatal("the release pages' details moved into trackers.db")
	}
	for _, table := range []string{"trackers_releases", "trackers_releases_fts", "kinodb_details", "kinodb_fts"} {
		if has, _ := hasTable(ctx, main, "main", table); has {
			t.Fatalf("%s still in kino.db", table)
		}
	}
	if b, found, _ := users.KV(ctx, "user/anna"); !found || string(b) != `{"name":"anna"}` {
		t.Fatal("a user's data touched")
	}
	// the next start: nothing to move, the moved rows stay
	own.Close()
	own2, err := openOwnDB(ctx, main, dir, log)
	ok(err)
	defer own2.Close()
	x2, _ := openIndex(own2)
	if n := x2.Count(ctx, "kinozal"); n != 1 {
		t.Fatalf("after a restart: %d", n)
	}
}
