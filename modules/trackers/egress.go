package trackers

// The server's own browser (a tracker's login by a person, browser.go/remote.go) goes out through egress: a proxy on
// loopback that dials public addresses only. A page in it — a tracker's, an ad's, a link a user clicks — cannot open
// anything of the server's own network (its other services, the containers next to it, the home network): the
// address is checked after DNS on every connection, plain HTTP and CONNECT (https, WebSockets) alike. Nor KinoGo's
// own site by its public name (core.OwnSite).

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

var egress struct {
	once sync.Once
	addr string // 127.0.0.1:port; "" — none (the browser goes without it: refused to start)
}

// egressAddr: the proxy's address, started on first use
func egressAddr() string {
	egress.once.Do(func() {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return
		}
		egress.addr = l.Addr().String()
		srv := &http.Server{Handler: http.HandlerFunc(serveEgress), ReadHeaderTimeout: 15 * time.Second}
		go srv.Serve(l)
	})
	return egress.addr
}

var egressDialer = &net.Dialer{Timeout: 20 * time.Second, KeepAlive: 30 * time.Second, Control: core.RefusePrivate}

var egressTransport = &http.Transport{
	DialContext:           core.DialOut(egressDialer),
	MaxIdleConns:          20,
	IdleConnTimeout:       60 * time.Second,
	ResponseHeaderTimeout: time.Minute,
}

// hopHeaders: a proxy's own, not passed on
var hopHeaders = []string{"Connection", "Proxy-Connection", "Keep-Alive", "Proxy-Authenticate", "Proxy-Authorization",
	"Te", "Trailer", "Transfer-Encoding", "Upgrade"}

func serveEgress(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodConnect {
		egressConnect(w, r)
		return
	}
	if r.URL.Scheme != "http" || r.URL.Host == "" {
		http.Error(w, "not a proxy request", http.StatusBadRequest)
		return
	}
	out := r.Clone(r.Context())
	out.RequestURI = ""
	for _, h := range hopHeaders {
		out.Header.Del(h)
	}
	resp, err := egressTransport.RoundTrip(out)
	if err != nil {
		http.Error(w, "blocked or unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for _, h := range hopHeaders {
		resp.Header.Del(h)
	}
	for k, v := range resp.Header {
		w.Header()[k] = v
	}
	w.WriteHeader(resp.StatusCode)
	io.Copy(w, resp.Body)
}

// egressConnect: a tunnel (https, wss) to a public address
func egressConnect(w http.ResponseWriter, r *http.Request) {
	host := r.Host
	if !strings.Contains(host, ":") {
		host += ":443"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	up, err := core.DialOut(egressDialer)(ctx, "tcp", host)
	cancel()
	if err != nil {
		http.Error(w, "blocked or unreachable", http.StatusBadGateway)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		up.Close()
		http.Error(w, "no tunnel", http.StatusInternalServerError)
		return
	}
	down, buf, err := hj.Hijack()
	if err != nil {
		up.Close()
		return
	}
	down.Write([]byte("HTTP/1.1 200 Connection Established\r\n\r\n"))
	go func() {
		if n := buf.Reader.Buffered(); n > 0 { // what the browser sent right after its CONNECT
			b, _ := buf.Reader.Peek(n)
			up.Write(b)
		}
		io.Copy(up, down)
		up.Close()
	}()
	io.Copy(down, up)
	down.Close()
}
