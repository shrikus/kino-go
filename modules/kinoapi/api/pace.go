package api

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// The master counts an ordinary key's requests by the second (8 by default) and closes the door for half an hour to an
// address that keeps going over; the master's own servers have no limit. The limit is learned from its answers
// (X-RateLimit-Limit): until then, and with no limit, nothing waits here.

// paceWindow: at most the limit in this long — a little over the master's second, as requests do not arrive evenly
var paceWindow = 1150 * time.Millisecond

const (
	busyTries = 4                // how many times a request refused with a 429 is asked again
	busyWait  = 10 * time.Second // a longer Retry-After is not waited for
	keptSlots = 1000             // no key has a higher limit
)

type pace struct {
	mu    sync.Mutex
	limit int         // requests a second, 0 — no limit known
	slots []time.Time // when the last requests went (or are to go), oldest first
}

// learn: the limit an answer names (a "0" — none)
func (p *pace) learn(h http.Header) {
	n, err := strconv.Atoi(h.Get("X-RateLimit-Limit"))
	if err != nil || n < 0 {
		return
	}
	p.mu.Lock()
	p.limit = min(n, keptSlots)
	p.mu.Unlock()
}

// wait: until the request's turn; at once an error when ctx would not last till then
func (p *pace) wait(ctx context.Context) error {
	p.mu.Lock()
	now := time.Now()
	at := now
	if n := len(p.slots); p.limit > 0 && n >= p.limit {
		if t := p.slots[n-p.limit].Add(paceWindow); t.After(at) {
			at = t
		}
	}
	if until, ok := ctx.Deadline(); ok && at.After(now) && !at.Before(until) {
		p.mu.Unlock()
		return context.DeadlineExceeded
	}
	if len(p.slots) >= 2*keptSlots {
		p.slots = append(p.slots[:0], p.slots[len(p.slots)-keptSlots:]...)
	}
	p.slots = append(p.slots, at)
	p.mu.Unlock()
	return sleep(ctx, at.Sub(now))
}

// spare: less than half of the limit is taken in the last window — room for a request nobody waits for
func (p *pace) spare() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.limit == 0 {
		return true
	}
	n, since := 0, time.Now().Add(-paceWindow)
	for i := len(p.slots) - 1; i >= 0 && p.slots[i].After(since); i-- {
		n++
	}
	return 2*n < p.limit
}

// Spare: the key's limit leaves room for a request made ahead of a viewer; no limit — always
func Spare() bool {
	w := current.Load()
	return w == nil || w.pace.spare()
}

func sleep(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryAfter: how long a 429 asks to wait (a second when it does not say)
func retryAfter(h http.Header) time.Duration {
	if n, err := strconv.Atoi(h.Get("Retry-After")); err == nil && n > 0 {
		return time.Duration(n) * time.Second
	}
	return time.Second
}
