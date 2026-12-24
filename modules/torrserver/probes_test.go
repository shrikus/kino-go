package torrserver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"kino-go/core"
)

func TestProbes(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}}
	probe := `{"streams":[{"codec_type":"video","codec_name":"hevc","width":3840,"height":2160},
		{"codec_type":"audio","codec_name":"eac3","channels":6,"tags":{"language":"rus","title":"Дубляж"}},
		{"codec_type":"audio","codec_name":"truehd","channels":8,"tags":{"language":"eng"}}],"format":{"duration":"8340.5"}}`
	hash := "0123456789abcdef0123456789abcdef01234567"
	post := func(ctx context.Context, path string, body any, h http.HandlerFunc) *httptest.ResponseRecorder {
		b, _ := json.Marshal(body)
		r := httptest.NewRequest("POST", path, bytes.NewReader(b)).WithContext(ctx)
		w := httptest.NewRecorder()
		h(w, r)
		return w
	}
	anna := core.WithViewer(context.Background(), core.Viewer{Name: "anna"})
	w := post(anna, "/probe", map[string]any{"hash": hash, "ref": "rutracker|/dl/rutracker/1", "file": "a.mkv",
		"probe": json.RawMessage(probe)}, m.handleProbe)
	if w.Code != 200 {
		t.Fatalf("probe: %d %s", w.Code, w.Body)
	}
	bob := core.WithViewer(context.Background(), core.Viewer{Name: "bob"})
	w = post(bob, "/probes", map[string]any{"hashes": []string{hash}, "refs": []string{"rutracker|/dl/rutracker/1", "x|y"}}, m.handleProbes)
	var got struct {
		Hash map[string]Probe `json:"hash"`
		Ref  map[string]Probe `json:"ref"`
	}
	json.Unmarshal(w.Body.Bytes(), &got)
	if p := got.Hash[hash]; len(p.Audio) != 2 || p.Audio[0].Lang != "rus" {
		t.Fatalf("by hash: %+v", got)
	}
	if p, ok := got.Ref["rutracker|/dl/rutracker/1"]; !ok || p.Hash != hash || len(got.Ref) != 1 {
		t.Fatalf("by ref: %+v", got.Ref)
	}
	guest := core.WithViewer(context.Background(), core.Viewer{Name: core.GuestName, Guest: true})
	other := "fedcba9876543210fedcba9876543210fedcba98"
	post(guest, "/probe", map[string]any{"hash": other, "probe": json.RawMessage(probe)}, m.handleProbe)
	if _, ok := m.probeOf(httptest.NewRequest("GET", "/", nil), other); ok {
		t.Fatal("a guest's probe kept")
	}
}

func TestContents(t *testing.T) {
	var files []tsFile
	for i := 1; i <= 10; i++ {
		files = append(files, tsFile{ID: i, Path: fmt.Sprintf("MobLand.S01/MobLand.S01E%02d.2160p.mkv", i), Length: 9 << 30})
	}
	files = append(files, tsFile{ID: 11, Path: "MobLand.S01/Subs/rus.srt", Length: 1 << 10})
	v, s, e, n := contents(files)
	if v != 10 || s != [2]int{1, 1} || e != [2]int{1, 10} || n != 10 {
		t.Fatalf("contents: %d %v %v %d", v, s, e, n)
	}
}

// TestProbesOutOfKV: tracks kept the old way (JSON in the key-value store) move into the tables; TorrServer's
// answers kept with them go, no file made
func TestProbesOutOfKV(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	dir := t.TempDir()
	m := &Module{store: core.NewStore(db, dir, "torrserver"), users: map[string]local{}}
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		h := fmt.Sprintf("%040x", i+1)
		m.store.SetKV(ctx, "probe/"+h, []byte(fmt.Sprintf(`{"hash":%q,"at":%d,"audio":[{"n":0,"lang":"rus"}],"subs":[]}`, h, 100+i)))
		m.store.SetKV(ctx, "probe/raw/"+h, []byte(`{"streams":[]}`))
		m.store.SetKV(ctx, "probe/ref/"+fmt.Sprintf("%040x", 100+i), []byte(h))
	}
	if err := m.ready(ctx); err != nil {
		t.Fatal(err)
	}
	if kv, _ := m.store.KVPrefix(ctx, "probe/"); len(kv) != 0 {
		t.Fatalf("left in the key-value store: %d", len(kv))
	}
	if _, err := os.Stat(filepath.Join(dir, "raw")); !os.IsNotExist(err) {
		t.Fatalf("the answers' files: %v", err)
	}
	if p, ok := m.keptProbe(ctx, fmt.Sprintf("%040x", 3)); !ok || p.At != 102 || len(p.Audio) != 1 || p.Audio[0].Lang != "rus" {
		t.Fatalf("moved: %+v", p)
	}
	var h string
	m.store.DB.QueryRow(`SELECT hash FROM torrserver_refs WHERE ref = ?`, fmt.Sprintf("%040x", 104)).Scan(&h)
	if h != fmt.Sprintf("%040x", 5) {
		t.Fatalf("ref: %q", h)
	}
}

// a viewer's reading: long texts cut, a file's name past its cap not kept, a kept release not replaced by a poorer
// reading, over the rate not kept
func TestProbeLimits(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}}
	bg := context.Background()
	anna, bob := core.WithViewer(bg, core.Viewer{Name: "anna-l"}), core.WithViewer(bg, core.Viewer{Name: "bob-l"})
	boss := core.WithViewer(bg, core.Viewer{Name: "boss-l", Admin: true})
	post := func(ctx context.Context, hash, file, ref string, tracks ...string) {
		t.Helper()
		var ss []map[string]any
		for _, title := range tracks {
			ss = append(ss, map[string]any{"codec_type": "audio", "codec_name": "ac3", "tags": map[string]string{"language": "rus", "title": title}})
		}
		b, _ := json.Marshal(map[string]any{"hash": hash, "file": file, "ref": ref, "probe": map[string]any{"streams": ss}})
		w := httptest.NewRecorder()
		m.handleProbe(w, httptest.NewRequest("POST", "/probe", bytes.NewReader(b)).WithContext(ctx))
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	h := func(i int) string { return fmt.Sprintf("%040x", i) }
	post(anna, h(1), strings.Repeat("a", 1<<20), "", "x")
	if _, ok := m.keptProbe(bg, h(1)); ok {
		t.Fatal("a file's name of a megabyte kept")
	}
	post(anna, h(2), "a.mkv", "", strings.Repeat("я", 5000), "Дубляж")
	if p, ok := m.keptProbe(bg, h(2)); !ok || len(p.Audio) != 2 || len(p.Audio[0].Title) > maxText || p.Audio[1].Title != "Дубляж" {
		t.Fatalf("a long title: %+v", p)
	}
	post(bob, h(2), "b.mkv", "s|new", "FAKE")
	if p, _ := m.keptProbe(bg, h(2)); p.File != "a.mkv" || len(p.Audio) != 2 || m.refHash(bg, "s|new") != h(2) {
		t.Fatalf("a poorer reading over it: %+v", p)
	}
	post(bob, h(2), "b.mkv", "", "one", "two", "three")
	if p, _ := m.keptProbe(bg, h(2)); len(p.Audio) != 3 {
		t.Fatal("a fuller reading not kept")
	}
	post(boss, h(2), "c.mkv", "", "one")
	if p, _ := m.keptProbe(bg, h(2)); len(p.Audio) != 1 {
		t.Fatal("an admin's reading not kept")
	}
	for probeRate.Allow("user/anna-l") {
	}
	post(anna, h(3), "a.mkv", "", "x")
	if _, ok := m.keptProbe(bg, h(3)); ok {
		t.Fatal("kept over the rate")
	}
	// a row from before the cap: its name read short, the answer capped
	db.Exec(`UPDATE torrserver_probes SET file = ? WHERE hash = ?`, strings.Repeat("a", 1<<20), h(2))
	if p, ok := m.keptProbe(bg, h(2)); !ok || len(p.File) != maxFile {
		t.Fatal("an old row", ok, len(p.File))
	}
}
