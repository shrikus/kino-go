package rent

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/gate"
)

func setup(t *testing.T) *Module {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m := &Module{exists: func(u string) bool { return u != "nobody" }, grown: func(u string) bool { return u != "kid" }}
	if err := m.open(context.Background(), core.NewStore(db, t.TempDir(), "rent"), slog.New(slog.DiscardHandler)); err != nil {
		t.Fatal(err)
	}
	return m
}

func call(t *testing.T, h http.HandlerFunc, v core.Viewer, path map[string]string, body, bearer string, code int) map[string]any {
	t.Helper()
	r := httptest.NewRequest("POST", "/", strings.NewReader(body))
	r = r.WithContext(core.WithViewer(r.Context(), v))
	for k, x := range path {
		r.SetPathValue(k, x)
	}
	if bearer != "" {
		r.Header.Set("Authorization", "Bearer "+bearer)
	}
	w := httptest.NewRecorder()
	h(w, r)
	if w.Code != code {
		t.Fatalf("HTTP %d, want %d: %s", w.Code, code, w.Body)
	}
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return out
}

func TestRent(t *testing.T) {
	m := setup(t)
	bg, boss, ann := context.Background(), core.Viewer{Name: "boss", Admin: true}, core.Viewer{Name: "ann"}
	call(t, admin(m.handleAddServer), ann, nil, `{"url":"https://ts1.example.com"}`, "", 403)
	call(t, m.handleAddServer, boss, nil, `{"url":"http://ts1.example.com"}`, "", 400)
	k1 := call(t, m.handleAddServer, boss, nil, `{"name":"One","url":"https://ts1.example.com/"}`, "", 200)["key"].(string)
	k2 := call(t, m.handleAddServer, boss, nil, `{"url":"https://ts2.example.com"}`, "", 200)["key"].(string)
	if m.rented(bg, "ann") != nil || call(t, m.handleMe, ann, nil, "", "", 200)["active"] != false {
		t.Fatal("no term yet")
	}
	call(t, m.handleTerm, boss, map[string]string{"user": "nobody"}, `{"days":30}`, "", 404)
	call(t, m.handleTerm, boss, map[string]string{"user": "ann"}, `{"streams":2}`, "", 400)
	call(t, m.handleTerm, boss, map[string]string{"user": "ann"}, `{"days":30}`, "", 200)
	call(t, m.handleTerm, boss, map[string]string{"user": "ann"}, `{"days":30,"streams":2}`, "", 200)
	if left := (m.terms["ann"].Until - time.Now().Unix() + 60) / 86400; left != 60 || m.terms["ann"].Streams != 2 {
		t.Fatalf("days are added: %d", left)
	}
	report := func(key string, up bool, mbps float64) map[string]any {
		b, _ := json.Marshal(gate.Report{Up: up, Mbps: mbps})
		return call(t, m.handleSync, core.Viewer{}, nil, string(b), key, 200)
	}
	call(t, m.handleSync, core.Viewer{}, nil, `{}`, "wrong", 401)
	call(t, m.handleSync, core.Viewer{}, nil, `{}`, "", 401)
	accs := report(k1, true, 500)["accounts"].([]any)
	report(k2, true, 0)
	x := m.rented(bg, "ann")
	if x == nil || x.URL != "https://ts2.example.com" || x.Backup == nil || x.Backup.URL != "https://ts1.example.com" {
		t.Fatalf("the less loaded one, the other behind it: %+v", x)
	}
	if a := accs[0].(map[string]any); a["login"] != x.User || a["pass"] != sum(x.Password) {
		t.Fatal(a)
	}
	report(k2, true, 900)
	if m.rented(bg, "ann").URL != "https://ts2.example.com" {
		t.Fatal("moved off a working server: its torrents are there")
	}
	report(k2, false, 0)
	if y := m.rented(bg, "ann"); y.URL != "https://ts1.example.com" || y.Backup != nil {
		t.Fatalf("its TorrServer is down: %+v", y)
	}
	report(k2, true, 0)
	call(t, m.handleSetMe, ann, nil, `{"server":2}`, "", 200)
	if m.rented(bg, "ann").URL != "https://ts2.example.com" {
		t.Fatal("chosen by hand")
	}
	pass := x.Password
	defer func(d time.Duration) { awaitFor = d }(awaitFor)
	awaitFor = 0
	if call(t, m.handleSetMe, ann, nil, `{"new_password":true}`, "", 200)["password"] == pass {
		t.Fatal("the same password")
	}
	kid := call(t, m.handleMe, core.Viewer{Name: "ann", Kids: true}, nil, "", "", 200)
	if kid["password"] != nil {
		t.Fatal("a children's profile sees the password")
	}
	call(t, m.handleSetMe, ann, nil, `{"use":false}`, "", 200)
	if m.rented(bg, "ann") != nil {
		t.Fatal("she chose her own")
	}
	call(t, m.handleSetMe, ann, nil, `{"use":true}`, "", 200)

	// over a restart, renamed, ended
	m.rename(bg, "ann", "anna")
	again := &Module{exists: m.exists}
	if err := again.open(bg, m.store, m.log); err != nil {
		t.Fatal(err)
	}
	if y := again.rented(bg, "anna"); y == nil || y.URL != "https://ts2.example.com" || again.rented(bg, "ann") != nil {
		t.Fatalf("after a restart: %+v", y)
	}
	call(t, m.handleTerm, boss, map[string]string{"user": "anna"}, `{"days":-61}`, "", 200)
	if m.rented(bg, "anna") != nil || len(report(k1, true, 0)["accounts"].([]any)) != 0 {
		t.Fatal("the term ended")
	}
}

// A server switched off gives nobody, and says why: its users' lists stay on it. An older gate reads the accounts alone.
func TestSwitchedOff(t *testing.T) {
	m := setup(t)
	boss := core.Viewer{Name: "boss", Admin: true}
	key := call(t, m.handleAddServer, boss, nil, `{"url":"https://ts1.example.com"}`, "", 200)["key"].(string)
	call(t, m.handleTerm, boss, map[string]string{"user": "ann"}, `{"days":30}`, "", 200)
	for _, on := range []bool{true, false, true} {
		body, n := `{"on":false}`, 0
		if on {
			body, n = `{"on":true}`, 1
		}
		call(t, m.handleSetServer, boss, map[string]string{"id": "1"}, body, "", 200)
		if x := call(t, m.handleSync, core.Viewer{}, nil, `{}`, key, 200); x["off"] != !on || len(x["accounts"].([]any)) != n {
			t.Fatalf("on %v: %v", on, x)
		}
	}
}
