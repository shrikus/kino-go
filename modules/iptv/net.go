package iptv

// The way out to providers. A playlist's address comes from a device, so the server must not become a scanner of
// its own network: playlists and guides at loopback, link-local or private addresses (the home network, the
// server itself) are loaded only for an admin, and of those not the server itself (Config.OwnServer lets it). The address is checked after DNS and on every connection, redirects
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

	"kino-go/core"
)

var errPrivate = core.ErrPrivate

// blocked, refusePrivate: core's (the same rules for every address a user gives)
func blocked(ip netip.Addr) bool { return core.Blocked(ip) }

func refusePrivate(network, address string, c syscall.RawConn) error {
	return core.RefusePrivate(network, address, c)
}

// newClient: the way to providers; lan — the home network too (an admin's playlists: whoever writes the list names the
// addresses in it, so this server itself and the containers beside it only with own — Config.OwnServer)
func newClient(lan, own bool) *http.Client {
	d := &net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}
	switch {
	case !lan:
		d.Control = refusePrivate
	case !own:
		d.Control = core.RefuseOwn
	}
	t := &http.Transport{
		// no proxy from the environment: the address checked must be the provider's own
		DialContext:           core.DialOut(d),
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

// publicHost: whether a stream's host is outside private networks
func publicHost(ctx context.Context, raw string) bool { return core.PublicHost(ctx, raw) }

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
	case errors.Is(err, errNoChannels), errors.Is(err, errTooBig):
		return err.Error()
	}
	return "не удалось загрузить плейлист"
}
