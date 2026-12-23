package core

import (
	"context"
	"fmt"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Guests' sessions do not pile up: one per device, for a limited time, so many an hour from an address.
func TestGuestsLimited(t *testing.T) {
	a, h := testAuth(t)
	bg := context.Background()
	const nginx, home = "192.168.1.2", "192.168.1.50"
	boss := call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	call(h, "POST", "/api/users/guest", `{"on":true}`, nginx, home, boss)
	count := func() (n int) {
		all, _ := a.store.KVPrefix(bg, "session/")
		for _, v := range all {
			if strings.Contains(string(v), "|guest|") {
				n++
			}
		}
		return n
	}
	guest := call(h, "POST", "/api/auth/guest", "", nginx, "203.0.113.7", nil).Result().Cookies()
	call(h, "POST", "/api/auth/guest", "", nginx, "203.0.113.7", guest)
	if count() != 1 {
		t.Fatalf("%d sessions of one device's guest", count())
	}
	for i := 2; i < guestsPerHour; i++ {
		if w := call(h, "POST", "/api/auth/guest", "", nginx, "203.0.113.7", nil); w.Code != 200 {
			t.Fatal(i, w.Code)
		}
	}
	if w := call(h, "POST", "/api/auth/guest", "", nginx, "203.0.113.7", nil); w.Code != 429 {
		t.Fatal("no limit", w.Code)
	}
	w := call(h, "POST", "/api/auth/guest", "", nginx, "203.0.113.8", nil)
	if w.Code != 200 {
		t.Fatal("another address", w.Code)
	}

	// one from when a guest's session was kept as long as a user's, and an ended one
	far, old := time.Now().Add(sessionLife).Unix(), time.Now().Add(-time.Hour).Unix()
	a.store.SetKV(bg, "session/far", []byte(strconv.FormatInt(far, 10)+"|guest|d1"))
	a.store.SetKV(bg, "session/boss", []byte(strconv.FormatInt(far, 10)+"|boss|d1"))
	a.store.SetKV(bg, "session/old", []byte(strconv.FormatInt(old, 10)+"|boss|d1"))
	if err := a.sweep(bg); err != nil {
		t.Fatal(err)
	}
	exp := func(k string) int64 {
		n, _ := strconv.ParseInt(strings.Split(a.kv(bg, "session/"+k), "|")[0], 10, 64)
		return n
	}
	if n := exp("far"); n < time.Now().Add(guestLife-time.Hour).Unix() || n > time.Now().Add(guestLife).Unix() {
		t.Fatal("a guest's old session", n)
	}
	if !strings.HasSuffix(a.kv(bg, "session/far"), "|guest|d1") || exp("boss") != far || a.kv(bg, "session/old") != "" {
		t.Fatal(a.kv(bg, "session/far"), exp("boss"), a.kv(bg, "session/old"))
	}
	if x := call(h, "GET", "/api/auth", "", nginx, "203.0.113.8", w.Result().Cookies()); !strings.Contains(x.Body.String(), `"guest":true`) {
		t.Fatal("a good session swept", x.Body)
	}
}

// A user's devices are not noted without limit, and what was set up by hand is kept.
func TestDevicesLimited(t *testing.T) {
	a, _ := testAuth(t)
	bg := context.Background()
	id := func(i int) string { return fmt.Sprintf("%032x", i) }
	now := time.Now().Unix()
	for i := range maxDevices {
		d := &Device{ID: id(i), Created: now - 1e6, Seen: now - 1e5 + int64(i), Users: map[string]int64{"ann": now}}
		switch i {
		case 0:
			d.NoHome = true
		case 1:
			d.Settings = []byte(`{}`)
		case 2:
			d.Kids = true
		case 3:
			d.Users["bob"] = now
		case 4:
			d.Name = "TV"
		}
		a.dev.list[d.ID] = d
		a.saveDevice(bg, d)
	}
	r := httptest.NewRequest("GET", "/", nil)
	a.touch(r, id(9000), "ann")
	a.touch(r, id(9001), "ann")
	if n := len(a.devicesOf("ann", false)); n != maxDevices {
		t.Fatal(n)
	}
	for _, i := range []int{0, 1, 2, 3, 4, 7, 9000, 9001} {
		if a.device(id(i)) == nil {
			t.Fatal("forgotten:", i)
		}
	}
	for _, i := range []int{5, 6} {
		if a.device(id(i)) != nil || a.kv(bg, "device/"+id(i)) != "" {
			t.Fatal("kept:", i)
		}
	}

	// one-off ones go; an unlinked one stays
	for i, noHome := range []bool{false, true} {
		d := &Device{ID: id(9100 + i), Created: now - 2e5, Seen: now - 2e5, Users: map[string]int64{}, NoHome: noHome}
		a.dev.list[d.ID] = d
		a.saveDevice(bg, d)
	}
	if err := a.sweep(bg); err != nil {
		t.Fatal(err)
	}
	if a.device(id(9100)) != nil || a.kv(bg, "device/"+id(9100)) != "" || a.device(id(9101)) == nil {
		t.Fatal("the one-off devices")
	}
}

// One IPv6 network is one client for the login codes: it does not take them all.
func TestPairPerNetwork(t *testing.T) {
	_, h := testAuth(t)
	setupBoss(t, h)
	n := 0
	for i := range 3 * pairPerIP {
		if call(h, "POST", "/api/auth/pair", "", fmt.Sprintf("[2001:db8:1:1::%x]", i+1), "", nil).Code == 200 {
			n++
		}
	}
	if n != pairPerIP {
		t.Fatalf("one /64 took %d codes", n)
	}
	if c := call(h, "POST", "/api/auth/pair", "", "[2001:db8:1:2::1]", "", nil).Code; c != 200 {
		t.Fatal("another network:", c)
	}
}

// Sessions read while their user is renamed go with the user: a new user of the old name never gets them.
func TestRenameWhileRead(t *testing.T) {
	a, _ := testAuth(t)
	bg := context.Background()
	a.createUser(bg, "boss", "secret1", true)
	if _, err := a.createUser(bg, "old", "secret1", false); err != nil {
		t.Fatal(err)
	}
	var toks []string
	for range 60 {
		w := httptest.NewRecorder()
		a.login(w, httptest.NewRequest("POST", "/", nil), "old")
		for _, c := range w.Result().Cookies() {
			if c.Name == sessionCookie {
				toks = append(toks, c.Value)
			}
		}
	}
	a.mu.Lock()
	a.sessions = map[string]session{} // a restart
	a.mu.Unlock()
	user := func(tok string) string {
		if u := a.tokenUser(httptest.NewRequest("GET", "/", nil), tok); u != nil {
			return u.Name
		}
		return ""
	}
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				user(toks[i%len(toks)])
			}
		}
	}()
	err := a.rename(bg, "old", "new")
	close(stop)
	<-done
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.createUser(bg, "old", "secret1", false); err != nil {
		t.Fatal(err)
	}
	for _, tok := range toks {
		if u := user(tok); u != "new" {
			t.Fatalf("a session of the renamed user is %q's", u)
		}
	}
}
