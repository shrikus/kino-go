package cache

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newTestCache(t *testing.T) *Cache {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "t.db")+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c, err := New(db, filepath.Join(dir, "cache"), Config{MemoryMB: 1, DiskMB: 1}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// age rewrites when key was stored, in both tiers.
func age(c *Cache, ns, key string, d time.Duration) {
	at := time.Now().Add(-d)
	if e := c.mem.get(memKey(ns, key)); e != nil {
		e.stored = at
	}
	c.db.Exec(`UPDATE cache SET stored=? WHERE ns=? AND key=?`, at.Unix(), ns, key)
}

func counter(val string, err error) (FetchFunc, *atomic.Int32) {
	var n atomic.Int32
	return func(ctx context.Context) ([]byte, error) {
		n.Add(1)
		if err != nil {
			return nil, err
		}
		return []byte(val), nil
	}, &n
}

func TestFreshHit(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Hour}
	f, calls := counter("v1", nil)
	for i := 0; i < 3; i++ {
		v, m, err := n.Get(context.Background(), "k", p, f)
		if err != nil || string(v) != "v1" {
			t.Fatalf("got %q %v", v, err)
		}
		if i > 0 && !m.Hit {
			t.Fatal("expected a hit")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fetches = %d, want 1", calls.Load())
	}
}

func TestStaleWhileRevalidate(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Minute, Stale: time.Hour}
	f1, _ := counter("old", nil)
	n.Get(context.Background(), "k", p, f1)
	age(c, "t", "k", 2*time.Minute)

	f2, calls := counter("new", nil)
	v, m, err := n.Get(context.Background(), "k", p, f2)
	if err != nil || string(v) != "old" || !m.Stale {
		t.Fatalf("stale read: %q %+v %v", v, m, err)
	}
	waitFor(t, func() bool { v, _, _ := n.Peek("k", p); return string(v) == "new" })
	if calls.Load() != 1 {
		t.Fatalf("background fetches = %d", calls.Load())
	}
}

func TestFallbackOnError(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Minute, Keep: 24 * time.Hour}
	f1, _ := counter("old", nil)
	n.Get(context.Background(), "k", p, f1)
	age(c, "t", "k", time.Hour)

	f2, _ := counter("", errors.New("tracker down"))
	v, m, err := n.Get(context.Background(), "k", p, f2)
	if err != nil || string(v) != "old" || !m.Fallback {
		t.Fatalf("fallback: %q %+v %v", v, m, err)
	}
}

func TestExpiredBeyondKeep(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Minute, Keep: time.Hour}
	f1, _ := counter("old", nil)
	n.Get(context.Background(), "k", p, f1)
	// expires is fixed at store time: push it into the past
	c.mem.remove(memKey("t", "k"))
	c.db.Exec(`UPDATE cache SET expires=? WHERE ns='t'`, time.Now().Add(-time.Second).Unix())
	f2, _ := counter("", errors.New("down"))
	if _, _, err := n.Get(context.Background(), "k", p, f2); err == nil {
		t.Fatal("expected an error past Keep")
	}
}

func TestNegative(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Minute, Negative: time.Hour}
	f, calls := counter("", errors.New("down"))
	for i := 0; i < 3; i++ {
		if _, _, err := n.Get(context.Background(), "k", p, f); err == nil {
			t.Fatal("expected an error")
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("fetches = %d, want 1 (negative cache)", calls.Load())
	}
}

func TestSingleflight(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Minute}
	var calls atomic.Int32
	release := make(chan struct{})
	f := func(ctx context.Context) ([]byte, error) {
		calls.Add(1)
		<-release
		return []byte("v"), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if v, _, err := n.Get(context.Background(), "k", p, f); err != nil || string(v) != "v" {
				t.Errorf("got %q %v", v, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(release)
	wg.Wait()
	if calls.Load() != 1 {
		t.Fatalf("fetches = %d, want 1", calls.Load())
	}
}

// A caller that gives up gets the old value; the fetch still completes and fills the cache.
func TestDeadlineFallbackAndDetachedFetch(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("t")
	p := Policy{Fresh: time.Minute, Keep: time.Hour}
	f1, _ := counter("old", nil)
	n.Get(context.Background(), "k", p, f1)
	age(c, "t", "k", 30*time.Minute)

	slow := func(ctx context.Context) ([]byte, error) {
		time.Sleep(200 * time.Millisecond)
		return []byte("new"), nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	v, m, err := n.Get(ctx, "k", p, slow)
	if err != nil || string(v) != "old" || !m.Fallback {
		t.Fatalf("deadline: %q %+v %v", v, m, err)
	}
	waitFor(t, func() bool { v, _, _ := n.Peek("k", p); return string(v) == "new" })
}

func TestPersistentAndFile(t *testing.T) {
	c := newTestCache(t)
	n := c.Namespace("files/x")
	p := Policy{Fresh: time.Hour, File: true}
	f, _ := counter("d8:announce", nil)
	n.Get(context.Background(), "42", p, f)
	c.mem.remove(memKey("files/x", "42")) // as after a restart
	g, calls := counter("other", nil)
	v, m, err := n.Get(context.Background(), "42", p, g)
	if err != nil || string(v) != "d8:announce" || !m.Hit || calls.Load() != 0 {
		t.Fatalf("persistent read: %q %+v %v calls=%d", v, m, err, calls.Load())
	}
}

func TestSweepQuota(t *testing.T) {
	c := newTestCache(t) // 1 MB quota
	n := c.Namespace("t")
	p := Policy{Fresh: time.Hour, File: true}
	big := make([]byte, 300<<10)
	for i, k := range []string{"a", "b", "c", "d", "e"} {
		n.Put(k, big, p)
		c.db.Exec(`UPDATE cache SET accessed=? WHERE key=?`, int64(1000+i), k)
	}
	if err := c.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	var total int64
	c.db.QueryRow(`SELECT SUM(size) FROM cache`).Scan(&total)
	if total > c.diskMax {
		t.Fatalf("total %d over quota %d", total, c.diskMax)
	}
	if _, _, ok := n.Peek("e", p); !ok {
		t.Fatal("the most recently accessed entry was evicted")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not reached")
}

// TestSweepDangling: the row of a file no longer there goes at the sweep; one whose file is there stays
func TestSweepDangling(t *testing.T) {
	c := newTestCache(t)
	ns := c.Namespace("img")
	p := Policy{Fresh: time.Hour, File: true}
	for _, k := range []string{"kept.jpg", "gone.jpg"} {
		if _, _, err := ns.Get(context.Background(), k, p, func(context.Context) ([]byte, error) { return []byte(k), nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(c.path("img", "gone.jpg")); err != nil {
		t.Fatal(err)
	}
	if err := c.Sweep(context.Background()); err != nil {
		t.Fatal(err)
	}
	count := func(key string) int {
		var n int
		c.db.QueryRow(`SELECT COUNT(*) FROM cache WHERE ns = 'img' AND key = ?`, key).Scan(&n)
		return n
	}
	if count("gone.jpg") != 0 || count("kept.jpg") != 1 {
		t.Fatalf("after the sweep: gone %d, kept %d", count("gone.jpg"), count("kept.jpg"))
	}
}

func TestDrop(t *testing.T) {
	c := newTestCache(t)
	n, keep := c.Namespace("mod/gone"), c.Namespace("mod/kept")
	p := Policy{Fresh: time.Hour, Keep: 24 * time.Hour, File: true}
	if err := n.Put("a", []byte("x"), p); err != nil {
		t.Fatal(err)
	}
	keep.Put("b", []byte("y"), p)
	if err := n.Drop(); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := n.Peek("a", p); ok {
		t.Fatal("a dropped entry still there")
	}
	if _, err := os.Stat(filepath.Join(c.dir, "mod_gone")); !os.IsNotExist(err) {
		t.Fatal("its folder stayed")
	}
	if _, _, ok := keep.Peek("b", p); !ok {
		t.Fatal("another namespace lost")
	}
}
