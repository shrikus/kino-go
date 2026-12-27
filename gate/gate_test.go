package gate

import (
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hashF = "ffffffffffffffffffffffffffffffffffffffff"
)

// fakeTS: a TorrServer that knows no users, as the real one
type fakeTS struct {
	mu    sync.Mutex
	list  map[string]string // hash -> title
	calls []string
	hold  chan struct{} // streams wait on it
	auth  bool          // a login reached it
	stat  string        // a stream's state, and the cache: none — of an ordinary film
	cache string
}

func (f *fakeTS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.auth = f.auth || r.Header.Get("Authorization") != ""
	f.mu.Unlock()
	js := func(v any) { json.NewEncoder(w).Encode(v) }
	one := func(h string) map[string]any {
		return map[string]any{"hash": h, "title": f.list[h], "name": "name", "data": "x"}
	}
	switch {
	case r.URL.Path == "/torrents":
		var q map[string]any
		json.NewDecoder(r.Body).Decode(&q)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, fmt.Sprint(q["action"], " ", q["hash"], q["link"]))
		h, _ := q["hash"].(string)
		switch q["action"] {
		case "add":
			h = magnetHash(q["link"].(string))
			f.list[h] = fmt.Sprint(q["title"])
			js(one(h))
		case "get":
			js(one(h))
		case "rem":
			delete(f.list, h)
		case "list":
			out := []any{}
			for h := range f.list {
				out = append(out, one(h))
			}
			js(out)
		}
	case r.URL.Path == "/torrent/upload":
		f.mu.Lock()
		defer f.mu.Unlock()
		f.list[hashF] = r.FormValue("title")
		js(one(hashF))
	case r.URL.Path == "/settings":
		js(map[string]any{"CacheSize": 1, "SslKey": "secret"})
	case r.URL.Path == "/cache":
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, "cache")
		io.WriteString(w, cmp.Or(f.cache, `{"PiecesLength":1048576,"PiecesCount":2000,"Pieces":{}}`))
	case r.URL.Path == "/stream" && r.URL.Query().Has("stat"):
		f.mu.Lock()
		defer f.mu.Unlock()
		io.WriteString(w, cmp.Or(f.stat, `{"file_stats":[{"id":1,"path":"a.mkv","length":2000000000}]}`))
	case strings.HasPrefix(r.URL.Path, "/stream"):
		io.WriteString(w, "video")
		w.(http.Flusher).Flush()
		if f.hold != nil {
			select {
			case <-f.hold:
			case <-r.Context().Done():
			}
		}
	default:
		io.WriteString(w, "MatriX.152")
	}
}

func acc(login string) Account {
	return Account{Login: login, Pass: hashPass("p-" + login), Until: time.Now().Unix() + 3600, Streams: 2, IPs: 2}
}

func setup(t *testing.T) (*Gate, *fakeTS) {
	ts := &fakeTS{list: map[string]string{}}
	up := httptest.NewServer(ts)
	t.Cleanup(up.Close)
	g, err := New(Config{Upstream: up.URL, Dir: t.TempDir()}, slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	g.setAccounts([]Account{acc("ann"), acc("bob")})
	return g, ts
}

func req(user, ip, method, target, body string) *http.Request {
	r := httptest.NewRequest(method, target, strings.NewReader(body))
	r.RemoteAddr = ip + ":1000"
	if user != "" {
		r.SetBasicAuth(user, "p-"+user)
	}
	return r
}

func do(g *Gate, user, method, target, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	g.ServeHTTP(w, req(user, "8.8.8.8", method, target, body))
	return w
}

func want(t *testing.T, w *httptest.ResponseRecorder, code int) {
	t.Helper()
	if w.Code != code {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, code, w.Body)
	}
}

func add(t *testing.T, g *Gate, user, hash, title string) {
	t.Helper()
	want(t, do(g, user, "POST", "/torrents", `{"action":"add","link":"magnet:?xt=urn:btih:`+hash+`","title":"`+title+`"}`), 200)
}

func TestLogin(t *testing.T) {
	g, ts := setup(t)
	want(t, do(g, "", "GET", "/echo", ""), 401)
	want(t, do(g, "eve", "GET", "/echo", ""), 401)
	if do(g, "", "GET", "/echo", "").Header().Get("WWW-Authenticate") == "" || do(g, "eve", "GET", "/echo", "").Header().Get("WWW-Authenticate") != "" {
		t.Fatal("a login is asked for once: a player needs it, a second time a browser shows its window")
	}
	want(t, do(g, "ann", "GET", "/echo", ""), 200)
	want(t, do(g, "", "OPTIONS", "/torrents", ""), 204)
	if ts.auth {
		t.Fatal("the viewer's login went to TorrServer")
	}
	key := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	link := "/stream/x?link=" + hashA + "&index=1&stat&auth="
	if c := do(g, "", "GET", link+key("ann:p-ann"), "").Code; c != 404 { // let in; the torrent is not added
		t.Fatal("a link with its own key", c)
	}
	want(t, do(g, "", "GET", link+key("ann:wrong"), ""), 401)
	want(t, do(g, "", "GET", "/echo?auth="+key("ann:p-ann"), ""), 401) // streams only
	old := acc("ann")
	old.Until = time.Now().Unix() - 1
	g.setAccounts([]Account{old})
	want(t, do(g, "ann", "GET", "/echo", ""), 402)
	for range maxTries {
		do(g, "eve", "GET", "/echo", "")
	}
	want(t, do(g, "eve", "GET", "/echo", ""), 429)
	g.setAccounts([]Account{acc("ann")})
	want(t, do(g, "ann", "GET", "/echo", ""), 200) // the same home, the right password
}

// An address with the key in it: everything works by it, the player's link too, and it is nobody else's
func TestKeyed(t *testing.T) {
	g, ts := setup(t)
	ann, bob := acc("ann"), acc("bob")
	ann.Pass, bob.Pass = hashPass("abcdefgh2345"), hashPass("bbbbbbbb2345")
	g.setAccounts([]Account{ann, bob})
	add := `{"action":"add","link":"magnet:?xt=urn:btih:` + hashA + `","title":"Film"}`
	for _, a := range []string{"/abcdefgh2345", "/abcdefgh2345:8090", "/abcdefgh2345:8090:8090"} {
		want(t, do(g, "", "GET", a+"/echo", ""), 200)
		want(t, do(g, "", "POST", a+"/torrents", add), 200)
		want(t, do(g, "", "GET", a+"/stream/x.mkv?link="+hashA+"&index=1&play", ""), 200)
	}
	want(t, do(g, "bob", "GET", "/abcdefgh2345/echo", ""), 200) // the app's login for another server is not looked at
	want(t, do(g, "", "GET", "/bbbbbbbb2345/stream/x.mkv?link="+hashA+"&index=1&play", ""), 404)
	want(t, do(g, "", "GET", "/abcdefgh2345", ""), 404)
	want(t, do(g, "", "GET", "/abcdefgh2345/shutdown", ""), 404)
	w := do(g, "", "GET", "/abcdefgh2346/echo", "")
	want(t, w, 401)
	if w.Header().Get("WWW-Authenticate") != "" {
		t.Fatal("a wrong key: no window for a login")
	}
	for range maxTries {
		do(g, "", "GET", "/abcdefgh2346/echo", "")
	}
	want(t, do(g, "", "GET", "/abcdefgh2346/echo", ""), 429)
	want(t, do(g, "", "GET", "/abcdefgh2345/echo", ""), 200)
	if ts.auth {
		t.Fatal("a login went to TorrServer")
	}
	g.setAccounts([]Account{bob}) // another password, the term over: the address is dead
	want(t, do(g, "", "GET", "/abcdefgh2345/echo", ""), 429)
}

func TestApart(t *testing.T) {
	g, ts := setup(t)
	add(t, g, "ann", hashA, "Ann's")
	add(t, g, "ann", hashB, "Ann's")
	add(t, g, "bob", hashB, "Bob's")
	var list []map[string]any
	json.Unmarshal(do(g, "bob", "POST", "/torrents", `{"action":"list"}`).Body.Bytes(), &list)
	if len(list) != 1 || list[0]["hash"] != hashB || list[0]["title"] != "Bob's" || list[0]["data"] != nil {
		t.Fatalf("bob's list: %v", list)
	}
	for _, x := range [][3]string{
		{"POST", "/torrents", `{"action":"get","hash":"` + hashA + `"}`}, {"POST", "/torrents", `{"action":"rem","hash":"` + hashA + `"}`},
		{"POST", "/cache", `{"action":"get","hash":"` + hashA + `"}`}, {"GET", "/ffp/" + hashA + "/1", ""}, {"GET", "/play/" + hashA + "/1", ""},
		{"GET", "/stream/x.mkv?link=" + hashA + "&index=1&play", ""}, {"GET", "/stream?link=magnet:?xt=urn:btih:" + hashA + "&index=1&play", ""},
		{"GET", "/stream?link=http://torrserver/x.torrent&play", ""}, {"GET", "/shutdown", ""}, {"GET", "/playlistall/all.m3u", ""},
		{"POST", "/waf", "{}"}, {"GET", "/", ""}, {"GET", "/ffp/" + hashB + "/../../shutdown", ""},
	} {
		want(t, do(g, "bob", x[0], x[1], x[2]), 404)
	}
	want(t, do(g, "bob", "POST", "/torrents", `{"action":"rem","hash":"`+hashB+`"}`), 200)
	if _, ok := ts.list[hashB]; !ok {
		t.Fatal("bob removed what ann still has")
	}
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"wipe"}`), 200)
	if len(ts.list) != 0 {
		t.Fatalf("left on TorrServer: %v", ts.list)
	}
}

func TestSettings(t *testing.T) {
	g, _ := setup(t)
	w := do(g, "ann", "POST", "/settings", `{"action":"get"}`)
	if want(t, w, 200); strings.Contains(w.Body.String(), "secret") || !strings.Contains(w.Body.String(), "CacheSize") {
		t.Fatal(w.Body)
	}
	want(t, do(g, "ann", "POST", "/settings", `{"action":"set","sets":{}}`), 403)
	want(t, do(g, "ann", "POST", "/settings", `{"action":"def"}`), 403)
}

func TestStreams(t *testing.T) {
	g, ts := setup(t)
	ts.hold = make(chan struct{})
	add(t, g, "ann", hashA, "")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = r.Header.Get("X-Test-IP") + ":1"
		g.ServeHTTP(w, r)
	}))
	defer srv.Close()
	play := func(ip string, id int) *http.Response {
		r, _ := http.NewRequest("GET", fmt.Sprintf("%s/stream/a.mkv?link=%s&index=%d&play", srv.URL, hashA, id), nil)
		r.SetBasicAuth("ann", "p-ann")
		r.Header.Set("X-Test-IP", ip)
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { res.Body.Close() })
		return res
	}
	first := play("1.1.1.1", 1)
	if first.StatusCode != 200 || play("1.1.1.1", 1).StatusCode != 200 { // the same video's second connection
		t.Fatal("one video")
	}
	if play("2.2.2.2", 1).StatusCode != 200 {
		t.Fatal("the second device")
	}
	if c := play("1.1.1.1", 2).StatusCode; c != 429 {
		t.Fatalf("a third video: %d", c)
	}
	if v, u := g.live.counts(); v != 2 || u != 1 {
		t.Fatal(v, u)
	}
	g.setAccounts(nil) // the account ended by the admin: its streams end
	done := make(chan struct{})
	go func() { io.Copy(io.Discard, first.Body); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the stream of an ended account goes on")
	}
	for i := 0; ; i++ {
		if v, _ := g.live.counts(); v == 0 {
			break
		} else if i > 100 {
			t.Fatal("places not given back")
		}
		time.Sleep(10 * time.Millisecond)
	}
	a := acc("ann")
	a.IPs, a.Streams = 1, 5
	if _, why := g.live.open(video{"ann", "1.1.1.1", hashA, "1"}, a, func() {}); why != "" {
		t.Fatal(why)
	}
	if _, why := g.live.open(video{"ann", "2.2.2.2", hashA, "1"}, a, func() {}); why == "" {
		t.Fatal("a second address let in")
	}
}

const (
	public  = "d8:announce3:udp4:infod6:lengthi5e4:name1:a12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaaee"
	private = "d8:announce3:udp4:infod6:lengthi5e4:name1:a12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaa7:privatei1eee"
)

func TestTorrentFiles(t *testing.T) {
	g, ts := setup(t)
	files := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/public":
			io.WriteString(w, public)
		case "/private":
			io.WriteString(w, private)
		case "/magnet":
			w.Header().Set("Location", "magnet:?xt=urn:btih:"+hashA)
			w.WriteHeader(302)
		default:
			io.WriteString(w, "<html>")
		}
	}))
	defer files.Close()
	link := func(p string) string { return `{"action":"add","title":"T","link":"` + files.URL + p + `"}` }
	w := do(g, "ann", "POST", "/torrents", link("/public"))
	if want(t, w, 400); !strings.Contains(w.Body.String(), "домашн") {
		t.Fatalf("a loopback address fetched: %s", w.Body)
	}
	g.fetch = fetcher(nil)
	want(t, do(g, "ann", "POST", "/torrents", link("/public")), 200)
	want(t, do(g, "ann", "POST", "/torrents", link("/magnet")), 200)
	if !g.own.has("ann", hashF) || !g.own.has("ann", hashA) {
		t.Fatal("not noted as hers")
	}
	w = do(g, "ann", "POST", "/torrents", link("/private"))
	if want(t, w, 400); !strings.Contains(w.Body.String(), "закрытого трекера") {
		t.Fatal(w.Body)
	}
	want(t, do(g, "ann", "POST", "/torrents", link("/html")), 400)
	ts.mu.Lock()
	n := len(ts.list)
	ts.mu.Unlock()
	if n != 2 {
		t.Fatal(n)
	}
	var b strings.Builder
	mw := multipart.NewWriter(&b)
	f, _ := mw.CreateFormFile("file", "x")
	io.WriteString(f, private)
	mw.Close()
	r := req("bob", "8.8.8.8", "POST", "/torrent/upload", b.String())
	r.Header.Set("Content-Type", mw.FormDataContentType())
	rec := httptest.NewRecorder()
	g.ServeHTTP(rec, r)
	want(t, rec, 400)
}

func TestPlace(t *testing.T) {
	if place("2001:db8:1:2:aaaa::1") != place("2001:db8:1:2:bbbb::2") || place("2001:db8:1:2::1") == place("2001:db8:1:3::1") || place("8.8.8.8") != "8.8.8.8" {
		t.Fatal("an IPv6 home is one place, an IPv4 address is one")
	}
}

func TestMagnet(t *testing.T) {
	m, h := cleanMagnet("magnet:?xt=urn:btih:" + strings.ToUpper(hashA) + "&dn=A+b&ws=http://10.0.0.1/&xs=http://x.y/&tr=" +
		url.QueryEscape("http://torrserver:8090/shutdown") + "&tr=" + url.QueryEscape("http://127.0.0.1/a") + "&tr=" + url.QueryEscape("udp://t.example.org:1/ann"))
	if h != hashA || strings.Contains(m, "ws=") || strings.Contains(m, "xs=") || strings.Contains(m, "8090") || strings.Contains(m, "127.0") || !strings.Contains(m, "t.example.org") {
		t.Fatal(m)
	}
}

func FuzzBencode(f *testing.F) {
	f.Add([]byte(public))
	f.Add([]byte("d4:infod4:name1:a"))
	f.Fuzz(func(t *testing.T, b []byte) { checkTorrent(b) })
}

func TestSync(t *testing.T) {
	g, _ := setup(t)
	answer := `{"accounts":[]}`
	kino := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(401)
			return
		}
		io.WriteString(w, answer)
	}))
	defer kino.Close()
	g.cfg.Kino = kino.URL
	if g.sync(context.Background(), Report{}) == nil || len(g.accs) != 2 {
		t.Fatal("a refusal must leave the accounts")
	}
	g.cfg.Key = "k"
	answer = `{}`
	if g.sync(context.Background(), Report{}) == nil || len(g.accs) != 2 {
		t.Fatal("an answer without accounts must leave them")
	}
	b, _ := json.Marshal(map[string]any{"accounts": []Account{acc("eve")}})
	answer = string(b)
	if err := g.sync(context.Background(), Report{}); err != nil {
		t.Fatal(err)
	}
	again, err := New(g.cfg, g.log)
	if err != nil {
		t.Fatal(err)
	}
	want(t, do(again, "eve", "GET", "/echo", ""), 200) // kept over a restart
	want(t, do(again, "ann", "GET", "/echo", ""), 401)
}

// What a torrent names is not called unless it is a tracker: TorrServer has no such check, and it may be told to call itself.
func TestTrackers(t *testing.T) {
	for tr, want := range map[string]bool{
		"udp://opentor.net:6969": true, "http://bt2.t-ru.org/ann?magnet": true, "http://bt02.nnm-club.info:2710/announce": true,
		"http://127.0.0.1:8090/shutdown": false, "http://torrserver.:8090/shutdown": false, "http://127.0.0.1.nip.io/shutdown": false,
		"http://evil.example/big": false, "http://t-ru.org.evil.example/": false, "http://xt-ru.org/": false, "udp://10.0.0.1:80": false,
		"udp://torrserver.:80": false, "http://bt.t-ru.org:8090/shutdown": false, "file:///etc/passwd": false,
	} {
		if goodTracker(tr) != want {
			t.Errorf("%s: %v", tr, !want)
		}
	}
	str := func(s string) string { return fmt.Sprintf("%d:%s", len(s), s) }
	good, bad := str("udp://opentor.net:6969"), str("http://127.0.0.1:8090/shutdown")
	info := "d6:lengthi5e4:name1:x12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaae"
	in := "d8:announce" + bad + "13:announce-listll" + bad + good + "el" + good + "ee4:info" + info + "5:nodesll4:hosti1eee8:url-list" + str("http://10.0.0.1/") + "e"
	if err := checkTorrent([]byte(in)); err != nil {
		t.Fatal(err)
	}
	out := string(cleanTorrent([]byte(in)))
	if want := "d8:announce" + good + "13:announce-listll" + good + "ee4:info" + info + "e"; out != want {
		t.Fatalf("%s\nwant %s", out, want)
	}
	if out := string(cleanTorrent([]byte("d8:announce" + bad + "4:info" + info + "e"))); out != "d4:info"+info+"e" {
		t.Fatal(out)
	}
}

// One renter's torrents do not break another's list, stay on the server for good, or hold everybody's memory.
func TestListOfMany(t *testing.T) {
	g, ts := setup(t)
	add(t, g, "bob", hashB, "Bob's")
	add(t, g, "ann", hashA, strings.Repeat("я", 5000))
	if n := len(g.own.of("ann")[hashA].Title); n > maxTitle {
		t.Fatalf("a title of %d bytes kept", n)
	}
	ts.mu.Lock()
	ts.list[hashF] = strings.Repeat("x", 40<<20)
	ts.mu.Unlock()
	w := do(g, "bob", "POST", "/torrents", `{"action":"list"}`)
	want(t, w, 200)
	if !strings.Contains(w.Body.String(), "Bob's") || w.Body.Len() > 1000 {
		t.Fatalf("bob's list: %d bytes", w.Body.Len())
	}
	g.setAccounts([]Account{acc("bob")}) // ann's term is over
	g.tidy(time.Now())
	if !g.own.has("ann", hashA) {
		t.Fatal("her list does not wait for her")
	}
	g.tidy(time.Now().Add(awayFor))
	for range 100 {
		ts.mu.Lock()
		_, still := ts.list[hashA]
		ts.mu.Unlock()
		if !still {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("ann's torrent stays on TorrServer")
}

// A film in parts through the subtitles' path would be watching without a place.
func TestSubOfFilm(t *testing.T) {
	part := func(total string) *http.Response {
		return &http.Response{StatusCode: 206, ContentLength: 100, Header: http.Header{"Content-Range": {"bytes 0-99/" + total}}}
	}
	if small(part("1000000000")) || small(part("*")) || !small(part("90000")) || small(&http.Response{StatusCode: 200, ContentLength: 1 << 30}) {
		t.Fatal("small")
	}
	var s slots
	done, ok := s.take("x", 1)
	if _, again := s.take("x", 1); !ok || again {
		t.Fatal("slots")
	}
	done()
	if _, ok := s.take("x", 1); !ok {
		t.Fatal("a slot is not given back")
	}
}

func TestOthersKeys(t *testing.T) {
	if x := mine(map[string]any{"hash": hashA, "name": "n", "torrs_hash": "packed"}, owned{}); x["torrs_hash"] != nil {
		t.Fatal("another's trackers are shown")
	}
}
