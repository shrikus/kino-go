package torrserver

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"sync/atomic"
	"testing"
	"time"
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
