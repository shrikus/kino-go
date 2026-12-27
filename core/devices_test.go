package core

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// jar keeps a device's cookies between calls
type jar map[string]*http.Cookie

func (j jar) list() []*http.Cookie {
	var out []*http.Cookie
	for _, c := range j {
		out = append(out, c)
	}
	return out
}

func (j jar) do(h http.Handler, method, path, body, ip string, headers ...string) (int, string) {
	return j.doVia(h, method, path, body, ip, "", headers...)
}

// doVia: through a proxy (peer) for the client at ip
func (j jar) doVia(h http.Handler, method, path, body, peer, ip string, headers ...string) (int, string) {
	w := call(h, method, path, body, peer, ip, j.list(), headers...)
	for _, c := range w.Result().Cookies() {
		if c.MaxAge < 0 {
			delete(j, c.Name)
		} else {
			j[c.Name] = c
		}
	}
	return w.Code, w.Body.String()
}

func TestDevices(t *testing.T) {
	_, h := testAuth(t)
	const outside = "203.0.113.7"
	laptop, tv := jar{}, jar{}
	if c, b := laptop.do(h, "POST", "/api/auth/setup", `{"name":"anna","password":"secret-1"}`, "192.168.1.50"); c != 200 {
		t.Fatalf("setup: %d %s", c, b)
	}
	if laptop[deviceCookie] == nil || laptop[sessionCookie] == nil {
		t.Fatal("no device or session cookie")
	}
	// the laptop's settings go to the server
	if c, _ := laptop.do(h, "PUT", "/api/device", `{"settings":{"device_ts":{"url":"http://ts.example:8090"},"device_sync":"on"}}`, outside); c != 200 {
		t.Fatalf("put device: %d", c)
	}
	// the TV pairs: a code, the laptop confirms it with its settings, the TV is in
	c, b := tv.do(h, "POST", "/api/auth/pair", ``, outside)
	var pr struct{ Code, Token string }
	json.Unmarshal([]byte(b), &pr)
	if c != 200 || len(pr.Code) != 6 {
		t.Fatalf("pair: %d %s", c, b)
	}
	if _, b := tv.do(h, "GET", "/api/auth/pair/"+pr.Token, ``, outside); !strings.Contains(b, "wait") {
		t.Fatalf("poll before: %s", b)
	}
	// the confirming side sees what asks
	if c, b := laptop.do(h, "GET", "/api/pair/"+pr.Code, ``, outside); c != 200 || !strings.Contains(b, `"ip":"203.0.113.7"`) {
		t.Fatalf("what asks: %d %s", c, b)
	}
	if c, _ := laptop.do(h, "GET", "/api/pair/000000x", ``, outside); c != 404 {
		t.Fatalf("a wrong code: %d", c)
	}
	if c, _ := tv.do(h, "GET", "/m/x/ping", ``, outside); c != 401 {
		t.Fatalf("the TV before pairing: %d", c)
	}
	if c, b := laptop.do(h, "POST", "/api/pair", `{"code":"`+pr.Code[:3]+" "+pr.Code[3:]+`","from":"`+laptop[deviceCookie].Value+`"}`, outside); c != 200 {
		t.Fatalf("confirm: %d %s", c, b)
	}
	if _, b := tv.do(h, "GET", "/api/auth/pair/"+pr.Token, ``, outside); !strings.Contains(b, `"ok"`) {
		t.Fatalf("poll after: %s", b)
	}
	if c, _ := tv.do(h, "GET", "/m/x/ping", ``, outside); c != 200 {
		t.Fatalf("the TV after pairing: %d", c)
	}
	if _, b := tv.do(h, "GET", "/api/device", ``, outside); !strings.Contains(b, "ts.example") {
		t.Fatalf("the TV took no settings: %s", b)
	}
	// a code is used once
	if c, _ := laptop.do(h, "POST", "/api/pair", `{"code":"`+pr.Code+`"}`, outside); c != 404 {
		t.Fatalf("a used code: %d", c)
	}
	// anna sees both devices
	_, b = laptop.do(h, "GET", "/api/devices", ``, outside)
	var list []deviceView
	json.Unmarshal([]byte(b), &list)
	if len(list) != 2 {
		t.Fatalf("devices: %s", b)
	}
	tvID := tv[deviceCookie].Value
	// the laptop turns the TV's syncing off, renames it
	if c, b := laptop.do(h, "POST", "/api/devices/"+tvID, `{"name":"Проектор","settings":{"device_sync":"off"}}`, outside); c != 200 || !strings.Contains(b, "Проектор") {
		t.Fatalf("change the TV: %d %s", c, b)
	}
	if _, b := tv.do(h, "GET", "/api/device", ``, outside); !strings.Contains(b, `"off"`) {
		t.Fatalf("the TV's settings: %s", b)
	}
	// and unlinks it: the TV asks for a login again
	if c, _ := laptop.do(h, "POST", "/api/devices/"+tvID+"/unlink", `{}`, outside); c != 200 {
		t.Fatalf("unlink: %d", c)
	}
	if c, _ := tv.do(h, "GET", "/m/x/ping", ``, outside); c != 401 {
		t.Fatalf("the TV after unlinking: %d", c)
	}
	// nobody else's devices
	if c, _ := tv.do(h, "POST", "/api/devices/"+laptop[deviceCookie].Value, `{"name":"x"}`, outside); c != 401 {
		t.Fatalf("a stranger changes the laptop: %d", c)
	}
}

// TestUnlinkHome: an unlinked box at home no longer gets in on the home network's pass
func TestUnlinkHome(t *testing.T) {
	_, h := testAuth(t)
	const nginx, home = "192.168.1.2", "192.168.1.50"
	laptop, box := jar{}, jar{}
	laptop.do(h, "POST", "/api/auth/setup", `{"name":"anna","password":"secret-1"}`, home)
	box.do(h, "GET", "/", ``, home) // the page: the box gets its device
	if c, _ := box.do(h, "GET", "/api/device", ``, home); c != 200 {
		t.Fatalf("the box at home: %d", c)
	}
	id := box[deviceCookie].Value
	if c, b := laptop.do(h, "POST", "/api/devices/"+id+"/unlink", `{}`, home); c != 200 {
		t.Fatalf("unlink: %d %s", c, b)
	}
	if c, _ := box.do(h, "GET", "/m/x/ping", ``, home); c != 401 {
		t.Fatalf("the unlinked box at home: %d", c)
	}
	if c, _ := box.do(h, "POST", "/api/auth/login", `{"name":"anna","password":"secret-1"}`, home); c != 200 {
		t.Fatalf("login: %d", c)
	}
	if c, _ := box.do(h, "GET", "/m/x/ping", ``, home); c != 200 {
		t.Fatalf("the box after a login: %d", c)
	}
	_ = nginx
}

// TestOldSession: a session from before devices is the device's it comes from — unlinking that device ends it
func TestOldSession(t *testing.T) {
	a, h := testAuth(t)
	box := jar{}
	box.do(h, "POST", "/api/auth/setup", `{"name":"anna","password":"secret-1"}`, "192.168.1.50")
	tok := box[sessionCookie].Value
	key := tokenKey(tok)
	v, _, _ := a.store.KV(context.Background(), "session/"+key)
	parts := strings.Split(string(v), "|")
	a.store.SetKV(context.Background(), "session/"+key, []byte(parts[0]+"|"+parts[1])) // as it was kept before
	a.mu.Lock()
	a.sessions = map[string]session{}
	a.mu.Unlock()
	const outside = "203.0.113.7"
	if c, _ := box.do(h, "GET", "/m/x/ping", ``, outside); c != 200 {
		t.Fatalf("an old session: %d", c)
	}
	if c, _ := box.do(h, "POST", "/api/devices/"+box[deviceCookie].Value+"/unlink", `{}`, outside); c != 200 {
		t.Fatalf("unlink: %d", c)
	}
	if c, _ := box.do(h, "GET", "/m/x/ping", ``, outside); c != 401 {
		t.Fatalf("an old session after unlinking: %d", c)
	}
}

// TestLookLike: a TV that comes back as a new device (another address of the server, its cookie gone) is offered the
// look the user set on it, not its TorrServer; another user's and another kind's are not
func TestLookLike(t *testing.T) {
	a, _ := testAuth(t)
	add := func(id, auto, user string, seen int64, settings string) *Device {
		d := &Device{ID: id, Auto: auto, Kind: "tv", Seen: seen, Users: map[string]int64{user: seen}}
		if settings != "" {
			d.Settings = json.RawMessage(settings)
		}
		a.dev.list[id] = d
		return d
	}
	add("1", "Телевизор Samsung", "anna", 1, `{"device":{"scale":0.9}}`)
	add("2", "Телевизор Samsung", "anna", 2, `{"device":{"cardTrailerSound":true},"device_ts":{"url":"http://ts"}}`)
	add("3", "Телевизор LG", "anna", 3, `{"device":{"scale":1.1}}`)
	add("4", "Телевизор Samsung", "mama", 4, `{"device":{"scale":1.1}}`)
	tv := add("5", "Телевизор Samsung", "anna", 5, "")
	if got := string(a.lookLike(tv, "anna")); got != `{"cardTrailerSound":true}` {
		t.Fatalf("the look: %s", got)
	}
	if got := a.lookLike(tv, "boss"); got != nil {
		t.Fatalf("somebody else's look: %s", got)
	}
}

// TestAdminSetsUp: an admin pairs a box for another user (a parent's) with the admin's own settings, then sees and
// changes it; the user cannot hand the box to somebody else
func TestAdminSetsUp(t *testing.T) {
	a, h := testAuth(t)
	const outside = "203.0.113.7"
	admin, box := jar{}, jar{}
	admin.do(h, "POST", "/api/auth/setup", `{"name":"anna","password":"secret-1"}`, "192.168.1.50")
	if _, err := a.createUser(context.Background(), "mama", "secret-2", false); err != nil {
		t.Fatal(err)
	}
	admin.do(h, "PUT", "/api/device", `{"settings":{"tv_playlists":[{"id":"k","url":"http://iptv.example/l.m3u","on":true}]}}`, outside)
	_, b := box.do(h, "POST", "/api/auth/pair", ``, outside)
	var pr struct{ Code, Token string }
	json.Unmarshal([]byte(b), &pr)
	if c, b := admin.do(h, "POST", "/api/pair", `{"code":"`+pr.Code+`","as":"mama","from":"`+admin[deviceCookie].Value+`"}`, outside); c != 200 {
		t.Fatalf("pair as mama: %d %s", c, b)
	}
	box.do(h, "GET", "/api/auth/pair/"+pr.Token, ``, outside)
	if _, b := box.do(h, "GET", "/api/auth", ``, outside); !strings.Contains(b, `"name":"mama"`) {
		t.Fatalf("the box is not mama's: %s", b)
	}
	if _, b := box.do(h, "GET", "/api/device", ``, outside); !strings.Contains(b, "iptv.example") {
		t.Fatalf("the box took no settings: %s", b)
	}
	// the admin sees it among everybody's, with its settings, and changes them
	_, b = admin.do(h, "GET", "/api/devices?all=1", ``, outside)
	if !strings.Contains(b, "mama") || !strings.Contains(b, "iptv.example") {
		t.Fatalf("all devices: %s", b)
	}
	if c, _ := admin.do(h, "POST", "/api/devices/"+box[deviceCookie].Value, `{"settings":{"device_sync":"off"}}`, outside); c != 200 {
		t.Fatalf("the admin changes mama's box: %d", c)
	}
	// mama cannot log a device in as anna
	_, b = jar{}.do(h, "POST", "/api/auth/pair", ``, outside)
	json.Unmarshal([]byte(b), &pr)
	if c, _ := box.do(h, "POST", "/api/pair", `{"code":"`+pr.Code+`","as":"anna"}`, outside); c != 403 {
		t.Fatalf("mama pairs as anna: %d", c)
	}
}

func TestKindOf(t *testing.T) {
	for ua, want := range map[string]string{
		"Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Version/18.0 Mobile/15E148 Safari/604.1": "phone",
		"Mozilla/5.0 (Linux; Android 14; SM-S911B) AppleWebKit/537.36 Chrome/131.0 Mobile Safari/537.36":                      "phone",
		"Mozilla/5.0 (Linux; Android 13; SM-X710) AppleWebKit/537.36 Chrome/131.0 Safari/537.36":                              "tablet",
		"Mozilla/5.0 (Linux; Android 9; Z2600 Build/PI; wv) AppleWebKit/537.36 Version/4.0 Chrome/120.0 Safari/537.36":        "tv",
		"Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 Chrome/131.0 Safari/537.36":                             "computer",
	} {
		if got := kindOf(ua); got != want {
			t.Errorf("%s: %s, want %s", ua, got, want)
		}
	}
}

// TestAutoNameTV: a TV's own browser is named by the TV, not by the "Safari" in its User-Agent
func TestAutoNameTV(t *testing.T) {
	for ua, want := range map[string]string{
		"KinoGo/0.7.8 (Apple TV; tvOS)": "Apple TV · приложение",
		"Mozilla/5.0 (SMART-TV; LINUX; Tizen 9.0) AppleWebKit/537.36 (KHTML, like Gecko) 120.0.6099.5/9.0 TV Safari/537.36":           "Телевизор Samsung",
		"Mozilla/5.0 (Web0S; Linux/SmartTV) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/108.0.5359.211 Safari/537.36 WebAppManager": "Телевизор LG",
	} {
		if got := autoName(ua); got != want {
			t.Errorf("%s: %q, want %q", ua, got, want)
		}
		if kindOf(ua) != "tv" {
			t.Errorf("%s: not a TV", ua)
		}
	}
}

// every device's «Качество картинок» is set to «высокое» once; a choice made afterwards stays
func TestImgHighOnce(t *testing.T) {
	a, _ := testAuth(t)
	ctx := context.Background()
	a.store.DeleteKV(ctx, "once/device-img-high")
	for id, s := range map[string]string{
		"aa000000000000000000000000000000": `{"device":{"imgQuality":"mid","scale":1.2},"device_sync":"off"}`,
		"bb000000000000000000000000000000": `{"device_ts":{"url":"http://ts.example"}}`,
	} {
		b, _ := json.Marshal(Device{ID: id, Name: "x", Settings: json.RawMessage(s)})
		a.store.SetKV(ctx, "device/"+id, b)
	}
	a.loadDevices(ctx)
	for _, id := range []string{"aa000000000000000000000000000000", "bb000000000000000000000000000000"} {
		var s struct {
			Device map[string]any `json:"device"`
		}
		json.Unmarshal(a.device(id).Settings, &s)
		if s.Device["imgQuality"] != "high" {
			t.Fatalf("%s: %v", id, s.Device)
		}
	}
	if s := string(a.device("aa000000000000000000000000000000").Settings); !strings.Contains(s, `"scale":1.2`) || !strings.Contains(s, `"device_sync":"off"`) {
		t.Fatalf("other settings lost: %s", s)
	}
	a.changeDevice(ctx, "aa000000000000000000000000000000", func(d *Device) { d.Settings = json.RawMessage(`{"device":{"imgQuality":"low"}}`) })
	a.loadDevices(ctx)
	if s := string(a.device("aa000000000000000000000000000000").Settings); !strings.Contains(s, `"low"`) {
		t.Fatalf("set again: %s", s)
	}
}
