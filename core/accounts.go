package core

// Accounts: what a module that logs devices in by its own means (the Telegram bot: modules/telegram) may do with the
// users — read them, add one, and log the asking device in exactly as a password or a pairing code does (a session
// of its own, the device's list of users, its cookies).

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"unicode/utf8"
)

type Accounts struct{ a *Auth }

// Accounts: the users, for a module that logs devices in
func (h *Host) Accounts() *Accounts { return &Accounts{h.app.auth} }

// Account: a user as a module sees them
type Account struct {
	Name    string
	Admin   bool
	Kids    bool
	Created int64 // when, Unix seconds
	NoPass  bool  // no password of their own yet: one nobody knows
}

func account(u *User) Account {
	return Account{Name: u.Name, Admin: u.Admin, Kids: u.Kids, Created: u.Created, NoPass: u.NoPass}
}

// Get: the user named so (ok false: none)
func (x *Accounts) Get(name string) (Account, bool) {
	if u := x.a.user(name); u != nil {
		return account(u), true
	}
	return Account{}, false
}

// List: every user, the oldest first
func (x *Accounts) List() []Account {
	out := []Account{}
	for _, u := range x.a.usersSorted() {
		out = append(out, account(&u))
	}
	return out
}

// Create adds a regular user (not an admin, not a children's profile) under a free name made from wanted: what a
// name may not hold dropped, a number added when taken. The password is a random one nobody knows: they log in by
// the module's way, or an admin gives them one. The name made.
func (x *Accounts) Create(ctx context.Context, wanted string) (string, error) {
	base := nameFrom(wanted)
	for i := 1; i < 1000; i++ {
		name := base
		if i > 1 {
			suffix := fmt.Sprintf("-%d", i)
			name = cutBytes(base, maxName-len(suffix)) + suffix
		}
		if !validName(name) || x.a.user(name) != nil {
			continue
		}
		b := make([]byte, 18)
		rand.Read(b)
		u, err := x.a.createUser(ctx, name, base64.RawURLEncoding.EncodeToString(b), false)
		var taken takenError
		if errors.As(err, &taken) {
			continue // taken in between: the next name
		}
		if err != nil {
			return "", err
		}
		x.a.mu.Lock()
		x.a.made[name] = u.Key
		x.a.mu.Unlock()
		x.a.log.Info("auth: user added", "user", name, "by", "module")
		if err := x.NoPassword(ctx, name); err != nil {
			x.a.log.Warn("auth: the first password will ask for the old one", "user", name, "err", err)
		}
		return name, nil
	}
	return "", fmt.Errorf("нет свободного имени для %q", wanted)
}

// NoPassword: the user's password is one nobody knows — they may set their first without it (not an admin: the rights
// are too much for a session alone)
func (x *Accounts) NoPassword(ctx context.Context, name string) error {
	return x.a.changeUser(ctx, name, func(u *User) error { u.NoPass = !u.Admin; return nil })
}

// nameFrom: wanted as a user name — the letters, digits, «.», «-», «_» it has, spaces as «_», at most maxName bytes
// (as validName counts: a Cyrillic letter is two); "user" when nothing is left
func nameFrom(wanted string) string {
	var b strings.Builder
	for _, c := range strings.TrimSpace(wanted) {
		switch {
		case c == ' ':
			b.WriteRune('_')
		case validName(string(c)):
			b.WriteRune(c)
		}
	}
	s := strings.Trim(cutBytes(b.String(), maxName), "_.-")
	if s == "" || strings.EqualFold(s, GuestName) {
		return "user"
	}
	return s
}

// cutBytes: s cut to at most n bytes, on a letter's boundary
func cutBytes(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for i < len(s) {
		_, size := utf8.DecodeRuneInString(s[i:])
		if i+size > n {
			break
		}
		i += size
	}
	return s[:i]
}

// Login logs the request's device in as user — a session of its own, made the device's current one, as a password
// or a pairing code does. how: the way, for the log ("telegram").
func (x *Accounts) Login(w http.ResponseWriter, r *http.Request, user, how string) error {
	if x.a.user(user) == nil {
		return fmt.Errorf("нет такого пользователя")
	}
	if err := x.a.login(w, r, user); err != nil {
		return err
	}
	x.a.log.Info("auth: logged in", "user", user, "by", how, "device", deviceOf(r), "ip", ClientIP(r))
	return nil
}

// KidsLeave: a request that will replace this device's session may go on — not from a children's profile, or with
// the parents' PIN in its body ({"pin"}); false: refused (answered already)
func (x *Accounts) KidsLeave(w http.ResponseWriter, r *http.Request) bool { return x.a.kidsLeave(w, r) }

// KidsLocked: the request comes from a children's profile
func (x *Accounts) KidsLocked(r *http.Request) bool { return kidsLocked(r) }

// Throttled: the client's address is resting after wrong guesses (passwords, codes)
func (x *Accounts) Throttled(ip string) bool { return x.a.throttled(ip) }

// Device: the request's device (its cookie made when it has none)
func (x *Accounts) Device(w http.ResponseWriter, r *http.Request) string { return ensureDevice(w, r) }

// DeviceOf: the request's device ("" — none yet)
func (x *Accounts) DeviceOf(r *http.Request) string { return deviceOf(r) }

// DeviceName: what the request's device is, as its User-Agent tells («Chrome · Windows», «Телевизор Samsung»)
func (x *Accounts) DeviceName(r *http.Request) string { return autoName(r.UserAgent()) }

// Discard takes back a user Create has just made, before anything was done as them (no session, no data of
// theirs): a module that could not use the name gives it back. An admin is never discarded.
//
// Only the very user Create made under that name goes (its key matched): a user of the same name made otherwise —
// by an admin, after this one was gone — stays.
func (x *Accounts) Discard(ctx context.Context, name string) error {
	x.a.saveMu.Lock()
	defer x.a.saveMu.Unlock()
	x.a.mu.Lock()
	u := x.a.users[name]
	key, made := x.a.made[name]
	delete(x.a.made, name)
	if u == nil || !made || u.Key != key {
		x.a.mu.Unlock()
		if u == nil {
			return nil
		}
		return fmt.Errorf("%s не был создан только что", name)
	}
	if u.Admin {
		x.a.mu.Unlock()
		return fmt.Errorf("%s — администратор", name)
	}
	delete(x.a.keys, u.Key)
	delete(x.a.users, name)
	x.a.mu.Unlock()
	ctx, stop := kept(ctx)
	defer stop()
	if err := x.a.store.DeleteKV(ctx, "user/"+name); err != nil {
		return err
	}
	x.a.log.Info("auth: user taken back", "user", name, "by", "module")
	return nil
}
