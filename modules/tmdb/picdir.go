package tmdb

// The pictures' folder (Config.PicturesDir — a disk or a NAS share): TMDB's pictures kept there for good, each once,
// instead of the cache — a TMDB file never changes (a new picture is a new name), so nothing there goes stale and
// nothing is asked again. A picture not there yet is fetched (TMDB, its mirrors) and laid down; one TMDB has not is
// remembered an hour. No folder set: the cache, as before.
//
// On disk: <dir>/<size>/<h[:2]>/<h><ext>, h — the file name's sha1 (TMDB's names differ by case alone, and a NAS
// share may not tell case apart). kinodb-sync's imghost keeps the same layout: the two may share a folder.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type picDir struct {
	dir string

	mu       sync.Mutex
	inflight map[string]*picCall
	gone     map[string]time.Time // TMDB has no such picture: until then

	served, fetched, errors atomic.Int64
}

type picCall struct {
	done chan struct{}
	data []byte
	err  error
}

func (d *picDir) path(size, file string) string {
	h := sha1.Sum([]byte(file))
	name := hex.EncodeToString(h[:])
	return filepath.Join(d.dir, size, name[:2], name+strings.ToLower(filepath.Ext(file)))
}

var errNoPicture = upstreamError{http.StatusNotFound}

// get: the picture from the folder, or fetched once (however many ask it at once) and laid down there
func (d *picDir) get(ctx context.Context, size, file string, fetch func(context.Context) ([]byte, error)) ([]byte, error) {
	p := d.path(size, file)
	if data, err := os.ReadFile(p); err == nil && len(data) > 0 {
		d.served.Add(1)
		return data, nil
	}
	key := size + "/" + file
	d.mu.Lock()
	if d.inflight == nil {
		d.inflight, d.gone = map[string]*picCall{}, map[string]time.Time{}
	}
	if until, ok := d.gone[key]; ok && time.Now().Before(until) {
		d.mu.Unlock()
		return nil, errNoPicture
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
				if err := layDown(p, c.data); err != nil {
					d.errors.Add(1)
				}
				d.fetched.Add(1)
			}
			d.mu.Lock()
			delete(d.inflight, key)
			var ue upstreamError
			if errors.As(c.err, &ue) && ue.status == http.StatusNotFound {
				d.gone[key] = time.Now().Add(time.Hour)
				if len(d.gone) > 100000 {
					d.gone = map[string]time.Time{}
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
