// Package limit holds what one viewer may take of what the server has for everybody: how often (Rate), how much at
// once (Slots). Not a module: the modules use it.
package limit

import (
	"context"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"kino-go/core"
)

// Who: whom a request counts for — a user by their name, a guest (and whoever has no session: a signed link) by their
// address, an IPv6 one by its /64 (one line has it whole)
func Who(r *http.Request) string {
	if v, ok := core.ViewerOf(r.Context()); ok && !v.Guest && v.Name != "" {
		return "user/" + v.Name
	}
	ip := core.ClientIP(r)
	if a, err := netip.ParseAddr(ip); err == nil && a.Unmap().Is6() {
		if p, err := a.Prefix(64); err == nil {
			ip = p.String()
		}
	}
	return "ip/" + ip
}

// Admin: the request is an admin's (not held to the limits)
func Admin(ctx context.Context) bool {
	v, _ := core.ViewerOf(ctx)
	return v.Admin
}

// Rate: Burst at once, then one each Every, for each key
type Rate struct {
	Burst int
	Every time.Duration

	mu   sync.Mutex
	full map[string]time.Time // when the key has its whole burst again
	now  func() time.Time     // a test's own
}

// Allow takes one of key's; false: none left now
func (r *Rate) Allow(key string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if r.now != nil {
		now = r.now()
	}
	if len(r.full) > 10000 { // those with their whole burst are as good as new
		for k, t := range r.full {
			if !t.After(now) {
				delete(r.full, k)
			}
		}
	}
	at := r.full[key]
	if at.Before(now) {
		at = now
	}
	if at = at.Add(r.Every); at.Sub(now) > time.Duration(r.Burst)*r.Every {
		return false
	}
	if r.full == nil {
		r.full = map[string]time.Time{}
	}
	r.full[key] = at
	return true
}

// Slots: at most Max at once for each key
type Slots struct {
	Max int

	mu sync.Mutex
	n  map[string]int
}

// Take: a slot of key's, given back by the function; false: all taken
func (s *Slots) Take(key string) (func(), bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n[key] >= s.Max {
		return nil, false
	}
	if s.n == nil {
		s.n = map[string]int{}
	}
	s.n[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.n[key]--; s.n[key] == 0 {
				delete(s.n, key)
			}
		})
	}, true
}

// Wait: Take, waiting for a slot for as long as ctx lets
func (s *Slots) Wait(ctx context.Context, key string) (func(), error) {
	for {
		if leave, ok := s.Take(key); ok {
			return leave, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
}
