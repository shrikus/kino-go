package iptv

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

// hlsProvider: a playlist of one HLS channel, its m3u8 (a relative segment, a key by URI="…") and the segment
func hlsProvider(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list.m3u":
			fmt.Fprintf(w, "#EXTM3U\n#EXTINF:-1 tvg-id=\"one\" group-title=\"Новости\",Первый\n%s/live/one/index.m3u8?token=SECRET\n", srv.URL)
		case "/live/one/index.m3u8":
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key.bin?token=SECRET\"\n#EXTINF:6,\nseg1.ts?token=SECRET\n")
		case "/live/one/seg1.ts":
			w.Header().Set("Content-Type", "video/mp2t")
			fmt.Fprint(w, "TS-BYTES")
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func call(m *Module, h http.HandlerFunc, method, target, body string, v core.Viewer) (int, string) {
	r := httptest.NewRequest(method, target, strings.NewReader(body)).WithContext(as(v))
	w := httptest.NewRecorder()
	h(w, r)
	b, _ := io.ReadAll(w.Result().Body)
	return w.Code, string(b)
}

// TestShared: an admin's playlist shared — not to a user it is not shared with; to one it is, by its key only and
// its streams through the server: the m3u8 rewritten, every address in it the server's, the provider's never seen
func TestShared(t *testing.T) {
	srv := hlsProvider(t)
	m := testModule(t)
	m.loadShares(context.Background())
	boss, anna, olga := core.Viewer{Name: "boss", Admin: true}, core.Viewer{Name: "anna"}, core.Viewer{Name: "olga"}
	list := srv.URL + "/list.m3u"
	if code, _ := call(m, m.handleSetShared, "POST", "/shared", `{"url":"`+list+`","name":"Дом","on":true}`, anna); code != 403 {
		t.Fatal("a user shared a playlist")
	}
	if code, b := call(m, m.handleSetShared, "POST", "/shared", `{"url":"`+list+`","name":"Дом","on":true}`, boss); code != 200 {
		t.Fatal(code, b)
	}
	call(m, m.handleSetShare, "POST", "/share", `{"user":"anna","on":true}`, boss)
	// anna: the key, no address
	code, b := call(m, m.handleShared, "GET", "/shared", "", anna)
	var got []struct{ Key, Name, URL string }
	json.Unmarshal([]byte(b), &got)
	if code != 200 || len(got) != 1 || got[0].URL != "" || got[0].Name != "Дом" || strings.Contains(b, srv.URL) {
		t.Fatalf("anna's list: %d %s", code, b)
	}
	key := got[0].Key
	// olga: nothing, and the key alone shows her nothing
	if _, b := call(m, m.handleShared, "GET", "/shared", "", olga); strings.TrimSpace(b) != "[]" {
		t.Fatalf("olga's list: %s", b)
	}
	if _, b := call(m, m.handleChannels, "GET", "/channels?keys="+key, "", olga); strings.Contains(b, "Первый") {
		t.Fatal("olga sees a playlist not shared with her")
	}
	_, b = call(m, m.handleChannels, "GET", "/channels?keys="+key, "", anna)
	if !strings.Contains(b, "Первый") {
		t.Fatalf("anna sees no channels: %s", b)
	}
	id := key + "." + "one"
	var chs struct{ Channels []Channel }
	json.Unmarshal([]byte(b), &chs)
	if len(chs.Channels) == 1 {
		id = chs.Channels[0].ID
	}
	if code, _ := call(m, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("id", id); m.handlePlay(w, r) }, "GET", "/play/x", "", olga); code != 404 {
		t.Fatal("olga plays it")
	}
	// anna's link: the server's, sealed
	_, b = call(m, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("id", id); m.handlePlay(w, r) }, "GET", "/play/x", "", anna)
	var play struct{ URL, Direct string }
	json.Unmarshal([]byte(b), &play)
	if !strings.Contains(play.URL, "/m/iptv/stream/s.m3u8?t=") || play.Direct != play.URL || strings.Contains(b, "SECRET") || strings.Contains(b, srv.Listener.Addr().String()) {
		t.Fatalf("anna's link: %s", b)
	}
	// the admin: the provider's own
	_, b = call(m, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("id", id); m.handlePlay(w, r) }, "GET", "/play/x", "", boss)
	if !strings.Contains(b, "SECRET") {
		t.Fatalf("the admin's link: %s", b)
	}
	// the stream through the server, with no login: the m3u8 rewritten
	stream := func(link string) (int, string) {
		u, _ := url.Parse(link)
		r := httptest.NewRequest("GET", u.RequestURI(), nil)
		r.SetPathValue("name", "s")
		w := httptest.NewRecorder()
		m.handleStream(w, r)
		b, _ := io.ReadAll(w.Result().Body)
		return w.Code, string(b)
	}
	code, list8 := stream(play.URL)
	if code != 200 || strings.Contains(list8, "SECRET") || strings.Contains(list8, srv.Listener.Addr().String()) ||
		strings.Count(list8, "/m/iptv/stream/") != 2 || !strings.Contains(list8, `URI="`) {
		t.Fatalf("the m3u8: %d\n%s", code, list8)
	}
	var seg string
	for _, l := range strings.Split(list8, "\n") {
		if strings.Contains(l, "/m/iptv/stream/s.ts?t=") {
			seg = l
		}
	}
	if code, body := stream(seg); code != 200 || body != "TS-BYTES" {
		t.Fatalf("the segment: %d %q", code, body)
	}
	// a ticket tampered with, or out of date: refused
	if code, _ := stream(play.URL[:len(play.URL)-3] + "AAA"); code != 403 {
		t.Fatal("a tampered ticket let in")
	}
	old, _ := m.seal(context.Background(), ticket{U: srv.URL + "/live/one/seg1.ts", E: time.Now().Add(-time.Minute).Unix(), L: true})
	if code, _ := stream("http://x/m/iptv/stream/s.ts?t=" + old); code != 403 {
		t.Fatal("an old ticket let in")
	}
	// an address the provider's answer names on another host of the home network: not followed
	evil := ticket{U: srv.URL + "/live/one/index.m3u8", L: true, K: key, N: "anna"}
	from, _ := url.Parse(evil.U)
	out := string(m.rewrite(context.Background(), []byte("#EXTM3U\nhttp://192.168.1.1/router.ts\n"), from, "http://x", evil))
	for _, l := range strings.Split(out, "\n") {
		if i := strings.Index(l, "?t="); i > 0 {
			if tk, ok := m.unseal(context.Background(), l[i+3:]); !ok || tk.L {
				t.Fatalf("another host kept the home network: %+v", tk)
			}
		}
	}
	// sharing off: anna sees it no more, and her links stop at once
	call(m, m.handleSetShare, "POST", "/share", `{"user":"anna","on":false}`, boss)
	if _, b := call(m, m.handleChannels, "GET", "/channels?keys="+key, "", anna); strings.Contains(b, "Первый") {
		t.Fatal("anna still sees it")
	}
	if code, _ := stream(play.URL); code != 403 {
		t.Fatal("a link outlived the sharing")
	}
	// the playlist unshared: a key once handed out opens nothing, and never the provider's link
	call(m, m.handleSetShare, "POST", "/share", `{"user":"anna","on":true}`, boss)
	call(m, m.handleSetShared, "POST", "/shared", `{"url":"`+list+`","on":false}`, boss)
	if _, b := call(m, m.handleChannels, "GET", "/channels?keys="+key, "", anna); strings.Contains(b, "Первый") {
		t.Fatal("an unshared playlist's key still opens it")
	}
	if code, b := call(m, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("id", id); m.handlePlay(w, r) }, "GET", "/play/x", "", anna); code != 404 || strings.Contains(b, "SECRET") {
		t.Fatalf("an unshared playlist played: %d %s", code, b)
	}
	// a user who opened it from its address knows it: the provider's link, as before
	m.open(as(olga), list, "", opener{name: "olga"})
	_, b = call(m, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("id", id); m.handlePlay(w, r) }, "GET", "/play/x", "", olga)
	if !strings.Contains(b, "SECRET") {
		t.Fatalf("olga's own: %s", b)
	}
}
