package torrserver

import (
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"kino-go/core"
)

// a "TorrServer" that answers with an HLS playlist instead of a file: ffmpeg, opened the way remux opens it, must not
// fetch the segment's address (here a loopback listener) — the format whitelist refuses the HLS demuxer
func TestRemuxRefusesPlaylists(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	var hits atomic.Int32
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer inner.Close()
	go func() {
		for {
			c, err := inner.Accept()
			if err != nil {
				return
			}
			hits.Add(1)
			c.Close()
		}
	}()
	list := fmt.Sprintf("#EXTM3U\n#EXT-X-TARGETDURATION:1\n#EXTINF:1,\nhttp://%s/secret.ts\n#EXT-X-ENDLIST\n", inner.Addr())
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, list)
	}))
	defer src.Close()
	// straight at ffmpeg (no relay in between): the whitelist alone holds
	cmd := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "http,tcp",
		"-format_whitelist", remuxFormats, "-i", src.URL+"/stream/file", "-f", "null", "-")
	out, _ := cmd.CombinedOutput()
	time.Sleep(200 * time.Millisecond)
	if n := hits.Load(); n != 0 {
		t.Fatalf("ffmpeg reached the inner address %d times: %s", n, out)
	}
}

// the owner's TorrServer (here on loopback) is reached through remux by an admin and from home, by nobody else who
// names its address; a user has one stream at a time
func TestRemuxOwnersServer(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("no ffmpeg")
	}
	var hits atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer ts.Close()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{store: core.NewStore(db, t.TempDir(), "torrserver"), remuxSlots: make(chan struct{}, 2), log: slog.Default(),
		cfg:   Config{URL: ts.URL},
		users: map[string]local{keyOf("anna", false): {URL: ts.URL}, keyOf("boss", false): {URL: ts.URL}}}
	ask := func(v core.Viewer, from string) (int, bool) {
		hits.Store(0)
		r := httptest.NewRequest("GET", "/remux/x/1", nil)
		r = r.WithContext(core.WithViewer(r.Context(), v))
		r.RemoteAddr = from + ":1000"
		r.SetPathValue("hash", strings.Repeat("a", 40))
		r.SetPathValue("file", "1")
		w := httptest.NewRecorder()
		m.handleRemux(w, r)
		return w.Code, hits.Load() > 0
	}
	if _, hit := ask(core.Viewer{Name: "anna"}, "203.0.113.5"); hit {
		t.Fatal("a user from outside reached the owner's TorrServer")
	}
	if _, hit := ask(core.Viewer{Name: "anna"}, "192.168.1.7"); !hit {
		t.Fatal("a user at home did not reach it")
	}
	if _, hit := ask(core.Viewer{Name: "boss", Admin: true}, "203.0.113.5"); !hit {
		t.Fatal("an admin did not reach it")
	}
	leave, _ := remuxOf.Take("user/anna")
	defer leave()
	if code, _ := ask(core.Viewer{Name: "anna"}, "192.168.1.7"); code != http.StatusServiceUnavailable {
		t.Fatal("a second stream at once", code)
	}
}
