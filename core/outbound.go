package core

// The way out for addresses users give (IPTV playlists, a TorrServer's address): the server must not become a
// scanner of its own network. A user's address may not reach loopback, private, link-local, CGNAT or multicast
// addresses (the home network, the server itself, the containers next to it) — the address is checked after DNS on
// every connection (net.Dialer.Control), redirects included. An admin's addresses may.
//
// ffmpeg dials by itself, so it gets a stream only through Relay: a loopback address of this server that fetches the
// one address given through such a checked client (Range requests pass, for seeking; redirects do not).

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// ErrPrivate: a user's address leads into a private network
var ErrPrivate = errors.New("address on a private network")

var (
	cgnat     = netip.MustParsePrefix("100.64.0.0/10")
	thisNet   = netip.MustParsePrefix("0.0.0.0/8")
	broadcast = netip.MustParseAddr("255.255.255.255")
)

// Blocked: an address a user's request may not reach (loopback, private, link-local, CGNAT, multicast, …)
func Blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnat.Contains(ip) ||
		thisNet.Contains(ip) || ip == broadcast
}

// RefusePrivate: net.Dialer.Control — the address being dialled, after DNS, is not Blocked
func RefusePrivate(network, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || Blocked(ap.Addr()) {
		return ErrPrivate
	}
	return nil
}

// ownSite: how this server itself is reached — a request it sends there for a user would come back to it from its own
// address, which the home network's pass (auth.go, homePass) takes for the owner at home
type ownSite struct {
	names func(ctx context.Context) []string // the public_url's host and the names an admin listed
	ports map[string]bool                    // the ports it answers on, 80 and 443 for a proxy before it
	port  string                             // its own one

	mu  sync.Mutex
	ips map[string]bool // what the names resolve to
	at  time.Time
}

var own atomic.Pointer[ownSite]

func setOwnSite(listen, public string, names func(ctx context.Context) []string) {
	_, port, _ := net.SplitHostPort(listen)
	o := &ownSite{names: names, port: port, ports: map[string]bool{"80": true, "443": true, port: true}}
	if u, err := url.Parse(public); err == nil && u.Port() != "" {
		o.ports[u.Port()] = true
	}
	own.Store(o)
}

// OwnSite: host:port, as it is asked for (before DNS), is this server's own site: one of its names, or an address by
// itself that its names resolve to. By the name asked for: the pass looks at the Host, and a stranger's name that
// points here gets nothing by it. Another port of the same machine is another service (a TorrServer at home).
func OwnSite(ctx context.Context, hostport string) bool {
	o := own.Load()
	host, port, err := net.SplitHostPort(hostport)
	if o == nil || err != nil {
		return false
	}
	if n, err := strconv.Atoi(port); err == nil {
		port = strconv.Itoa(n) // "09118" is dialled as 9118
	}
	if !o.ports[port] {
		return false
	}
	host = hostOnly(host)
	ip, err := netip.ParseAddr(host)
	byIP := err == nil
	ip = ip.WithZone("").Unmap() // "2001:db8::1%eth0" is dialled as the address without its zone
	if byIP && port == o.port {
		return true // an address by itself on the server's own port: which addresses are its it cannot know (Docker)
	}
	names := o.names(ctx)
	if !byIP {
		return contains(names, host)
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if time.Since(o.at) > 5*time.Minute {
		o.at, o.ips = time.Now(), map[string]bool{}
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		for _, n := range names {
			if list, err := net.DefaultResolver.LookupIP(ctx, "ip", n); err == nil {
				for _, x := range list {
					o.ips[x.String()] = true
				}
			}
		}
	}
	return o.ips[ip.String()]
}

// DialOut: d's DialContext that does not dial this server's own site (OwnSite)
func DialOut(d *net.Dialer) func(ctx context.Context, network, addr string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if OwnSite(ctx, addr) {
			return nil, ErrPrivate
		}
		return d.DialContext(ctx, network, addr)
	}
}

// RefuseOwn: net.Dialer.Control for the addresses in an admin's list (somebody else's playlist): the home network may
// be reached, this server itself, the containers beside it and link-local addresses (a cloud's metadata) may not
func RefuseOwn(network, address string, c syscall.RawConn) error {
	return refuseExcept(nil, AnyHome)(network, address, c)
}

// refuseExcept: RefusePrivate but for the addresses allowed (the owner's own TorrServer on the home network) and,
// with home valid, the home network's addresses (RFC 1918, ULA) — never loopback, link-local, CGNAT or multicast,
// never one of this server's own addresses, and never a network of the server's the user is not on (Docker's
// networks next to it): those are the server itself and what runs beside it. home is the user's own address, or
// AnyHome (an admin's list: only the server's own addresses refused).
func refuseExcept(allow map[netip.AddrPort]bool, home netip.Addr) func(string, string, syscall.RawConn) error {
	return func(network, address string, c syscall.RawConn) error {
		if ap, err := netip.ParseAddrPort(address); err == nil {
			a := ap.Addr().Unmap()
			if allow[netip.AddrPortFrom(a, ap.Port())] || (home.IsValid() && a.IsPrivate() && !serverSide(a, home)) {
				return nil
			}
		}
		return RefusePrivate(network, address, c)
	}
}

// Reachable: Outbound with these arguments would connect to raw's host (every address it resolves to passes the
// rules), and one of them answers a TCP connect now — a look ahead, for offering what needs it (the remux): a
// TorrServer at a viewer's home that a public server cannot reach is not offered, an admin's included. A host that
// does not resolve is not reachable. The connect's answer is kept a minute per address; the connection itself is
// checked again when it is made.
func Reachable(ctx context.Context, raw string, lan bool, home netip.Addr, allow []netip.AddrPort) bool {
	addrs := Resolve(ctx, raw)
	if len(addrs) == 0 {
		return false
	}
	if !lan {
		set := map[netip.AddrPort]bool{}
		for _, a := range allow {
			set[a] = true
		}
		check := refuseExcept(set, home)
		for _, a := range addrs {
			if check("tcp", a.String(), nil) != nil {
				return false
			}
		}
	}
	return answers(ctx, addrs)
}

// reachTimeout: how long Reachable waits for a connect; reachKeep: how long its answer is kept
const (
	reachTimeout = 1500 * time.Millisecond
	reachKeep    = time.Minute
)

// reachDial: a TCP connect to a, closed at once (tests replace it)
var reachDial = func(ctx context.Context, a netip.AddrPort) bool {
	d := net.Dialer{Timeout: reachTimeout}
	c, err := d.DialContext(ctx, "tcp", a.String())
	if err != nil {
		return false
	}
	c.Close()
	return true
}

var reachSeen = struct {
	sync.Mutex
	m map[netip.AddrPort]reachAnswer
}{m: map[netip.AddrPort]reachAnswer{}}

type reachAnswer struct {
	ok bool
	at time.Time
}

// answers: one of addrs answers a connect (all tried at once, reachTimeout at most; answers kept reachKeep)
func answers(ctx context.Context, addrs []netip.AddrPort) bool {
	now := time.Now()
	var ask []netip.AddrPort
	reachSeen.Lock()
	for a, x := range reachSeen.m {
		if now.Sub(x.at) > reachKeep {
			delete(reachSeen.m, a)
		}
	}
	for _, a := range addrs {
		if x, ok := reachSeen.m[a]; ok {
			if x.ok {
				reachSeen.Unlock()
				return true
			}
			continue
		}
		ask = append(ask, a)
	}
	reachSeen.Unlock()
	if len(ask) == 0 {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, reachTimeout)
	defer cancel()
	got := make(chan bool, len(ask))
	for _, a := range ask {
		go func(a netip.AddrPort) {
			ok := reachDial(ctx, a)
			reachSeen.Lock()
			reachSeen.m[a] = reachAnswer{ok: ok, at: time.Now()}
			reachSeen.Unlock()
			got <- ok
		}(a)
	}
	for range ask {
		if <-got {
			return true
		}
	}
	return false
}

// AnyHome: refuseExcept's home for an address an admin gave as a home one (a radio station): the home network may
// be reached, the server's own addresses may not
var AnyHome = netip.IPv6Unspecified()

// serverSide: a is this server's own address, or on a network of the server's that client is not on
func serverSide(a, client netip.Addr) bool {
	for _, p := range ownNets() {
		if p.Addr() == a {
			return true
		}
		if client != AnyHome && p.Contains(a) && !p.Contains(client) {
			return true
		}
		if client == AnyHome && inContainer() && dockerNets.Contains(p.Addr()) && p.Contains(a) {
			return true // the containers beside this one
		}
	}
	return false
}

var dockerNets = netip.MustParsePrefix("172.16.0.0/12") // Docker's own networks, by default

var inContainer = sync.OnceValue(func() bool {
	_, err := os.Stat("/.dockerenv")
	return err == nil
})

// ownNets: this server's interfaces' addresses with their networks (read once a minute)
var ownNets = func() func() []netip.Prefix {
	var mu sync.Mutex
	var nets []netip.Prefix
	var at time.Time
	return func() []netip.Prefix {
		mu.Lock()
		defer mu.Unlock()
		if time.Since(at) < time.Minute && at != (time.Time{}) {
			return nets
		}
		nets, at = nil, time.Now()
		addrs, _ := net.InterfaceAddrs()
		for _, x := range addrs {
			if n, ok := x.(*net.IPNet); ok {
				ip, ok := netip.AddrFromSlice(n.IP)
				ones, _ := n.Mask.Size()
				if ok {
					nets = append(nets, netip.PrefixFrom(ip.Unmap(), ones))
				}
			}
		}
		return nets
	}
}()

// HomeClient: the request's client when it is at home with the server — a home network's address (RFC 1918, ULA),
// or a global IPv6 address in one of the server's own /64 networks (one home line's); not loopback (the server
// itself, or a proxy that did not say who the client is). Invalid: not at home.
func HomeClient(r *http.Request) netip.Addr {
	ip, err := netip.ParseAddr(ClientIP(r))
	if err != nil {
		return netip.Addr{}
	}
	ip = ip.Unmap()
	if ip.IsPrivate() {
		return ip
	}
	if ip.Is6() && ip.IsGlobalUnicast() {
		for _, p := range ownNets() {
			if p.Addr().Is6() && p.Addr().IsGlobalUnicast() && p.Bits() <= 64 {
				if q, err := p.Addr().Prefix(64); err == nil && q.Contains(ip) {
					return ip
				}
			}
		}
	}
	return netip.Addr{}
}

// PublicHost: a URL's host resolves to public addresses only (a look before handing it on; the connection itself is
// checked again by the client)
func PublicHost(ctx context.Context, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return !Blocked(ip)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if Blocked(ip) {
			return false
		}
	}
	return true
}

// Resolve: the addresses with ports a URL's host has (for Outbound's allow list); none when it does not resolve
func Resolve(ctx context.Context, raw string) []netip.AddrPort {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return nil
	}
	port := u.Port()
	if port == "" {
		port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
	}
	p, err := netip.ParseAddrPort(net.JoinHostPort("0.0.0.0", port))
	if err != nil {
		return nil
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return []netip.AddrPort{netip.AddrPortFrom(ip.Unmap(), p.Port())}
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil {
		return nil
	}
	out := make([]netip.AddrPort, 0, len(ips))
	for _, ip := range ips {
		out = append(out, netip.AddrPortFrom(ip.Unmap(), p.Port()))
	}
	return out
}

// Outbound: a client for a user's address — private addresses refused unless lan (an admin's), or the address is
// one of allow, or home (the user's own address, at home) and the address is on a home network (RFC 1918, ULA: so
// the server reaches nothing there they could not; loopback and the like stay refused); no redirects followed (a
// redirect answer is returned as it is); no proxy from the environment (the address checked must be the one
// dialled). timeout 0: none (a stream; the request's context ends it).
func Outbound(lan bool, home netip.Addr, allow []netip.AddrPort, timeout time.Duration) *http.Client {
	c := outbound(lan, home, allow, timeout)
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

// OutboundFollow: Outbound (not an admin's: lan off, nothing extra allowed) that follows redirects — every
// connection, a redirect's too, is checked as it is dialled. For what ffmpeg never sees: a station's stream, a logo.
func OutboundFollow(home bool, timeout time.Duration) *http.Client {
	h := netip.Addr{}
	if home {
		h = AnyHome
	}
	return outbound(false, h, nil, timeout)
}

func outbound(lan bool, home netip.Addr, allow []netip.AddrPort, timeout time.Duration) *http.Client {
	d := &net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}
	if !lan {
		set := map[netip.AddrPort]bool{}
		for _, a := range allow {
			set[a] = true
		}
		d.Control = refuseExcept(set, home)
	}
	t := &http.Transport{
		DialContext:           DialOut(d),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          4,
		IdleConnTimeout:       30 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: time.Minute,
	}
	return &http.Client{Timeout: timeout, Transport: t}
}

// Untrusted marks an answer whose bytes come from elsewhere (a picture of TMDB's, a station's logo, a tracker's
// page) so that opened by itself on this server's origin it runs nothing: a script in an SVG or an HTML page would
// otherwise run with the viewer's session. An <img> draws it as before.
func Untrusted(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; img-src data:; style-src 'unsafe-inline'")
}

// relay: the loopback server ffmpeg reads users' streams from
var relay struct {
	once    sync.Once
	base    string // http://127.0.0.1:port/r/
	err     error
	mu      sync.Mutex
	targets map[string]*relayTarget
}

type relayTarget struct {
	url    string
	header http.Header
	client *http.Client
}

// Relay: a loopback address ffmpeg can read target from — fetched by client (Outbound: the address checked), with
// header added (a login), Range passed for seeking. Only GET and HEAD of that one address; a redirect is refused.
// stop forgets the address (call it when ffmpeg is done).
func Relay(target string, header http.Header, client *http.Client) (local string, stop func(), err error) {
	relay.once.Do(startRelay)
	if relay.err != nil {
		return "", nil, relay.err
	}
	b := make([]byte, 24)
	rand.Read(b)
	tok := base64.RawURLEncoding.EncodeToString(b)
	relay.mu.Lock()
	relay.targets[tok] = &relayTarget{url: target, header: header, client: client}
	relay.mu.Unlock()
	return relay.base + tok, func() {
		relay.mu.Lock()
		delete(relay.targets, tok)
		relay.mu.Unlock()
		client.CloseIdleConnections() // a client per stream: its connections go with it
	}, nil
}

func startRelay() {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		relay.err = err
		return
	}
	relay.targets = map[string]*relayTarget{}
	relay.base = "http://" + l.Addr().String() + "/r/"
	srv := &http.Server{Handler: http.HandlerFunc(serveRelay), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(l)
}

// relayHeaders: what of the source's answer ffmpeg gets — never its Content-Type: a playlist's type would make ffmpeg
// open it as HLS and fetch the segments' addresses by itself, past this relay's checks
var relayHeaders = []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified", "ETag"}

// playlist: a body that is an HLS (or other M3U) playlist, not media — refused whatever its type says
func playlist(head []byte) bool {
	head = bytes.TrimPrefix(head, []byte("\xef\xbb\xbf"))
	head = bytes.TrimLeft(head, " \t\r\n")
	return bytes.HasPrefix(bytes.ToUpper(head), []byte("#EXTM3U"))
}

func serveRelay(w http.ResponseWriter, r *http.Request) {
	tok := strings.TrimPrefix(r.URL.Path, "/r/")
	relay.mu.Lock()
	t := relay.targets[tok]
	relay.mu.Unlock()
	if t == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		http.NotFound(w, r)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), r.Method, t.url, nil)
	if err != nil {
		http.Error(w, "bad source", http.StatusBadGateway)
		return
	}
	for k, v := range t.header {
		req.Header[k] = v
	}
	if rg := r.Header.Get("Range"); rg != "" {
		req.Header.Set("Range", rg)
	}
	resp, err := t.client.Do(req)
	if err != nil {
		http.Error(w, "source unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		http.Error(w, "the source redirects", http.StatusBadGateway) // ffmpeg would follow it by itself
		return
	}
	body := bufio.NewReaderSize(resp.Body, 64)
	if head, _ := body.Peek(32); playlist(head) {
		http.Error(w, "the source is a playlist", http.StatusBadGateway)
		return
	}
	for _, k := range relayHeaders {
		if v := resp.Header.Get(k); v != "" {
			w.Header().Set(k, v)
		}
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, body)
}
