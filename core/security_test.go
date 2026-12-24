package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	tNginx   = "192.168.1.2"
	tHome    = "192.168.1.50"
	tOutside = "203.0.113.7"
)

// setupBoss: the first admin set from home; their device's jar
func setupBoss(t *testing.T, h http.Handler) jar {
	t.Helper()
	boss := jar{}
	if c, b := boss.doVia(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, tNginx, tHome); c != 200 {
		t.Fatalf("setup: %d %s", c, b)
	}
	return boss
}

// homeBox: a box at home without a session (the home network's pass), known after its first visits
func homeBox(h http.Handler) jar {
	box := jar{}
	box.doVia(h, "GET", "/", ``, tNginx, tHome)
	box.doVia(h, "GET", "/api/auth", ``, tNginx, tHome)
	return box
}

func authState(t *testing.T, body string) (out struct {
	Authed bool
	User   struct{ Name, Key string }
}) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("auth state %s: %v", body, err)
	}
	return out
}

// A user's key stands for them only where tools call without a session.
func TestKeyScope(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	key := a.user("anna").Key
	for _, p := range []string{"/m/x/who", "/api/users", "/api/me/settings", "/api/devices", "/api/pair/123456"} {
		if w := call(h, "GET", p+"?apikey="+key, "", tNginx, tOutside, nil); w.Code != 401 {
			t.Errorf("%s with a key: %d %s", p, w.Code, w.Body)
		}
	}
	if w := call(h, "POST", "/api/pair?apikey="+key, `{"code":"123456"}`, tNginx, tOutside, nil); w.Code != 401 {
		t.Errorf("pair confirm with a key: %d", w.Code)
	}
	for _, p := range []string{"/dl/who"} {
		if w := call(h, "GET", p+"?apikey="+key, "", tNginx, tOutside, nil); w.Body.String() != "who:anna" {
			t.Errorf("%s with a key: %d %s", p, w.Code, w.Body)
		}
	}
	if w := call(h, "GET", "/api/auth?apikey="+key, "", tNginx, tOutside, nil); authState(t, w.Body.String()).Authed {
		t.Errorf("/api/auth with a key: %s", w.Body)
	}
	if w := call(h, "POST", "/m/trackers/lostfilm/cookies?apikey="+key, "a=1", tNginx, tOutside, nil, "Content-Type", "text/plain"); w.Code != 401 {
		t.Errorf("a tracker's tool action with a key: %d", w.Code)
	}
	// its body is a Cookie header, not JSON: a session of an admin's own may send it
	if w := call(h, "POST", "/m/trackers/lostfilm/cookies", "a=1", tNginx, tOutside, nil, "Content-Type", "text/plain"); w.Code == 415 {
		t.Errorf("a tracker's session as text: %d", w.Code)
	}
}

// The home network's pass is not shown the owner's key; a session of their own is.
func TestKeyShown(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	old := a.user("boss").Key
	box := homeBox(h)
	if _, b := box.doVia(h, "GET", "/api/auth", ``, tNginx, tHome); authState(t, b).User.Name != "boss" || authState(t, b).User.Key != "" {
		t.Fatalf("the home network's pass sees the key: %s", b)
	}
	if _, b := boss.doVia(h, "GET", "/api/auth", ``, tNginx, tHome); authState(t, b).User.Key != old {
		t.Fatalf("the owner's own session: %s", b)
	}
}

// Another site's page cannot change anything; bodies are JSON.
func TestCrossSite(t *testing.T) {
	_, h := testAuth(t)
	boss := setupBoss(t, h)
	add := func(name string, headers ...string) int {
		c, _ := boss.doVia(h, "POST", "/api/users", `{"name":"`+name+`","password":"pass-123"}`, tNginx, tHome, headers...)
		return c
	}
	if c := add("a1", "Origin", "https://evil.example"); c != 403 {
		t.Errorf("another origin: %d", c)
	}
	if c := add("a2", "Sec-Fetch-Site", "cross-site"); c != 403 {
		t.Errorf("Sec-Fetch-Site cross-site: %d", c)
	}
	if c := add("a3", "Origin", "null"); c != 403 {
		t.Errorf("a null origin: %d", c)
	}
	// a Samsung TV of 2020 (Tizen 5.5): our app's frame posts with Origin null; it says it is the frame, a header
	// another site's page cannot send (a custom header needs a CORS preflight, and the server allows none)
	if c := add("a7", "Origin", "null", "X-KinoGo-Frame", "1"); c != 200 {
		t.Errorf("our Tizen app's frame (Origin null): %d", c)
	}
	// an old Android box (Chrome 66) does the same: our page's own mark, which leaves its cookies Lax — that browser
	// drops SameSite=None
	if c := add("a9", "Origin", "null", "X-KinoGo", "1"); c != 200 {
		t.Errorf("our page in an old WebView (Origin null): %d", c)
	}
	if c := add("a10", "Origin", "https://evil.example", "X-KinoGo", "1"); c != 403 {
		t.Errorf("another origin with our mark: %d", c)
	}
	r := httptest.NewRequest("POST", "/api/auth/login", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-KinoGo", "1")
	if sameSite(r) != http.SameSiteLaxMode {
		t.Error("our mark changed the cookies")
	}
	if c := add("a8", "Origin", "null", "X-KinoGo-Frame", "1", "Sec-Fetch-Site", "cross-site"); c != 403 {
		t.Errorf("Origin null from a cross-site page: %d", c)
	}
	if c := add("a4", "Content-Type", "text/plain"); c != 415 {
		t.Errorf("a text/plain body: %d", c)
	}
	if c := add("a5", "Origin", "http://kino:5173", "Sec-Fetch-Site", "same-origin"); c != 200 {
		t.Errorf("our own page: %d", c)
	}
	if c := add("a6"); c != 200 {
		t.Errorf("no Origin (a script with a session): %d", c)
	}
	// reads stay open to links and pictures from elsewhere
	if c, _ := boss.doVia(h, "GET", "/m/x/ping", ``, tNginx, tHome, "Sec-Fetch-Site", "cross-site"); c != 200 {
		t.Errorf("a cross-site read: %d", c)
	}
	// the setup too: not from another site's page at home
	_, h2 := testAuth(t)
	if c, _ := (jar{}).doVia(h2, "POST", "/api/auth/setup", `{"password":"secret-1"}`, tNginx, tHome, "Origin", "http://router.lan"); c != 403 {
		t.Errorf("setup from another origin: %d", c)
	}
	// behind nginx with a public_url whose host the proxy does not pass on
	a3, h3 := testAuth(t)
	a3.public = "https://kino.example"
	j := jar{}
	if c, _ := j.doVia(h3, "POST", "/api/auth/setup", `{"password":"secret-1"}`, tNginx, tHome, "Origin", "https://kino.example"); c != 200 {
		t.Errorf("setup from the public address: %d", c)
	}
}

// A state change on the home network's pass needs a device the server knows (not a page that dropped its cookies).
func TestHomePassStateChange(t *testing.T) {
	_, h := testAuth(t)
	setupBoss(t, h)
	if w := call(h, "POST", "/api/users", `{"name":"x1","password":"pass-123"}`, tNginx, tHome, nil); w.Code != 401 {
		t.Fatalf("no cookies at home: %d", w.Code)
	}
	forged := []*http.Cookie{{Name: deviceCookie, Value: strings.Repeat("ab", 16)}}
	if w := call(h, "POST", "/api/users", `{"name":"x2","password":"pass-123"}`, tNginx, tHome, forged); w.Code != 401 {
		t.Fatalf("an unknown device at home: %d", w.Code)
	}
	if w := call(h, "GET", "/m/x/ping", "", tNginx, tHome, nil); w.Code != 200 {
		t.Fatalf("a read at home without cookies: %d", w.Code)
	}
	box := homeBox(h)
	if c, b := box.doVia(h, "POST", "/api/users", `{"name":"x3","password":"pass-123"}`, tNginx, tHome); c != 200 {
		t.Fatalf("a known box at home: %d %s", c, b)
	}
}

// A children's profile does not leave without the PIN: not by unlinking, the guest button or pairing.
func TestKidsEscape(t *testing.T) {
	_, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users/pin", `{"pin":"2468"}`, tNginx, tHome)
	boss.doVia(h, "POST", "/api/users/guest", `{"on":true}`, tNginx, tHome)
	boss.doVia(h, "POST", "/api/users", `{"name":"kid","password":"kid-1234","kids":true}`, tNginx, tHome)
	kid := jar{}
	if c, _ := kid.do(h, "POST", "/api/auth/login", `{"name":"kid","password":"kid-1234"}`, tOutside); c != 200 {
		t.Fatal("kid login")
	}
	id := kid[deviceCookie].Value
	if c, _ := kid.do(h, "POST", "/api/auth/guest", `{}`, tOutside); c != 403 {
		t.Errorf("guest from a children's profile: %d", c)
	}
	if c, _ := kid.do(h, "POST", "/api/auth/pair", `{}`, tOutside); c != 403 {
		t.Errorf("pairing from a children's profile: %d", c)
	}
	if c, _ := kid.do(h, "POST", "/api/devices/"+id+"/unlink", `{}`, tOutside); c != 403 {
		t.Errorf("unlinking from a children's profile: %d", c)
	}
	if _, b := kid.do(h, "GET", "/api/auth", ``, tOutside); authState(t, b).User.Name != "kid" {
		t.Fatalf("the kid is still in: %s", b)
	}
	if c, _ := kid.do(h, "POST", "/api/auth/pair", `{"pin":"2468"}`, tOutside); c != 200 {
		t.Errorf("pairing with the PIN: %d", c)
	}
	if c, _ := kid.do(h, "POST", "/api/auth/guest", `{"pin":"2468"}`, tOutside); c != 200 {
		t.Errorf("guest with the PIN: %d", c)
	}
}

// Unlinking any user (not only the owner) stops the home network's pass for the device; a guest's button does not
// bring it back, a real login does.
func TestUnlinkUserHome(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	boss.doVia(h, "POST", "/api/users/guest", `{"on":true}`, tNginx, tHome)
	box := jar{}
	box.doVia(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	id := box[deviceCookie].Value
	if c, b := boss.doVia(h, "POST", "/api/devices/"+id+"/unlink", `{"user":"anna"}`, tNginx, tHome); c != 200 {
		t.Fatalf("unlink anna: %d %s", c, b)
	}
	if c, b := box.doVia(h, "GET", "/m/x/who", ``, tNginx, tHome); c != 401 {
		t.Fatalf("the unlinked box at home is somebody: %d %s", c, b)
	}
	box.doVia(h, "POST", "/api/auth/guest", `{}`, tNginx, tHome)
	box.doVia(h, "POST", "/api/auth/logout", `{}`, tNginx, tHome)
	if d := a.device(id); d == nil || !d.NoHome {
		t.Fatal("a guest's button brought the home network's pass back")
	}
	if c, b := box.doVia(h, "GET", "/m/x/who", ``, tNginx, tHome); c != 401 {
		t.Fatalf("after the guest left: %d %s", c, b)
	}
	box.doVia(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	if d := a.device(id); d == nil || d.NoHome {
		t.Fatal("a login did not make the box a device again")
	}
}

// A removed user's sessions end in the store too: a new user under the same name does not get them.
func TestRemovedUserSessions(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	anna := jar{}
	anna.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside)
	if c, _ := boss.doVia(h, "DELETE", "/api/users/anna", ``, tNginx, tHome); c != 200 {
		t.Fatalf("remove: %d", c)
	}
	all, _ := a.store.KVPrefix(context.Background(), "session/")
	for _, v := range all {
		if strings.Contains(string(v), "|anna") {
			t.Fatalf("a removed user's session is kept: %s", v)
		}
	}
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"other-123"}`, tNginx, tHome)
	if c, b := anna.do(h, "GET", "/m/x/who", ``, tOutside); c != 401 {
		t.Fatalf("the old session works for the new anna: %d %s", c, b)
	}
}

// Codes are capped per address; a device asking again replaces its own.
func TestPairCap(t *testing.T) {
	_, h := testAuth(t)
	setupBoss(t, h)
	tv := jar{}
	for i := 0; i < 5; i++ {
		if c, _ := tv.do(h, "POST", "/api/auth/pair", ``, tOutside); c != 200 {
			t.Fatalf("the same device again (%d): %d", i, c)
		}
	}
	for i := 0; i < pairPerIP-1; i++ {
		if c, _ := (jar{}).do(h, "POST", "/api/auth/pair", ``, tOutside); c != 200 {
			t.Fatalf("device %d: %d", i, c)
		}
	}
	if c, _ := (jar{}).do(h, "POST", "/api/auth/pair", ``, tOutside); c != 429 {
		t.Fatalf("a code past the cap from one address: %d", c)
	}
	if c, _ := (jar{}).do(h, "POST", "/api/auth/pair", ``, "198.51.100.9"); c != 200 {
		t.Fatalf("another address: %d", c)
	}
}

// A session from before devices, never used since, ends when its user is unlinked from a device.
func TestOldSessionUnused(t *testing.T) {
	a, h := testAuth(t)
	boss := setupBoss(t, h)
	boss.doVia(h, "POST", "/api/users", `{"name":"anna","password":"anna-123"}`, tNginx, tHome)
	box := jar{}
	box.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"anna-123"}`, tOutside)
	key := tokenKey(box[sessionCookie].Value)
	v, _, _ := a.store.KV(context.Background(), "session/"+key)
	parts := strings.Split(string(v), "|")
	a.store.SetKV(context.Background(), "session/"+key, []byte(parts[0]+"|"+parts[1])) // as it was kept before
	a.mu.Lock()
	a.sessions = map[string]session{}
	a.mu.Unlock()
	if c, _ := boss.doVia(h, "POST", "/api/devices/"+box[deviceCookie].Value+"/unlink", `{"user":"anna"}`, tNginx, tHome); c != 200 {
		t.Fatalf("unlink: %d", c)
	}
	if c, _ := box.do(h, "GET", "/m/x/ping", ``, tOutside); c != 401 {
		t.Fatalf("an old session after unlinking: %d", c)
	}
}

// The admins' list says who the owner is (the server's own accounts go with them).
func TestUsersOwner(t *testing.T) {
	_, h := testAuth(t)
	boss := setupBoss(t, h)
	_, b := boss.doVia(h, "GET", "/api/users", ``, tNginx, tHome)
	if !strings.Contains(b, `"owner":"boss"`) || !strings.Contains(b, `"name":"boss","admin":true`) || !strings.Contains(b, `"owner":true`) {
		t.Fatalf("users: %s", b)
	}
}

// TestFrameCookies: a frame's cookies (our Samsung TV app) are SameSite=None over https only; a page's stay Lax
func TestFrameCookies(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Header.Set("X-Forwarded-Proto", "https")
	if sameSite(r) != http.SameSiteLaxMode {
		t.Fatal("a page: not Lax")
	}
	r.Header.Set("Sec-Fetch-Dest", "iframe")
	if sameSite(r) != http.SameSiteNoneMode {
		t.Fatal("a frame over https: not None")
	}
	r = httptest.NewRequest("GET", "/api/auth", nil)
	r.Header.Set("X-KinoGo-Frame", "1")
	if sameSite(r) != http.SameSiteLaxMode {
		t.Fatal("a frame over http: None without Secure")
	}
}
