package iptv

// The way out to providers. A playlist's address comes from a device, so the server must not become a scanner of
// its own network: playlists and guides at loopback, link-local or private addresses (the home network, the
// server itself) are loaded only for an admin. The address is checked after DNS and on every connection, redirects
// included (net.Dialer.Control); connections are not shared between the two ways. Errors leave without addresses
// (redact): a provider's links carry the subscription's login.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"syscall"
	"time"
)

var errPrivate = errors.New("address on a private network")

var (
	cgnat     = netip.MustParsePrefix("100.64.0.0/10")
	thisNet   = netip.MustParsePrefix("0.0.0.0/8")
	broadcast = netip.MustParseAddr("255.255.255.255")
)

// blocked: an address a non-admin's playlist may not reach (loopback, private, link-local, CGNAT, multicast, …)
func blocked(ip netip.Addr) bool {
	ip = ip.Unmap()
	return !ip.IsValid() || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
		ip.IsInterfaceLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || cgnat.Contains(ip) ||
		thisNet.Contains(ip) || ip == broadcast
}

// refusePrivate: net.Dialer.Control — the address being dialled, after DNS
func refusePrivate(network, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil || blocked(ap.Addr()) {
		return errPrivate
	}
	return nil
}

// newClient: the way to providers; lan — private addresses too (an admin's playlists)
func newClient(lan bool) *http.Client {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	if !lan {
		d.Control = refusePrivate
	}
	t := &http.Transport{
		// no proxy from the environment: the address checked must be the provider's own
		DialContext:           d.DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          20,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	return &http.Client{Timeout: 3 * time.Minute, Transport: t, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 5 {
			return errors.New("too many redirects")
		}
		if req.URL.Scheme != "http" && req.URL.Scheme != "https" {
			return errors.New("a redirect off http(s)")
		}
		return nil
	}}
}

// client: the way for a source (m.mu not needed: lan is passed in)
func (m *Module) client(lan bool) *http.Client {
	if lan {
		return m.lanHTTP
	}
	return m.http
}

// publicHost: whether a stream's host is outside private networks (for ffmpeg, which dials by itself)
func publicHost(ctx context.Context, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	if ip, err := netip.ParseAddr(u.Hostname()); err == nil {
		return !blocked(ip)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ips, err := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if err != nil || len(ips) == 0 {
		return false
	}
	for _, ip := range ips {
		if blocked(ip) {
			return false
		}
	}
	return true
}

var urlRe = regexp.MustCompile(`[a-zA-Z][a-zA-Z0-9+.-]*://[^\s"'<>]+`)

// redact: a text with every address cut down to its scheme and host (no login, path or query: providers put the
// subscription's login there)
func redact(s string) string {
	return urlRe.ReplaceAllStringFunc(s, func(x string) string {
		u, err := url.Parse(x)
		if err != nil || u.Host == "" {
			return "…"
		}
		return u.Scheme + "://" + u.Host + "/…"
	})
}

// statusError: a provider answered, but not with the list
type statusError int

func (e statusError) Error() string { return fmt.Sprintf("HTTP %d", int(e)) }

var errNoChannels = errors.New("в плейлисте нет каналов")

// publicErr: what a non-admin is told of a failed load (no network details: they would map the server's network)
func publicErr(err error) string {
	var se statusError
	switch {
	case errors.As(err, &se):
		return "провайдер ответил: " + se.Error()
	case errors.Is(err, errNoChannels):
		return errNoChannels.Error()
	}
	return "не удалось загрузить плейлист"
}
