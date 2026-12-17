package core

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"
)

// DNS rebinding: a page of another site whose name was pointed at the server's home address reaches it from a
// browser at home with the site's name as the Host — the home network's pass is not for it
func TestRebindingNoHomePass(t *testing.T) {
	a, h := testAuth(t)
	const home = "192.168.1.50"
	evil := []string{"Host", "rebind.attacker.example"}
	// no first user can be set from it
	if w := call(h, "POST", "/api/auth/setup", `{"password":"secret-1"}`, home, "", nil, evil...); w.Code != 403 {
		t.Fatalf("setup by a foreign name: %d", w.Code)
	}
	if _, err := a.createUser(context.Background(), "boss", "secret-1", true); err != nil {
		t.Fatal(err)
	}
	// by the home name the pass works
	if w := call(h, "GET", "/m/x/who", "", home, "", nil); w.Body.String() != "who:boss" {
		t.Fatalf("home by its name: %d %s", w.Code, w.Body)
	}
	// by the foreign name: a cookie comes (any visit gets one), but no user, no device, no state change
	j := jar{}
	if c, b := j.do(h, "GET", "/m/x/who", "", home, evil...); c != 401 {
		t.Fatalf("rebound GET: %d %s", c, b)
	}
	if c, _ := j.do(h, "GET", "/api/auth", "", home, evil...); c != 200 {
		t.Fatalf("auth state: %d", c)
	}
	if id := j[deviceCookie]; id == nil || a.device(id.Value) != nil {
		t.Fatalf("a rebound page made a device record")
	}
	if c, _ := j.do(h, "POST", "/api/users", `{"name":"evil","password":"secret-9","admin":true}`, home, evil...); c != 401 {
		t.Fatalf("rebound POST: %d", c)
	}
	if a.user("evil") != nil {
		t.Fatal("a rebound page made an admin")
	}
	_, b := j.do(h, "GET", "/api/auth", "", home, evil...)
	if !strings.Contains(b, `"lan":false`) || !strings.Contains(b, `"lan_foreign_host":true`) {
		t.Fatalf("auth by a foreign name: %s", b)
	}
	// a name the admin lists is the server's
	login := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, "203.0.113.7", "", nil)
	if login.Code != 200 {
		t.Fatalf("login: %d", login.Code)
	}
	s := login.Result().Cookies()
	if w := call(h, "POST", "/api/auth/lan", `{"hosts":["https://Kino.Example.org:8443/x"," media.example.net "]}`, "203.0.113.7", "", s); w.Code != 200 ||
		!strings.Contains(w.Body.String(), `"kino.example.org"`) {
		t.Fatalf("hosts: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", "/m/x/who", "", home, "", nil, "Host", "kino.example.org"); w.Body.String() != "who:boss" {
		t.Fatalf("a listed name: %s", w.Body)
	}
	if w := call(h, "GET", "/m/x/who", "", home, "", nil, evil...); w.Code != 401 {
		t.Fatalf("an unlisted name: %d", w.Code)
	}
	// the list is an admin's (with a session) to change
	if w := call(h, "POST", "/api/auth/lan", `{"hosts":["rebind.attacker.example"]}`, home, "", nil); w.Code != 401 {
		t.Fatalf("hosts by the home pass: %d", w.Code)
	}
	if w := call(h, "POST", "/api/auth/lan", `{"hosts":["a b"]}`, "203.0.113.7", "", s); w.Code != 400 {
		t.Fatalf("a bad name: %d", w.Code)
	}
}

// a proxy at home that rewrites Host (nginx's default: the upstream's address) — the rebound page's request arrives
// by an address, its Origin still names the page's site: no state change by the home pass from it, even with an
// X-Forwarded-Host the page set itself
func TestRebindingThroughProxy(t *testing.T) {
	a, h := testAuth(t)
	if _, err := a.createUser(context.Background(), "boss", "secret-1", true); err != nil {
		t.Fatal(err)
	}
	const home = "192.168.1.50"
	byAddr := []string{"Host", "192.168.1.10:9118"}
	j := jar{}
	for i := 0; i < 2; i++ { // the cookie, then the record (it came back)
		if c, _ := j.do(h, "GET", "/api/auth", "", home, byAddr...); c != 200 {
			t.Fatalf("visit: %d", c)
		}
	}
	if id := j[deviceCookie]; id == nil || a.device(id.Value) == nil {
		t.Fatal("no device by the home address")
	}
	evil := append(append([]string{}, byAddr...), "Origin", "http://rebind.attacker.example", "X-Forwarded-Host", "rebind.attacker.example")
	if c, b := j.do(h, "POST", "/api/users", `{"name":"evil","password":"secret-9","admin":true}`, home, evil...); c != 401 && c != 403 {
		t.Fatalf("rebound POST through a proxy: %d %s", c, b)
	}
	if a.user("evil") != nil {
		t.Fatal("a rebound page made an admin")
	}
	// the server's own page by its address changes state as before
	own := append(append([]string{}, byAddr...), "Origin", "http://192.168.1.10:9118")
	if c, b := j.do(h, "POST", "/api/users", `{"name":"kid","password":"secret-2"}`, home, own...); c != 200 {
		t.Fatalf("own page: %d %s", c, b)
	}
}

func TestOwnHost(t *testing.T) {
	a, _ := testAuth(t)
	a.public = "https://kino.example.com"
	for host, want := range map[string]bool{
		"192.168.1.5:9118": true, "[fd00::5]:9118": true, "kino": true, "nas.local": true, "kino.lan": true,
		"box.home.arpa": true, "localhost:9118": true, "kino.example.com": true, "KINO.EXAMPLE.COM.": true,
		"kino.example.com.attacker.example": false, "attacker.example": false, "192.168.1.5.nip.io": false,
	} {
		r := httptestRequest(host)
		if got := a.ownHost(r); got != want {
			t.Errorf("ownHost(%q) = %v", host, got)
		}
	}
}

func httptestRequest(host string) *http.Request {
	r, _ := http.NewRequest("GET", "http://x/", nil)
	r.Host = host
	return r
}

// two creates of one name at once: one wins, the other is told it is taken (never two people on one user)
func TestCreateUserRace(t *testing.T) {
	a, _ := testAuth(t)
	ctx := context.Background()
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, errs[i] = a.createUser(ctx, "same", "secret-1", false)
		}(i)
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		if err == nil {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("created %d times: %v", ok, errs)
	}
}

// Accounts.Create at once for names that come out the same ("user"): each gets a name of its own
func TestAccountsCreateRace(t *testing.T) {
	a, _ := testAuth(t)
	x := &Accounts{a}
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	names := map[string]int{}
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			n, err := x.Create(ctx, "🙂")
			if err != nil {
				t.Error(err)
				return
			}
			mu.Lock()
			names[n]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(names) != 4 {
		t.Fatalf("names: %v", names)
	}
	for n, c := range names {
		if c != 1 {
			t.Fatalf("%s given %d times", n, c)
		}
	}
}

// Discard takes back only the user Create made: one of the same name made otherwise stays
func TestDiscardExact(t *testing.T) {
	a, _ := testAuth(t)
	x := &Accounts{a}
	ctx := context.Background()
	n, err := x.Create(ctx, "ann")
	if err != nil {
		t.Fatal(err)
	}
	// gone, then made again by an admin under the same name
	if err := x.Discard(ctx, n); err != nil || a.user(n) != nil {
		t.Fatalf("discard: %v", err)
	}
	if _, err := a.createUser(ctx, n, "secret-1", false); err != nil {
		t.Fatal(err)
	}
	if err := x.Discard(ctx, n); err == nil || a.user(n) == nil {
		t.Fatalf("an admin's user was discarded: %v", err)
	}
	if _, err := a.createUser(ctx, "boss", "secret-1", true); err != nil {
		t.Fatal(err)
	}
	if err := x.Discard(ctx, "boss"); err == nil || a.user("boss") == nil {
		t.Fatal("an admin was discarded")
	}
}

// a new password ends the user's sessions on other devices; the device that changed it stays logged in
func TestPasswordEndsSessions(t *testing.T) {
	a, h := testAuth(t)
	const out = "203.0.113.7"
	ctx := context.Background()
	a.createUser(ctx, "boss", "secret-1", true)
	a.createUser(ctx, "ann", "secret-1", false)
	phone, laptop, adminJar := jar{}, jar{}, jar{}
	for _, j := range []jar{phone, laptop} {
		if c, _ := j.do(h, "POST", "/api/auth/login", `{"name":"ann","password":"secret-1"}`, out); c != 200 {
			t.Fatal("login")
		}
	}
	oldKey := a.user("ann").Key
	if c, _ := laptop.do(h, "POST", "/api/auth/password", `{"old":"secret-1","new":"secret-2"}`, out); c != 200 {
		t.Fatal("password")
	}
	// the /dl key is new: the old one (read by a stolen session) no longer is anybody's
	if _, ok := a.UserByKey(oldKey); ok {
		t.Fatal("the old key still works")
	}
	if v, ok := a.UserByKey(a.user("ann").Key); !ok || v.Name != "ann" {
		t.Fatal("the new key")
	}
	if c, _ := laptop.do(h, "GET", "/m/x/ping", "", out); c != 200 {
		t.Fatalf("this device after the change: %d", c)
	}
	if c, _ := phone.do(h, "GET", "/m/x/ping", "", out); c != 401 {
		t.Fatalf("another device after the change: %d", c)
	}
	// an admin sets ann's password: all of ann's sessions end
	adminJar.do(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, out)
	if c, b := adminJar.do(h, "POST", "/api/users/ann", `{"password":"secret-3"}`, out); c != 200 {
		t.Fatalf("admin password: %d %s", c, b)
	}
	if c, _ := laptop.do(h, "GET", "/m/x/ping", "", out); c != 401 {
		t.Fatalf("ann after the admin's change: %d", c)
	}
	if c, _ := adminJar.do(h, "GET", "/m/x/ping", "", out); c != 200 {
		t.Fatalf("the admin: %d", c)
	}
}

// a burst of wrong passwords sent at once gets no more tries than sent one by one
func TestLoginBurst(t *testing.T) {
	a, h := testAuth(t)
	a.createUser(context.Background(), "boss", "secret-1", true)
	var wg sync.WaitGroup
	codes := make([]int, 12)
	for i := range codes {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			codes[i] = call(h, "POST", "/api/auth/login", `{"name":"boss","password":"nope"}`, "203.0.113.9", "", nil).Code
		}(i)
	}
	wg.Wait()
	tried := 0
	for _, c := range codes {
		if c == 403 {
			tried++
		}
	}
	if tried > maxTries {
		t.Fatalf("%d passwords checked: %v", tried, codes)
	}
	// resting now: even the right one waits
	if c := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, "203.0.113.9", "", nil).Code; c != 429 {
		t.Fatalf("after the burst: %d", c)
	}
	// an IPv6 home line is one: another address of the same /64 rests too
	for i := 0; i < maxTries+1; i++ {
		call(h, "POST", "/api/auth/login", `{"name":"boss","password":"nope"}`, fmt.Sprintf("2001:db8:1:2::%x", i+1), "", nil)
	}
	if c := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, "2001:db8:1:2::ff", "", nil).Code; c != 429 {
		t.Fatalf("same /64: %d", c)
	}
}

// settings are kept for a user's own device; a guest's are not, and made-up devices stop at the cap
func TestDeviceSettingsOwn(t *testing.T) {
	a, h := testAuth(t)
	const out = "203.0.113.7"
	a.createUser(context.Background(), "ann", "secret-1", false)
	a.store.SetKV(context.Background(), "guest", []byte("1"))
	g := jar{}
	g.do(h, "POST", "/api/auth/guest", ``, out)
	if c, _ := g.do(h, "PUT", "/api/device", `{"settings":{"device":{}}}`, out); c != 403 {
		t.Fatalf("a guest's settings: %d", c)
	}
	j := jar{}
	j.do(h, "POST", "/api/auth/login", `{"name":"ann","password":"secret-1"}`, out)
	if c, _ := j.do(h, "PUT", "/api/device", `{"settings":{"device":{}}}`, out); c != 200 {
		t.Fatalf("own device: %d", c)
	}
	// a script making up a device each time: stopped at the cap
	sess := j[sessionCookie]
	codes := map[int]int{}
	for i := 0; i < maxDevicesWithSettings+5; i++ {
		k := jar{sessionCookie: sess, deviceCookie: &http.Cookie{Name: deviceCookie, Value: fmt.Sprintf("%032x", i+1)}}
		c, _ := k.do(h, "PUT", "/api/device", `{"settings":{"device":{}}}`, out)
		codes[c]++
	}
	if codes[429] == 0 || a.settingsDevices("ann") > maxDevicesWithSettings {
		t.Fatalf("no cap: %v, %d devices", codes, a.settingsDevices("ann"))
	}
	// the same box as a guest afterwards: ann's settings are not handed to it
	j.do(h, "POST", "/api/auth/logout", ``, out)
	j.do(h, "POST", "/api/auth/guest", ``, out)
	if c, b := j.do(h, "GET", "/api/device", "", out); c != 200 || !strings.Contains(b, `"settings":null`) {
		t.Fatalf("a guest on ann's box: %d %s", c, b)
	}
}

// no hash slot within hashWait: the login answers busy and the try is not counted
func TestLoginBusy(t *testing.T) {
	a, h := testAuth(t)
	a.createUser(context.Background(), "boss", "secret-1", true)
	was := hashWait
	hashWait = 50 * time.Millisecond
	defer func() { hashWait = was }()
	for i := 0; i < cap(hashSlots); i++ {
		hashSlots <- struct{}{}
	}
	for i := 0; i < maxTries+2; i++ {
		if w := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, "203.0.113.11", "", nil); w.Code != 503 {
			t.Fatalf("busy: %d", w.Code)
		}
	}
	for i := 0; i < cap(hashSlots); i++ {
		<-hashSlots
	}
	if w := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, "203.0.113.11", "", nil); w.Code != 200 {
		t.Fatalf("after the flood: %d (busy answers counted as tries?)", w.Code)
	}
}

// two renames of one user at once: one of them, never two users with one key and password
func TestRenameRace(t *testing.T) {
	a, _ := testAuth(t)
	ctx := context.Background()
	a.createUser(ctx, "ann", "secret-1", false)
	for round := 0; round < 20; round++ {
		from := "ann"
		if round > 0 {
			for _, u := range a.usersSorted() {
				if u.Name != "ann" && !u.Admin {
					from = u.Name
				}
			}
		}
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				a.rename(ctx, from, fmt.Sprintf("r%d_%d", round, i))
			}(i)
		}
		wg.Wait()
		if n := len(a.usersSorted()); n != 1 {
			t.Fatalf("round %d: %d users", round, n)
		}
	}
}
