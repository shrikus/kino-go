package core

// Accounts: what a module that logs devices in by its own means (the Telegram bot: modules/telegram) may do with the
// users — read them, add one, and log the asking device in exactly as a password or a pairing code does (a session
// of its own, the device's list of users, its cookies).

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"strings"
)

type Accounts struct{ a *Auth }

// Accounts: the users, for a module that logs devices in
func (h *Host) Accounts() *Accounts { return &Accounts{h.app.auth} }

// Account: a user as a module sees them
type Account struct {
	Name  string
	Admin bool
	Kids  bool
}

func account(u *User) Account { return Account{Name: u.Name, Admin: u.Admin, Kids: u.Kids} }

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
			name = cutRunes(base, 32-len(suffix)) + suffix
		}
		if !validName(name) || x.a.user(name) != nil {
			continue
		}
		b := make([]byte, 18)
		rand.Read(b)
		if _, err := x.a.createUser(ctx, name, base64.RawURLEncoding.EncodeToString(b), false); err != nil {
			return "", err
		}
		x.a.log.Info("auth: user added", "user", name, "by", "module")
		return name, nil
	}
	return "", fmt.Errorf("нет свободного имени для %q", wanted)
}

// nameFrom: wanted as a user name — the letters, digits, «.», «-», «_» it has, spaces as «_», at most 32; "user"
// when nothing is left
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
	s := strings.Trim(cutRunes(b.String(), 32), "_.-")
	if s == "" || strings.EqualFold(s, GuestName) {
		return "user"
	}
	return s
}

func cutRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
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
