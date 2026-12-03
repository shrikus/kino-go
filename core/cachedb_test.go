package core

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"kino-go/core/cache"
)

// TestCacheMove: a kino.db holding the cache's table (as before) — moved into cache/cache.db once: its rows (a file's
// too: the picture still served from its file), kino.db without it, a half-made cache.db from a move cut off thrown
// away; then a user's own entries found by their suffix
func TestCacheMove(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	main, err := OpenDB(filepath.Join(dir, "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer main.Close()
	cdir := filepath.Join(dir, "cache")
	// the old layout: the cache's table in kino.db, its files in the folder
	old, err := cache.New(main, cdir, cache.Config{}, log)
	if err != nil {
		t.Fatal(err)
	}
	fetches := 0
	get := func(c *cache.Cache, ns, key string, file bool) string {
		b, _, err := c.Namespace(ns).Get(ctx, key, cache.Policy{Fresh: time.Hour, File: file}, func(context.Context) ([]byte, error) {
			fetches++
			return []byte("fetched " + key), nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	get(old, "tmdb/img", "poster.jpg", true)
	get(old, "trackers/search", "дюна|@anna", false)
	get(old, "trackers/search", "дюна|@boris", false)
	if fetches != 3 {
		t.Fatalf("%d fetches", fetches)
	}
	os.MkdirAll(cdir, 0o755)
	if err := os.WriteFile(filepath.Join(cdir, "cache.db"), []byte("half"), 0o644); err != nil {
		t.Fatal(err)
	}

	c, cdb, err := openCache(ctx, main, cdir, cache.Config{}, log)
	if err != nil {
		t.Fatal(err)
	}
	defer cdb.Close()
	if has, _ := tableIn(ctx, main, "main", "cache"); has {
		t.Fatal("the cache's table still in kino.db")
	}
	// served from the moved rows (and the picture from its file), nothing fetched again
	if got := get(c, "tmdb/img", "poster.jpg", true); got != "fetched poster.jpg" || fetches != 3 {
		t.Fatalf("the picture: %q, %d fetches", got, fetches)
	}
	if get(c, "trackers/search", "дюна|@anna", false) == "" || fetches != 3 {
		t.Fatalf("a row fetched again: %d", fetches)
	}
	keys := c.Namespace("trackers/search").KeysEnding("|@anna")
	if len(keys) != 1 || keys[0] != "дюна|@anna" {
		t.Fatalf("KeysEnding: %v", keys)
	}
}
