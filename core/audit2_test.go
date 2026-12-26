package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// halfClosed sends the requests in one segment and closes its side: the server's context of the connection is cancelled
// while they run, and the answers still come
func halfClosed(t *testing.T, addr string, reqs ...string) string {
	t.Helper()
	c, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	io.WriteString(c, strings.Join(reqs, ""))
	c.(*net.TCPConn).CloseWrite()
	b, _ := io.ReadAll(c)
	return string(b)
}

// cut: a request from home by j whose client goes away as soon as gone() is true
func cut(h http.Handler, j jar, method, path, body string, gone func() bool) *httptest.ResponseRecorder {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer cancel()
		for !gone() {
			select {
			case <-done:
				return
			case <-time.After(10 * time.Microsecond):
			}
		}
	}()
	defer close(done)
	r := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	r.RemoteAddr, r.Host = tNginx+":1", "kino:9118"
	r.Header.Set("X-Real-IP", tHome)
	r.Header.Set("Content-Type", "application/json")
	for _, c := range j.list() {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// «Без пароля из дома» switched off stays off for a request whose connection is gone.
func TestLanOffCancelled(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/auth/lan", `{"trusted":false}`, tNginx, tHome)
	srv := httptest.NewServer(h)
	defer srv.Close()
	dev := strings.Repeat("ab", 16)
	a.changeDevice(context.Background(), dev, func(d *Device) { d.Seen = time.Now().Unix() }) // a known device
	head := " HTTP/1.1\r\nHost: 127.0.0.1\r\nCookie: kg_device=" + dev + "\r\n"
	body := `{"name":"evil","password":"evil-123","admin":true}`
	for range 20 {
		if out := halfClosed(t, srv.Listener.Addr().String(), "GET /"+head+"\r\n", "GET /api/users"+head+"\r\n"); strings.Contains(out, `"users":[`) {
			t.Fatalf("the users read with the pass off: %s", out)
		}
		halfClosed(t, srv.Listener.Addr().String(), "GET /"+head+"\r\n",
			fmt.Sprintf("POST /api/users%sContent-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", head, len(body), body))
	}
	if a.user("evil") != nil {
		t.Fatal("an admin made with the pass off")
	}
	r := httptest.NewRequest("GET", "/api/users", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r.RemoteAddr, r.Host = tHome+":1", "kino:9118"
	if v, ok := a.who(r.WithContext(ctx)); ok {
		t.Fatalf("a cancelled request is %s", v.Name)
	}
}

// The settings or a session not read: nobody is let in as the owner, and a server whose users are not read does not
// start as a new one.
func TestReadFailsClosed(t *testing.T) {
	a, h := testAuth(t)
	setupBoss(t, h)
	box := homeBox(h)
	r := httptest.NewRequest("GET", "/api/users", nil)
	r.RemoteAddr, r.Host = tHome+":1", "kino:9118"
	r.AddCookie(box[deviceCookie])
	if v, _ := a.who(r); v.Name != "boss" {
		t.Fatal("no home pass to begin with")
	}
	if _, err := a.store.DB.Exec(`ALTER TABLE kv RENAME TO kv_away`); err != nil {
		t.Fatal(err)
	}
	if a.lanTrusted(context.Background()) || a.guestOn(context.Background()) || a.pinOK(r, "") {
		t.Error("a failed read opens something")
	}
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: strings.Repeat("x", tokenLen)})
	if u, err := a.sessionOf(r); u != nil || err == nil {
		t.Errorf("a session not read: %v %v", u, err)
	}
	if v, ok := a.who(r); ok {
		t.Errorf("let in as %s", v.Name)
	}
	if b := newAuth(a.store, a.log); b.loadErr == nil {
		t.Error("the users not read, and no error")
	}
}

// A removal is carried through though the client went away half way: a new user of the name finds nothing.
func TestRemoveClientGone(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	u := jar{}
	u.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside)
	u.do(h, "PUT", "/api/me/history", `{"of":"old"}`, tOutside)
	manySessions(a)
	hookErr := errors.New("not called")
	OnUserRemoved(func(ctx context.Context, user string) {
		if user == "anna" {
			hookErr = ctx.Err()
		}
	})
	if w := cut(h, boss, "DELETE", "/api/users/anna", "", func() bool { return a.user("anna") == nil }); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if hookErr != nil {
		t.Errorf("a module's hook: %v", hookErr)
	}
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"other-99"}`, tNginx, tHome)
	if c, b := u.do(h, "GET", "/api/me/history", "", tOutside); c != 401 {
		t.Errorf("the removed user's session: %d %s", c, b)
	}
	if _, found, _ := a.me().KV(context.Background(), "anna/history"); found {
		t.Error("the removed user's history is there")
	}
}

// manySessions: a live server's others, so ending somebody's takes a while
func manySessions(a *Auth) {
	for i := range 500 {
		a.store.SetKV(context.Background(), fmt.Sprintf("session/%064x", i), []byte("9999999999|boss|"))
	}
}

// Sessions left by a removal of before that was cut off do not open a new user of the name.
func TestNewUserOldSessions(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	tok := strings.Repeat("t", tokenLen)
	a.store.SetKV(context.Background(), "session/"+tokenKey(tok), []byte("9999999999|anna|"))
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"other-99"}`, tNginx, tHome)
	if w := call(h, "GET", "/m/x/who", "", tOutside, "", []*http.Cookie{{Name: sessionCookie, Value: tok}}); w.Code != 401 {
		t.Errorf("an old session: %d %s", w.Code, w.Body)
	}
}

// A password changed by an admin ends the user's sessions, the admin's client gone or not; not ended — said.
func TestResetClientGone(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	u := jar{}
	u.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside)
	manySessions(a)
	old := a.user("anna").Hash
	if w := cut(h, boss, "POST", "/api/users/anna", `{"password":"new-pass-1"}`, func() bool { return a.user("anna").Hash != old }); w.Code != 200 {
		t.Fatalf("reset: %d %s", w.Code, w.Body)
	}
	if c, b := u.do(h, "GET", "/m/x/who", "", tOutside); c != 401 {
		t.Errorf("the old session: %d %s", c, b)
	}
	u.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"new-pass-1"}`, tOutside)
	if _, err := a.store.DB.Exec(`CREATE TRIGGER keep BEFORE DELETE ON kv WHEN old.key LIKE 'session/%' BEGIN SELECT RAISE(ABORT, 'no'); END`); err != nil {
		t.Fatal(err)
	}
	if c, _ := boss.doVia(h, "POST", "/api/users/anna", `{"password":"new-pass-2"}`, tNginx, tHome); c != 500 {
		t.Errorf("sessions not ended: %d", c)
	}
	if c, _ := boss.doVia(h, "DELETE", "/api/users/anna", "", tNginx, tHome); c != 500 || a.user("anna") == nil {
		t.Errorf("a removal that ended no sessions: %d", c)
	}
}

// A rename moves everything, or (the database refuses) nothing.
func TestRenameWhole(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	u := jar{}
	u.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside)
	u.do(h, "PUT", "/api/me/history", `{"h":1}`, tOutside)
	if _, err := a.store.DB.Exec(`CREATE TRIGGER stay BEFORE UPDATE OF key ON kv BEGIN SELECT RAISE(ABORT, 'no'); END`); err != nil {
		t.Fatal(err)
	}
	if c, _ := boss.doVia(h, "POST", "/api/users/anna", `{"name":"Аня"}`, tNginx, tHome); c == 200 {
		t.Error("a rename that failed said it was made")
	}
	if a.user("anna") == nil || a.user("Аня") != nil {
		t.Fatal("half renamed")
	}
	if _, b := u.do(h, "GET", "/api/me/history", "", tOutside); b != `{"h":1}` {
		t.Fatalf("her history after a failed rename: %s", b)
	}
	a.store.DB.Exec(`DROP TRIGGER stay`)
	if w := cut(h, boss, "POST", "/api/users/anna", `{"name":"Аня"}`, func() bool { return a.user("anna") == nil }); w.Code != 200 {
		t.Fatalf("rename: %d %s", w.Code, w.Body)
	}
	if _, b := u.do(h, "GET", "/api/me/history", "", tOutside); b != `{"h":1}` {
		t.Errorf("her history: %s", b)
	}
	b := newAuth(a.store, a.log) // as after a restart
	if b.user("Аня") == nil || b.user("anna") != nil {
		t.Error("the stored record")
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.AddCookie(u[sessionCookie])
	if x := b.sessionUser(r); x == nil || x.Name != "Аня" {
		t.Errorf("the stored session: %v", x)
	}
}

// A user's made-up devices stay within bounds, whatever is set on them; what is there already stays.
func TestDeviceLimits(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users/pin", `{"pin":"2468"}`, tNginx, tHome)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	u := jar{}
	u.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside)
	first := u[deviceCookie].Value
	on := func(i int, path, body string) int {
		id := fmt.Sprintf("%032x", i)
		ck := []*http.Cookie{{Name: deviceCookie, Value: id}, u[sessionCookie]}
		call(h, "GET", "/api/auth", "", tOutside, "", ck)
		return call(h, "POST", "/api/devices/"+id+path, body, tOutside, "", ck).Code
	}
	for i := 1; i <= maxDevicesWithSettings; i++ {
		if c := on(i, "", `{"settings":{"x":1}}`); c != 200 {
			t.Fatalf("settings on device %d: %d", i, c)
		}
	}
	if c := on(1000, "", `{"settings":{"x":1}}`); c != 429 {
		t.Errorf("settings over the limit: %d", c)
	}
	if c := on(1000, "", fmt.Sprintf(`{"copy_from":"%032x"}`, 1)); c != 429 {
		t.Errorf("settings copied over the limit: %d", c)
	}
	if c := on(1, "", `{"settings":{"x":2}}`); c != 200 {
		t.Errorf("settings changed at the limit: %d", c)
	}
	for i := 2000; i < 2000+maxDevices+50; i++ {
		on(i, "", `{"kids":true}`)
	}
	if n := len(a.devicesOf("anna", false)); n != maxDevices {
		t.Errorf("%d devices of a user", n)
	}
	if a.device(fmt.Sprintf("%032x", 1)) == nil || a.device(fmt.Sprintf("%032x", 2000)) == nil {
		t.Error("a device with something of its own forgotten")
	}
	// unlinked ones: the latest maxLeft remembered
	a.dev.mu.Lock()
	for id, d := range a.dev.list {
		if d.Kids && id != first {
			delete(a.dev.list, id)
		}
	}
	a.dev.mu.Unlock()
	a.changeDevice(context.Background(), strings.Repeat("c", 32), func(d *Device) { d.NoHome = true }) // from before
	for i := 5000; i < 5000+maxLeft+30; i++ {
		if c := on(i, "/unlink", `{}`); c != 200 {
			t.Fatalf("unlink %d: %d", i, c)
		}
	}
	n := 0
	for _, d := range a.dev.list {
		if d.Left == "anna" {
			n++
		}
	}
	if n != maxLeft {
		t.Errorf("%d unlinked devices remembered", n)
	}
	if a.device(strings.Repeat("c", 32)) == nil {
		t.Error("a device unlinked before is forgotten")
	}
}

// What is changed of a device in memory is stored though the client is gone.
func TestDeviceSavedClientGone(t *testing.T) {
	a, _ := testAuth(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	id := strings.Repeat("d", 32)
	a.changeDevice(ctx, id, func(d *Device) { d.Kids = true })
	if d := newAuth(a.store, a.log).device(id); d == nil || !d.Kids {
		t.Errorf("after a restart: %+v", d)
	}
}

// Junk in the sessions cookie is not looked up; of what looks like tokens, the first maxTokens.
func TestSessionsCookieJunk(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	tok := boss[sessionCookie].Value
	seen := func(list string) int {
		r := httptest.NewRequest("GET", "/", nil)
		r.AddCookie(&http.Cookie{Name: sessionsCookie, Value: list})
		_, users := a.deviceSessions(r)
		return len(users)
	}
	if len(tok) != tokenLen || seen(tok) != 1 || seen(strings.Repeat("a.", 5000)+tok) != 1 {
		t.Error("a session of ours not found")
	}
	if seen(strings.Repeat(strings.Repeat("z", tokenLen)+".", maxTokens)+tok) != 0 {
		t.Error("tokens looked up without end")
	}
}

// On a children's device an admin's session does not change who gets in from home.
func TestKidsDeviceLan(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users/pin", `{"pin":"2468"}`, tNginx, tHome)
	id := boss[deviceCookie].Value
	if c, b := boss.doVia(h, "POST", "/api/devices/"+id, `{"kids":true}`, tNginx, tHome); c != 200 {
		t.Fatalf("kids: %d %s", c, b)
	}
	if c, _ := boss.doVia(h, "POST", "/api/auth/lan", `{"trusted":false,"hosts":["x.example"]}`, tNginx, tHome); c != 401 {
		t.Errorf("lan from a children's device: %d", c)
	}
	if !a.lanTrusted(context.Background()) || len(a.hosts(context.Background())) != 0 {
		t.Error("changed")
	}
	_, b := boss.doVia(h, "GET", "/api/auth", "", tNginx, tHome)
	var out map[string]any
	json.Unmarshal([]byte(b), &out)
	if _, ok := out["hosts"]; ok {
		t.Error("the server's names shown")
	}
}

// The server's own address is its own however it is written.
func TestOwnSiteSpelling(t *testing.T) {
	was := own.Load()
	defer own.Store(was)
	setOwnSite(":9118", "https://kino.example", func(context.Context) []string { return []string{"kino.example"} })
	for x, want := range map[string]bool{"[2001:db8::1]:9118": true, "[2001:db8::1%eth0]:9118": true, "[::ffff:203.0.113.5]:9118": true,
		"203.0.113.5:09118": true, "kino.example:0443": true, "203.0.113.5:8090": false, "other.example:443": false} {
		if OwnSite(context.Background(), x) != want {
			t.Errorf("%s: %v", x, !want)
		}
	}
}

// No hash slot for the first unknown name: said to be busy, and the next one is checked as long as a real one.
func TestDummyHashBusy(t *testing.T) {
	wait := hashWait
	was, _ := dummyHash()
	defer func() { hashWait = wait; dummy.Store(was) }()
	dummy.Store("") // as at a start
	hashWait = time.Millisecond
	for range cap(hashSlots) {
		hashSlots <- struct{}{}
	}
	_, err := dummyHash()
	for range cap(hashSlots) {
		<-hashSlots
	}
	hashWait = wait
	if err != errBusy {
		t.Errorf("no slot: %v", err)
	}
	if h, err := dummyHash(); h == "" || err != nil {
		t.Errorf("after it: %q %v", h, err)
	}
}

// The compose file publishes on IPv4 only: over IPv6 docker-proxy's address would stand for the client's.
func TestComposePorts(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "install", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), `- "0.0.0.0:9118:9118"`) || strings.Contains(string(b), `- "9118:9118"`) {
		t.Error("9118 is published without an IPv4 address")
	}
}

// The users' list tells when each was last seen: the latest of their devices or logins, nothing for one never seen.
func TestUsersSeen(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	for _, n := range []string{"anna", "vera"} {
		boss.doVia(h, "POST", "/api/users", `{"name":"`+n+`","password":"pass-1234"}`, tNginx, tHome)
	}
	for id, at := range map[string]int64{"ab": 100, "cd": 300, "ef": 200} {
		a.changeDevice(context.Background(), strings.Repeat(id, 16), func(d *Device) { d.Users = map[string]int64{"anna": at} })
	}
	// logged in for a moment two days ago: the device is forgotten, the session tells
	at := time.Now().Add(-48 * time.Hour).Unix()
	a.store.SetKV(context.Background(), "session/x", []byte(fmt.Sprintf("%d|gleb|%s", time.Unix(at, 0).Add(sessionLife).Unix(), strings.Repeat("0", 32))))
	seen := a.lastSeen(context.Background())
	if seen["gleb"] != at {
		t.Fatalf("by the session: %d, want %d", seen["gleb"], at)
	}
	if seen["anna"] != 300 || seen["vera"] != 0 {
		t.Fatalf("seen: %v", seen)
	}
	if _, out := boss.doVia(h, "GET", "/api/users", "", tNginx, tHome); !strings.Contains(out, `"seen":300`) {
		t.Fatalf("the list: %s", out)
	}
}
