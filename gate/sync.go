package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"kino-go/core"
)

const syncEvery = 5 * time.Second // KinoGo sends a user here once we know them

// Report: what the gate tells KinoGo of itself (modules/rent keeps it)
type Report struct {
	Version string  `json:"version"`
	Up      bool    `json:"up"`     // its TorrServer answers
	Videos  int     `json:"videos"` // watched now
	Users   int     `json:"users"`  // by how many accounts
	Mbps    float64 `json:"mbps"`   // sent to viewers since the last report
}

func (g *Gate) accountsPath() string { return filepath.Join(g.cfg.Dir, "accounts.json") }

func (g *Gate) loadAccounts() {
	b, err := os.ReadFile(g.accountsPath())
	if err != nil {
		return
	}
	var list []Account
	if json.Unmarshal(b, &list) == nil {
		g.setAccounts(list)
	}
}

// setAccounts: the accounts as they are now; streams of those who may not watch any more end
func (g *Gate) setAccounts(list []Account) (changed bool) {
	next, keys := make(map[string]Account, len(list)), make(map[string]string, len(list))
	for _, a := range list {
		if a.Login != "" && len(a.Pass) == 64 {
			next[a.Login], keys[a.Pass] = a, a.Login
		}
	}
	g.mu.Lock()
	old := g.accs
	changed = !reflect.DeepEqual(old, next)
	g.accs, g.keys = next, keys
	g.mu.Unlock()
	if changed {
		g.live.check(next, time.Now())
	}
	return changed
}

// tidy: what must happen whether KinoGo answers or not — terms end, lists nobody came back for go
func (g *Gate) tidy(now time.Time) {
	g.mu.RLock()
	accs := g.accs // replaced, never changed
	g.mu.RUnlock()
	g.live.check(accs, now)
	for _, v := range g.live.videos() {
		g.large.touch(v.login, v.hash)
	}
	var gone []string
	if !g.off { // else everybody is away only because the server is
		gone = g.own.keep(accs, now)
	}
	g.drop(gone)
}

// orphans: torrents to take off TorrServer: it would keep them, and list them, for good
type orphans struct {
	mu   sync.Mutex // the map
	m    map[string]bool
	work sync.Mutex // one sweep at a time
}

// drop: torrents nobody has any more; those still being watched, or not taken off this time, wait for the next sweep
func (g *Gate) drop(hashes []string) {
	g.left.mu.Lock()
	if g.left.m == nil {
		g.left.m = map[string]bool{}
	}
	for _, h := range hashes {
		g.left.m[h] = true
	}
	n := len(g.left.m)
	g.left.mu.Unlock()
	if n > 0 {
		go g.sweep()
	}
}

func (g *Gate) sweep() {
	if !g.left.work.TryLock() {
		return
	}
	defer g.left.work.Unlock()
	g.left.mu.Lock()
	hashes := slices.Collect(maps.Keys(g.left.m))
	g.left.mu.Unlock()
	for _, h := range hashes {
		unlock := g.locks.lock(h)
		done := g.own.shared("", h) // somebody added it again
		if !done && !g.live.watched(h, "") {
			done = g.rem(h) == nil
		}
		unlock()
		if done {
			g.left.mu.Lock()
			delete(g.left.m, h)
			g.left.mu.Unlock()
		}
	}
}

// rem: a torrent off TorrServer, whoever asked for it still there or not
func (g *Gate) rem(hash string) error {
	err := g.act("rem", hash)
	if err == nil {
		g.fresh.done(hash)
	}
	return err
}

// act: rem, or drop — out of TorrServer's memory only
func (g *Gate) act(action, hash string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	code, _, err := g.ask((&http.Request{Header: http.Header{}}).WithContext(ctx), "/torrents", map[string]any{"action": action, "hash": hash})
	if err == nil && code != 200 {
		err = fmt.Errorf("HTTP %d", code)
	}
	return err
}

func (g *Gate) syncLoop(ctx context.Context) {
	last, sent, failed := time.Now(), g.live.sent.Load(), false
	for {
		now, total := time.Now(), g.live.sent.Load()
		rep := Report{Version: core.Version, Up: g.ping(ctx)}
		rep.Videos, rep.Users = g.live.counts()
		if d := now.Sub(last).Seconds(); d > 1 {
			rep.Mbps = float64(total-sent) * 8 / 1e6 / d
		}
		last, sent = now, total
		if err := g.sync(ctx, rep); err != nil {
			if ctx.Err() == nil && !failed {
				g.log.Warn("KinoGo does not give the accounts: the last ones stay", "err", err)
			}
			failed = true
		} else if failed || g.synced.IsZero() {
			g.log.Info("accounts from KinoGo", "accounts", len(g.accs))
			failed, g.synced = false, now
		}
		g.tidy(time.Now())
		if err := g.own.save(); err != nil {
			g.log.Error("owners not saved", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(syncEvery):
		}
	}
}

func (g *Gate) sync(ctx context.Context, rep Report) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	b, _ := json.Marshal(rep)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, g.cfg.Kino+"/api/rent/sync", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+g.cfg.Key)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("HTTP %d", res.StatusCode)
	}
	var out struct {
		Accounts *[]Account `json:"accounts"`
		Off      bool       `json:"off"` // nobody is given because the server is switched off (an older KinoGo does not say)
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&out); err != nil {
		return err
	}
	if out.Accounts == nil { // some other page's answer: nobody is thrown out for it
		return errors.New("no accounts in the answer")
	}
	g.off = out.Off
	if g.setAccounts(*out.Accounts) {
		g.stale = true
	}
	if g.stale { // until it is written: over a restart the old ones would come in again
		if err := writeFile(g.accountsPath(), *out.Accounts); err != nil {
			g.log.Error("accounts not saved", "err", err)
			return nil
		}
		g.stale = false
	}
	return nil
}

func (g *Gate) ping(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.cfg.Upstream+"/echo", nil)
	if err != nil {
		return false
	}
	g.authorize(req)
	res, err := g.up.Do(req)
	if err != nil {
		return false
	}
	res.Body.Close()
	return res.StatusCode == 200
}

// keepSettings: the config's settings on TorrServer, written once after a start, when they differ (a write drops
// every torrent)
func (g *Gate) keepSettings(ctx context.Context) {
	if len(g.cfg.Settings) == 0 {
		return
	}
	for {
		err := g.applySettings(ctx)
		if err == nil {
			return
		}
		g.log.Warn("TorrServer's settings", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
}

func (g *Gate) applySettings(ctx context.Context) error {
	r := (&http.Request{Header: http.Header{}}).WithContext(ctx)
	code, b, err := g.ask(r, "/settings", map[string]any{"action": "get"})
	if err != nil {
		return err
	}
	var all map[string]any
	if code != 200 || json.Unmarshal(b, &all) != nil {
		return fmt.Errorf("HTTP %d", code)
	}
	same := true
	for k, v := range g.cfg.Settings {
		if fmt.Sprint(all[k]) != fmt.Sprint(v) {
			same = false
			all[k] = v
		}
	}
	if same {
		return nil
	}
	code, _, err = g.ask(r, "/settings", map[string]any{"action": "set", "sets": all})
	if err == nil && code != 200 {
		err = fmt.Errorf("set: HTTP %d", code)
	}
	if err == nil {
		g.log.Info("TorrServer's settings written")
	}
	return err
}
