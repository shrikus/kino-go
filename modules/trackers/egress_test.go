package trackers

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// the browser's way out reaches no address of the server's own network: plain HTTP, CONNECT
func TestEgressRefusesPrivate(t *testing.T) {
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "secret") }))
	defer inside.Close()
	proxy, _ := url.Parse("http://" + egressAddr())
	c := &http.Client{Transport: &http.Transport{Proxy: http.ProxyURL(proxy)}, Timeout: 10 * time.Second}
	resp, err := c.Get(inside.URL)
	if err != nil || resp.StatusCode != http.StatusBadGateway {
		t.Fatalf("plain HTTP to loopback: %v %v", err, resp)
	}
	resp.Body.Close()
	conn, err := net.Dial("tcp", egressAddr())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	host := strings.TrimPrefix(inside.URL, "http://")
	fmt.Fprintf(conn, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", host, host)
	line, _ := bufio.NewReader(conn).ReadString('\n')
	if !strings.Contains(line, "502") {
		t.Fatalf("CONNECT to loopback: %q", line)
	}
}

// the real browser behind it: a page at a home address does not open (needs Firefox and Xvfb)
func TestBrowserNoPrivate(t *testing.T) {
	ff, ok := serverFirefox()
	if !ok {
		t.Skip("no Firefox")
	}
	var hit atomic.Bool
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit.Store(true)
		fmt.Fprint(w, "<html><body>secret-inside</body></html>")
	}))
	defer inside.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	fx, err := startFirefox(ctx, ff.path, ff.ua, 800, 600, inside.URL, "")
	if err != nil {
		t.Skip("Firefox did not start: ", err)
	}
	defer fx.stop()
	time.Sleep(8 * time.Second)
	if hit.Load() {
		t.Fatal("the browser opened a page of the server's own network")
	}
}
