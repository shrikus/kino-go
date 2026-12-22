package adult

// The pictures' folder (Config.PicturesDir — a disk or a NAS share): ThePornDB's pictures kept there for good, each
// once, instead of the cache. A picture's key is its address's sha1 (pic), so an address that changes is a new
// picture and nothing there goes stale. One that could not be fetched is not asked again for a minute.
//
// On disk: <dir>/<key[:2]>/<key> (no extension: the bytes tell the type).

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

type picDir struct {
	dir string

	mu       sync.Mutex
	inflight map[string]*picCall
	failed   map[string]time.Time // not fetched: not asked again until then
}

type picCall struct {
	done chan struct{}
	data []byte
	err  error
}

func (d *picDir) path(key string) string { return filepath.Join(d.dir, key[:2], key) }

// read: the picture if the folder has it
func (d *picDir) read(key string) ([]byte, bool) {
	data, err := os.ReadFile(d.path(key))
	return data, err == nil && len(data) > 0
}

type fetchError struct{}

func (fetchError) Error() string { return "the picture failed a moment ago" }

// get: the picture fetched once (however many ask it at once) and laid down in the folder
func (d *picDir) get(ctx context.Context, key string, fetch func(context.Context) ([]byte, error)) ([]byte, error) {
	d.mu.Lock()
	if d.inflight == nil {
		d.inflight, d.failed = map[string]*picCall{}, map[string]time.Time{}
	}
	if until, ok := d.failed[key]; ok && time.Now().Before(until) {
		d.mu.Unlock()
		return nil, fetchError{}
	}
	c := d.inflight[key]
	if c == nil {
		c = &picCall{done: make(chan struct{})}
		d.inflight[key] = c
		go func() { // detached: a viewer who leaves still leaves the picture laid down
			fctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			c.data, c.err = fetch(fctx)
			cancel()
			if c.err == nil {
				_ = layDown(d.path(key), c.data) // not written: served all the same, asked again next time
			}
			d.mu.Lock()
			delete(d.inflight, key)
			if c.err != nil {
				d.failed[key] = time.Now().Add(time.Minute)
				if len(d.failed) > 10000 {
					d.failed = map[string]time.Time{}
				}
			}
			d.mu.Unlock()
			close(c.done)
		}()
	}
	d.mu.Unlock()
	select {
	case <-c.done:
		return c.data, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// layDown: a picture written whole or not at all
func layDown(p string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
