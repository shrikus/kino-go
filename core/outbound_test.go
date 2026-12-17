package core

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

// the relay ffmpeg reads from: a user's address may not reach the server's own network, an allowed one (the owner's
// TorrServer) and an admin's may; Range passes; a redirect is refused (ffmpeg would follow it by itself)
func TestRelay(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/moved" {
			http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
			return
		}
		if r.Header.Get("Authorization") != "Basic dTpw" {
			w.WriteHeader(401)
			return
		}
		http.ServeContent(w, r, "f.bin", time.Time{}, strings.NewReader("0123456789"))
	}))
	defer src.Close()
	get := func(c *http.Client, path, rng string) (int, string) {
		t.Helper()
		local, stop, err := Relay(src.URL+path, http.Header{"Authorization": {"Basic dTpw"}}, c)
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		req, _ := http.NewRequest("GET", local, nil)
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if c, _ := get(Outbound(false, false, nil, 0), "/f", ""); c != http.StatusBadGateway {
		t.Fatalf("a user's address into loopback: %d", c)
	}
	// a user at home: the home network is theirs, the server's loopback still is not
	if c, _ := get(Outbound(false, true, nil, 0), "/f", ""); c != http.StatusBadGateway {
		t.Fatalf("at home, loopback: %d", c)
	}
	allow := Resolve(context.Background(), src.URL)
	if c, b := get(Outbound(false, false, allow, 0), "/f", "bytes=2-4"); c != http.StatusPartialContent || b != "234" {
		t.Fatalf("allowed, a range: %d %q", c, b)
	}
	if c, b := get(Outbound(true, false, nil, 0), "/f", ""); c != 200 || b != "0123456789" {
		t.Fatalf("an admin's: %d %q", c, b)
	}
	if c, _ := get(Outbound(true, false, nil, 0), "/moved", ""); c != http.StatusBadGateway {
		t.Fatalf("a redirect: %d", c)
	}
	// a token forgotten after stop
	local, stop, _ := Relay(src.URL+"/f", nil, Outbound(true, false, nil, 0))
	stop()
	if resp, err := http.Get(local); err != nil || resp.StatusCode != 404 {
		t.Fatalf("after stop: %v", err)
	}
}

func TestBlocked(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "172.19.0.5", "192.168.1.1", "169.254.169.254", "100.64.0.1", "::1", "fd00::1", "fe80::1", "0.0.0.0", "::ffff:127.0.0.1"} {
		if !Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s not blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "2001:4860:4860::8888"} {
		if Blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s blocked", s)
		}
	}
}

func TestRefuseExceptHome(t *testing.T) {
	for _, c := range []struct {
		addr string
		home bool
		ok   bool
	}{
		{"192.168.1.5:8090", false, false},
		{"192.168.1.5:8090", true, true},
		{"10.0.0.7:8090", true, true},
		{"[fd00::5]:8090", true, true},
		{"127.0.0.1:9118", true, false},
		{"[::1]:9118", true, false},
		{"169.254.169.254:80", true, false},
		{"100.64.0.1:80", true, false},
		{"8.8.8.8:80", false, true},
	} {
		err := refuseExcept(nil, c.home)("tcp", c.addr, nil)
		if (err == nil) != c.ok {
			t.Errorf("%s home=%v: err %v", c.addr, c.home, err)
		}
	}
}

// the relay hands ffmpeg bytes only: not the source's type (a playlist's would open the HLS demuxer, which fetches
// its segments by itself), and no playlist at all, whatever type it comes with
func TestRelayNoPlaylists(t *testing.T) {
	src := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list":
			w.Header().Set("Content-Type", "video/x-matroska")
			io.WriteString(w, "\ufeff #extm3u\n#EXTINF:1,\nhttp://127.0.0.1:1/x.ts\n")
		default:
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			io.WriteString(w, "\x1aE\xdf\xa3 media")
		}
	}))
	defer src.Close()
	get := func(path string) (*http.Response, string) {
		local, stop, err := Relay(src.URL+path, nil, Outbound(true, false, nil, 0))
		if err != nil {
			t.Fatal(err)
		}
		defer stop()
		resp, err := http.Get(local)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp, string(b)
	}
	if resp, _ := get("/list"); resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("a playlist: %d", resp.StatusCode)
	}
	resp, b := get("/media")
	if resp.StatusCode != 200 || b != "\x1aE\xdf\xa3 media" || resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("media: %d %q %q", resp.StatusCode, resp.Header.Get("Content-Type"), b)
	}
}
