package torrserver

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/modules/trackers"
)

// fakeTS: a TorrServer — a release's files come at the second «get», its ffprobe at once; what was added and removed
type fakeTS struct {
	mu          sync.Mutex
	had         []string
	added, gone []string
	gets        int
	user, pass  string
	noFFprobe   bool
}

func (f *fakeTS) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if u, p, _ := r.BasicAuth(); u != f.user || p != f.pass {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/ffp/") {
		if f.noFFprobe {
			w.WriteHeader(500)
			w.Write([]byte(`exec: "ffprobe": executable file not found in $PATH`))
			return
		}
		w.Write([]byte(`{"streams":[{"codec_type":"video","codec_name":"hevc","width":3840,"height":2160},
{"codec_type":"audio","codec_name":"eac3","channels":6,"tags":{"language":"rus","title":"Дубляж"}}],"format":{"duration":"7200"}}`))
		return
	}
	var req struct{ Action, Link, Hash string }
	json.NewDecoder(r.Body).Decode(&req)
	switch req.Action {
	case "list":
		var out []map[string]string
		for _, h := range f.had {
			out = append(out, map[string]string{"hash": h})
		}
		json.NewEncoder(w).Encode(out)
	case "add":
		f.added = append(f.added, req.Link)
		json.NewEncoder(w).Encode(map[string]string{"hash": "0123456789ABCDEF0123456789ABCDEF01234567"})
	case "get":
		f.gets++
		if f.gets < 2 {
			json.NewEncoder(w).Encode(map[string]any{"hash": req.Hash})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"bytes_read": 12 << 20, "file_stats": []tsFile{
			{ID: 1, Path: "Film/sample.mkv", Length: 50 << 20}, {ID: 2, Path: "Film/Film.2160p.mkv", Length: 40 << 30}}})
	case "rem":
		f.gone = append(f.gone, req.Hash)
	}
}

func TestProbeOn(t *testing.T) {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m := &Module{store: core.NewStore(db, t.TempDir(), "torrserver"), users: map[string]local{}, log: slog.Default()}
	ts := &fakeTS{user: "u", pass: "p"}
	srv := httptest.NewServer(ts)
	defer srv.Close()
	c := conf{URL: srv.URL, User: "u", Password: "p"}
	hash := "0123456789abcdef0123456789abcdef01234567"
	r := trackers.ProbeCandidate{Tracker: "rutor", Title: "Фильм", Magnet: "magnet:?xt=urn:btih:" + hash, Hash: hash}
	ctx := context.Background()

	if in, err := m.tsReady(ctx, c); err != nil || len(in) != 0 {
		t.Fatalf("ready: %v %v", in, err)
	}
	got, traffic, err := m.probeOn(ctx, c, r, 20*time.Second)
	if err != nil || !got || traffic != 12<<20 {
		t.Fatalf("%v %v %d", got, err, traffic)
	}
	if len(ts.added) != 1 || len(ts.gone) != 1 || !strings.EqualFold(ts.gone[0], hash) {
		t.Fatalf("added %v, removed %v", ts.added, ts.gone)
	}
	p, ok := m.keptProbe(ctx, hash)
	if !ok || p.File != "Film/Film.2160p.mkv" || len(p.Audio) != 1 || p.Duration != 7200 {
		t.Fatalf("kept %+v", p)
	}
	if !m.known(ctx, hash) {
		t.Fatal("a release read is not known")
	}

	// somebody watches it in TorrServer: known to be there, not touched
	ts.had, ts.added, ts.gone = []string{strings.ToUpper(hash)}, nil, nil
	if in, err := m.tsReady(ctx, c); err != nil || !in[hash] || len(ts.gone) != 0 {
		t.Fatalf("a release in TorrServer: %v %v, removed %v", in, err, ts.gone)
	}

	// no ffprobe at TorrServer: the walk waits (the release not marked), the release removed again
	ts.had, ts.gets, ts.gone, ts.noFFprobe = nil, 0, nil, true
	var down tsDown
	if _, _, err := m.probeOn(ctx, c, r, 20*time.Second); !errors.As(err, &down) || len(ts.gone) != 1 {
		t.Fatalf("no ffprobe: %v, removed %v", err, ts.gone)
	}
	// a wrong login: TorrServer down for the walk
	if _, err := m.tsReady(ctx, conf{URL: srv.URL}); !errors.As(err, &down) {
		t.Fatalf("no login: %v", err)
	}
}

func TestProbeWalkWindow(t *testing.T) {
	s := probeWalkSettings{From: 2, To: 8}
	if !s.inWindow(2) || !s.inWindow(7) || s.inWindow(8) || s.inWindow(23) {
		t.Fatal("2 to 8")
	}
	s = probeWalkSettings{From: 22, To: 6}
	if !s.inWindow(23) || !s.inWindow(0) || !s.inWindow(5) || s.inWindow(6) || s.inWindow(12) {
		t.Fatal("22 to 6, over midnight")
	}
	s = probeWalkSettings{From: 5, To: 5}
	if !s.inWindow(13) {
		t.Fatal("all day")
	}
	if c := (probeWalkSettings{PerHour: 0, From: 30, DayGB: -1, Timeout: 1}).clamp(); c.PerHour != 1 || c.From != 23 || c.DayGB != 0 || c.Timeout != 20 {
		t.Fatalf("clamp: %+v", c)
	}
}
