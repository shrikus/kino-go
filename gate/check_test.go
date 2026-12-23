package gate

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func torrentOf(info string) []byte { return []byte("d4:info" + info + "e") }

func hashes(n int) string { return fmt.Sprintf("6:pieces%d:%s", n*20, strings.Repeat("a", n*20)) }

// The sizes TorrServer would divide by, or fill its memory with; what real torrents have goes through.
func TestSizes(t *testing.T) {
	file := func(n int64, name string) string {
		return fmt.Sprintf("d6:lengthi%de4:pathl%d:%see", n, len(name), name)
	}
	for name, x := range map[string]struct {
		info string
		want error
	}{
		"one file":          {"d6:lengthi40000e4:name1:x12:piece lengthi16384e" + hashes(3) + "e", nil},
		"small pieces":      {"d6:lengthi1500e4:name1:x12:piece lengthi1024e" + hashes(2) + "e", nil},
		"the largest piece": {"d6:lengthi67108865e4:name1:x12:piece lengthi67108864e" + hashes(2) + "e", nil},
		"empty and padding files": {"d5:filesl" + file(0, "a.nfo") + "d4:attr1:p6:lengthi84e4:pathl4:.pad2:84ee" + file(16300, "b.mkv") +
			"e4:name1:x12:piece lengthi16384e" + hashes(1) + "e", nil},
		"hybrid":               {"d9:file treed1:xd0:d6:lengthi5eeee6:lengthi5e12:meta versioni2e4:name1:x12:piece lengthi16384e" + hashes(1) + "e", nil},
		"v2":                   {"d9:file treed1:xd0:d6:lengthi5eeee12:meta versioni2e4:name1:x12:piece lengthi16384ee", nil},
		"not private, said so": {"d6:lengthi5e4:name1:x12:piece lengthi16384e" + hashes(1) + "7:privatei0ee", nil},

		"nothing in it":        {"d6:lengthi0e4:name1:x12:piece lengthi0e6:pieces0:e", errBroken},
		"no sizes":             {"d4:name1:xe", errBroken},
		"files that cancel":    {"d5:filesl" + file(1000, "a") + file(-1000, "b") + "e4:name1:x12:piece lengthi0e6:pieces0:e", errBroken},
		"a negative file":      {"d5:filesl" + file(20000, "a") + file(-10000, "b") + "e4:name1:x12:piece lengthi16384e" + hashes(1) + "e", errBroken},
		"negative pieces":      {"d6:lengthi5e4:name1:x12:piece lengthi-16384e" + hashes(1) + "e", errBroken},
		"a piece length twice": {"d6:lengthi5e4:name1:x12:piece lengthi16384e12:piece lengthi0e" + hashes(1) + "e", errNotTorr},
		"too few hashes":       {"d6:lengthi40000e4:name1:x12:piece lengthi16384e" + hashes(2) + "e", errBroken},
		"huge pieces":          {"d6:lengthi5e4:name1:x12:piece lengthi1073741824e" + hashes(1) + "e", errPiece},
		"a million pieces":     {fmt.Sprintf("d6:lengthi%de4:name1:x12:piece lengthi16384e%se", 16384*(maxPieces+1), hashes(maxPieces+1)), errLarge},
		"sums past int64":      {"d5:filesl" + strings.Repeat(file(1<<62, "a"), 4) + "e4:name1:x12:piece lengthi16384e6:pieces0:e", errLarge},
		"private":              {"d6:lengthi5e4:name1:x12:piece lengthi16384e" + hashes(1) + "7:privatei1ee", errPrivate},
	} {
		if err := checkTorrent(torrentOf(x.info)); !errors.Is(err, x.want) {
			t.Errorf("%s: %v, want %v", name, err, x.want)
		}
	}
}

// Large torrents one after another would take all of TorrServer's memory; the same one again is not one more.
func TestHeavy(t *testing.T) {
	var x weights
	for range 10 {
		if !x.add("ann", hashA, maxPieces) {
			t.Fatal("the same torrent counted again")
		}
	}
	if !x.add("ann", hashB, maxPieces) || x.add("ann", hashF, maxPieces) || !x.add("bob", hashF, maxPieces) || !x.add("ann", hashF, 2000) {
		t.Fatal("weights")
	}
}

// A magnet's sizes come from peers: looked at before the first read, once.
func TestMagnetSizes(t *testing.T) {
	g, ts := setup(t)
	add(t, g, "ann", hashA, "x")
	add(t, g, "ann", hashB, "x")
	asked := func() (n int) {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		for _, c := range ts.calls {
			if c == "cache" {
				n++
			}
		}
		return n
	}
	play := "/stream/x?index=1&play&link="
	for range 3 {
		want(t, do(g, "ann", "GET", play+hashA, ""), 200)
	}
	if asked() != 1 {
		t.Fatalf("asked %d times", asked())
	}
	ts.mu.Lock()
	ts.cache = `{"PiecesLength":0,"PiecesCount":0}`
	ts.mu.Unlock()
	for _, p := range []string{play + hashB, "/stream/x?index=1&preload&link=" + hashB, "/play/" + hashB + "/1", "/ffp/" + hashB + "/1"} {
		if w := do(g, "ann", "GET", p, ""); w.Code != 400 || strings.Contains(w.Body.String(), "video") {
			t.Fatalf("%s: HTTP %d %s", p, w.Code, w.Body)
		}
	}
	ts.mu.Lock()
	_, there := ts.list[hashB]
	ts.cache, ts.stat = "", `{"file_stats":[{"id":1,"length":5},{"id":2,"length":-5}]}`
	ts.mu.Unlock()
	if there {
		t.Fatal("it stays in TorrServer's memory")
	}
	add(t, g, "ann", hashF, "x")
	want(t, do(g, "ann", "GET", play+hashF, ""), 400)
}

// Large files are read a few at a time; the usual small ones do not wait for them.
func TestBigFiles(t *testing.T) {
	g, _ := setup(t)
	big := func() io.Reader { return strings.NewReader(strings.Repeat("a", 2*bigFile)) }
	var all []func()
	for i := range maxBig {
		b, done, err := g.readTorrent(fmt.Sprint("u", i), big())
		if err != nil || len(b) != 2*bigFile {
			t.Fatal(err)
		}
		all = append(all, done)
	}
	if _, _, err := g.readTorrent("ann", big()); err != errBusy {
		t.Fatal(err)
	}
	if _, _, err := g.readTorrent("ann", strings.NewReader(public)); err != nil {
		t.Fatal(err)
	}
	for _, done := range all {
		done()
	}
	_, done, err := g.readTorrent("ann", big())
	if err != nil {
		t.Fatal(err)
	}
	done()
	if _, _, err := g.readTorrent("ann", strings.NewReader(strings.Repeat("a", maxTorrent+1))); err != errNotTorr {
		t.Fatal(err)
	}
}

// watch opens a stream that goes on; its end closes ended
func watch(t *testing.T, s *httptest.Server, user, hash, index string) (ended chan struct{}) {
	t.Helper()
	r, _ := http.NewRequest("GET", s.URL+"/stream/x?play&link="+hash+"&index="+index, nil)
	r.SetBasicAuth(user, "p-"+user)
	res, err := http.DefaultClient.Do(r)
	if err != nil || res.StatusCode != 200 {
		t.Fatal(err, res)
	}
	io.ReadFull(res.Body, make([]byte, 5))
	ended = make(chan struct{})
	go func() {
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		close(ended)
	}()
	return ended
}

func ends(t *testing.T, c chan struct{}, what string) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(3 * time.Second):
		t.Fatal(what)
	}
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 300 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal(what)
}

// KinoGo silent: a term still ends in the middle of a film. A limit made smaller cuts the latest video.
func TestStreamsEnd(t *testing.T) {
	g, ts := setup(t)
	ts.hold = make(chan struct{})
	s := httptest.NewServer(g)
	defer s.Close()
	defer close(ts.hold)
	add(t, g, "ann", hashA, "x")
	one, two := watch(t, s, "ann", hashA, "1"), watch(t, s, "ann", hashA, "2")
	g.tidy(time.Now())
	a := acc("ann")
	a.Streams = 1
	g.setAccounts([]Account{a, acc("bob")})
	ends(t, two, "past the new limit")
	select {
	case <-one:
		t.Fatal("the first video cut too")
	case <-time.After(100 * time.Millisecond):
	}
	g.tidy(time.Now().Add(2 * time.Hour))
	ends(t, one, "watching past the term")
	// let in with the old password a moment before the accounts changed
	cut := make(chan struct{})
	old := acc("bob")
	old.Pass = hashPass("old")
	g.live.open(video{"bob", "2.2.2.2", hashA, "1"}, old, func() { close(cut) })
	g.tidy(time.Now())
	ends(t, cut, "watching with a password that is no more")
}

// Pushed out of the list, or its owner gone, while somebody watches: off TorrServer once they stop.
func TestOrphans(t *testing.T) {
	g, ts := setup(t)
	ts.hold = make(chan struct{})
	s := httptest.NewServer(g)
	defer s.Close()
	add(t, g, "ann", hashA, "x")
	end := watch(t, s, "ann", hashA, "1")
	there := func() bool {
		ts.mu.Lock()
		defer ts.mu.Unlock()
		_, ok := ts.list[hashA]
		return ok
	}
	g.own.remove("ann", hashA)
	g.drop([]string{hashA})
	time.Sleep(50 * time.Millisecond)
	if !there() {
		t.Fatal("taken away from under a viewer")
	}
	close(ts.hold)
	ends(t, end, "the stream")
	until(t, "stays on TorrServer for good", func() bool { g.tidy(time.Now()); return !there() })
}

// A server switched off for a week keeps its users' lists; an older KinoGo, which does not say so, costs them nothing for days.
func TestSwitchedOff(t *testing.T) {
	g, _ := setup(t)
	answer := `{"accounts":[],"off":true}`
	kino := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, answer) }))
	defer kino.Close()
	g.cfg.Kino = kino.URL
	add(t, g, "ann", hashA, "x")
	if err := g.sync(context.Background(), Report{}); err != nil {
		t.Fatal(err)
	}
	want(t, do(g, "ann", "GET", "/echo", ""), 401)
	g.tidy(time.Now())
	g.tidy(time.Now().Add(7 * 24 * time.Hour))
	if !g.own.has("ann", hashA) {
		t.Fatal("the list is lost")
	}
	answer = `{"accounts":[]}`
	if err := g.sync(context.Background(), Report{}); err != nil {
		t.Fatal(err)
	}
	g.tidy(time.Now())
	g.tidy(time.Now().Add(awayFor - time.Hour))
	if !g.own.has("ann", hashA) {
		t.Fatal("the list is lost in less than awayFor")
	}
	g.tidy(time.Now().Add(awayFor))
	if g.own.has("ann", hashA) {
		t.Fatal("the list stays for good")
	}
}

func TestDisk(t *testing.T) {
	g, _ := setup(t)
	kino := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"accounts":[]}`) }))
	defer kino.Close()
	g.cfg.Kino = kino.URL
	writeFile(g.accountsPath(), []Account{acc("ann")})
	os.Mkdir(g.accountsPath()+".tmp", 0o700) // the disk is full, say
	g.sync(context.Background(), Report{})
	os.Remove(g.accountsPath() + ".tmp")
	g.sync(context.Background(), Report{})
	if b, _ := os.ReadFile(g.accountsPath()); string(b) != "[]" {
		t.Fatalf("over a restart they would come in again: %s", b)
	}
	for _, x := range []string{"", `{"ann":{"aa`, "null"} {
		p := filepath.Join(t.TempDir(), "owners.json")
		os.WriteFile(p, []byte(x), 0o600)
		o, err := loadOwners(p)
		if err != nil {
			t.Fatalf("%q: %v", x, err)
		}
		o.add("ann", hashA, "", "")
		if b, _ := os.ReadFile(p + ".bad"); string(b) != x {
			t.Fatalf("%q is not kept aside", x)
		}
	}
}

// A page in a torrent does not run at the server's name.
func TestSandbox(t *testing.T) {
	g, _ := setup(t)
	if h := do(g, "ann", "GET", "/echo", "").Header(); h.Get("Content-Security-Policy") != "sandbox" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(h)
	}
	w := httptest.NewRecorder()
	copyHeaders(w, &http.Response{Header: http.Header{"Content-Type": {"video/x-matroska"}}})
	if w.Header().Get("X-Content-Type-Options") != "" {
		t.Fatal("a video's type is left to the player")
	}
}

func TestQuestions(t *testing.T) {
	g, _ := setup(t)
	add(t, g, "ann", hashA, "x")
	for range maxAsk {
		g.busy.take("ann ask", maxAsk)
	}
	want(t, do(g, "ann", "POST", "/torrents", `{"action":"list"}`), 429)
	want(t, do(g, "ann", "POST", "/cache", `{"hash":"`+hashA+`"}`), 429)
	want(t, do(g, "ann", "GET", "/stream?stat&link="+hashA, ""), 429)
	want(t, do(g, "ann", "GET", "/stream/x?play&index=1&link="+hashA, ""), 200)
	want(t, do(g, "bob", "POST", "/torrents", `{"action":"list"}`), 200)
}

// Taken off for its last owner while another adds it: the other keeps it.
func TestAddWhileRemoved(t *testing.T) {
	g, ts := setup(t)
	for range 50 {
		add(t, g, "ann", hashA, "x")
		gone := make(chan struct{})
		go func() { g.remove(acc("ann"), hashA); close(gone) }()
		add(t, g, "bob", hashA, "x")
		<-gone
		ts.mu.Lock()
		_, there := ts.list[hashA]
		ts.mu.Unlock()
		if !there {
			t.Fatal("bob has it in the list, TorrServer has not")
		}
		g.remove(acc("bob"), hashA)
	}
	if len(g.locks.m) != 0 {
		t.Fatal("locks left")
	}
}

// ffprobe on the rented server opens films and nothing that names other addresses (install/ts-node/ffprobe).
func TestFfprobeFormats(t *testing.T) {
	b, err := os.ReadFile("../install/ts-node/ffprobe")
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat("../install/ts-node/ffprobe"); st.Mode()&0o111 == 0 {
		t.Fatal("not executable: TorrServer would take the plain one")
	}
	list := ","
	for _, m := range regexp.MustCompile(`(?m)^formats=(?:\$formats,)?(\S+)$`).FindAllStringSubmatch(string(b), -1) {
		list += m[1] + ","
	}
	for _, f := range []string{"matroska", "webm", "mov", "mp4", "avi", "mpegts", "mpeg", "flv", "asf", "ogg", "mp3", "flac", "ac3", "dts", "srt", "ass"} {
		if !strings.Contains(list, ","+f+",") {
			t.Errorf("%s is not played", f)
		}
	}
	for _, f := range []string{"hls", "dash", "webm_dash_manifest", "concat", "sdp", "rtsp", "rtp", "imf", "image2", "vobsub", "tedcaptions", "ffmetadata"} {
		if strings.Contains(list, ","+f+",") {
			t.Errorf("%s is opened", f)
		}
	}
	real, err := exec.LookPath("ffprobe")
	if err != nil {
		t.Skip("no ffprobe here")
	}
	wrap := filepath.Join(t.TempDir(), "ffprobe")
	os.WriteFile(wrap, []byte(strings.Replace(string(b), "/usr/bin/ffprobe", real, 1)), 0o700)
	hit := make(chan string, 10)
	inner := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit <- r.URL.Path }))
	defer inner.Close()
	wav := "RIFF\x34\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x10\x00\x00\x00" + strings.Repeat("\x00", 16)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := wav
		w.Header().Set("Content-Type", "audio/x-wav")
		if r.URL.Path == "/list" {
			w.Header().Set("Content-Type", "audio/x-mpegurl")
			body = "#EXTM3U\n#EXT-X-TARGETDURATION:10\n#EXTINF:10,\n" + inner.URL + "/inside.ts\n#EXT-X-ENDLIST\n"
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(body))
	}))
	defer srv.Close()
	if out, err := exec.Command(wrap, "-loglevel", "error", "-show_format", srv.URL+"/film").CombinedOutput(); err != nil {
		t.Fatalf("a file is not read: %v %s", err, out)
	}
	if out, err := exec.Command(wrap, "-loglevel", "error", "-show_format", srv.URL+"/list").CombinedOutput(); err == nil {
		t.Fatalf("a playlist is read: %s", out)
	}
	select {
	case p := <-hit:
		t.Fatal("called ", p)
	default:
	}
}
