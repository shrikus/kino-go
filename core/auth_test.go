package core

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func testAuth(t *testing.T) (*Auth, http.Handler) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	a := newAuth(NewStore(db, t.TempDir(), "core.auth"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	mux := http.NewServeMux()
	a.routes(mux)
	mux.HandleFunc("GET /m/x/ping", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("pong")) })
	who := func(w http.ResponseWriter, r *http.Request) {
		v, _ := ViewerOf(r.Context())
		w.Write([]byte("who:" + v.Name))
	}
	mux.HandleFunc("GET /m/x/who", who)
	mux.HandleFunc("GET /dl/who", who)
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("page")) })
	return a, a.wrap(mux)
}

// call makes a request from addr (the direct peer) with an optional X-Real-IP and cookie; a body goes as JSON, as
// the client sends it
func call(h http.Handler, method, path, body, addr, realIP string, cookies []*http.Cookie, headers ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr = addr + ":5000"
	r.Host = "kino:9118" // the server by its home name (a "Host" header below gives another)
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(headers); i += 2 {
		if headers[i] == "Host" {
			r.Host = headers[i+1]
			continue
		}
		r.Header.Set(headers[i], headers[i+1])
	}
	if realIP != "" {
		r.Header.Set("X-Real-IP", realIP)
	}
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// Making an account of one's own: only while an admin has it on, a regular user, so many an hour.
func TestSignup(t *testing.T) {
	a, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	sign := func(ip, name, pw string) *httptest.ResponseRecorder {
		return call(h, "POST", "/api/auth/signup", `{"name":"`+name+`","password":"`+pw+`"}`, nginx, ip, nil)
	}
	if w := sign(outside, "ann", "secret-12"); w.Code != 403 {
		t.Fatalf("before the setup: %d", w.Code)
	}
	boss := call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	if w := sign(outside, "ann", "secret-12"); w.Code != 403 {
		t.Fatalf("while off: %d", w.Code)
	}
	if w := call(h, "POST", "/api/users/signup", `{"on":true}`, nginx, outside, nil); w.Code != 401 {
		t.Fatalf("switched on by nobody: %d", w.Code)
	}
	if w := call(h, "POST", "/api/users/signup", `{"on":true}`, nginx, outside, boss); w.Code != 200 {
		t.Fatalf("switch: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", "/api/auth", "", nginx, outside, nil); !strings.Contains(w.Body.String(), `"signup":true`) {
		t.Fatalf("state: %s", w.Body)
	}
	for _, x := range []struct {
		name, pw string
		code     int
	}{{"BOSS", "secret-12", 409}, {"ann", "short", 400}, {"a b", "secret-12", 400}, {"guest", "secret-12", 400}} {
		if w := sign(outside, x.name, x.pw); w.Code != x.code {
			t.Fatalf("%s: %d %s", x.name, w.Code, w.Body)
		}
	}
	w := sign(outside, "ann", "secret-12")
	if w.Code != 200 || a.user("ann") == nil || a.user("ann").Admin {
		t.Fatalf("signup: %d %s", w.Code, w.Body)
	}
	if x := call(h, "GET", "/m/x/who", "", nginx, outside, w.Result().Cookies()); x.Body.String() != "who:ann" {
		t.Fatalf("not logged in: %s", x.Body)
	}
	if w := call(h, "POST", "/api/auth/login", `{"name":"ann","password":"secret-12"}`, nginx, outside, nil); w.Code != 200 {
		t.Fatalf("login: %d", w.Code)
	}
	for i, code := range []int{200, 200, 429} { // ann was the first of three
		if w := sign(outside, "bob"+strconv.Itoa(i), "secret-12"); w.Code != code {
			t.Fatalf("%d from one address: %d %s", i+2, w.Code, w.Body)
		}
	}
	if w := sign("203.0.113.8", "eve", "secret-12"); w.Code != 200 {
		t.Fatalf("another address: %d %s", w.Code, w.Body)
	}
	a.mu.Lock()
	a.signed[""].n = signupsPerHour
	a.mu.Unlock()
	if w := sign("203.0.113.9", "zed", "secret-12"); w.Code != 429 {
		t.Fatalf("above the hour's: %d", w.Code)
	}
}

// An account a module made has a password nobody knows: its first is set without the old one, by a session of its own;
// after that the old one is asked for as usual. The other devices stay logged in.
func TestFirstPassword(t *testing.T) {
	a, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil)
	x := &Accounts{a}
	name, err := x.Create(context.Background(), "ann")
	if err != nil {
		t.Fatal(err)
	}
	enter := func() []*http.Cookie {
		w := httptest.NewRecorder()
		if err := x.Login(w, httptest.NewRequest("POST", "/", nil), name, "test"); err != nil {
			t.Fatal(err)
		}
		return w.Result().Cookies()
	}
	tv, phone := enter(), enter()
	state := func(c []*http.Cookie) bool {
		return strings.Contains(call(h, "GET", "/api/auth", "", nginx, outside, c).Body.String(), `"no_pass":true`)
	}
	set := func(body string, c []*http.Cookie) int {
		return call(h, "POST", "/api/auth/password", body, nginx, outside, c).Code
	}
	if !state(phone) {
		t.Fatal("not told that there is no password")
	}
	if c := set(`{"new":"short"}`, phone); c != 400 {
		t.Fatalf("short: %d", c)
	}
	if c := set(`{"new":"secret-22"}`, phone); c != 200 {
		t.Fatalf("the first: %d", c)
	}
	if state(phone) || !strings.Contains(call(h, "GET", "/m/x/who", "", nginx, outside, tv).Body.String(), "who:ann") {
		t.Fatal("still no password, or the TV is logged out")
	}
	if w := call(h, "POST", "/api/auth/login", `{"name":"ann","password":"secret-22"}`, nginx, outside, nil); w.Code != 200 {
		t.Fatalf("login: %d", w.Code)
	}
	if c := set(`{"new":"secret-33"}`, phone); c != 403 {
		t.Fatalf("the second without the old one: %d", c)
	}
	// an admin is never let to
	if x.NoPassword(context.Background(), "boss"); a.user("boss").NoPass {
		t.Fatal("an admin")
	}
}

func TestPasswordHash(t *testing.T) {
	h, err := hashPassword("secret-1")
	if err != nil {
		t.Fatal(err)
	}
	if !checkPassword(h, "secret-1") || checkPassword(h, "secret-2") || checkPassword("", "") {
		t.Fatal("password check is wrong")
	}
}

func TestAuthFlow(t *testing.T) {
	_, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"

	// the page is open, the API is not — from outside
	if w := call(h, "GET", "/", "", nginx, outside, nil); w.Code != 200 {
		t.Fatalf("page: %d", w.Code)
	}
	if w := call(h, "GET", "/m/x/ping", "", nginx, outside, nil); w.Code != 401 {
		t.Fatalf("api from outside: %d", w.Code)
	}
	// .torrent links: with a key it is the module's business, without one they need a session
	if w := call(h, "GET", "/dl/who?apikey=k", "", nginx, outside, nil); w.Code != 200 {
		t.Fatalf("a link with a key: %d", w.Code)
	}
	if w := call(h, "GET", "/dl/who", "", nginx, outside, nil); w.Code != 401 {
		t.Fatalf("a link without a key from outside: %d", w.Code)
	}
	// a direct peer from outside cannot claim a home address
	if w := call(h, "GET", "/m/x/ping", "", outside, home, nil); w.Code != 401 {
		t.Fatalf("spoofed home address: %d", w.Code)
	}
	// before the first user there is nobody for the home network to act as: the client asks for the setup
	if w := call(h, "GET", "/m/x/ping", "", nginx, home, nil); w.Code != 401 {
		t.Fatalf("api from home before the setup: %d", w.Code)
	}
	// the first password is set from home only
	if w := call(h, "POST", "/api/auth/setup", `{"password":"secret-1"}`, nginx, outside, nil); w.Code != 403 {
		t.Fatalf("setup from outside: %d", w.Code)
	}
	if w := call(h, "POST", "/api/auth/setup", `{"password":"secret-1"}`, nginx, home, nil); w.Code != 200 {
		t.Fatalf("setup from home: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/auth/setup", `{"password":"other-2"}`, nginx, home, nil); w.Code != 403 {
		t.Fatalf("second setup: %d", w.Code)
	}
	// the home network passes now (trusted by default), as the admin
	if w := call(h, "GET", "/m/x/ping", "", nginx, home, nil); w.Code != 200 {
		t.Fatalf("api from home: %d", w.Code)
	}
	// a wrong password, then the right one from outside gives a working session
	if w := call(h, "POST", "/api/auth/login", `{"password":"nope"}`, nginx, outside, nil); w.Code != 403 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	w := call(h, "POST", "/api/auth/login", `{"password":"secret-1"}`, nginx, outside, nil)
	if w.Code != 200 || len(w.Result().Cookies()) == 0 {
		t.Fatalf("login: %d", w.Code)
	}
	session := w.Result().Cookies()
	if w := call(h, "GET", "/m/x/ping", "", nginx, outside, session); w.Code != 200 {
		t.Fatalf("api with a session: %d", w.Code)
	}
	// the home network can be made to log in too
	if w := call(h, "POST", "/api/auth/lan", `{"trusted":false}`, nginx, home, nil); w.Code != 401 {
		t.Fatalf("lan switch without a session: %d", w.Code)
	}
	if w := call(h, "POST", "/api/auth/lan", `{"trusted":false}`, nginx, outside, session); w.Code != 200 {
		t.Fatalf("lan switch: %d", w.Code)
	}
	if w := call(h, "GET", "/m/x/ping", "", nginx, home, nil); w.Code != 401 {
		t.Fatalf("home after lan off: %d", w.Code)
	}
	// logout ends the session
	call(h, "POST", "/api/auth/logout", "", nginx, outside, session)
	if w := call(h, "GET", "/m/x/ping", "", nginx, outside, session); w.Code != 401 {
		t.Fatalf("api after logout: %d", w.Code)
	}
}

func TestUsers(t *testing.T) {
	a, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil)
	login := func(body string) []*http.Cookie {
		w := call(h, "POST", "/api/auth/login", body, nginx, outside, nil)
		if w.Code != 200 {
			t.Fatalf("login %s: %d %s", body, w.Code, w.Body)
		}
		return w.Result().Cookies()
	}
	boss := login(`{"password":"secret-1"}`) // the only user: the password is enough
	if w := call(h, "POST", "/api/users", `{"name":"anna","password":"anna-1"}`, nginx, outside, boss); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/auth/login", `{"password":"anna-1"}`, nginx, outside, nil); w.Code != 403 {
		t.Fatalf("two users: a login needs a name: %d", w.Code)
	}
	anna := login(`{"name":"anna","password":"anna-1"}`)
	if w := call(h, "GET", "/api/users", "", nginx, outside, anna); w.Code != 403 {
		t.Fatalf("users for a non-admin: %d", w.Code)
	}
	// each user's own data
	call(h, "PUT", "/api/me/history", `[1,2]`, nginx, outside, anna)
	if w := call(h, "GET", "/api/me/history", "", nginx, outside, anna); w.Body.String() != "[1,2]" {
		t.Fatalf("anna history: %s", w.Body)
	}
	if w := call(h, "GET", "/api/me/history", "", nginx, outside, boss); w.Body.String() != "null" {
		t.Fatalf("boss sees anna's history: %s", w.Body)
	}
	// an admin reads somebody's history (their card); a user does not
	if w := call(h, "GET", "/api/users/anna/history", "", nginx, outside, boss); w.Body.String() != "[1,2]" {
		t.Fatalf("admin reads anna's history: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", "/api/users/boss/history", "", nginx, outside, anna); w.Code != 403 {
		t.Fatalf("a user reads another's history: %d", w.Code)
	}
	if w := call(h, "GET", "/api/users/nobody/history", "", nginx, outside, boss); w.Code != 404 {
		t.Fatalf("history of nobody: %d", w.Code)
	}
	// a key acts as its user
	g := a.user("anna")
	if v, ok := a.UserByKey(g.Key); !ok || v.Name != "anna" || v.Admin {
		t.Fatalf("by key: %+v %v", v, ok)
	}
	// the last admin stays
	if w := call(h, "DELETE", "/api/users/boss", "", nginx, outside, boss); w.Code != 400 {
		t.Fatalf("delete self: %d", w.Code)
	}
	if w := call(h, "DELETE", "/api/users/anna", "", nginx, outside, boss); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
	if w := call(h, "GET", "/m/x/ping", "", nginx, outside, anna); w.Code != 401 {
		t.Fatalf("a removed user's session: %d", w.Code)
	}
	if _, ok := a.UserByKey(g.Key); ok {
		t.Fatal("a removed user's key still works")
	}
}

// An install from before users: its password becomes the admin's; its sessions end (whoever knew the one password
// logs in again as a user).
func TestOldPassword(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := NewStore(db, t.TempDir(), "core.auth")
	hash, _ := hashPassword("old-pass")
	st.SetKV(t.Context(), "password", []byte(hash))
	st.SetKV(t.Context(), "session/"+tokenKey("tok"), []byte("4102444800"))
	a := newAuth(st, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if u := a.user("admin"); u == nil || !u.Admin || !checkPassword(u.Hash, "old-pass") {
		t.Fatalf("admin: %+v", u)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: "tok"})
	if u := a.sessionUser(r); u != nil {
		t.Fatalf("an old session still works: %+v", u)
	}
}

func TestGuest(t *testing.T) {
	_, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil)
	if w := call(h, "POST", "/api/auth/guest", "", nginx, outside, nil); w.Code != 403 {
		t.Fatalf("guest while off: %d", w.Code)
	}
	boss := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, nginx, outside, nil).Result().Cookies()
	call(h, "POST", "/api/users/guest", `{"on":true}`, nginx, outside, boss)
	if w := call(h, "POST", "/api/users", `{"name":"Guest","password":"x-123456"}`, nginx, outside, boss); w.Code != 400 {
		t.Fatalf("the guest name taken by a user: %d", w.Code)
	}
	w := call(h, "POST", "/api/auth/guest", "", nginx, outside, nil)
	if w.Code != 200 {
		t.Fatalf("guest login: %d", w.Code)
	}
	guest := w.Result().Cookies()
	if w := call(h, "GET", "/api/auth", "", nginx, outside, guest); !strings.Contains(w.Body.String(), `"guest":true`) {
		t.Fatalf("guest state: %s", w.Body)
	}
	call(h, "PUT", "/api/me/settings", `{"x":1}`, nginx, outside, guest)
	if w := call(h, "GET", "/api/me/settings", "", nginx, outside, guest); w.Body.String() != "null" {
		t.Fatalf("a guest's settings kept: %s", w.Body)
	}
	call(h, "POST", "/api/users/guest", `{"on":false}`, nginx, outside, boss)
	if w := call(h, "GET", "/m/x/ping", "", nginx, outside, guest); w.Code != 401 {
		t.Fatalf("guest after switching off: %d", w.Code)
	}
}

// A device remembers everyone who logged in on it: switching asks for no password, logging out goes on with another.
func TestSwitch(t *testing.T) {
	_, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	w := call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1","guest":true}`, nginx, home, nil)
	jar := w.Result().Cookies()
	merge := func(old, nw []*http.Cookie) []*http.Cookie {
		m := map[string]*http.Cookie{}
		for _, c := range old {
			m[c.Name] = c
		}
		for _, c := range nw {
			if c.MaxAge < 0 {
				delete(m, c.Name)
			} else {
				m[c.Name] = c
			}
		}
		out := []*http.Cookie{}
		for _, c := range m {
			out = append(out, c)
		}
		return out
	}
	if w := call(h, "GET", "/api/auth", "", nginx, outside, jar); !strings.Contains(w.Body.String(), `"guest":true`) {
		t.Fatalf("the guest login from the setup: %s", w.Body)
	}
	call(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, nginx, outside, jar)
	jar = merge(jar, call(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, nginx, outside, jar).Result().Cookies())
	if w := call(h, "GET", "/api/auth", "", nginx, outside, jar); !strings.Contains(w.Body.String(), `"accounts":["boss","anna"]`) ||
		!strings.Contains(w.Body.String(), `"name":"anna"`) {
		t.Fatalf("two on the device, anna current: %s", w.Body)
	}
	jar = merge(jar, call(h, "POST", "/api/auth/switch", `{"name":"boss"}`, nginx, outside, jar).Result().Cookies())
	if w := call(h, "GET", "/api/auth", "", nginx, outside, jar); !strings.Contains(w.Body.String(), `"name":"boss"`) {
		t.Fatalf("switched to boss: %s", w.Body)
	}
	if w := call(h, "POST", "/api/auth/switch", `{"name":"nobody"}`, nginx, outside, jar); w.Code != 403 {
		t.Fatalf("switch to a stranger: %d", w.Code)
	}
	jar = merge(jar, call(h, "POST", "/api/auth/logout", "", nginx, outside, jar).Result().Cookies())
	if w := call(h, "GET", "/api/auth", "", nginx, outside, jar); !strings.Contains(w.Body.String(), `"name":"anna"`) ||
		!strings.Contains(w.Body.String(), `"accounts":["anna"]`) {
		t.Fatalf("after boss left, anna goes on: %s", w.Body)
	}
}

// A renamed user keeps their sessions and data.
func TestRename(t *testing.T) {
	a, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	boss := call(h, "POST", "/api/auth/setup", `{"password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	call(h, "PUT", "/api/me/history", `[7]`, nginx, outside, boss)
	moved := ""
	OnUserRenamed(func(_ context.Context, from, to string) { moved = from + ">" + to })
	if w := call(h, "POST", "/api/users/admin", `{"name":"sergey"}`, nginx, outside, boss); w.Code != 200 {
		t.Fatalf("rename: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", "/api/auth", "", nginx, outside, boss); !strings.Contains(w.Body.String(), `"name":"sergey"`) {
		t.Fatalf("the session after the rename: %s", w.Body)
	}
	if w := call(h, "GET", "/api/me/history", "", nginx, outside, boss); w.Body.String() != "[7]" {
		t.Fatalf("data after the rename: %s", w.Body)
	}
	if a.user("admin") != nil || a.user("sergey") == nil || moved != "admin>sergey" {
		t.Fatalf("the record and the hook: %v %q", a.user("admin"), moved)
	}
	if w := call(h, "POST", "/api/auth/login", `{"name":"sergey","password":"secret-1"}`, nginx, outside, nil); w.Code != 200 {
		t.Fatalf("login with the new name: %d", w.Code)
	}
}

// At home the owner needs no session: they are on the device's list, and switching to them drops the current one.
func TestSwitchHome(t *testing.T) {
	_, h := testAuth(t)
	const nginx, home = "192.168.1.2", "192.168.1.50"
	call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil)
	boss := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	call(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, nginx, home, boss)
	anna := call(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, nginx, home, nil).Result().Cookies()
	if w := call(h, "GET", "/api/auth", "", nginx, home, anna); !strings.Contains(w.Body.String(), `"accounts":["anna","boss"]`) {
		t.Fatalf("every user listed at home: %s", w.Body)
	}
	w := call(h, "POST", "/api/auth/switch", `{"name":"boss"}`, nginx, home, anna)
	if w.Code != 200 {
		t.Fatalf("switch to the owner at home: %d", w.Code)
	}
	var cur []*http.Cookie
	for _, c := range anna {
		if c.Name != sessionCookie {
			cur = append(cur, c)
		}
	}
	if w := call(h, "GET", "/api/auth", "", nginx, home, cur); !strings.Contains(w.Body.String(), `"name":"boss"`) {
		t.Fatalf("the owner after the switch: %s", w.Body)
	}
}

// At home any user is a choice away, with no password.
func TestSwitchHomeAny(t *testing.T) {
	_, h := testAuth(t)
	const nginx, home, outside = "192.168.1.2", "192.168.1.50", "203.0.113.7"
	boss := call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	call(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, nginx, home, boss)
	if w := call(h, "POST", "/api/auth/switch", `{"name":"anna"}`, nginx, outside, nil); w.Code != 403 {
		t.Fatalf("from outside without a session: %d", w.Code)
	}
	// a state change on the home network's pass needs a device it knows: no cookies, no owner
	if w := call(h, "POST", "/api/auth/switch", `{"name":"anna"}`, nginx, home, nil); w.Code != 403 {
		t.Fatalf("at home without a device: %d", w.Code)
	}
	// a new box at home: its first visit gives it a device, then it switches
	box := jar{}
	box.doVia(h, "GET", "/", ``, nginx, home)
	box.doVia(h, "GET", "/api/auth", ``, nginx, home)
	if c, b := box.doVia(h, "POST", "/api/auth/switch", `{"name":"anna"}`, nginx, home); c != 200 {
		t.Fatalf("at home: %d %s", c, b)
	}
	if _, b := box.doVia(h, "GET", "/api/auth", ``, nginx, home); !strings.Contains(b, `"name":"anna"`) {
		t.Fatalf("anna at home: %s", b)
	}
}

func TestAvatar(t *testing.T) {
	_, h := testAuth(t)
	const nginx, home = "192.168.1.2", "192.168.1.50"
	boss := call(h, "POST", "/api/auth/setup", `{"password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	if w := call(h, "POST", "/api/auth/avatar", `{"avatar":"lorelei:abc"}`, nginx, home, boss); w.Code != 200 {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	if w := call(h, "POST", "/api/auth/avatar", `{"avatar":"<script>"}`, nginx, home, boss); w.Code != 400 {
		t.Fatalf("a bad one: %d", w.Code)
	}
	if w := call(h, "GET", "/api/auth", "", nginx, home, boss); !strings.Contains(w.Body.String(), `"avatar":"lorelei:abc"`) ||
		!strings.Contains(w.Body.String(), `"avatars":{"admin":"lorelei:abc"}`) {
		t.Fatalf("auth state: %s", w.Body)
	}
}

// A children's profile: leaving it takes the parents' PIN.
func TestKids(t *testing.T) {
	_, h := testAuth(t)
	const nginx, home, outside = "192.168.1.2", "192.168.1.50", "203.0.113.7"
	boss := call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	if w := call(h, "POST", "/api/users", `{"name":"kid","password":"kid-1234","kids":true}`, nginx, home, boss); w.Code != 400 {
		t.Fatalf("a children's profile before the PIN: %d", w.Code)
	}
	call(h, "POST", "/api/users/pin", `{"pin":"2468"}`, nginx, home, boss)
	if w := call(h, "POST", "/api/users", `{"name":"kid","password":"kid-1234","kids":true}`, nginx, home, boss); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	kid := call(h, "POST", "/api/auth/login", `{"name":"kid","password":"kid-1234"}`, nginx, outside, nil).Result().Cookies()
	if w := call(h, "GET", "/api/auth", "", nginx, outside, kid); !strings.Contains(w.Body.String(), `"kids":true`) {
		t.Fatalf("kid's state: %s", w.Body)
	}
	if w := call(h, "POST", "/api/auth/logout", `{}`, nginx, outside, kid); w.Code != 403 {
		t.Fatalf("logout without the PIN: %d", w.Code)
	}
	if w := call(h, "POST", "/api/auth/switch", `{"name":"boss","pin":"1111"}`, nginx, home, kid); w.Code != 403 {
		t.Fatalf("switch with a wrong PIN: %d", w.Code)
	}
	if w := call(h, "POST", "/api/auth/switch", `{"name":"boss","pin":"2468"}`, nginx, home, kid); w.Code != 200 {
		t.Fatalf("switch with the PIN: %d", w.Code)
	}
}

// A children's device: whoever uses it is a children's profile there; out of it takes the PIN (or an admin elsewhere).
func TestKidsDevice(t *testing.T) {
	_, h := testAuth(t)
	const nginx, home, outside = "192.168.1.2", "192.168.1.50", "203.0.113.7"
	boss := call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil).Result().Cookies()
	tab := call(h, "POST", "/api/auth/login", `{"name":"boss","password":"secret-1"}`, nginx, outside, nil).Result().Cookies()
	call(h, "GET", "/api/auth", "", nginx, outside, tab) // the device is noted
	id := ""
	for _, c := range tab {
		if c.Name == deviceCookie {
			id = c.Value
		}
	}
	if id == "" {
		t.Fatal("no device cookie")
	}
	if w := call(h, "POST", "/api/devices/"+id, `{"kids":true,"age":6}`, nginx, outside, tab); w.Code != 400 {
		t.Fatalf("a children's device before the PIN: %d", w.Code)
	}
	call(h, "POST", "/api/users/pin", `{"pin":"2468"}`, nginx, home, boss)
	if w := call(h, "POST", "/api/devices/"+id, `{"kids":true,"age":6}`, nginx, outside, tab); w.Code != 200 {
		t.Fatalf("on: %d %s", w.Code, w.Body)
	}
	state := call(h, "GET", "/api/auth", "", nginx, outside, tab).Body.String()
	if !strings.Contains(state, `"kids":true`) || !strings.Contains(state, `"kids_device":true`) || !strings.Contains(state, `"age":6`) ||
		!strings.Contains(state, `"admin":false`) {
		t.Fatalf("on the children's device: %s", state)
	}
	if w := call(h, "GET", "/api/auth", "", nginx, home, boss); strings.Contains(w.Body.String(), `"kids":true`) {
		t.Fatalf("the same account elsewhere: %s", w.Body)
	}
	if w := call(h, "POST", "/api/devices/"+id, `{"age":12}`, nginx, outside, tab); w.Code != 403 {
		t.Fatalf("a looser limit without the PIN: %d", w.Code)
	}
	if w := call(h, "POST", "/api/devices/"+id, `{"age":0}`, nginx, outside, tab); w.Code != 200 {
		t.Fatalf("a stricter limit: %d", w.Code)
	}
	if w := call(h, "POST", "/api/devices/"+id, `{"kids":false,"pin":"1111"}`, nginx, outside, tab); w.Code != 403 {
		t.Fatalf("off with a wrong PIN: %d", w.Code)
	}
	if w := call(h, "POST", "/api/devices/"+id, `{"kids":false,"pin":"2468"}`, nginx, outside, tab); w.Code != 200 {
		t.Fatalf("off with the PIN: %d %s", w.Code, w.Body)
	}
	if w := call(h, "GET", "/api/auth", "", nginx, outside, tab); strings.Contains(w.Body.String(), `"kids":true`) {
		t.Fatalf("off: %s", w.Body)
	}
	// an admin on another device turns it off without the PIN
	call(h, "POST", "/api/devices/"+id, `{"kids":true}`, nginx, outside, tab)
	if w := call(h, "POST", "/api/devices/"+id, `{"kids":false}`, nginx, home, boss); w.Code != 200 {
		t.Fatalf("off by an admin elsewhere: %d %s", w.Code, w.Body)
	}
}

// TestTicketPath: a module's ticketed path is open to a request with a ticket only — its handler checks it
func TestTicketPath(t *testing.T) {
	TicketPath("/m/test-ticket/")
	if protected(httptest.NewRequest("GET", "/m/test-ticket/s?t=abc", nil)) {
		t.Fatal("a ticketed request held up")
	}
	if !protected(httptest.NewRequest("GET", "/m/test-ticket/s", nil)) || !protected(httptest.NewRequest("GET", "/m/other/s?t=abc", nil)) {
		t.Fatal("no ticket, or another path, let through")
	}
}
