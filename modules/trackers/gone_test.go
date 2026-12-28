package trackers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"golang.org/x/text/encoding/charmap"

	"kino-go/core/source"
)

// fileDrv: a site that lists release "1" and gives what is set for its file
type fileDrv struct {
	*fakeDrv
	file []byte
	err  error
	dls  int
}

func (d *fileDrv) Search(context.Context, *Session, Query) ([]Release, error) {
	return []Release{{Title: "Film", Ref: "1", Seeders: 42}}, nil
}

func (d *fileDrv) Download(context.Context, *Session, string) (*Download, error) {
	d.dls++
	if d.err != nil {
		return nil, d.err
	}
	return &Download{Torrent: d.file}, nil
}

const (
	filmInfo  = "d6:lengthi5e4:name4:Film12:piece lengthi16384e6:pieces20:aaaaaaaaaaaaaaaaaaaae"
	filmFile  = "d8:announce3:udp4:info" + filmInfo + "e"
	otherFile = "d4:infod6:lengthi6e4:name4:Filmee"
)

// goneWorld: "pub" and "priv" as in newWorld and one more public tracker, all with one index
func goneWorld(t *testing.T) (w *world, x *Index, third *Tracker, drv map[string]*fileDrv) {
	w = newWorld(t)
	x, _ = testIndex(t)
	third = userTracker(t, w.st, "third", "public")
	third.search, third.files, third.pol, third.dlPol = w.pub.search, w.pub.files, w.pub.pol, w.pub.dlPol
	byID := map[string]*Tracker{"pub": w.pub, "priv": w.priv, "third": third}
	drv = map[string]*fileDrv{}
	for id, tr := range byID {
		drv[id] = &fileDrv{fakeDrv: w.drv, file: []byte(filmFile)}
		tr.drv, tr.index, tr.indexOn = drv[id], x, true
		tr.others = func(id string) *Tracker { return byID[id] }
	}
	return
}

func TestGoneElsewhere(t *testing.T) {
	w, x, _, drv := goneWorld(t)
	ctx := context.Background()
	hash := torrentHash([]byte(filmFile))
	x.Upsert(ctx, "priv", []Release{{Ref: "1", Title: "Film", InfoHash: hash, Seeders: 42}})
	x.Upsert(ctx, "third", []Release{{Ref: "7", Title: "Film", InfoHash: hash, Seeders: 2}})
	drv["priv"].err = ErrGone
	for range 2 { // the second time by what is kept of the release: the site is not asked
		d, err := w.priv.download(w.admin, "1")
		if err != nil || string(d.Torrent) != filmFile {
			t.Fatalf("the same torrent from another tracker: %+v %v", d, err)
		}
	}
	if drv["priv"].dls != 1 {
		t.Fatalf("a site that said gone is asked once: %d", drv["priv"].dls)
	}
	if x.Count(ctx, "priv") != 0 || x.Count(ctx, "third") != 1 {
		t.Fatal("out of the index, the other tracker's stays")
	}
	items, err := w.priv.Search(w.admin, source.Query{Text: "film"})
	if err != nil || len(items) != 0 {
		t.Fatalf("still in the site's search, not shown: %v %v", items, err)
	}
	// kept over a restart
	if again, err := openIndex(x.db); err != nil || !again.Gone("priv", "1") || again.Gone("priv", "2") {
		t.Fatalf("kept: %v", err)
	}
}

// A failure that says nothing of the release leaves it in the index; its file comes from another tracker all the same.
func TestFailedElsewhere(t *testing.T) {
	w, x, _, drv := goneWorld(t)
	ctx := context.Background()
	hash := torrentHash([]byte(filmFile))
	x.Upsert(ctx, "pub", []Release{{Ref: "1", Title: "Film", InfoHash: hash}})
	x.Upsert(ctx, "third", []Release{{Ref: "7", Title: "Film", InfoHash: hash}})
	drv["pub"].err = errors.New("HTTP 502")
	if d, err := w.pub.download(w.guest, "1"); err != nil || string(d.Torrent) != filmFile {
		t.Fatalf("%+v %v", d, err)
	}
	if x.Gone("pub", "1") || x.Count(ctx, "pub") != 1 {
		t.Fatal("a site down has not lost its releases")
	}
}

// Another torrent behind the same hash in the index (updated in place) is not taken, nor a private tracker's file.
func TestElsewhereNotTaken(t *testing.T) {
	w, x, _, drv := goneWorld(t)
	ctx := context.Background()
	hash := torrentHash([]byte(filmFile))
	x.Upsert(ctx, "pub", []Release{{Ref: "1", Title: "Film", InfoHash: hash}})
	x.Upsert(ctx, "third", []Release{{Ref: "7", Title: "Film", InfoHash: hash}})
	x.Upsert(ctx, "priv", []Release{{Ref: "1", Title: "Film", InfoHash: hash, Seeders: 9}})
	drv["pub"].err, drv["third"].file = ErrGone, []byte(otherFile)
	for name, who := range map[string]context.Context{"admin": w.admin, "no viewer (a signed link)": ctx} {
		d, err := w.pub.download(who, "1")
		if err != nil || d.Torrent != nil || magnetHash(d.Magnet) != hash {
			t.Fatalf("%s: the magnet is left: %+v %v", name, d, err)
		}
	}
	if drv["priv"].dls != 0 {
		t.Fatal("a private tracker was asked for a public one's release")
	}
}

func TestTorrentHash(t *testing.T) {
	if h := torrentHash([]byte(filmFile)); len(h) != 40 || h == torrentHash([]byte(otherFile)) {
		t.Fatal(h)
	}
	for _, bad := range []string{"", "d", "<html>", "d4:infod4:name1:a", "d4:info", "d99999999999999999999:x", "de"} {
		if h := torrentHash([]byte(bad)); h != "" {
			t.Fatalf("%q: %s", bad, h)
		}
	}
}

// What the sites answer for a release they removed; an ordinary failure is none of it.
func TestDriversSayGone(t *testing.T) {
	cp := func(s string) string { o, _ := charmap.Windows1251.NewEncoder().String(s); return o }
	for _, c := range []struct {
		drv    Driver
		status int
		body   string
		gone   bool
	}{
		{kinozal{}, 200, "Торрент файл не найден.", true},
		{kinozal{}, 200, "Превышен лимит", false},
		{bitru{}, 200, `{"error":"torrent file not found or corrupted"}`, true},
		{bitru{}, 200, `{"error":"too many requests"}`, false},
		{megapeer{}, 404, cp("Раздача удалена:"), true},
		{megapeer{}, 404, "not found", false},
		{megapeer{}, 502, "", false},
		{nnmclub{}, 404, "Темы, которую вы запросили, не существует.", true},
		{nnmclub{}, 200, "тема без торрента", false},
		{selezen{}, 404, "<script>var dle_root = '/'</script>", true},
		{selezen{}, 404, "nginx", false},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.WriteHeader(c.status)
			w.Write([]byte(c.body))
		}))
		_, st := testIndex(t)
		tr := userTracker(t, st, c.drv.Info().ID, "public")
		base, _ := url.Parse(srv.URL + "/")
		tr.s.base.Store(base)
		if d, err := c.drv.Download(context.Background(), tr.s, "12"); errors.Is(err, ErrGone) != c.gone {
			t.Errorf("%s %d %q: %+v %v", c.drv.Info().ID, c.status, c.body, d, err)
		}
		srv.Close()
	}
}

// goneMaster: a master that fails its first answer
type goneMaster struct {
	Master
	calls int
	got   []GoneRow
}

func (m *goneMaster) Gone(_ context.Context, rows []GoneRow) (int, error) {
	if m.calls++; m.calls == 1 {
		return 0, errors.New("down")
	}
	m.got = append(m.got, rows...)
	return len(rows), nil
}

func TestGoneToMaster(t *testing.T) {
	mm := &goneMaster{}
	SetMaster(mm)
	defer SetMaster(nil)
	w, _, _, _ := goneWorld(t)
	noteGone("kinozal", "2107584", w.pub.log)
	for range 3 { // failed, sent, nothing left
		sendGone(context.Background())
	}
	if mm.calls != 2 || len(mm.got) != 1 || mm.got[0] != (GoneRow{"kinozal", "2107584"}) {
		t.Fatalf("%d calls, %v", mm.calls, mm.got)
	}
}

// NNM-Club leads a guest from a closed topic to its login page: gone when only the topic is closed, not the whole site.
func TestNNMClosedTopic(t *testing.T) {
	for _, siteClosed := range []bool{false, true} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/forum/viewtopic.php" || siteClosed && r.URL.Path == "/forum/index.php" {
				http.Redirect(w, r, "/forum/login.php?redirect=x", http.StatusFound)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Write([]byte("<title>NNM-Club</title>"))
		}))
		_, st := testIndex(t)
		tr := userTracker(t, st, "noname-club", "public")
		base, _ := url.Parse(srv.URL + "/")
		tr.s.base.Store(base)
		if _, err := (nnmclub{}).Download(context.Background(), tr.s, "12"); errors.Is(err, ErrGone) == siteClosed || err == nil {
			t.Errorf("the site closed %v: %v", siteClosed, err)
		}
		srv.Close()
	}
}
