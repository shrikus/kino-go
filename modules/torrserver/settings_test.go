package torrserver

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"

	"kino-go/core"
)

func TestPerUser(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{cfg: Config{URL: "http://ts.home:8090", PublicURL: "https://ts.example.com/key"},
		store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}}
	bg := context.Background() // background work: the owner's
	if c := m.confOf(bg); c.URL != "http://ts.home:8090" || c.Public != "https://ts.example.com/key" {
		t.Fatalf("the owner's from the config: %+v", c)
	}
	anna := core.WithViewer(bg, core.Viewer{Name: "anna"})
	if c := m.confOf(anna); c.URL != "" || c.Public != "" || c.User != "" {
		t.Fatalf("a user has none of the owner's: %+v", c)
	}
	m.users[keyOf("anna", false)] = local{URL: "http://anna.home:8090", Login: true, User: "a", Password: "p"}
	if c := m.confOf(anna); c.URL != "http://anna.home:8090" || c.User != "a" {
		t.Fatalf("anna's own: %+v", c)
	}
	if c := m.confOf(bg); c.URL != "http://ts.home:8090" {
		t.Fatalf("the owner's after anna set hers: %+v", c)
	}
}

func TestBackup(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{cfg: Config{URL: "http://ts.home:8090"}, store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}}
	bg := context.Background()
	if c := m.confOf(bg); c.Backup != nil {
		t.Fatalf("no backup set: %+v", c.Backup)
	}
	m.users[keyOf(core.Owner(), true)] = local{BackupURL: "http://ts2.home:8090", BackupUser: "u", BackupPassword: "p", SaveDB: true}
	c := m.confOf(bg)
	if c.URL != "http://ts.home:8090" || c.Backup == nil || c.Backup.URL != "http://ts2.home:8090" || c.Backup.User != "u" || !c.Backup.SaveDB {
		t.Fatalf("the backup: %+v / %+v", c, c.Backup)
	}
	v := m.settingsView(bg)
	if v["backup_url"] != "http://ts2.home:8090" || v["backup_has_password"] != true || v["backup_password"] != nil {
		t.Fatalf("settings view: %v", v)
	}
}

// a TorrServer's address takes paths, not a query, fragment or login: what the server adds stays a path of it
func TestPlainBase(t *testing.T) {
	for raw, want := range map[string]bool{
		"http://192.168.1.10:8090": true, "https://torr.example.com/key123": true,
		"http://npm:81/api/x?a=": false, "http://ts.example/#x": false, "http://u:p@ts.example": false,
		"ftp://ts.example": false, "http://": false,
	} {
		u, err := url.Parse(raw)
		if got := err == nil && plainBase(u); got != want {
			t.Errorf("plainBase(%q) = %v", raw, got)
		}
	}
}

// a login written into an address (http://u:p@host) moves into its own fields: kept from before, or saved now
func TestLoginsOutOfAddresses(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{cfg: Config{URL: "http://cu:cp@ts.home:8090"}, store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}}
	bg := context.Background()
	if c := m.confOf(bg); c.URL != "http://ts.home:8090" || c.User != "cu" || c.Password != "cp" {
		t.Fatalf("the config's address with a login: %+v", c)
	}
	old, _ := json.Marshal(local{URL: "http://u:p%40ss@anna.home:8090", BackupURL: "http://bu:bp@b.home:8090"})
	m.store.SetKV(bg, keyOf("anna", false), old)
	anna := core.WithViewer(bg, core.Viewer{Name: "anna"})
	c := m.confOf(anna)
	if c.URL != "http://anna.home:8090" || c.User != "u" || c.Password != "p@ss" || c.Backup == nil ||
		c.Backup.URL != "http://b.home:8090" || c.Backup.User != "bu" || c.Backup.Password != "bp" {
		t.Fatalf("kept from before: %+v %+v", c, c.Backup)
	}
	if b, _, _ := m.store.KV(bg, keyOf("anna", false)); strings.Contains(string(b), "@anna.home") {
		t.Fatalf("not stored moved: %s", b)
	}
	// saved now
	post := func(v core.Viewer, body string) int {
		r := httptest.NewRequest("POST", "/m/torrserver/settings", strings.NewReader(body)).WithContext(core.WithViewer(bg, v))
		w := httptest.NewRecorder()
		m.handleSetSettings(w, r)
		return w.Code
	}
	if code := post(core.Viewer{Name: "bob"}, `{"url":"http://x:y@bob.home:8090"}`); code != 200 {
		t.Fatalf("save: %d", code)
	}
	if c := m.confOf(core.WithViewer(bg, core.Viewer{Name: "bob"})); c.URL != "http://bob.home:8090" || c.User != "x" || c.Password != "y" {
		t.Fatalf("saved: %+v", c)
	}
	// a children's profile does not change it
	if code := post(core.Viewer{Name: "kid", Kids: true}, `{"url":"http://evil.home:8090"}`); code != 403 {
		t.Fatalf("kids: %d", code)
	}
}

func TestSettingsAway(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}}
	for addr, away := range map[string]bool{"192.168.1.7:5000": false, "203.0.113.7:5000": true} {
		r := httptest.NewRequest("GET", "/settings", nil)
		r.RemoteAddr = addr
		w := httptest.NewRecorder()
		m.handleSettings(w, r)
		var out map[string]any
		if json.Unmarshal(w.Body.Bytes(), &out) != nil || out["away"] != away {
			t.Errorf("%s: %s", addr, w.Body)
		}
	}
}

// settings not read (a request given up) are neither remembered as empty nor saved over
func TestSettingsUnread(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st, bg := core.NewStore(db, t.TempDir(), "torrserver"), context.Background()
	m := &Module{store: st, users: map[string]local{}}
	kept := `{"url":"http://anna.home:8090","login":true,"user":"a","password":"p","save_db":false}`
	st.SetKV(bg, settingsKey+"@anna", []byte(kept))
	anna := core.WithViewer(bg, core.Viewer{Name: "anna"})
	dead, cancel := context.WithCancel(anna)
	cancel()
	m.confOf(dead)
	w := httptest.NewRecorder()
	m.handleSetSettings(w, httptest.NewRequest("POST", "/", strings.NewReader(`{"save_db":true}`)).WithContext(dead))
	if w.Code != 500 {
		t.Fatal("saved over the unread:", w.Code)
	}
	if u := m.confOf(anna).URL; u != "http://anna.home:8090" {
		t.Fatalf("remembered as %q", u)
	}
	if b, _, _ := st.KV(bg, settingsKey+"@anna"); string(b) != kept {
		t.Fatalf("stored: %s", b)
	}
}
