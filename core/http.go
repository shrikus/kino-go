package core

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strings"
	"time"
)

// Router collects a module's routes; they are mounted only if the module initialised successfully.
type Router struct {
	id     string
	routes []route
	raw    []route // prefix handlers that see the path as is (see HandleRawPrefix)
}

type route struct {
	pattern string
	h       http.Handler
}

// Handle registers pattern ("GET /status") under /m/<id>/.
func (r *Router) Handle(pattern string, h http.Handler) {
	method, path := splitPattern(pattern)
	r.routes = append(r.routes, route{method + "/m/" + r.id + path, h})
}

func (r *Router) HandleFunc(pattern string, f http.HandlerFunc) { r.Handle(pattern, f) }

// HandleRoot registers pattern at the server root — for compatibility APIs (CUB, /dl).
func (r *Router) HandleRoot(pattern string, h http.Handler) {
	method, path := splitPattern(pattern)
	r.routes = append(r.routes, route{method + path, h})
}

func (r *Router) HandleRootFunc(pattern string, f http.HandlerFunc) { r.HandleRoot(pattern, f) }

// HandleRawPrefix serves every path starting with prefix before ServeMux, which would "clean" paths with
// "//" by redirecting — proxies whose path embeds a URL (/tmdb/https://api.themoviedb.org/...) need them intact.
func (r *Router) HandleRawPrefix(prefix string, h http.Handler) {
	r.raw = append(r.raw, route{prefix, h})
}

func splitPattern(p string) (method, path string) {
	if i := strings.IndexByte(p, ' '); i > 0 {
		method, path = p[:i+1], strings.TrimSpace(p[i+1:])
	} else {
		path = p
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return method, path
}

// mount adds the routes to mux; a conflicting pattern fails the module instead of crashing the server.
func (r *Router) mount(mux *http.ServeMux, log *slog.Logger) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("routes: %v", p)
		}
	}()
	for _, rt := range r.routes {
		mux.Handle(rt.pattern, recoverer(rt.h, log))
	}
	return nil
}

// rawMux dispatches raw prefix handlers and falls back to the ServeMux.
type rawMux struct {
	routes []route
	next   http.Handler
}

func (m *rawMux) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	for _, rt := range m.routes {
		if strings.HasPrefix(r.URL.Path, rt.pattern) {
			rt.h.ServeHTTP(w, r)
			return
		}
	}
	m.next.ServeHTTP(w, r)
}

func recoverer(h http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if p := recover(); p != nil {
				if p == http.ErrAbortHandler {
					panic(p)
				}
				log.Error("panic in handler", "path", r.URL.Path, "panic", p, "stack", string(debug.Stack()))
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		h.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
	size   int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = 200
	}
	n, err := w.ResponseWriter.Write(b)
	w.size += n
	return n, err
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func accessLog(h http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		h.ServeHTTP(&timedWriter{statusWriter: sw, start: start}, r)
		d := time.Since(start)
		// a stream (an event stream, a video) is as long as it is watched: not an answer's time
		stream := strings.HasPrefix(sw.Header().Get("Content-Type"), "text/event-stream") ||
			strings.HasPrefix(sw.Header().Get("Content-Type"), "video/")
		if !stream {
			routeTimes.note(routeName(r.Method, r.URL.Path), d, d >= slowAnswer)
			if d >= slowAnswer {
				log.Info("slow answer", "method", r.Method, "path", r.URL.Path, "status", sw.status, "ms", d.Milliseconds())
			}
		}
		log.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.status, "size", sw.size,
			"ms", d.Milliseconds(), "ip", ClientIP(r))
	})
}

// ClientIP is the address of the client. Straight from outside it is the peer: such a request cannot claim to come
// from anywhere else. From a peer on a home network (a proxy: nginx, Nginx Proxy Manager) it is what the proxy says —
// X-Forwarded-For read from the right: the proxy appends the address it saw, so the rightmost address that is not a
// home or loopback one is the client's, and whatever a client put to the left of it is not believed. Without such an
// address it is X-Real-IP, then the leftmost of X-Forwarded-For (a chain of home proxies: the client is at home),
// then the peer. A client from outside never comes out as a home address unless the proxy itself says so.
func ClientIP(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !isPrivate(host) {
		return host
	}
	var chain []string // X-Forwarded-For's addresses, the left first (more than one header: one list)
	for _, h := range r.Header.Values("X-Forwarded-For") {
		for _, part := range strings.Split(h, ",") {
			if ip := plainIP(part); ip != "" {
				chain = append(chain, ip)
			}
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		if !isPrivate(chain[i]) {
			return chain[i]
		}
	}
	if ip := plainIP(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	if len(chain) > 0 {
		return chain[0]
	}
	return host
}

// plainIP: an address as a header gives it ("1.2.3.4", "1.2.3.4:5678", "[::1]:80", " ::1 "), "" when it is none
func plainIP(s string) string {
	s = strings.TrimSpace(s)
	if h, _, err := net.SplitHostPort(s); err == nil {
		s = h
	}
	s = strings.Trim(s, "[]")
	if ip := net.ParseIP(s); ip != nil {
		return ip.String()
	}
	return ""
}

// BaseURL is the external base URL for links: the configured public_url or scheme://host of the request.
func BaseURL(public string, r *http.Request) string {
	if public != "" {
		return strings.TrimRight(public, "/")
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p != "" {
		scheme = p
	}
	host := r.Host
	if h := r.Header.Get("X-Forwarded-Host"); h != "" {
		host = h
	}
	return scheme + "://" + host
}

func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.Encode(v)
}
