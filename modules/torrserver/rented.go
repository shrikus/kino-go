package torrserver

import (
	"context"
	"sync/atomic"
)

// Rented: a TorrServer the server's owner lends a user (modules/rent), used in place of their own
type Rented struct {
	Trial               bool   // a free try, not a rental paid for or given
	Until               int64  // when it ends, Unix seconds
	Name                string // the server's, for the viewer
	URL, User, Password string
	Backup              *Rented // another of them, for when this one does not answer
}

var rentedFn atomic.Pointer[func(ctx context.Context, user string) *Rented]

// SetRented: who tells the TorrServer a user rents (nil from it: none, or they chose their own)
func SetRented(fn func(ctx context.Context, user string) *Rented) { rentedFn.Store(&fn) }

var termFn atomic.Pointer[func(user string) (until int64, trial bool)]

// SetTerm: who tells until when a user's rental runs (0: none) — also while its server is not the one in use: switched
// off by the user, or not ready for them yet
func SetTerm(fn func(user string) (until int64, trial bool)) { termFn.Store(&fn) }

func termOf(user string) (until int64, trial bool) {
	if fn := termFn.Load(); fn != nil && *fn != nil && user != "" {
		return (*fn)(user)
	}
	return 0, false
}

func rentedOf(ctx context.Context, user string) *Rented {
	fn := rentedFn.Load()
	if fn == nil || *fn == nil || user == "" {
		return nil
	}
	return (*fn)(ctx, user)
}

// confOf: ctx's user's TorrServer as it is used — the one they rent, else their own (URL "" — none). With a single
// rented one their own, if any, is the backup.
func (m *Module) confOf(ctx context.Context) conf {
	own := m.ownConf(ctx)
	name, _ := whose(ctx)
	x := rentedOf(ctx, name)
	if x == nil {
		return own
	}
	c := conf{URL: x.URL, User: x.User, Password: x.Password, SaveDB: own.SaveDB, Rented: true}
	if b := x.Backup; b != nil {
		c.Backup = &conf{URL: b.URL, User: b.User, Password: b.Password, SaveDB: own.SaveDB, Rented: true}
	} else if own.URL != "" {
		own.Backup = nil
		c.Backup = &own
	}
	return c
}
