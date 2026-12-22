package torrserver

import (
	"context"
	"path/filepath"
	"testing"

	"kino-go/core"
)

func TestRented(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	defer SetRented(nil)
	m := &Module{store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{
		keyOf("anna", false): {URL: "http://anna.home:8090", Login: true, User: "a", Password: "p", SaveDB: true}}}
	anna := core.WithViewer(context.Background(), core.Viewer{Name: "anna"})
	SetRented(func(_ context.Context, user string) *Rented {
		if user != "anna" {
			return nil
		}
		return &Rented{Name: "One", URL: "https://ts1.example.com", User: "kg", Password: "s"}
	})
	c := m.confOf(anna)
	if c.URL != "https://ts1.example.com" || c.User != "kg" || !c.SaveDB || c.Backup == nil || c.Backup.URL != "http://anna.home:8090" {
		t.Fatalf("the rented one, her own behind it: %+v / %+v", c, c.Backup)
	}
	if v := m.settingsView(anna); v["url"] != "http://anna.home:8090" || v["user"] != "a" || v["rented"] != "One" {
		t.Fatalf("her own settings stay hers: %v", v)
	}
	if c := m.confOf(core.WithViewer(context.Background(), core.Viewer{Name: "bob"})); c.URL != "" {
		t.Fatalf("bob rents nothing: %+v", c)
	}
}
