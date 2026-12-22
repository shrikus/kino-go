package iptv

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

func TestBlocked(t *testing.T) {
	for _, s := range []string{"127.0.0.1", "10.1.2.3", "192.168.1.15", "172.16.0.1", "169.254.169.254", "100.64.1.1",
		"0.0.0.0", "::1", "fe80::1", "fd00::1", "::ffff:192.168.1.1", "224.0.0.1", "255.255.255.255"} {
		if !blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s not blocked", s)
		}
	}
	for _, s := range []string{"8.8.8.8", "93.184.216.34", "2606:4700::1111"} {
		if blocked(netip.MustParseAddr(s)) {
			t.Errorf("%s blocked", s)
		}
	}
}

func TestRedact(t *testing.T) {
	got := redact(`Get "http://user:pw@tv.example:8080/get.php?username=u1&password=p1&type=m3u": dial tcp: refused`)
	if strings.Contains(got, "u1") || strings.Contains(got, "p1") || strings.Contains(got, "pw") || !strings.Contains(got, "tv.example:8080") {
		t.Fatalf("redact: %s", got)
	}
	if publicErr(statusError(403)) != "провайдер ответил: HTTP 403" || publicErr(errNoChannels) != errNoChannels.Error() ||
		publicErr(errPrivate) != "не удалось загрузить плейлист" {
		t.Fatal("publicErr")
	}
}

// provider: a playlist (one file: line among the channels) and its guide, gzipped under a name without .gz
func provider(t *testing.T) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/list.m3u":
			fmt.Fprintf(w, "#EXTM3U url-tvg=\"%s/guide\"\n#EXTINF:-1 tvg-id=\"one\" group-title=\"Новости\",Первый\n%s/one/video.m3u8\n"+
				"#EXTINF:-1 tvg-id=\"two\",Файл\nfile:///etc/passwd\n#EXTINF:-1 tvg-id=\"three\",Пайп\npipe:0\n", srv.URL, srv.URL)
		case "/guide":
			now := time.Now().UTC()
			var b bytes.Buffer
			gz := gzip.NewWriter(&b)
			fmt.Fprintf(gz, `<tv><programme start="%s +0000" stop="%s +0000" channel="one"><title>Сейчас</title></programme></tv>`,
				now.Add(-time.Hour).Format("20060102150405"), now.Add(time.Hour).Format("20060102150405"))
			gz.Close()
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(b.Bytes())
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testModule(t *testing.T) *Module {
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Module{store: core.NewStore(db, t.TempDir(), "iptv"), http: newClient(false, false), lanHTTP: newClient(true, true),
		sources: map[string]*source{}}
}

func as(v core.Viewer) context.Context { return core.WithViewer(context.Background(), v) }

func openAs(m *Module, v core.Viewer, body string) (int, sourceView) {
	r := httptest.NewRequest("POST", "/open", strings.NewReader(body)).WithContext(as(v))
	w := httptest.NewRecorder()
	m.handleOpen(w, r)
	var out sourceView
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// waitLoaded: until a load of s is done, its guide too
func waitLoaded(t *testing.T, m *Module, s *source) {
	for deadline := time.Now().Add(10 * time.Second); ; {
		m.mu.RLock()
		done := !s.loading
		m.mu.RUnlock()
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the load never ended")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestOpenGuard: guests open nothing; a user's playlist on the home network is not loaded (and the error says
// nothing of the network), an admin's is; only http(s) streams are channels; a gzipped guide is known by its bytes
func TestOpenGuard(t *testing.T) {
	srv := provider(t)
	m := testModule(t)
	body := `{"url":"` + srv.URL + `/list.m3u"}`
	if code, _ := openAs(m, core.Viewer{Name: core.GuestName, Guest: true}, body); code != http.StatusForbidden {
		t.Fatalf("a guest: %d", code)
	}
	code, v := openAs(m, core.Viewer{Name: "anna"}, body)
	if code != 200 || v.Channels != 0 || v.Error != "не удалось загрузить плейлист" {
		t.Fatalf("a user, home network: %d %+v", code, v)
	}
	code, v = openAs(m, core.Viewer{Name: "boss", Admin: true}, body)
	if code != 200 || v.Channels != 1 || v.Error != "" {
		t.Fatalf("an admin: %d %+v", code, v)
	}
	s := m.sources[v.Key]
	waitLoaded(t, m, s)
	m.mu.RLock()
	g := s.st.guide["one"]
	m.mu.RUnlock()
	if len(g) != 1 || g[0].Title != "Сейчас" {
		t.Fatalf("guide: %+v", g)
	}
	// a refresh right after a load is not done again
	r := httptest.NewRequest("POST", "/refresh", strings.NewReader(`{"key":"`+v.Key+`"}`)).WithContext(as(core.Viewer{Name: "anna"}))
	at := s.st.at
	m.handleRefresh(httptest.NewRecorder(), r)
	if s.st.at != at || s.loading {
		t.Fatal("refreshed right after a load")
	}
}

// TestCap: a user may keep only so many playlists open
func TestCap(t *testing.T) {
	m := testModule(t)
	for i := 0; i < maxPerUser; i++ {
		m.sources[fmt.Sprint(i)] = &source{by: "anna", st: &loaded{at: time.Now()}, used: time.Now()}
	}
	if _, err := m.open(as(core.Viewer{Name: "anna"}), "http://192.0.2.1/x.m3u", "", opener{name: "anna"}); err != errTooMany {
		t.Fatalf("over the cap: %v", err)
	}
}

// TestRetry: a playlist that never loaded is tried again on open after a minute (not 6 hours later), and by
// refreshAll after a few minutes; one unused goes with its snapshot
func TestRetry(t *testing.T) {
	srv := provider(t)
	m := testModule(t)
	u := srv.URL + "/list.m3u"
	key := keyOf(u, "")
	m.sources[key] = &source{pl: Playlist{ID: key, URL: u}, lan: true, used: time.Now(),
		st: &loaded{err: "x", msg: "x", at: time.Now().Add(-2 * time.Minute)}}
	s, err := m.open(as(core.Viewer{Name: "anna"}), u, "", opener{name: "anna"})
	if err != nil || len(s.st.channels) != 1 {
		t.Fatalf("not retried: %v %+v", err, s.st)
	}
	// a failed reload after 5 minutes keeps the channels and is tried again by refreshAll
	waitLoaded(t, m, s)
	m.mu.Lock()
	s.st = &loaded{channels: s.st.channels, err: "x", at: time.Now().Add(-6 * time.Minute)}
	s.fails = 1
	m.mu.Unlock()
	m.refreshAll(context.Background())
	if s.st.err != "" {
		t.Fatalf("not retried by refreshAll: %+v", s.st)
	}
	// unused for a day: gone, with its snapshot and its record
	m.saveSnap(key, s.st)
	m.remember(context.Background(), key, record{URL: u})
	s.used = time.Now().Add(-25 * time.Hour)
	m.refreshAll(context.Background())
	if _, err := os.Stat(m.snapPath(key)); !os.IsNotExist(err) || m.sources[key] != nil {
		t.Fatal("an unused playlist kept")
	}
	if _, ok, _ := m.store.KV(context.Background(), "src/"+key); ok {
		t.Fatal("its record kept")
	}
}

func TestWarmDropsStale(t *testing.T) {
	m := testModule(t)
	ctx := context.Background()
	b, _ := json.Marshal(record{URL: "http://192.0.2.1/a.m3u", EPG: "http://192.0.2.1/g.xml", Used: time.Now().Unix()})
	m.store.SetKV(ctx, "src/"+keyOf("http://192.0.2.1/a.m3u", ""), b) // a key from before guides were in it
	old, _ := json.Marshal(record{URL: "http://192.0.2.1/b.m3u", Used: time.Now().Add(-48 * time.Hour).Unix()})
	m.store.SetKV(ctx, "src/"+keyOf("http://192.0.2.1/b.m3u", ""), old)
	stale := m.snapPath("deadbeef00")
	os.MkdirAll(filepath.Dir(stale), 0o755)
	os.WriteFile(stale, []byte("x"), 0o644)
	os.Chtimes(stale, time.Now().Add(-2*time.Hour), time.Now().Add(-2*time.Hour))
	m.warm(ctx)
	if all, _ := m.store.KVPrefix(ctx, "src/"); len(all) != 0 {
		t.Fatalf("stale records kept: %v", all)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("a stale snapshot kept")
	}
}

func TestThumbPrune(t *testing.T) {
	tt := &thumbs{list: map[string]*thumb{}}
	for i := 0; i < thumbMax+10; i++ {
		tt.list[fmt.Sprint(i)] = &thumb{at: time.Now().Add(-time.Duration(i) * time.Second)}
	}
	tt.list["old"] = &thumb{at: time.Now().Add(-time.Hour)}
	if !tt.prune() || len(tt.list) >= thumbMax || tt.list["old"] != nil || tt.list["0"] == nil {
		t.Fatalf("prune: %d", len(tt.list))
	}
}
