package gate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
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

// setAccounts: the accounts as they are now; streams of those gone, or given another password, end
func (g *Gate) setAccounts(list []Account) (changed bool) {
	next := make(map[string]Account, len(list))
	for _, a := range list {
		if a.Login != "" && len(a.Pass) == 64 {
			next[a.Login] = a
		}
	}
	g.mu.Lock()
	old := g.accs
	changed = !reflect.DeepEqual(old, next)
	g.accs = next
	g.mu.Unlock()
	if changed {
		g.live.stop(func(l string) bool { a, ok := next[l]; return ok && a.Pass == old[l].Pass })
		gone := g.own.keep(func(l string) bool { _, ok := next[l]; return ok })
		if len(gone) > 0 {
			go g.drop(context.Background(), gone)
		}
	}
	return changed
}

// drop: torrents nobody has any more go off TorrServer: it would keep them, and list them, for good
func (g *Gate) drop(ctx context.Context, hashes []string) {
	r := (&http.Request{Header: http.Header{}}).WithContext(ctx)
	for _, h := range hashes {
		if !g.live.watched(h) && !g.own.shared("", h) {
			g.ask(r, "/torrents", map[string]any{"action": "rem", "hash": h})
		}
	}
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
	}
	if err := json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(&out); err != nil {
		return err
	}
	if out.Accounts == nil { // some other page's answer: nobody is thrown out for it
		return errors.New("no accounts in the answer")
	}
	if g.setAccounts(*out.Accounts) {
		return writeFile(g.accountsPath(), *out.Accounts)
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
