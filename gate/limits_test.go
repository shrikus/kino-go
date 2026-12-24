package gate

import (
	"bytes"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// A stream's state is TorrServer's whole word on the torrent: what another account wrote in it is not shown.
func TestStatOfOthers(t *testing.T) {
	g, ts := setup(t)
	add(t, g, "ann", hashA, "Ann's")
	add(t, g, "bob", hashA, "Bob's")
	ts.mu.Lock()
	ts.stat = `{"hash":"` + hashA + `","title":"Ann's","poster":"ann.jpg","data":"ann","torrs_hash":"key","stat":3,"file_stats":[{"id":1,"path":"a.mkv","length":5}]}`
	ts.mu.Unlock()
	w := do(g, "bob", "GET", "/stream/a.mkv?link="+hashA+"&index=1&stat", "")
	want(t, w, 200)
	b := w.Body.String()
	if strings.Contains(strings.ToLower(b), "ann") || strings.Contains(b, "torrs_hash") || !strings.Contains(b, "Bob's") || !strings.Contains(b, `"path":"a.mkv"`) || !strings.Contains(b, `"stat":3`) {
		t.Fatal(b)
	}
}

// Requests begun and never finished do not fill the gate's memory.
func TestBodies(t *testing.T) {
	was := bodyFor
	bodyFor = 300 * time.Millisecond
	defer func() { bodyFor = was }()
	g, ts := setup(t)
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"list","data":"`+strings.Repeat("a", 100<<10)+`"}`), 200) // Lampa's card
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"list","data":"`+strings.Repeat("a", maxBody)+`"}`), 413)

	s := httptest.NewServer(g)
	defer s.Close()
	defer s.CloseClientConnections()
	for range manyBod {
		c, err := net.Dial("tcp", s.Listener.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		fmt.Fprintf(c, "POST /torrents HTTP/1.1\r\nHost: x\r\nAuthorization: Basic %s\r\nContent-Length: 1000\r\n\r\n{", base64.StdEncoding.EncodeToString([]byte("ann:p-ann")))
	}
	until(t, "nobody reads", func() bool {
		g.busy.mu.Lock()
		defer g.busy.mu.Unlock()
		return g.busy.m["ann body"] == manyBod
	})
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"list"}`), 429)
	want(t, do(g, "bob", "POST", "/torrents", `{"action":"list"}`), 200)
	until(t, "held for good", func() bool { return do(g, "ann", "POST", "/torrents", `{"action":"list"}`).Code == 200 })

	// the time to send a request is not the time to answer it
	ts.mu.Lock()
	r, _ := http.NewRequest("POST", s.URL+"/torrents", strings.NewReader(`{"action":"add","link":"`+hashA+`"}`))
	r.SetBasicAuth("ann", "p-ann")
	got := make(chan int, 1)
	go func() {
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			got <- 0
			return
		}
		defer res.Body.Close()
		if b, _ := io.ReadAll(res.Body); !strings.Contains(string(b), hashA) { // ended without a word
			got <- 0
			return
		}
		got <- res.StatusCode
	}()
	time.Sleep(3 * bodyFor)
	ts.mu.Unlock()
	if c := <-got; c != 200 {
		t.Fatal("a slow answer is cut", c)
	}
}

func hashOf(i int) string { return fmt.Sprintf("%040x", i+1) }

// did: how often TorrServer was asked so
func (f *fakeTS) did(call string) (n int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, call) {
			n++
		}
	}
	return n
}

// Large magnets are counted as large files are; what others have, and what is being watched, stays.
func TestHeavyMagnets(t *testing.T) {
	g, ts := setup(t)
	ts.mu.Lock()
	ts.cache = fmt.Sprintf(`{"PiecesLength":16384,"PiecesCount":%d}`, maxPieces)
	ts.mu.Unlock()
	play := func(user, hash string) int {
		return do(g, user, "GET", "/stream/x?index=1&play&link="+hash, "").Code
	}
	fit := manyHeavy / maxPieces
	for i := range fit {
		add(t, g, "ann", hashOf(i), "")
		if c := play("ann", hashOf(i)); c != 200 {
			t.Fatal(i, c)
		}
	}
	add(t, g, "ann", hashA, "")
	if play("ann", hashA) != 400 || ts.did("drop "+hashA) != 1 || ts.did("rem") != 0 || !g.own.has("ann", hashA) {
		t.Fatal("one too many: out of the memory, still in the list")
	}
	add(t, g, "bob", hashB, "")
	add(t, g, "ann", hashB, "")
	if play("ann", hashB) != 400 || ts.did("drop "+hashB) != 0 {
		t.Fatal("bob's torrent is stopped")
	}
	if play("bob", hashB) != 200 || play("ann", hashOf(0)) != 200 {
		t.Fatal("another account, or a film counted already")
	}
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"add","link":"`+hashA+`"}`), 400) // known: not even loaded

	// a film watched for long is still counted: others are refused, not its next piece
	g.large.mu.Lock()
	for h, w := range g.large.m["ann"] {
		w.at = time.Now().Add(-heavyFor + time.Second)
		g.large.m["ann"][h] = w
	}
	g.large.mu.Unlock()
	done, _ := g.live.open(video{"ann", "8.8.8.8", hashOf(0), "1"}, acc("ann"), func() {})
	defer done()
	g.tidy(time.Now())
	g.large.mu.Lock()
	kept, other := time.Since(g.large.m["ann"][hashOf(0)].at), time.Since(g.large.m["ann"][hashOf(1)].at)
	g.large.mu.Unlock()
	if kept > time.Minute || other < time.Minute {
		t.Fatal(kept, other)
	}
}

// Magnets nobody looks at are held too: a few at a time. Ordinary ones a client opens one after another all go in.
func TestFreshMagnets(t *testing.T) {
	g, ts := setup(t)
	link := func(i int) string { return `{"action":"add","link":"` + hashOf(i) + `"}` }
	for i := range maxFresh {
		want(t, do(g, "ann", "POST", "/torrents", link(i)), 200)
	}
	w := do(g, "ann", "POST", "/torrents", link(maxFresh))
	if want(t, w, 400); !strings.Contains(w.Body.String(), "новых раздач") {
		t.Fatal(w.Body)
	}
	want(t, do(g, "ann", "POST", "/torrents", link(0)), 200) // the same again
	want(t, do(g, "bob", "POST", "/torrents", link(maxFresh)), 200)
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"rem","hash":"`+hashOf(0)+`"}`), 200)
	want(t, do(g, "ann", "POST", "/torrents", link(maxFresh)), 200)
	for i := range 40 { // opened: a client asks for the files
		h := hashOf(100 + i)
		g.fresh.done(hashOf(1))
		add(t, g, "ann", h, "")
		if err := g.seen(t.Context(), "ann", h, []byte(`{"file_stats":[{"length":2000000000}]}`)); err != nil {
			t.Fatal(err)
		}
		if _, ok := g.sizes.get(h); !ok {
			t.Fatal("not looked at")
		}
	}
	// told of too early: its first read decides
	ts.mu.Lock()
	ts.cache = `{"PiecesLength":0,"PiecesCount":0}`
	ts.mu.Unlock()
	if err := g.seen(t.Context(), "ann", hashA, []byte(`{"file_stats":[{"length":5}]}`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := g.sizes.get(hashA); ok {
		t.Fatal("refused for good")
	}
}

// The speed test: one connection for an account, again and again a few times, not without end.
func TestSpeed(t *testing.T) {
	was := speedWait
	speedWait = 300 * time.Millisecond
	defer func() { speedWait = was }()
	g, _ := setup(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		buf := bytes.Repeat([]byte("x"), 64<<10)
		for r.Context().Err() == nil {
			w.Write(buf)
		}
	}))
	defer up.Close()
	g.cfg.Upstream = up.URL
	s := httptest.NewServer(g)
	defer s.Close()
	get := func() *http.Response {
		r, _ := http.NewRequest("GET", s.URL+"/download/1000", nil)
		r.SetBasicAuth("ann", "p-ann")
		res, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	first := get()
	second := get()
	if b, _ := io.ReadAll(second.Body); first.StatusCode != 200 || second.StatusCode != 429 || !strings.Contains(string(b), "замеряют") {
		t.Fatal(first.StatusCode, second.StatusCode, string(b))
	}
	first.Body.Close()
	for i := 1; i < maxSpeed; i++ { // hung up, and at once the next
		res := get()
		io.ReadFull(res.Body, make([]byte, 1000))
		res.Body.Close()
		if res.StatusCode != 200 {
			t.Fatal(i, res.StatusCode)
		}
	}
	last := get()
	if b, _ := io.ReadAll(last.Body); last.StatusCode != 429 || !strings.Contains(string(b), "подряд") {
		t.Fatal(last.StatusCode, string(b))
	}
	if g.speed.allow("ann", time.Now()) || !g.speed.allow("bob", time.Now()) || !g.speed.allow("ann", time.Now().Add(speedFor)) {
		t.Fatal("the count")
	}
}
