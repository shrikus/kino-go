package core

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

// TestMeOwnerAndVersion: a write names its user and the version it was made from; an older client names neither
func TestMeOwnerAndVersion(t *testing.T) {
	_, h := testAuth(t)
	const nginx, outside, home = "192.168.1.2", "203.0.113.7", "192.168.1.50"
	call(h, "POST", "/api/auth/setup", `{"name":"boss","password":"secret-1"}`, nginx, home, nil)
	boss := call(h, "POST", "/api/auth/login", `{"password":"secret-1"}`, nginx, outside, nil).Result().Cookies()
	if w := call(h, "POST", "/api/users", `{"name":"Аня","password":"anna-1"}`, nginx, outside, boss); w.Code != 200 {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	anna := call(h, "POST", "/api/auth/login", `{"name":"Аня","password":"anna-1"}`, nginx, outside, nil).Result().Cookies()
	do := func(method, body, user, version string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "/api/me/settings", strings.NewReader(body))
		r.RemoteAddr = nginx + ":1000"
		r.Header.Set("X-Forwarded-For", outside)
		r.Header.Set("X-Real-IP", outside)
		r.Header.Set("Content-Type", "application/json")
		if user != "" {
			r.Header.Set("X-KinoGo-User", url.PathEscape(user))
		}
		if version != "" {
			r.Header.Set("X-KinoGo-Version", version)
		}
		for _, c := range anna {
			r.AddCookie(c)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	want := func(w *httptest.ResponseRecorder, code int, what string) string {
		t.Helper()
		if w.Code != code {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body)
		}
		return w.Header().Get("X-KinoGo-Version")
	}
	if v := want(do("GET", "", "Аня", ""), 200, "none yet"); v != "-" {
		t.Fatalf("version of no document: %q", v)
	}
	// another user's page: neither reads nor writes hers
	want(do("PUT", `{"x":0}`, "boss", "-"), http.StatusConflict, "another user's write")
	want(do("GET", "", "boss", ""), http.StatusConflict, "another user's read")
	v1 := want(do("PUT", `{"x":1}`, "Аня", "-"), 200, "the first write")
	if v := want(do("GET", "", "Аня", ""), 200, "read"); v != v1 || v == "-" {
		t.Fatalf("versions: written %q, read %q", v1, v)
	}
	want(do("GET", "", "Аня", v1), http.StatusNoContent, "the same version")
	// an older client: no name, no version — taken as before, and the version moves
	want(do("PUT", `{"x":2}`, "", ""), 200, "an older client")
	v2 := want(do("PUT", `{"x":3}`, "Аня", v1), http.StatusPreconditionFailed, "made from an old version")
	if w := do("GET", "", "Аня", v1); w.Body.String() != `{"x":2}` || w.Header().Get("X-KinoGo-Version") != v2 {
		t.Fatalf("after a refused write: %s", w.Body)
	}
	// many at once from one version: one gets in
	var wg sync.WaitGroup
	var mu sync.Mutex
	in := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := do("PUT", `{"y":`+string(rune('0'+i))+`}`, "Аня", v2); w.Code == 200 {
				mu.Lock()
				in++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if in != 1 {
		t.Fatalf("%d writes from one version", in)
	}
}
