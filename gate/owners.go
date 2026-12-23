package gate

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// maxOwned: torrents one account keeps in its list; the longest unused goes first
const maxOwned = 200

// owned: a torrent as one account added it (its title and poster are theirs, whatever TorrServer keeps)
type owned struct {
	Title  string `json:"title,omitempty"`
	Poster string `json:"poster,omitempty"`
	Used   int64  `json:"used"`
}

// owners: which account added which torrent, kept in a file
type owners struct {
	mu    sync.Mutex
	path  string
	m     map[string]map[string]owned // login -> hash
	away  map[string]time.Time        // accounts not there any more, since when we see it
	dirty bool
}

func loadOwners(path string) (*owners, error) {
	o := &owners{path: path, m: map[string]map[string]owned{}, away: map[string]time.Time{}}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return o, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(b, &o.m); err != nil || o.m == nil {
		// cut short by a lost power, say: the lists are gone, the server is not
		o.m = map[string]map[string]owned{}
		return o, os.Rename(path, path+".bad")
	}
	return o, nil
}

// writeFile: whole or not at all
func writeFile(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path+".tmp", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Sync() // else a lost power may leave the new name with nothing in it
	}
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

func (o *owners) save() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if !o.dirty {
		return nil
	}
	if err := writeFile(o.path, o.m); err != nil {
		return err
	}
	o.dirty = false
	return nil
}

// a title and a poster's address longer than these are cut: they are kept in memory and in the file for everybody
const (
	maxTitle  = 500
	maxPoster = 2000
)

func cut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}

// add notes a torrent as the account's; gone: those pushed out of its list that nobody else has
func (o *owners) add(login, hash, title, poster string) (gone []string) {
	title, poster = cut(title, maxTitle), cut(poster, maxPoster)
	o.mu.Lock()
	defer o.mu.Unlock()
	l := o.m[login]
	if l == nil {
		l = map[string]owned{}
		o.m[login] = l
	}
	l[hash] = owned{Title: title, Poster: poster, Used: time.Now().Unix()}
	for len(l) > maxOwned {
		oldest, at := "", int64(0)
		for h, x := range l {
			if h != hash && (oldest == "" || x.Used < at) {
				oldest, at = h, x.Used
			}
		}
		delete(l, oldest)
		if !o.sharedLocked(login, oldest) {
			gone = append(gone, oldest)
		}
	}
	o.dirty = true
	return gone
}

// has: the account added it (and uses it now)
func (o *owners) has(login, hash string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	x, ok := o.m[login][hash]
	if ok && time.Now().Unix()-x.Used > 600 {
		x.Used = time.Now().Unix()
		o.m[login][hash] = x
		o.dirty = true
	}
	return ok
}

func (o *owners) of(login string) map[string]owned {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := make(map[string]owned, len(o.m[login]))
	for h, x := range o.m[login] {
		out[h] = x
	}
	return out
}

func (o *owners) set(login, hash, title, poster string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if x, ok := o.m[login][hash]; ok {
		x.Title, x.Poster = cut(title, maxTitle), cut(poster, maxPoster)
		o.m[login][hash] = x
		o.dirty = true
	}
}

// remove: no longer theirs; others: somebody else still has it
func (o *owners) remove(login, hash string) (others bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if _, ok := o.m[login][hash]; ok {
		delete(o.m[login], hash)
		o.dirty = true
	}
	return o.sharedLocked(login, hash)
}

// shared: somebody else has it too
func (o *owners) shared(login, hash string) bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.sharedLocked(login, hash)
}

func (o *owners) sharedLocked(login, hash string) bool {
	for l, hs := range o.m {
		if _, ok := hs[hash]; ok && l != login {
			return true
		}
	}
	return false
}

// awayFor: how long a list waits for its owner: a term is often paid for a day or two after its end
const awayFor = 3 * 24 * time.Hour

// keep: the accounts gone for awayFor take their lists with them; gone: the torrents nobody has now
func (o *owners) keep(accs map[string]Account, now time.Time) (gone []string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	left := map[string]bool{}
	for l, hs := range o.m {
		if _, ok := accs[l]; ok {
			delete(o.away, l)
		} else if since, ok := o.away[l]; !ok {
			o.away[l] = now
		} else if now.Sub(since) >= awayFor {
			delete(o.m, l)
			delete(o.away, l)
			o.dirty = true
			for h := range hs {
				left[h] = true
			}
		}
	}
	for h := range left {
		if !o.sharedLocked("", h) {
			gone = append(gone, h)
		}
	}
	return gone
}
