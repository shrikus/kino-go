package trackers

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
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

// the real browser behind it: a page at a home address does not open (needs Chromium)
func TestBrowserNoPrivate(t *testing.T) {
	if chromePath() == "" {
		t.Skip("no Chromium")
	}
	inside := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<html><body>secret-inside</body></html>")
	}))
	defer inside.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ch, err := startChrome(ctx, 800, 600)
	if err != nil {
		t.Skip("Chromium did not start: ", err)
	}
	defer ch.stop()
	ch.c.call(ctx, ch.page, "Page.navigate", map[string]any{"url": inside.URL}, nil)
	time.Sleep(2 * time.Second)
	var text string
	ch.c.eval(ctx, ch.page, `document.body ? document.body.innerText : ''`, &text)
	if strings.Contains(text, "secret-inside") {
		t.Fatal("the browser opened a page of the server's own network")
	}
}

// a public site does open through it (KINO_EGRESS_PUBLIC=1: needs the internet)
func TestBrowserPublic(t *testing.T) {
	if chromePath() == "" || os.Getenv("KINO_EGRESS_PUBLIC") == "" {
		t.Skip("no Chromium or no KINO_EGRESS_PUBLIC")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	ch, err := startChrome(ctx, 800, 600)
	if err != nil {
		t.Fatal(err)
	}
	defer ch.stop()
	ch.c.call(ctx, ch.page, "Page.navigate", map[string]any{"url": "https://example.com/"}, nil)
	if !ch.c.waitFor(ctx, ch.page, `document.body && document.title.length > 0 && document.body.innerText.length > 50 && location.host === 'example.com'`, 20*time.Second) {
		t.Fatal("a public page did not open through the proxy")
	}
}
