package torrserver

import (
	"context"
	"net/url"
	"path/filepath"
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
