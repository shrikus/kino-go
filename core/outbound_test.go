package core

import (
	"context"
	"io"
	"net"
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
	if c, _ := get(Outbound(false, netip.Addr{}, nil, 0), "/f", ""); c != http.StatusBadGateway {
		t.Fatalf("a user's address into loopback: %d", c)
	}
	// a user at home: the home network is theirs, the server's loopback still is not
	if c, _ := get(Outbound(false, netip.MustParseAddr("192.168.1.50"), nil, 0), "/f", ""); c != http.StatusBadGateway {
		t.Fatalf("at home, loopback: %d", c)
	}
	allow := Resolve(context.Background(), src.URL)
	if c, b := get(Outbound(false, netip.Addr{}, allow, 0), "/f", "bytes=2-4"); c != http.StatusPartialContent || b != "234" {
		t.Fatalf("allowed, a range: %d %q", c, b)
	}
	if c, b := get(Outbound(true, netip.Addr{}, nil, 0), "/f", ""); c != 200 || b != "0123456789" {
		t.Fatalf("an admin's: %d %q", c, b)
	}
	if c, _ := get(Outbound(true, netip.Addr{}, nil, 0), "/moved", ""); c != http.StatusBadGateway {
		t.Fatalf("a redirect: %d", c)
	}
	// a token forgotten after stop
	local, stop, _ := Relay(src.URL+"/f", nil, Outbound(true, netip.Addr{}, nil, 0))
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
	home := netip.MustParseAddr("192.168.77.50") // the user's own address at home
	none := netip.Addr{}
	for _, c := range []struct {
		addr string
		home netip.Addr
		ok   bool
	}{
		{"192.168.77.5:8090", none, false},
		{"192.168.77.5:8090", home, true},
		{"10.0.0.7:8090", home, true},
		{"[fd00::5]:8090", home, true},
		{"10.0.0.7:8090", AnyHome, true},
		{"127.0.0.1:9118", home, false},
		{"[::1]:9118", home, false},
		{"169.254.169.254:80", home, false},
		{"100.64.0.1:80", home, false},
		{"8.8.8.8:80", none, true},
	} {
		err := refuseExcept(nil, c.home)("tcp", c.addr, nil)
		if (err == nil) != c.ok {
			t.Errorf("%s home=%v: err %v", c.addr, c.home, err)
		}
	}
	// the server's own addresses, and its networks the user is not on (Docker's), are never "home"
	for _, p := range ownNets() {
		a := p.Addr()
		if !a.IsPrivate() {
			continue
		}
		if err := refuseExcept(nil, AnyHome)("tcp", netip.AddrPortFrom(a, 80).String(), nil); err == nil {
			t.Errorf("own address %s reached", a)
		}
		if p.Bits() < 31 {
			other := a.Next()
			if !p.Contains(home) && refuseExcept(nil, home)("tcp", netip.AddrPortFrom(other, 80).String(), nil) == nil {
				t.Errorf("%s on the server's network %s reached by a user from elsewhere", other, p)
			}
			if refuseExcept(nil, a.Prev())("tcp", netip.AddrPortFrom(other, 80).String(), nil) != nil && other != a {
				t.Errorf("%s on the user's own network %s refused", other, p)
			}
		}
	}
}

func TestHomeClient(t *testing.T) {
	for ip, home := range map[string]bool{"192.168.1.5": true, "fd00::5": true, "203.0.113.7": false, "127.0.0.1": false} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = net.JoinHostPort(ip, "5000")
		if got := HomeClient(r).IsValid(); got != home {
			t.Errorf("%s: %v", ip, got)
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
		local, stop, err := Relay(src.URL+path, nil, Outbound(true, netip.Addr{}, nil, 0))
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

func TestReachable(t *testing.T) {
	ctx := context.Background()
	up := map[netip.AddrPort]bool{}
	dials := 0
	orig := reachDial
	reachDial = func(_ context.Context, a netip.AddrPort) bool { dials++; return up[a] }
	t.Cleanup(func() { reachDial = orig })
	reset := func() {
		reachSeen.Lock()
		reachSeen.m = map[netip.AddrPort]reachAnswer{}
		reachSeen.Unlock()
		dials = 0
	}
	for _, a := range []string{"127.0.0.1:8090", "192.168.77.9:8090", "8.8.8.8:8090"} {
		up[netip.MustParseAddrPort(a)] = true
	}
	home := netip.MustParseAddr("192.168.77.50")
	if Reachable(ctx, "http://127.0.0.1:8090", false, home, nil) || !Reachable(ctx, "http://127.0.0.1:8090", true, netip.Addr{}, nil) {
		t.Fatal("loopback")
	}
	if Reachable(ctx, "http://192.168.77.9:8090", false, netip.Addr{}, nil) || !Reachable(ctx, "http://192.168.77.9:8090", false, home, nil) {
		t.Fatal("a home address")
	}
	if !Reachable(ctx, "http://127.0.0.1:8090", false, netip.Addr{}, []netip.AddrPort{netip.MustParseAddrPort("127.0.0.1:8090")}) {
		t.Fatal("allowed")
	}
	if !Reachable(ctx, "http://8.8.8.8:8090", false, netip.Addr{}, nil) {
		t.Fatal("public")
	}
	// an admin's address the server cannot connect to (a TorrServer at the admin's home, the server elsewhere): not
	// reachable — the rules allow it, the network does not
	reset()
	if Reachable(ctx, "http://10.9.8.7:8090", true, netip.Addr{}, nil) || dials != 1 {
		t.Fatalf("an admin's unanswering address: dials %d", dials)
	}
	// the answer is kept: no second connect within the minute
	if Reachable(ctx, "http://10.9.8.7:8090", true, netip.Addr{}, nil) || dials != 1 {
		t.Fatalf("kept: dials %d", dials)
	}
	// a host that does not resolve: not reachable, an admin's either, no connect tried
	reset()
	if Reachable(ctx, "http://no-such-host.invalid:8090", true, netip.Addr{}, nil) || dials != 0 {
		t.Fatalf("unresolvable: dials %d", dials)
	}
}

// TestReachDial: the real connect — a listener answers, a closed port does not
func TestReachDial(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	a := netip.MustParseAddrPort(l.Addr().String())
	l.Close()
	if reachDial(context.Background(), a) {
		t.Fatal("a closed port answered")
	}
	l2, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l2.Close()
	go func() {
		for {
			c, err := l2.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
	if !reachDial(context.Background(), netip.MustParseAddrPort(l2.Addr().String())) {
		t.Fatal("a listener did not answer")
	}
}
