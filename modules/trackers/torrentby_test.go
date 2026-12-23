package trackers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"kino-go/core"
	"kino-go/core/source"
)

func tbyTestRow(n int, date, id, hash string, xl int64, title string, seeds int) string {
	return fmt.Sprintf(`<tr class="ttable_col%d"><td style="white-space:nowrap;text-align:center;">%s</td>`+
		`<td style="white-space:nowrap;"><a class="dwnld" rel="nofollow" href="/d/?id=%s"></a> `+
		`<a class="magnet" href="magnet:?xt=urn:btih:%s&dn=Film&xl=%d&tr=udp://torrent.by:2710"></a></td>`+
		`<td style="width:100%%;"><a name="search_select" style="float:left;" href="/%s/Film-2026">%s</a></td>`+
		`<td style="white-space:nowrap;"></td><td style="white-space:nowrap;">7.40 GB</td>`+
		`<td style="white-space:nowrap"><font color="green">&uarr; %d</font> <font color="red">&darr; 6</font></td></tr>`,
		n, date, id, hash, xl, id, title, seeds)
}

func TestTorrentByRows(t *testing.T) {
	help := `<center><h2><a href="/help/">Раздачи требующие поддержки</a></h2></center><table class="ttable_headinner">` +
		tbyTestRow(1, "Сегодня", "1", strings.Repeat("a", 40), 10, "Help", 0) + `</table>`
	page := help + `<table class="ttable_headinner">` +
		tbyTestRow(1, "2026-12-11", "225574", "45A699A3517224ED14E33238BEF3BB931EDFEC2F", 2541347506, "Фильм / Film (2026) WEB-DL 720p", 3) +
		tbyTestRow(2, "Вчера", "225575", strings.Repeat("b", 40), 5, "Second &amp; more", 0) + `</table>`
	drv := torrentby{}
	s := testSession(t, drv, func(r *http.Request) []byte {
		if r.URL.Path == "/d/" {
			return []byte("d8:announce3:urle")
		}
		return []byte(page)
	})
	rels, next, err := drv.List(context.Background(), s, "films", "")
	if err != nil || next != "1" || len(rels) != 2 {
		t.Fatalf("list: %v next %q %d", err, next, len(rels))
	}
	r := rels[0]
	if r.Ref != "225574" || r.Title != "Фильм / Film (2026) WEB-DL 720p" || r.Size != 2541347506 || r.Seeders != 3 ||
		r.Leechers != 6 || r.Cat != "films" || r.InfoHash != "45A699A3517224ED14E33238BEF3BB931EDFEC2F" ||
		!strings.HasSuffix(r.Details, "/225574/Film-2026") || r.Date.Day() != 11 {
		t.Fatalf("row: %+v", r)
	}
	if rels[1].Title != "Second & more" {
		t.Fatalf("title: %q", rels[1].Title)
	}
	now := time.Date(2026, 12, 14, 1, 0, 0, 0, msk)
	if tbyParseDate("Сегодня", now).Day() != 14 || tbyParseDate("Вчера", now).Day() != 13 || !tbyParseDate("x", now).IsZero() {
		t.Fatal("dates")
	}
	d, err := drv.Download(context.Background(), s, "225574")
	if err != nil || len(d.Torrent) == 0 {
		t.Fatalf("download: %v", err)
	}
}

func TestTorrentByCaptcha(t *testing.T) {
	page := `<p>С вашего IP адреса поступают подозрительные запросы.</p>Введите проверочный код:`
	drv, bg := torrentby{}, context.Background()
	s := testSession(t, drv, func(*http.Request) []byte { return []byte(page) })
	if _, _, err := drv.List(bg, s, "films", ""); !errors.Is(err, errCaptcha) {
		t.Fatalf("list: %v", err)
	}
	for _, q := range []string{"", "Дюна"} {
		if _, err := drv.Search(bg, s, Query{Text: q}); !errors.Is(err, errCaptcha) {
			t.Fatalf("search %q: %v", q, err)
		}
	}
	if _, err := drv.Download(bg, s, "1"); !errors.Is(err, errCaptcha) {
		t.Fatalf("download: %v", err)
	}
	// nothing found, the words searched for on the page: no captcha
	page = `<h2><a href="/help/">Раздачи требующие поддержки</a></h2><table></table>Введите проверочный код`
	if rels, err := drv.Search(bg, s, Query{Text: "Введите проверочный код"}); err != nil || len(rels) != 0 {
		t.Fatalf("empty: %v %d", err, len(rels))
	}
}

func TestCaptchaRests(t *testing.T) {
	w := newWorld(t)
	drv := &captchaDrv{fakeDrv: w.drv}
	w.pub.drv = drv
	for _, q := range []string{"one", "two"} { // the second is not asked of the site
		if _, _, err := w.pub.query(w.anna, q, nil); !errors.Is(err, errCaptcha) {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := w.pub.download(w.anna, "7"); !errors.Is(err, errCaptcha) || w.drv.dls != 0 {
		t.Fatalf("download: %v, asked %d", err, w.drv.dls)
	}
	if drv.asked.Load() != 1 {
		t.Fatalf("asked %d times", drv.asked.Load())
	}
	st := w.pub.Status()
	if d := time.Until(st.RestUntil); d < 23*time.Hour || d > 24*time.Hour || !st.Healthy {
		t.Fatalf("status: %+v", st)
	}
	// kept over a restart; an admin setting the address lifts it
	saved, ok := w.pub.health.take()
	var h health
	h.restore(saved)
	if !ok || !h.resting() {
		t.Fatal("the rest is lost at a restart")
	}
	h.reset()
	if h.resting() {
		t.Fatal("a reset lifts the rest")
	}
}

type captchaDrv struct {
	*fakeDrv
	asked atomic.Int32
}

func (d *captchaDrv) Search(context.Context, *Session, Query) ([]Release, error) {
	d.asked.Add(1)
	return nil, errCaptcha
}

// a site that may ask for a code: a card's two titles are not asked at once, and the second not at all once the first
// met the code's page
func TestCodeSiteTurns(t *testing.T) {
	defer func(d time.Duration) { codeGap = d }(codeGap)
	codeGap = 60 * time.Millisecond
	w := newWorld(t)
	bg := context.Background()
	if err := w.pub.turn(bg); err != nil || !w.pub.turnAt.IsZero() {
		t.Fatal("another site is not held back", err)
	}
	drv := &captchaDrv{fakeDrv: w.drv}
	w.pub.drv = askingDrv{drv}
	start := time.Now()
	for range 3 {
		if err := w.pub.turn(bg); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 2*codeGap {
		t.Fatalf("three requests in %s", d)
	}
	var wg sync.WaitGroup
	for _, q := range []string{"дюна", "dune"} {
		wg.Add(1)
		go func() { defer wg.Done(); w.pub.query(w.anna, q, nil) }()
	}
	wg.Wait()
	if n := drv.asked.Load(); n != 1 {
		t.Fatalf("asked %d times", n)
	}
}

type countsMaster struct{ Master }

func (countsMaster) Search(context.Context, string, string, int) (json.RawMessage, error) {
	return json.RawMessage(`[]`), nil
}
func (countsMaster) Counts(context.Context) (map[string]int, error) {
	return map[string]int{"pub": 9}, nil
}

// a site that may ask for a code, its releases in the master: the index answers, no live search behind it
func TestCodeSiteIndexOnly(t *testing.T) {
	w := newWorld(t)
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "i.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if w.pub.index, err = openIndex(db); err != nil {
		t.Fatal(err)
	}
	w.pub.indexOn = true
	drv := &captchaDrv{fakeDrv: w.drv}
	w.pub.drv = askingDrv{drv}
	SetMaster(countsMaster{})
	reset := func(n map[string]int, at time.Time) {
		masterCounts.Lock()
		masterCounts.n, masterCounts.at = n, at
		masterCounts.Unlock()
	}
	reset(map[string]int{"pub": 9}, time.Now())
	defer func() { SetMaster(nil); reset(nil, time.Time{}) }()
	ask := func(live bool) {
		t.Helper()
		if _, err := w.pub.Search(w.anna, source.Query{Text: "дюна", IndexFirst: !live}); err != nil && !errors.Is(err, errCaptcha) {
			t.Fatal(err)
		}
		time.Sleep(50 * time.Millisecond)
	}
	ask(false)
	ask(true)              // a card's second request, everything live
	reset(nil, time.Now()) // just started: the counts not known yet
	ask(true)
	if n := drv.asked.Load(); n != 0 {
		t.Fatalf("asked the site %d times", n)
	}
	reset(map[string]int{}, time.Now()) // the master has none of it: searched live, as any site
	ask(true)
	if drv.asked.Load() != 1 {
		t.Fatal("not searched live")
	}
}

type askingDrv struct{ *captchaDrv }

func (askingDrv) AsksCode(context.Context, *Session) (bool, error) { return true, nil }

// the code typed by an admin in the server's browser: "done" ends the rest only once the site lets the server in
func TestCaptchaTyped(t *testing.T) {
	w := newWorld(t)
	page := `Введите проверочный код:`
	w.pub.drv = torrentby{}
	w.pub.own.s = testSession(t, torrentby{}, func(*http.Request) []byte { return []byte(page) })
	w.pub.s = w.pub.own.s
	w.pub.health.restFor(captchaRest)
	add := func(token string) {
		remotes.Lock()
		remotes.m[token] = &remote{fx: &firefox{stop: func() {}}, tracker: "pub", site: w.pub.s.Base}
		remotes.Unlock()
	}
	add("tok")
	defer closeRemote("tok")
	done := func(ctx context.Context) int {
		return serve(w.m.handleRemoteDone, "POST /{tracker}/browser/done", ctx, "POST", "/pub/browser/done", `{"token":"tok","force":true}`).Code
	}
	owner := context.Background() // nobody asks: the server's own side
	if c := done(w.anna); c != 403 {
		t.Fatalf("a viewer: %d", c)
	}
	if c := done(owner); c != 400 || !w.pub.health.resting() {
		t.Fatalf("still asked: %d, resting %v", c, w.pub.health.resting())
	}
	page = `<a href="/help/"></a>`
	if c := done(owner); c != 200 || w.pub.health.resting() {
		t.Fatalf("let in: %d, resting %v", c, w.pub.health.resting())
	}
}

func TestSiteRoots(t *testing.T) {
	if _, err := siteRoots("lencr-y.pem"); err != nil {
		t.Fatal(err)
	}
	if _, err := siteRoots("none.pem"); err == nil {
		t.Fatal("a missing file must fail")
	}
}
