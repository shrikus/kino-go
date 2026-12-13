// Package api: the master's API — a kinoapi (github.com/oneevil/kino-api) this KinoGo reads its catalog from (titles,
// people, seasons, skip markers, the calendar, TMDB's lists through it) and the trackers' releases and their tracks
// (its /api/v1/kinogo/rpc/ calls). One address and this server's API key (made in kinoapi's «Управление ключами»);
// modules/kinoapi sets them. Its answers are kept in the core cache: GET for hours (stale-while-revalidate), and served
// from there when kinoapi does not answer.
package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
)

// UA: no curl or Go User-Agent goes out
const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

const maxBody = 32 << 20

type way struct {
	base string // https://kinoapi.example.com (no slash at the end)
	key  string
	ns   *cache.Namespace
}

var current atomic.Pointer[way]

var hc = &http.Client{Timeout: 2 * time.Minute}

// Set: the master in force (base "" — none)
func Set(base, key string, ns *cache.Namespace) {
	if base == "" || key == "" {
		current.Store(nil)
		return
	}
	current.Store(&way{strings.TrimRight(base, "/"), key, ns})
}

// On: a master is set
func On() bool { return current.Load() != nil }

// Base: the master's address ("" — none)
func Base() string {
	if w := current.Load(); w != nil {
		return w.base
	}
	return ""
}

var (
	// ErrOff: no master set (Настройки → Мастер-база)
	ErrOff = errors.New("мастер-база не настроена — Настройки → Мастер-база")
	// ErrNotFound: the master has no such thing (404)
	ErrNotFound = errors.New("not found")
)

// Error: the master's answer that was not a success
type Error struct {
	Status int
	Msg    string
}

func (e Error) Error() string {
	if e.Msg != "" {
		return fmt.Sprintf("kinoapi: HTTP %d: %s", e.Status, e.Msg)
	}
	return fmt.Sprintf("kinoapi: HTTP %d", e.Status)
}

// Policy: how long a kind of answer is kept
var (
	// Card: a title's card, its people, seasons — hours, then served while asked again
	Card = cache.Policy{Fresh: 6 * time.Hour, Stale: 7 * 24 * time.Hour, Keep: 30 * 24 * time.Hour, Negative: time.Minute, Timeout: 20 * time.Second}
	// Short: what changes within the day (markers, the next episodes, search)
	Short = cache.Policy{Fresh: 30 * time.Minute, Stale: 24 * time.Hour, Keep: 7 * 24 * time.Hour, Negative: 30 * time.Second, Timeout: 15 * time.Second}
)

// PerSecond: requests to the master a second at most. kinoapi limits a key (30 a second at most) and bans the address
// for half an hour after 200 requests over it in 10 minutes: a cold cache (a calendar, a home screen) must not get there.
const PerSecond = 20

var pace struct {
	sync.Mutex
	next time.Time
}

// wait: the request's turn — PerSecond spread evenly (ok false: ctx ended first)
func wait(ctx context.Context) error {
	pace.Lock()
	now := time.Now()
	at := pace.next
	if at.Before(now) {
		at = now
	}
	pace.next = at.Add(time.Second / PerSecond)
	pace.Unlock()
	if d := time.Until(at); d > 0 {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-t.C:
		}
	}
	return nil
}

// Do: one request to the master (path from the root: /api/v1/…); body nil — a GET. Its errors carry no key.
func Do(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	w := current.Load()
	if w == nil {
		return nil, ErrOff
	}
	if err := wait(ctx); err != nil {
		return nil, err
	}
	u := w.base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-Key", w.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	start := time.Now()
	resp, err := hc.Do(req)
	if err != nil {
		return nil, errors.New("kinoapi не ответил: " + strings.ReplaceAll(err.Error(), w.key, "…"))
	}
	defer resp.Body.Close()
	defer func() { core.NoteCall("kinoapi "+strings.SplitN(path, "?", 2)[0], time.Since(start)) }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBody {
		return nil, errors.New("kinoapi: the answer is too long")
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(data, &e)
		return nil, Error{resp.StatusCode, e.Error.Message}
	}
	return data, nil
}

// Get: a GET of the API (path under /api/v1, its query) through the cache, the answer decoded into out (a 404:
// ErrNotFound — kept as an answer too)
func Get(ctx context.Context, path string, q url.Values, p cache.Policy, out any) error {
	w := current.Load()
	if w == nil {
		return ErrOff
	}
	key := path
	if len(q) > 0 {
		key += "?" + q.Encode()
	}
	data, _, err := w.ns.Get(ctx, key, p, func(ctx context.Context) ([]byte, error) {
		b, err := Do(ctx, http.MethodGet, "/api/v1"+path, q, nil)
		if errors.Is(err, ErrNotFound) {
			return []byte("null"), nil // none there: an answer, kept as one
		}
		return b, err
	})
	if err != nil {
		return err
	}
	if string(data) == "null" {
		return ErrNotFound
	}
	if err := json.Unmarshal(data, out); err != nil {
		w.ns.Delete(key)
		return fmt.Errorf("kinoapi: %s: bad answer", path)
	}
	return nil
}

// Peek: what the cache holds of a GET (any age), not asked of the master
func Peek(path string, q url.Values, p cache.Policy, out any) bool {
	w := current.Load()
	if w == nil {
		return false
	}
	key := path
	if len(q) > 0 {
		key += "?" + q.Encode()
	}
	data, _, ok := w.ns.Peek(key, p)
	return ok && string(data) != "null" && json.Unmarshal(data, out) == nil
}

// RPC: one of the master's KinoGo calls (/api/v1/kinogo/rpc/<fn>), not cached
func RPC(ctx context.Context, fn string, args, out any) error {
	data, err := Do(ctx, http.MethodPost, "/api/v1/kinogo/rpc/"+fn, nil, args)
	if err != nil {
		return err
	}
	if out == nil {
		return nil
	}
	return json.Unmarshal(data, out)
}

// TMDB: TMDB's API through the master (its key, not ours): an address of api.themoviedb.org/3/ asked there
func TMDB(ctx context.Context, upstream string) ([]byte, error) {
	rest, ok := strings.CutPrefix(upstream, "https://api.themoviedb.org/3/")
	if !ok {
		return nil, errors.New("TMDB: not an API address")
	}
	path, query, _ := strings.Cut(rest, "?")
	q, _ := url.ParseQuery(query)
	q.Del("api_key")
	return Do(ctx, http.MethodGet, "/api/v1/kinogo/tmdb/"+path, q, nil)
}
