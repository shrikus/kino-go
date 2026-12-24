package iptv

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

// two addresses with one key: whoever opens the other one gets nothing of the shared one, nor is taken for one who
// knows its address
func TestOneKeyTwoPlaylists(t *testing.T) {
	const a, b = "http://192.0.2.1/l?904717", "http://192.0.2.1/l?2263128"
	key := keyOf(a, "")
	if key != keyOf(b, "") {
		t.Fatal("the pair")
	}
	m := testModule(t)
	m.loadShares(context.Background())
	boss, anna := core.Viewer{Name: "boss", Admin: true}, core.Viewer{Name: "anna"}
	call(m, m.handleSetShared, "POST", "/shared", `{"url":"`+a+`","name":"Дом","on":true}`, boss)
	call(m, m.handleSetShare, "POST", "/share", `{"user":"anna","on":true}`, boss)
	st := &loaded{at: time.Now(), channels: []Channel{{ID: key + ".one", Name: "Первый", Group: "Новости", url: "http://192.0.2.1/one?token=SECRET"}}}
	m.sources[key] = &source{pl: Playlist{ID: key, URL: a}, st: st, used: time.Now(), by: "boss"}
	play := func() string {
		_, s := call(m, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("id", key+".one"); m.handlePlay(w, r) }, "GET", "/play/x", "", anna)
		return s
	}
	if s := play(); !strings.Contains(s, "/stream/") || strings.Contains(s, "SECRET") {
		t.Fatalf("before: %s", s)
	}
	if code, _ := openAs(m, anna, `{"url":"`+b+`"}`); code != http.StatusConflict {
		t.Fatalf("the other address opened: %d", code)
	}
	if s := play(); strings.Contains(s, "SECRET") {
		t.Fatal("the provider's address handed out")
	}
	// not loaded now, its snapshot left: not for the other address either
	m.saveSnap(key, st)
	m.remember(context.Background(), key, record{URL: a})
	if !m.recorded(context.Background(), key, a, "") || m.recorded(context.Background(), key, b, "") {
		t.Fatal("whose the snapshot is")
	}
	delete(m.sources, key)
	if _, err := m.open(as(anna), b, "", opener{name: "anna"}); err != errKey || m.sources[key] != nil {
		t.Fatalf("opened over a shared one: %v", err)
	}
}

// long fields cut, an address too long left out, no more than maxKept of it all; an ordinary list of 20 thousand
// channels whole
func TestPlaylistCaps(t *testing.T) {
	var b strings.Builder
	b.WriteString("#EXTM3U\n")
	for i := 0; i < maxChannels; i++ {
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-id=\"ch%d\" tvg-logo=\"http://logos.example/%s/%d.png\" group-title=\"Кино и сериалы\",Канал номер %d HD\nhttp://tv.example/%s/%d/video.m3u8?token=%s\n",
			i, strings.Repeat("l", 100), i, i, strings.Repeat("p", 60), i, strings.Repeat("t", 300))
	}
	if chs, _, _, err := parseM3U(strings.NewReader(b.String())); err != nil || len(chs) != maxChannels {
		t.Fatalf("an ordinary list: %d %v", len(chs), err)
	}
	pad := strings.Repeat("x", 500<<10)
	b.Reset()
	fmt.Fprintf(&b, "#EXTM3U\n#EXTINF:-1 tvg-id=\"%s\" tvg-logo=\"http://x/%s\",%s\nhttp://tv.example/1\n#EXTINF:-1,Two\nhttp://tv.example/%s\n", pad[:9000], pad[:9000], pad, pad)
	for i := 0; i < 4000; i++ {
		fmt.Fprintf(&b, "#EXTINF:-1 tvg-logo=\"http://x/%s\",n\nhttp://tv.example/%d/%s\n", pad[:3900], i, pad[:3900])
	}
	chs, _, _, err := parseM3U(strings.NewReader(b.String()))
	if err != nil || len(chs) < 2 || len(chs[0].Name) != nameMax || len(chs[0].tvg) != nameMax || chs[0].Logo != "" || chs[1].Name == "Two" {
		t.Fatalf("caps: %d %v", len(chs), err)
	}
	if n := (&loaded{channels: chs}).size(); n > maxKept+maxKept/10 {
		t.Fatalf("%d MB kept", n>>20)
	}
}

// a user's playlists hold so much together; an admin's are not counted
func TestUserBytes(t *testing.T) {
	m := testModule(t)
	m.sources["1"] = &source{by: "anna", size: userBytes - 1000}
	mine, other := &source{by: "anna"}, &source{by: "bob"}
	if m.room(mine) != 1000 || m.room(other) != userBytes || m.room(&source{by: "anna", admin: true}) != userBytes {
		t.Fatal(m.room(mine), m.room(other))
	}
}

// loads: so many of one user's at once, the others' go on
func TestLoadTurns(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	leave, err := turn(ctx, guideLoads, &guideLoadsBy, "anna")
	if err != nil {
		t.Fatal(err)
	}
	defer leave()
	if _, err := turn(ctx, guideLoads, &guideLoadsBy, "anna"); err == nil {
		t.Fatal("two guides of one user at once")
	}
	ctx, cancel = context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	other, err := turn(ctx, guideLoads, &guideLoadsBy, "bob")
	if err != nil {
		t.Fatal("another user held back", err)
	}
	other()
}

// an admin opening a list of the internet's does not let it name home addresses; one at home, or one an admin shares, may
func TestHomeList(t *testing.T) {
	m := testModule(t)
	m.loadShares(context.Background())
	boss := core.Viewer{Name: "boss", Admin: true}
	ctx, cancel := context.WithCancel(as(boss))
	cancel() // the load itself is not waited for
	open := func(u string) bool {
		m.sources[keyOf(u, "")] = &source{pl: Playlist{ID: keyOf(u, ""), URL: u}, by: "anna", used: time.Now(), st: &loaded{at: time.Now(), channels: []Channel{{}}}}
		s, err := m.open(ctx, u, "", opener{name: "boss", lan: true})
		if err != nil || !s.admin {
			t.Fatal(err)
		}
		return s.lan
	}
	if open("http://203.0.113.9/list.m3u") {
		t.Fatal("a list of the internet's let home")
	}
	if !open("http://192.168.1.5/list.m3u") {
		t.Fatal("a list at home not let there")
	}
	call(m, m.handleSetShared, "POST", "/shared", `{"url":"http://203.0.113.10/list.m3u","name":"Дом","on":true}`, boss)
	if !open("http://203.0.113.10/list.m3u") {
		t.Fatal("a shared list not let home")
	}
}

// one user's streams through the server: so many at once
func TestStreamsPerUser(t *testing.T) {
	srv := hlsProvider(t)
	m := testModule(t)
	m.loadShares(context.Background())
	m.shared["k"], m.shareTo["anna-s"], m.shareTo["bob-s"] = sharedPL{Key: "k"}, true, true
	for i := 0; i < streamsOf.Max; i++ {
		leave, ok := streamsOf.Take("anna-s")
		if !ok {
			t.Fatal("within the cap")
		}
		defer leave()
	}
	stream := func(user string) int {
		tk, _ := m.seal(context.Background(), ticket{U: srv.URL + "/live/one/seg1.ts", E: time.Now().Add(time.Minute).Unix(), L: true, K: "k", N: user})
		code, _ := call(m, m.handleStream, "GET", "/stream/s.ts?t="+tk, "", core.Viewer{})
		return code
	}
	if a, b := stream("anna-s"), stream("bob-s"); a != http.StatusTooManyRequests || b != http.StatusOK {
		t.Fatal(a, b)
	}
}
