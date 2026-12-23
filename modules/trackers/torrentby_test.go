package trackers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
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

func TestSiteRoots(t *testing.T) {
	if _, err := siteRoots("lencr-y.pem"); err != nil {
		t.Fatal(err)
	}
	if _, err := siteRoots("none.pem"); err == nil {
		t.Fatal("a missing file must fail")
	}
}
