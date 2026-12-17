package core

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestClientIP(t *testing.T) {
	for _, c := range []struct {
		name, peer, xff, real, want string
	}{
		{"straight from outside: headers ignored", "203.0.113.5", "192.168.1.2", "10.0.0.1", "203.0.113.5"},
		{"a proxy, no headers", "172.18.0.2", "", "", "172.18.0.2"},
		{"a proxy appending", "172.18.0.2", "203.0.113.5", "", "203.0.113.5"},
		// a client from outside claims to be at home: the proxy appends what it saw, that one counts
		{"spoofed home address on the left", "172.18.0.2", "192.168.1.2, 203.0.113.5", "", "203.0.113.5"},
		{"spoofed loopback", "172.18.0.2", "127.0.0.1, 203.0.113.5", "203.0.113.5", "203.0.113.5"},
		// a client puts another outside address to the left: the rightmost outside one is the client
		{"spoofed outside address", "172.18.0.2", "198.51.100.7, 203.0.113.5", "", "203.0.113.5"},
		// two proxies (a CDN-less chain): the home ones on the right are skipped
		{"proxies on the right", "172.18.0.2", "203.0.113.5, 10.0.0.3", "", "203.0.113.5"},
		// a proxy passing X-Real-IP through but appending X-Forwarded-For: the appended one wins
		{"spoofed X-Real-IP", "172.18.0.2", "203.0.113.5", "192.168.1.2", "203.0.113.5"},
		{"X-Real-IP alone", "172.18.0.2", "", "203.0.113.5", "203.0.113.5"},
		{"X-Real-IP over a home chain", "172.18.0.2", "192.168.1.2", "203.0.113.5", "203.0.113.5"},
		{"at home behind a home proxy", "172.18.0.2", "192.168.1.2", "", "192.168.1.2"},
		{"junk and ports", "172.18.0.2", "unknown, 203.0.113.5:4433", "", "203.0.113.5"},
		{"IPv6", "172.18.0.2", "[2001:db8::1]:443", "", "2001:db8::1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.peer + ":5000"
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if c.real != "" {
			r.Header.Set("X-Real-IP", c.real)
		}
		if got := ClientIP(r); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// several X-Forwarded-For headers are one list: the last one's right end is the proxy's
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "172.18.0.2:5000"
	r.Header.Add("X-Forwarded-For", "203.0.113.5")
	r.Header.Add("X-Forwarded-For", "192.168.1.2")
	if got := ClientIP(r); got != "203.0.113.5" {
		t.Errorf("two headers: %q", got)
	}
}

// a client from outside that claims a home address through the proxy is not let in as the home network
func TestSpoofedHomeNotLAN(t *testing.T) {
	_, h := testAuth(t)
	rec := call(h, "GET", "/api/auth", "", "172.18.0.2", "", nil, "X-Forwarded-For", "192.168.1.2, 203.0.113.5")
	if body := rec.Body.String(); !strings.Contains(body, `"ip":"203.0.113.5"`) || strings.Contains(body, `"lan":true`) {
		t.Fatalf("spoofed: %s", body)
	}
	rec = call(h, "GET", "/api/auth", "", "172.18.0.2", "", nil, "X-Forwarded-For", "192.168.1.2")
	if body := rec.Body.String(); !strings.Contains(body, `"lan":true`) {
		t.Fatalf("at home: %s", body)
	}
}
