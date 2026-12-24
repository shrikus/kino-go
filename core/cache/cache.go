// Package cache is the core caching service shared by all modules.
//
// Two tiers: an in-memory LRU bounded by bytes, and a persistent tier — SQLite rows for small values,
// files under <data>/cache/ for large ones (.torrent, images). Every lookup takes a Policy:
//
//	age < Fresh                 served as is
//	age < Fresh+Stale           served at once, refreshed in the background (stale-while-revalidate)
//	older                       fetched synchronously; if the fetch fails or the caller's deadline
//	                            passes first, the old value is served while age < Keep (fallback)
//
// Concurrent lookups of the same key share one fetch (singleflight). The fetch runs detached from the
// caller with its own timeout, so a caller that gives up early still leaves the result in the cache.
// Fetch errors with nothing to fall back to are remembered for Negative, so a dead upstream is not hammered.
package cache

import (
	"context"
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Config struct {
	MemoryMB int `json:"memory_mb"` // in-memory tier, default 64
	DiskMB   int `json:"disk_mb"`   // persistent tier (SQLite + files), default 4096
}

type Policy struct {
	Fresh    time.Duration
	Stale    time.Duration // after Fresh: serve and refresh in the background
	Keep     time.Duration // total lifetime: fallback when the upstream fails; at least Fresh+Stale
	Negative time.Duration // remember a failed fetch (with nothing to serve) for this long
	// NegativeOf, when set, says it by the error (a missing picture for long, a source out of breath shortly); 0 — Negative
	NegativeOf func(error) time.Duration
	Timeout    time.Duration // fetch timeout, default 30s
	File       bool          // store as a file instead of a SQLite row (large blobs)
	Memory     bool          // memory tier only, not persisted
}

func (p Policy) keep() time.Duration {
	if p.Keep < p.Fresh+p.Stale {
		return p.Fresh + p.Stale
	}
	return p.Keep
}

// Meta describes how a value was served.
type Meta struct {
	Stored   time.Time // when the value was fetched
	Hit      bool      // served from the cache
	Stale    bool      // older than Fresh (a background refresh was started)
	Fallback bool      // the fetch failed or timed out; an old value was served
}

type FetchFunc func(ctx context.Context) ([]byte, error)

type Cache struct {
	db      *sql.DB
	dir     string
	log     *slog.Logger
	mem     *lru
	diskMax int64

	mu     sync.Mutex
	flight map[string]*call
	neg    map[string]negative
	stats  map[string]*Stats
}

type Stats struct {
	Hits, Stale, Fallback, Misses, Fetches, Errors atomic.Int64
}

type call struct {
	done chan struct{}
	data []byte
	at   time.Time
	err  error
}

type negative struct {
	err   error
	until time.Time
}

type entry struct {
	data    []byte
	stored  time.Time
	expires time.Time
	touched time.Time // last access written to the persistent tier
}

func New(db *sql.DB, dir string, cfg Config, log *slog.Logger) (*Cache, error) {
	if cfg.MemoryMB <= 0 {
		cfg.MemoryMB = 64
	}
	if cfg.DiskMB <= 0 {
		cfg.DiskMB = 4096
	}
	_, err := db.Exec(`
CREATE TABLE IF NOT EXISTS cache (
	ns       TEXT    NOT NULL,
	key      TEXT    NOT NULL,
	stored   INTEGER NOT NULL,
	expires  INTEGER NOT NULL,
	accessed INTEGER NOT NULL,
	size     INTEGER NOT NULL,
	file     INTEGER NOT NULL,
	data     BLOB,
	PRIMARY KEY (ns, key)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS cache_expires ON cache(expires);
CREATE INDEX IF NOT EXISTS cache_accessed ON cache(accessed);`)
	if err != nil {
		return nil, fmt.Errorf("cache schema: %w", err)
	}
	return &Cache{
		db:      db,
		dir:     dir,
		log:     log,
		mem:     newLRU(int64(cfg.MemoryMB) << 20),
		diskMax: int64(cfg.DiskMB) << 20,
		flight:  map[string]*call{},
		neg:     map[string]negative{},
		stats:   map[string]*Stats{},
	}, nil
}

// Namespace returns a view of the cache whose keys don't collide with other namespaces (one per module or purpose).
func (c *Cache) Namespace(ns string) *Namespace {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.stats[ns] == nil {
		c.stats[ns] = &Stats{}
	}
	return &Namespace{c: c, ns: ns, st: c.stats[ns]}
}

type Namespace struct {
	c  *Cache
	ns string
	st *Stats
}

func (n *Namespace) Name() string { return n.ns }

// Get returns the cached value for key, fetching it according to the policy.
func (n *Namespace) Get(ctx context.Context, key string, p Policy, fetch FetchFunc) ([]byte, Meta, error) {
	c := n.c
	now := time.Now()
	e := c.lookup(n.ns, key, p)
	if e != nil {
		age := now.Sub(e.stored)
		if age < p.Fresh {
			n.st.Hits.Add(1)
			return e.data, Meta{Stored: e.stored, Hit: true}, nil
		}
		if age < p.Fresh+p.Stale {
			n.st.Stale.Add(1)
			c.start(n, key, p, fetch)
			return e.data, Meta{Stored: e.stored, Hit: true, Stale: true}, nil
		}
	}
	if e == nil {
		if err := c.negative(n.ns, key); err != nil {
			n.st.Errors.Add(1)
			return nil, Meta{}, err
		}
	}
	n.st.Misses.Add(1)
	cl := c.start(n, key, p, fetch)
	select {
	case <-cl.done:
		if cl.err == nil {
			return cl.data, Meta{Stored: cl.at}, nil
		}
		if e != nil {
			n.st.Fallback.Add(1)
			return e.data, Meta{Stored: e.stored, Hit: true, Stale: true, Fallback: true}, nil
		}
		return nil, Meta{}, cl.err
	case <-ctx.Done():
		if e != nil {
			n.st.Fallback.Add(1)
			return e.data, Meta{Stored: e.stored, Hit: true, Stale: true, Fallback: true}, nil
		}
		return nil, Meta{}, ctx.Err()
	}
}

// Peek returns a cached value without fetching (any age within Keep).
func (n *Namespace) Peek(key string, p Policy) ([]byte, Meta, bool) {
	e := n.c.lookup(n.ns, key, p)
	if e == nil {
		return nil, Meta{}, false
	}
	return e.data, Meta{Stored: e.stored, Hit: true, Stale: time.Since(e.stored) >= p.Fresh}, true
}

// Put stores a value directly.
func (n *Namespace) Put(key string, data []byte, p Policy) error {
	return n.c.store(n.ns, key, data, time.Now(), p)
}

// Delete drops a value from both tiers.
// KeysEnding: the namespace's stored keys that end with suffix (a user's own entries, to drop them)
func (n *Namespace) KeysEnding(suffix string) []string {
	esc := strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`).Replace(suffix)
	rows, err := n.c.db.Query(`SELECT key FROM cache WHERE ns = ? AND key LIKE ? ESCAPE '\'`, n.ns, "%"+esc)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var k string
		if rows.Scan(&k) == nil && strings.HasSuffix(k, suffix) {
			out = append(out, k)
		}
	}
	return out
}

func (n *Namespace) Delete(key string) {
	c := n.c
	k := memKey(n.ns, key)
	c.mem.remove(k)
	var file int
	if c.db.QueryRow(`SELECT file FROM cache WHERE ns=? AND key=?`, n.ns, key).Scan(&file) == nil {
		c.db.Exec(`DELETE FROM cache WHERE ns=? AND key=?`, n.ns, key)
		if file == 1 {
			os.Remove(c.path(n.ns, key))
		}
	}
}

// Drop: the whole namespace gone — its entries, in memory and on disk, and its folder (a module's cache read no
// more: dropped once at its start)
func (n *Namespace) Drop() error {
	c := n.c
	rows, err := c.db.Query(`SELECT key FROM cache WHERE ns = ?`, n.ns)
	if err != nil {
		return err
	}
	for rows.Next() {
		var key string
		if rows.Scan(&key) == nil {
			c.mem.remove(memKey(n.ns, key))
		}
	}
	rows.Close()
	if _, err := c.db.Exec(`DELETE FROM cache WHERE ns = ?`, n.ns); err != nil {
		return err
	}
	return os.RemoveAll(filepath.Join(c.dir, unsafeChars.ReplaceAllString(n.ns, "_")))
}

// JSON is Get for values encoded as JSON.
func JSON[T any](ctx context.Context, n *Namespace, key string, p Policy, fetch func(ctx context.Context) (T, error)) (T, Meta, error) {
	var zero T
	data, meta, err := n.Get(ctx, key, p, func(ctx context.Context) ([]byte, error) {
		v, err := fetch(ctx)
		if err != nil {
			return nil, err
		}
		return json.Marshal(v)
	})
	if err != nil {
		return zero, meta, err
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		n.Delete(key)
		return zero, meta, fmt.Errorf("cache %s: decode: %w", n.ns, err)
	}
	return v, meta, nil
}

func memKey(ns, key string) string { return ns + "\x00" + key }

// start runs fetch for key unless one is already in flight; it never blocks.
func (c *Cache) start(n *Namespace, key string, p Policy, fetch FetchFunc) *call {
	k := memKey(n.ns, key)
	c.mu.Lock()
	if cl := c.flight[k]; cl != nil {
		c.mu.Unlock()
		return cl
	}
	cl := &call{done: make(chan struct{})}
	c.flight[k] = cl
	c.mu.Unlock()

	n.st.Fetches.Add(1)
	go func() {
		timeout := p.Timeout
		if timeout <= 0 {
			timeout = 30 * time.Second
		}
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		func() {
			defer func() {
				if r := recover(); r != nil {
					cl.err = fmt.Errorf("panic: %v", r)
				}
			}()
			cl.data, cl.err = fetch(ctx)
		}()
		cl.at = time.Now()
		if cl.err == nil {
			if err := c.store(n.ns, key, cl.data, cl.at, p); err != nil {
				c.log.Warn("cache store", "ns", n.ns, "err", err)
			}
		} else {
			n.st.Errors.Add(1)
			neg := p.Negative
			if p.NegativeOf != nil {
				if d := p.NegativeOf(cl.err); d > 0 {
					neg = d
				}
			}
			if neg > 0 {
				c.mu.Lock()
				c.neg[k] = negative{err: cl.err, until: time.Now().Add(neg)}
				c.mu.Unlock()
			}
		}
		c.mu.Lock()
		delete(c.flight, k)
		c.mu.Unlock()
		close(cl.done)
	}()
	return cl
}

func (c *Cache) negative(ns, key string) error {
	k := memKey(ns, key)
	c.mu.Lock()
	defer c.mu.Unlock()
	if ng, ok := c.neg[k]; ok {
		if time.Now().Before(ng.until) {
			return ng.err
		}
		delete(c.neg, k)
	}
	return nil
}

func (c *Cache) lookup(ns, key string, p Policy) *entry {
	k := memKey(ns, key)
	now := time.Now()
	if e := c.mem.get(k); e != nil {
		if now.After(e.expires) {
			c.mem.remove(k)
			return nil
		}
		if !p.Memory && now.Sub(e.touched) > time.Hour {
			e.touched = now
			go c.db.Exec(`UPDATE cache SET accessed=? WHERE ns=? AND key=?`, now.Unix(), ns, key)
		}
		return e
	}
	if p.Memory {
		return nil
	}
	var stored, expires int64
	var file int
	var data []byte
	err := c.db.QueryRow(`SELECT stored, expires, file, data FROM cache WHERE ns=? AND key=?`, ns, key).
		Scan(&stored, &expires, &file, &data)
	if err != nil {
		return nil
	}
	if now.Unix() >= expires {
		return nil
	}
	if file == 1 {
		data, err = os.ReadFile(c.path(ns, key))
		if err != nil {
			c.db.Exec(`DELETE FROM cache WHERE ns=? AND key=?`, ns, key)
			return nil
		}
	}
	e := &entry{data: data, stored: time.Unix(stored, 0), expires: time.Unix(expires, 0), touched: now}
	c.db.Exec(`UPDATE cache SET accessed=? WHERE ns=? AND key=?`, now.Unix(), ns, key)
	c.mem.put(k, e)
	return e
}

func (c *Cache) store(ns, key string, data []byte, at time.Time, p Policy) error {
	e := &entry{data: data, stored: at, expires: at.Add(p.keep()), touched: time.Now()}
	c.mem.put(memKey(ns, key), e)
	if p.Memory {
		return nil
	}
	var blob []byte
	file := 0
	if p.File {
		file = 1
		path := c.path(ns, key)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		tmp := path + ".tmp"
		if err := os.WriteFile(tmp, data, 0o644); err != nil {
			return err
		}
		if err := os.Rename(tmp, path); err != nil {
			return err
		}
	} else {
		blob = data
	}
	_, err := c.db.Exec(`INSERT INTO cache (ns, key, stored, expires, accessed, size, file, data) VALUES (?,?,?,?,?,?,?,?)
ON CONFLICT(ns, key) DO UPDATE SET stored=excluded.stored, expires=excluded.expires, accessed=excluded.accessed,
	size=excluded.size, file=excluded.file, data=excluded.data`,
		ns, key, at.Unix(), e.expires.Unix(), time.Now().Unix(), len(data), file, blob)
	return err
}

var unsafeChars = regexp.MustCompile(`[^a-zA-Z0-9_.-]+`)

func (c *Cache) path(ns, key string) string {
	h := sha1.Sum([]byte(key))
	name := hex.EncodeToString(h[:])
	return filepath.Join(c.dir, unsafeChars.ReplaceAllString(ns, "_"), name[:2], name)
}

// Sweep removes expired entries and the rows of files no longer there, and trims the persistent tier to the disk quota
// (least recently accessed first).
func (c *Cache) Sweep(ctx context.Context) error {
	now := time.Now()
	c.mu.Lock()
	for k, ng := range c.neg {
		if now.After(ng.until) {
			delete(c.neg, k)
		}
	}
	c.mu.Unlock()

	if err := c.deleteWhere(ctx, `expires <= ?`, now.Unix()); err != nil {
		return err
	}
	if err := c.dropDangling(ctx); err != nil {
		return err
	}
	var total int64
	if err := c.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(size),0) FROM cache`).Scan(&total); err != nil {
		return err
	}
	if total <= c.diskMax {
		return nil
	}
	// drop the least recently accessed entries until 90% of the quota
	target := total - c.diskMax*9/10
	rows, err := c.db.QueryContext(ctx, `SELECT accessed, size FROM cache ORDER BY accessed`)
	if err != nil {
		return err
	}
	var cut, freed int64
	for rows.Next() {
		var acc, size int64
		rows.Scan(&acc, &size)
		freed += size
		cut = acc
		if freed >= target {
			break
		}
	}
	rows.Close()
	c.log.Info("cache over quota", "total_mb", total>>20, "quota_mb", c.diskMax>>20)
	return c.deleteWhere(ctx, `accessed <= ?`, cut)
}

// dropDangling: the rows of files no longer there (removed by hand, a folder lost) — a lookup drops one it reads, the
// rest would lie in the table for good
func (c *Cache) dropDangling(ctx context.Context) error {
	rows, err := c.db.QueryContext(ctx, `SELECT ns, key FROM cache WHERE file = 1`)
	if err != nil {
		return err
	}
	type row struct{ ns, key string }
	var gone []row
	for rows.Next() {
		var r row
		if rows.Scan(&r.ns, &r.key) == nil {
			if _, err := os.Stat(c.path(r.ns, r.key)); os.IsNotExist(err) {
				gone = append(gone, r)
			}
		}
	}
	rows.Close()
	for _, r := range gone {
		c.mem.remove(memKey(r.ns, r.key))
		if _, err := c.db.ExecContext(ctx, `DELETE FROM cache WHERE ns = ? AND key = ? AND file = 1`, r.ns, r.key); err != nil {
			return err
		}
	}
	if len(gone) > 0 {
		c.log.Info("cache: rows of files no longer there dropped", "rows", len(gone))
	}
	return nil
}

func (c *Cache) deleteWhere(ctx context.Context, where string, arg any) error {
	rows, err := c.db.QueryContext(ctx, `SELECT ns, key, file FROM cache WHERE `+where, arg)
	if err != nil {
		return err
	}
	type victim struct {
		ns, key string
		file    int
	}
	var vs []victim
	for rows.Next() {
		var v victim
		rows.Scan(&v.ns, &v.key, &v.file)
		vs = append(vs, v)
	}
	rows.Close()
	for _, v := range vs {
		c.mem.remove(memKey(v.ns, v.key))
		if v.file == 1 {
			os.Remove(c.path(v.ns, v.key))
		}
	}
	_, err = c.db.ExecContext(ctx, `DELETE FROM cache WHERE `+where, arg)
	return err
}

type NamespaceStats struct {
	Namespace string `json:"namespace"`
	Entries   int64  `json:"entries"`
	Bytes     int64  `json:"bytes"`
	Hits      int64  `json:"hits"`
	Stale     int64  `json:"stale"`
	Fallback  int64  `json:"fallback"`
	Misses    int64  `json:"misses"`
	Fetches   int64  `json:"fetches"`
	Errors    int64  `json:"errors"`
}

type Report struct {
	MemoryBytes   int64            `json:"memory_bytes"`
	MemoryEntries int              `json:"memory_entries"`
	DiskQuota     int64            `json:"disk_quota"`
	Namespaces    []NamespaceStats `json:"namespaces"`
	// the data folder as a whole (set by the app): kino.db (the users, their settings, bookmarks, history), everything
	// in the folder, and what is free on its disk
	DBBytes int64 `json:"db_bytes"`
	// Parts: the data folder by what it holds — "users" (kino.db), "cache" (its folder), a module's own databases by its
	// id ("trackers": the index of releases, "kinodb": the catalog)
	Parts     map[string]int64 `json:"parts,omitempty"`
	DataBytes int64            `json:"data_bytes"`
	FreeBytes int64            `json:"free_bytes"`
}

func (c *Cache) Report(ctx context.Context) (Report, error) {
	r := Report{DiskQuota: c.diskMax}
	r.MemoryBytes, r.MemoryEntries = c.mem.usage()
	byNS := map[string]*NamespaceStats{}
	c.mu.Lock()
	for ns, st := range c.stats {
		byNS[ns] = &NamespaceStats{Namespace: ns, Hits: st.Hits.Load(), Stale: st.Stale.Load(), Fallback: st.Fallback.Load(),
			Misses: st.Misses.Load(), Fetches: st.Fetches.Load(), Errors: st.Errors.Load()}
	}
	c.mu.Unlock()
	rows, err := c.db.QueryContext(ctx, `SELECT ns, COUNT(*), SUM(size) FROM cache GROUP BY ns`)
	if err != nil {
		return r, err
	}
	defer rows.Close()
	for rows.Next() {
		var ns string
		var n, b int64
		rows.Scan(&ns, &n, &b)
		s := byNS[ns]
		if s == nil {
			s = &NamespaceStats{Namespace: ns}
			byNS[ns] = s
		}
		s.Entries, s.Bytes = n, b
	}
	for _, s := range byNS {
		r.Namespaces = append(r.Namespaces, *s)
	}
	sort.Slice(r.Namespaces, func(i, j int) bool { return r.Namespaces[i].Namespace < r.Namespaces[j].Namespace })
	return r, rows.Err()
}

var ErrNotFound = errors.New("not found")
