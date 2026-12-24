// Package api: the master's API — a kinoapi (KinoM API, https://api.kinom.net) this KinoGo reads its catalog from (titles,
// people, seasons, skip markers, the calendar, TMDB's lists through it) and the trackers' releases and their tracks
// (its /api/v1/kinogo/rpc/ calls). One address and this server's API key (made on the master's site; an ordinary one with a subscription reads);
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
	"sync/atomic"
	"syscall"
	"time"

	"kino-go/core"
	"kino-go/core/cache"
)

// UA: no curl or Go User-Agent goes out
const UA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

const maxBody = 32 << 20

type way struct {
	base  string // https://kinoapi.example.com (no slash at the end)
	key   string
	ns    *cache.Namespace
	pace  pace
	batch batch
}

var current atomic.Pointer[way]

// hc: the master's client — it follows a redirect only on the same scheme and host: X-API-Key is no header Go knows
// to drop, so a redirect elsewhere (or to plain http) would carry the key along
var hc = &http.Client{Timeout: 2 * time.Minute, CheckRedirect: sameSite}

func sameSite(req *http.Request, via []*http.Request) error {
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	if first := via[0].URL; req.URL.Scheme != first.Scheme || !strings.EqualFold(req.URL.Host, first.Host) {
		return fmt.Errorf("the master redirects to %s://%s: not followed", req.URL.Scheme, req.URL.Host)
	}
	return nil
}

// Set: the master in force (base "" — none)
func Set(base, key string, ns *cache.Namespace) {
	if base == "" || key == "" {
		current.Store(nil)
		return
	}
	current.Store(&way{base: strings.TrimRight(base, "/"), key: key, ns: ns})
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
	// ErrOff: no master set (Настройки → Администрирование → Мастер-база)
	ErrOff = errors.New("мастер-база не настроена — Настройки → Администрирование → Мастер-база")
	// ErrNotFound: the master has no such thing (404)
	ErrNotFound = errors.New("not found")
)

// Error: the master's answer that was not a success
type Error struct {
	Status int
	Msg    string
	Code   string        // kinoapi's own name of it (IP_BANNED…)
	after  time.Duration // a 429: how long to wait
}

// Banned: the master has closed its door to this server's address for a while (too many requests)
func Banned(err error) bool {
	var e Error
	return errors.As(err, &e) && e.Status == http.StatusForbidden && e.Code == "IP_BANNED"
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
	// Schedule: a series' next episode (one request a bookmarked series)
	Schedule = cache.Policy{Fresh: 6 * time.Hour, Stale: 24 * time.Hour, Keep: 7 * 24 * time.Hour, Negative: time.Minute, Timeout: 15 * time.Second}
)

// restartPauses: a GET that met the master restarting is asked again after these
var restartPauses = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second}

// restarting: nobody answered at the master's address, or the proxy before it said so (a 502–504 with no message of
// kinoapi's own), or its answer broke off — as while it restarts, a few seconds
func restarting(err error) bool {
	var e Error
	if errors.As(err, &e) {
		return e.Msg == "" && e.Status >= http.StatusBadGateway && e.Status <= http.StatusGatewayTimeout
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, io.ErrUnexpectedEOF)
}

// Do: a request to the master (path from the root: /api/v1/…); body nil — a GET. Its errors carry no key. It keeps to
// the key's limit (pace.go): a 429 was not taken up, so anything refused with it is asked again. A GET waits a restart
// of the master out. All while ctx lasts.
func Do(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	for restarts, busy := 0, 0; ; {
		data, err := once(ctx, method, path, q, body)
		var pause time.Duration
		var e Error
		switch {
		case err == nil:
			return data, nil
		case errors.As(err, &e) && e.Status == http.StatusTooManyRequests && busy < busyTries && e.after <= busyWait:
			pause = e.after
			busy++
		case method == http.MethodGet && restarts < len(restartPauses) && restarting(err):
			pause = restartPauses[restarts]
			restarts++
		default:
			return data, err
		}
		if until, ok := ctx.Deadline(); ok && time.Until(until) <= pause {
			return data, err
		}
		if sleep(ctx, pause) != nil {
			return data, err
		}
	}
}

// noAnswer: the request failed before any answer; the error's text without the key, its cause kept
type noAnswer struct {
	msg   string
	cause error
}

func (e noAnswer) Error() string { return e.msg }
func (e noAnswer) Unwrap() error { return e.cause }

// once: one request, as Do — with the others of its moment when it may (batch.go)
func once(ctx context.Context, method, path string, q url.Values, body any) ([]byte, error) {
	w := current.Load()
	if w == nil {
		return nil, ErrOff
	}
	name := path
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var sent []byte
	if body != nil {
		var err error
		if sent, err = json.Marshal(body); err != nil {
			return nil, err
		}
	}
	var r reply
	if method == http.MethodGet && batched(name) {
		r = w.together(ctx, path)
	} else {
		r = w.alone(ctx, method, name, path, sent)
	}
	if r.err != nil {
		return nil, r.err
	}
	if r.status == http.StatusNotFound {
		return nil, ErrNotFound
	}
	if r.status != http.StatusOK {
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(r.data, &e)
		return nil, Error{r.status, e.Error.Message, e.Error.Code, retryAfter(r.header)}
	}
	return r.data, nil
}

// alone: a request by itself, at its turn
func (w *way) alone(ctx context.Context, method, name, path string, body []byte) reply {
	if err := w.pace.wait(ctx); err != nil {
		return reply{err: noAnswer{"мастер-база: очередь запросов не дошла вовремя", err}}
	}
	start := time.Now()
	resp, err := w.do(ctx, method, path, body)
	if err != nil {
		return reply{err: err}
	}
	defer resp.Body.Close()
	defer func() { core.NoteCall("kinoapi "+name, time.Since(start)) }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return reply{err: err}
	}
	if len(data) > maxBody {
		return reply{err: errors.New("kinoapi: the answer is too long")}
	}
	return reply{status: resp.StatusCode, header: resp.Header, data: data}
}

// do: the HTTP request itself; its error carries no key
func (w *way) do(ctx context.Context, method, path string, body []byte) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		rd = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, w.base+path, rd)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", UA)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-Key", w.key)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, noAnswer{"kinoapi не ответил: " + strings.ReplaceAll(err.Error(), w.key, "…"), err}
	}
	w.pace.learn(resp.Header)
	return resp, nil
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
