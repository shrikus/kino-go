package core

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// anna: a regular user logged in from outside, beside the first admin
func withAnna(t *testing.T) (a *Auth, h http.Handler, boss, anna jar) {
	t.Helper()
	a, h = testAuth(t)
	boss, anna = setupBoss(t, h), jar{}
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	if c, b := anna.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside); c != 200 {
		t.Fatal(c, b)
	}
	return a, h, boss, anna
}

func onDevice(j jar, dev string) []*http.Cookie {
	return []*http.Cookie{{Name: sessionCookie, Value: j[sessionCookie].Value}, {Name: deviceCookie, Value: dev}}
}

// storm: fn over and over from n goroutines while during runs
func storm(n int, fn func(i int), during func()) {
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			for {
				select {
				case <-stop:
					return
				default:
					fn(i)
				}
			}
		})
	}
	during()
	close(stop)
	wg.Wait()
}

// A device's record is read by some requests while others change it: a map shared between them ended the process.
func TestDeviceRecordShared(t *testing.T) {
	_, h, _, anna := withAnna(t)
	b, home := strings.Repeat("ab", 16), anna[deviceCookie].Value
	storm(16, func(i int) {
		if i%4 == 0 {
			call(h, "POST", "/api/devices/"+b+"/unlink", `{}`, tNginx, tOutside, onDevice(anna, home))
		} else {
			call(h, "GET", "/api/devices", ``, tNginx, tOutside, onDevice(anna, b))
		}
	}, func() { time.Sleep(1500 * time.Millisecond) })
}

// A login of one's own does not make guessing somebody else's password free; one's own mistakes are forgiven by it.
func TestLockoutOwnLogin(t *testing.T) {
	_, h, _, _ := withAnna(t)
	login := func(name, pw, ip string) int {
		c, _ := (jar{}).do(h, "POST", "/api/auth/login", `{"name":"`+name+`","password":"`+pw+`"}`, ip)
		return c
	}
	guess := func(name, ip string, n int) {
		var wg sync.WaitGroup
		for range n {
			wg.Go(func() { login(name, "guess-1", ip) })
		}
		wg.Wait()
	}
	guess("boss", tOutside, 4)
	if c := login("anna", "anna-123", tOutside); c != 200 {
		t.Fatalf("own login: %d", c)
	}
	guess("boss", tOutside, 1)
	if c := login("boss", "guess-2", tOutside); c != 429 {
		t.Fatalf("the sixth guess: %d", c)
	}
	const other = "198.51.100.9"
	for range 2 {
		guess("anna", other, 4)
		if c := login("anna", "anna-123", other); c != 200 {
			t.Fatalf("after mistakes of one's own: %d", c)
		}
	}
}

// A change of one's own under way does not undo what an admin did meanwhile.
func TestChangesDoNotUndo(t *testing.T) {
	a, h, boss, anna := withAnna(t)
	boss.doVia(h, "POST", "/api/users/anna", `{"admin":true}`, tNginx, tHome)
	avatar := func(int) {
		call(h, "POST", "/api/auth/avatar", `{"avatar":"a:b"}`, tNginx, tOutside, onDevice(anna, anna[deviceCookie].Value))
	}
	storm(8, avatar, func() {
		time.Sleep(50 * time.Millisecond)
		boss.doVia(h, "POST", "/api/users/anna", `{"admin":false}`, tNginx, tHome)
		time.Sleep(100 * time.Millisecond)
	})
	if a.user("anna").Admin {
		t.Fatal("an admin again")
	}
	storm(8, avatar, func() {
		time.Sleep(50 * time.Millisecond)
		if c, b := boss.doVia(h, "DELETE", "/api/users/anna", ``, tNginx, tHome); c != 200 {
			t.Error(c, b)
		}
		time.Sleep(100 * time.Millisecond)
	})
	if _, kept, _ := a.store.KV(context.Background(), "user/anna"); kept || a.user("anna") != nil {
		t.Fatal("back after being removed")
	}
}

// A new password ends copied cookies and codes confirmed before; the device it was changed on stays logged in.
func TestPasswordEndsCopies(t *testing.T) {
	_, h, _, anna := withAnna(t)
	copied := onDevice(anna, anna[deviceCookie].Value)
	const thief = "198.51.100.7"
	tv := jar{}
	_, b := tv.do(h, "POST", "/api/auth/pair", ``, thief)
	field := func(name string) string {
		_, x, _ := strings.Cut(b, `"`+name+`":"`)
		x, _, _ = strings.Cut(x, `"`)
		return x
	}
	if w := call(h, "POST", "/api/pair", `{"code":"`+field("code")+`"}`, tNginx, thief, copied); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if c, b := anna.do(h, "POST", "/api/auth/password", `{"old":"anna-123","new":"anna-456"}`, tOutside); c != 200 {
		t.Fatal(c, b)
	}
	if _, who := anna.do(h, "GET", "/m/x/who", ``, tOutside); who != "who:anna" {
		t.Fatalf("logged out where it was changed: %s", who)
	}
	if w := call(h, "GET", "/m/x/who", "", tNginx, thief, copied); w.Code != 401 {
		t.Fatalf("copied cookies: %d %s", w.Code, w.Body)
	}
	if _, st := tv.do(h, "GET", "/api/auth/pair/"+field("token"), ``, thief); !strings.Contains(st, "gone") {
		t.Fatalf("a code confirmed before: %s", st)
	}
}

// A user's request is not sent to this server's own site, where it would be the home network's owner.
func TestOwnSite(t *testing.T) {
	was := own.Load()
	t.Cleanup(func() { own.Store(was) })
	setOwnSite(":9118", "https://kino.example.com", func(context.Context) []string { return []string{"kino.example.com", "localhost"} })
	for addr, want := range map[string]bool{
		"kino.example.com:443": true, "KINO.example.com.:80": true, "kino.example.com:9118": true,
		"kino.example.com:8090": false, // a TorrServer at the same name
		"127.0.0.1:443":         true,  // what a name of ours resolves to
		"203.0.113.9:9118":      true, "203.0.113.9:443": false, "tracker.example.org:443": false,
	} {
		if got := OwnSite(context.Background(), addr); got != want {
			t.Errorf("%s: %v", addr, got)
		}
	}
	if _, err := DialOut(&net.Dialer{})(context.Background(), "tcp", "kino.example.com:443"); err != ErrPrivate {
		t.Errorf("dialled: %v", err)
	}
	for _, addr := range []string{"127.0.0.1:80", "169.254.169.254:80", "[::1]:80"} {
		if RefuseOwn("tcp", addr, nil) == nil {
			t.Errorf("an admin's list reaches %s", addr)
		}
	}
	if err := RefuseOwn("tcp", "10.250.250.250:80", nil); err != nil {
		t.Errorf("the home network: %v", err)
	}
}
