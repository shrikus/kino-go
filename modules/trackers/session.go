package trackers

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/PuerkitoBio/goquery"
	"golang.org/x/net/html/charset"
	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/charmap"

	"kino-go/core"
)

const defaultUA = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

// ErrLoggedOut is returned by a driver when a page shows that the session is gone; the tracker logs in and retries.
var ErrLoggedOut = errors.New("logged out")

// Account holds tracker credentials from the config.
type Account struct {
	Username  string
	Password  string
	Cookie    string // raw Cookie header (TeamHD: cookie bound to the browser's User-Agent)
	UserAgent string
}

// Session is a tracker's HTTP client: cookie jar persisted in the store, site charset, limited concurrency.
type Session struct {
	ID      string
	key     string                   // where its cookies and User-Agent are kept: the tracker's id, "id@user" for a user's own
	base    *atomic.Pointer[url.URL] // the site's address, one for all its sessions: setSite moves them while they work
	Account Account                  // drivers read it while logging in (under the tracker's login lock); else account()
	accMu   sync.RWMutex
	client  *http.Client
	jar     *jar
	enc     encoding.Encoding // site charset for request parameters; nil = UTF-8
	store   *core.Store
	sem     chan struct{}
	solver  challengeSolver // Cloudflare challenges (solver.go); nil = none (no browser on the server)
	referer bool            // send the site's own address as Referer (Megapeer answers 403 without it)
	// refererURL: the Referer of every request, redirects too ("" none); transport: the site's own (its CA)
	refererURL string
	transport  http.RoundTripper
	log        *slog.Logger

	mu    sync.Mutex // guards saved, ua
	saved string
	ua    string // current User-Agent: from the config, or the one a cf_clearance cookie is bound to

	solveMu      sync.Mutex
	solvedAt     time.Time
	solveBlocked time.Time
	solving      atomic.Bool // a challenge is being solved in the background (quick requests)
}

// Page is a fetched HTML page decoded to UTF-8.
type Page struct {
	URL    *url.URL
	Status int
	Body   []byte
	Doc    *goquery.Document
}

func newSession(id, site, cs string, parallel int, acc Account, store *core.Store, timeout time.Duration, solver challengeSolver, log *slog.Logger) (*Session, error) {
	base, err := url.Parse(strings.TrimRight(site, "/") + "/")
	if err != nil {
		return nil, fmt.Errorf("site %q: %w", site, err)
	}
	j := newJar()
	s := &Session{ID: id, key: id, base: new(atomic.Pointer[url.URL]), Account: acc, jar: j, store: store, sem: make(chan struct{}, max(parallel, 1)), solver: solver, log: log}
	s.base.Store(base)
	s.ua = acc.UserAgent
	if s.ua == "" {
		s.ua = defaultUA
	}
	if strings.EqualFold(cs, "windows-1251") {
		s.enc = charmap.Windows1251
	}
	s.transport = http.DefaultTransport
	s.client = &http.Client{Jar: j, Timeout: timeout, Transport: browserUA{s, s.transport}}
	return s, nil
}

// forUser: a session of the same site for one user's own account — its own cookies, the same limit on parallel
// requests (the site counts our address, not our users).
func (s *Session) forUser(user string, acc Account) *Session {
	n := &Session{ID: s.ID, key: userKey(s.ID, user), base: s.base, Account: acc, jar: newJar(), enc: s.enc, store: s.store,
		sem: s.sem, solver: s.solver, referer: s.referer, refererURL: s.refererURL, transport: s.transport,
		log: s.log.With("user", user)}
	n.ua = acc.UserAgent
	if n.ua == "" {
		n.ua = defaultUA
	}
	n.client = &http.Client{Jar: n.jar, Timeout: s.client.Timeout, Transport: browserUA{n, n.transport}}
	return n
}

// Base: the site's address now
func (s *Session) Base() *url.URL { return s.base.Load() }

// URL resolves a site-relative path ("forum/tracker.php") or returns an absolute URL unchanged.
func (s *Session) URL(path string) string {
	u, err := s.Base().Parse(path)
	if err != nil {
		return s.Base().String() + strings.TrimLeft(path, "/")
	}
	return u.String()
}

// Encode encodes parameters in the site charset (cp1251 sites expect cp1251 percent-encoding).
func (s *Session) Encode(v url.Values) string {
	if s.enc == nil {
		return v.Encode()
	}
	e := url.Values{}
	for k, vs := range v {
		ek := s.encodeString(k)
		for _, x := range vs {
			e.Add(ek, s.encodeString(x))
		}
	}
	return e.Encode()
}

func (s *Session) encodeString(x string) string {
	out, err := encoding.ReplaceUnsupported(s.enc.NewEncoder()).String(x)
	if err != nil {
		return x
	}
	return out
}

// known: the parts of a text the site's charset has, letters and digits («Eşref Tek» in cp1251: «E», «ref», «Tek»)
func (s *Session) known(text string) []string {
	return strings.FieldsFunc(text, func(r rune) bool {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return true
		}
		if s.enc == nil {
			return false
		}
		_, err := s.enc.NewEncoder().String(string(r))
		return err != nil
	})
}

// shows: a page has the search text on it — the parts of it the site's charset has, a letter alone not counted; none
// of them is not known: false
func (s *Session) shows(body, text string) bool {
	any := false
	for _, w := range s.known(text) {
		if utf8.RuneCountInString(w) < 2 {
			continue
		}
		if !strings.Contains(body, w) {
			return false
		}
		any = true
	}
	return any
}

// Get fetches an HTML page; query is appended as-is (use Encode).
func (s *Session) Get(ctx context.Context, path, query string) (*Page, error) {
	u := s.URL(path)
	if query != "" {
		if strings.Contains(u, "?") {
			u += "&" + query
		} else {
			u += "?" + query
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	return s.page(req)
}

// PostForm posts form values (encoded in the site charset) and returns the resulting page.
func (s *Session) PostForm(ctx context.Context, path string, form url.Values) (*Page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL(path), strings.NewReader(s.Encode(form)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return s.page(req)
}

func (s *Session) page(req *http.Request) (*Page, error) {
	resp, body, err := s.Do(req)
	if err != nil {
		return nil, err
	}
	r, err := charset.NewReader(bytes.NewReader(body), resp.Header.Get("Content-Type"))
	if err != nil {
		return nil, err
	}
	text, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(text))
	if err != nil {
		return nil, err
	}
	p := &Page{URL: resp.Request.URL, Status: resp.StatusCode, Body: text, Doc: doc}
	s.dump(req, text)
	if resp.StatusCode >= 400 {
		return p, fmt.Errorf("%s: HTTP %d", req.URL.Path, resp.StatusCode)
	}
	return p, nil
}

// SetCookie puts a cookie for the whole site into the jar (static gate cookies some sites require).
func (s *Session) SetCookie(name, value string) {
	s.jar.SetCookies(s.Base(), []*http.Cookie{{Name: name, Value: value, Path: "/"}})
}

// dump saves fetched pages to $KINO_DUMP (debugging, test fixtures).
func (s *Session) dump(req *http.Request, body []byte) {
	dir := os.Getenv("KINO_DUMP")
	if dir == "" {
		return
	}
	name := fmt.Sprintf("%s-%s-%s.html", s.ID, time.Now().Format("150405.000"),
		strings.Trim(dumpName.ReplaceAllString(req.URL.Path, "_"), "_"))
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, name), body, 0o644)
}

var dumpName = regexp.MustCompile(`[^a-zA-Z0-9.]+`)

// Do performs a request with the session's headers and returns the raw body (max 32 MB).
// A Cloudflare challenge is solved once in the server's browser (solver.go); its cookies and User-Agent are kept and the
// request retried.
// A quick request (a viewer's search: withQuick) does not wait the ~13 s a solving takes: it fails with ErrSolving
// and the challenge is solved in the background, for the next one.
func (s *Session) Do(req *http.Request) (*http.Response, []byte, error) {
	resp, body, err := s.do(req)
	if err != nil || !isChallenge(resp, body) {
		return resp, body, err
	}
	if s.solver == nil {
		return resp, body, errors.New("Cloudflare challenge, no browser on the server to pass it (Firefox)")
	}
	if isQuick(req.Context()) {
		s.solveBehind(req.URL.String())
		return resp, body, ErrSolving
	}
	if err := s.solve(req.Context(), req.URL.String()); err != nil {
		return resp, body, fmt.Errorf("Cloudflare challenge: %w", err)
	}
	retry := req.Clone(req.Context())
	if req.GetBody != nil {
		retry.Body, _ = req.GetBody()
	}
	resp, body, err = s.do(retry)
	if err == nil && isChallenge(resp, body) {
		err = errors.New("Cloudflare challenge persists after solving")
	}
	return resp, body, err
}

func isChallenge(resp *http.Response, body []byte) bool {
	if resp.StatusCode == 429 { // a site's own gate with Turnstile (Pornolab's challenge.php: too many pages an hour)
		return bytes.Contains(body, []byte("challenges.cloudflare.com/turnstile"))
	}
	if resp.StatusCode != 403 && resp.StatusCode != 503 {
		return false
	}
	return resp.Header.Get("cf-mitigated") == "challenge" ||
		bytes.Contains(body, []byte("<title>Just a moment")) || bytes.Contains(body, []byte("challenges.cloudflare.com"))
}

func (s *Session) solve(ctx context.Context, u string) error {
	s.solveMu.Lock()
	defer s.solveMu.Unlock()
	now := time.Now()
	if now.Sub(s.solvedAt) < 30*time.Second {
		return nil // solved by a concurrent request
	}
	if now.Before(s.solveBlocked) {
		return errors.New("solving failed recently, next try after " + s.solveBlocked.Format("15:04:05"))
	}
	start := time.Now()
	cookies, ua, err := s.solver.solve(ctx, u)
	if err != nil {
		s.solveBlocked = time.Now().Add(5 * time.Minute)
		s.log.Warn("challenge not solved", "err", err)
		return err
	}
	target, _ := url.Parse(u)
	s.jar.SetCookies(target, cookies)
	for _, c := range cookies {
		if c.Name == gateCookie {
			s.dropCookie(gateLeftover)
		}
	}
	s.mu.Lock()
	s.ua = ua
	s.mu.Unlock()
	s.store.SetKV(ctx, "ua/"+s.key, []byte(ua))
	s.saveCookies(ctx)
	s.solvedAt = time.Now()
	s.log.Info("Cloudflare challenge solved", "ms", time.Since(start).Milliseconds())
	return nil
}

// ErrSolving: a quick request met a Cloudflare challenge, being solved in the background
var ErrSolving = errors.New("Cloudflare challenge: being solved in the background, the next search gets through")

type quickKey struct{}

// withQuick marks requests that someone waits for (a viewer's search): a challenge is not solved while they wait
func withQuick(ctx context.Context) context.Context { return context.WithValue(ctx, quickKey{}, true) }

func isQuick(ctx context.Context) bool { q, _ := ctx.Value(quickKey{}).(bool); return q }

// solveBehind solves the challenge at u in the background, one solving at a time
func (s *Session) solveBehind(u string) {
	if !s.solving.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.solving.Store(false)
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		s.solve(ctx, u)
	}()
}

func (s *Session) userAgent() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ua
}

func (s *Session) do(req *http.Request) (*http.Response, []byte, error) {
	select {
	case s.sem <- struct{}{}:
	case <-req.Context().Done():
		return nil, nil, req.Context().Err()
	}
	defer func() { <-s.sem }()
	req.Header.Set("User-Agent", s.userAgent())
	if req.Header.Get("Accept") == "" {
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	}
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.8")
	if s.referer && req.Header.Get("Referer") == "" {
		req.Header.Set("Referer", s.Base().String())
	}
	if c := s.account().Cookie; c != "" && sameSite(req.URL, s.Base()) {
		req.Header.Set("Cookie", c)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return resp, nil, err
	}
	return resp, body, nil
}

// sameSite: u is on the site itself or a subdomain of it: the account's cookie, typed as it is, goes nowhere else
// (LostFilm's release pages and files are another site's: they go by the hash in their links)
func sameSite(u, site *url.URL) bool {
	host, base := strings.ToLower(u.Hostname()), strings.TrimPrefix(strings.ToLower(site.Hostname()), "www.")
	return host == base || strings.HasSuffix(host, "."+base)
}

// PostRaw posts form values and returns the raw body (JSON APIs).
func (s *Session) PostRaw(ctx context.Context, path string, form url.Values) ([]byte, error) {
	return s.postRaw(ctx, path, form, nil)
}

// PostXHR posts form values as the site's own scripts do from its page from (an AJAX request: some answer
// nothing to a plain POST) and returns the raw body.
func (s *Session) PostXHR(ctx context.Context, path, from string, form url.Values) ([]byte, error) {
	return s.postRaw(ctx, path, form, map[string]string{"X-Requested-With": "XMLHttpRequest", "Referer": s.URL(from),
		"Origin": strings.TrimRight(s.URL("/"), "/")})
}

func (s *Session) postRaw(ctx context.Context, path string, form url.Values, hdr map[string]string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL(path), strings.NewReader(s.Encode(form)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json,*/*")
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, body, err := s.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		return body, fmt.Errorf("%s: HTTP %d", req.URL.Path, resp.StatusCode)
	}
	return body, nil
}

// Fetch downloads a file (a .torrent) as raw bytes. An HTTP error comes with its page's bytes.
func (s *Session) Fetch(ctx context.Context, path string) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.URL(path), nil)
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Accept", "application/x-bittorrent,*/*")
	resp, body, err := s.Do(req)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode >= 400 {
		return body, "", fmt.Errorf("%s: HTTP %d", req.URL.Path, resp.StatusCode)
	}
	return body, resp.Header.Get("Content-Type"), nil
}

type savedCookie struct {
	Name  string `json:"n"`
	Value string `json:"v"`
}

// cookieURLs: cookies set for these paths are persisted (phpBB/TorrentPier sites scope them to /forum/).
func (s *Session) cookieURLs() []*url.URL {
	forum, _ := s.Base().Parse("forum/")
	return []*url.URL{s.Base(), forum}
}

// saveCookies persists the jar when it changed (after login and after requests that refresh the session).
func (s *Session) saveCookies(ctx context.Context) {
	seen := map[string]bool{}
	var list []savedCookie
	for _, u := range s.cookieURLs() {
		for _, c := range s.jar.Cookies(u) {
			if !seen[c.Name] {
				seen[c.Name] = true
				list = append(list, savedCookie{c.Name, c.Value})
			}
		}
	}
	data, _ := json.Marshal(list)
	s.mu.Lock()
	changed := string(data) != s.saved
	s.saved = string(data)
	s.mu.Unlock()
	if changed {
		s.store.SetKV(ctx, "cookies/"+s.key, data)
	}
}

func (s *Session) loadCookies(ctx context.Context) error {
	ua, ok, err := s.store.KV(ctx, "ua/"+s.key)
	if err != nil {
		return err
	}
	if ok && len(ua) > 0 {
		s.mu.Lock()
		s.ua = string(ua)
		s.mu.Unlock()
	}
	data, ok, err := s.store.KV(ctx, "cookies/"+s.key)
	if err != nil || !ok {
		return err
	}
	var list []savedCookie
	if json.Unmarshal(data, &list) != nil {
		return nil
	}
	cs := make([]*http.Cookie, 0, len(list))
	for _, c := range list {
		cs = append(cs, &http.Cookie{Name: c.Name, Value: c.Value, Path: "/"})
	}
	s.jar.SetCookies(s.Base(), cs)
	s.mu.Lock()
	s.saved = string(data)
	s.mu.Unlock()
	return nil
}

// dropCookie: one cookie out of the jar, whatever its domain
func (s *Session) dropCookie(name string) {
	var keep []*http.Cookie
	found := false
	for _, c := range s.jar.Cookies(s.Base()) {
		if c.Name == name {
			found = true
			continue
		}
		keep = append(keep, &http.Cookie{Name: c.Name, Value: c.Value, Path: "/"})
	}
	if found {
		s.jar.reset()
		s.jar.SetCookies(s.Base(), keep)
	}
}

// clearCookies drops the session before a login; Cloudflare's clearance and a site gate's cookie are kept (without the
// gate's, the login's POST meets the gate).
func (s *Session) clearCookies(ctx context.Context) {
	var keep []*http.Cookie
	for _, c := range s.jar.Cookies(s.Base()) {
		if strings.HasPrefix(c.Name, "cf_") || strings.HasPrefix(c.Name, "__cf") || c.Name == gateCookie {
			keep = append(keep, &http.Cookie{Name: c.Name, Value: c.Value, Path: "/"})
		}
	}
	s.jar.reset()
	s.jar.SetCookies(s.Base(), keep)
	s.mu.Lock()
	s.saved = ""
	s.mu.Unlock()
	s.store.DeleteKV(ctx, "cookies/"+s.key)
}

// jar is a cookie jar that can be emptied while requests are in flight (on re-login).
type jar struct {
	mu sync.RWMutex
	j  *cookiejar.Jar
}

func newJar() *jar {
	j, _ := cookiejar.New(nil)
	return &jar{j: j}
}

func (j *jar) SetCookies(u *url.URL, cookies []*http.Cookie) {
	j.mu.RLock()
	defer j.mu.RUnlock()
	j.j.SetCookies(u, cookies)
}

func (j *jar) Cookies(u *url.URL) []*http.Cookie {
	j.mu.RLock()
	defer j.mu.RUnlock()
	return j.j.Cookies(u)
}

func (j *jar) reset() {
	n, _ := cookiejar.New(nil)
	j.mu.Lock()
	j.j = n
	j.mu.Unlock()
}

// browserUA makes sure no request to a site ever leaves with Go's own User-Agent ("Go-http-client/1.1"):
// trackers ban bot-looking clients, and our servers share one public IP. It also covers redirects.
type browserUA struct {
	s    *Session
	next http.RoundTripper
}

func (b browserUA) RoundTrip(req *http.Request) (*http.Response, error) {
	if ua := req.Header.Get("User-Agent"); ua == "" || strings.HasPrefix(ua, "Go-http-client") {
		req = req.Clone(req.Context())
		req.Header.Set("User-Agent", b.s.userAgent())
	}
	// Go's client sets the Referer of a redirect to the page it came from: the site's own address, which a gate
	// like Ultradox's turns away
	if b.s.refererURL != "" && req.Header.Get("Referer") != b.s.refererURL {
		req = req.Clone(req.Context())
		req.Header.Set("Referer", b.s.refererURL)
	}
	return b.next.RoundTrip(req)
}

// trustCA: the site's requests trust a PEM file of certs/ besides the system's roots
func (s *Session) trustCA(name string) error {
	pool, err := siteRoots(name)
	if err != nil {
		return err
	}
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.TLSClientConfig = &tls.Config{RootCAs: pool}
	s.transport = t
	s.client = &http.Client{Jar: s.client.Jar, Timeout: s.client.Timeout, Transport: browserUA{s, t}}
	return nil
}

// account: a copy of the credentials (they change from the device)
func (s *Session) account() Account {
	s.accMu.RLock()
	defer s.accMu.RUnlock()
	return s.Account
}

// setAccount replaces the credentials; the caller holds the tracker's login lock
func (s *Session) setAccount(a Account) {
	s.accMu.Lock()
	old := s.Account.UserAgent
	s.Account = a
	s.accMu.Unlock()
	if a.UserAgent != old { // a browser's User-Agent given (or taken away): it goes out from now on, a restart too
		ua := a.UserAgent
		if ua == "" {
			ua = defaultUA
		}
		s.mu.Lock()
		s.ua = ua
		s.mu.Unlock()
		s.store.SetKV(context.Background(), "ua/"+s.key, []byte(ua))
	}
}
