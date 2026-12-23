package trackers

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func udTestRow(date, sec, news, title string, xl int64, dn string) string {
	return fmt.Sprintf("<tr>\n\t<td class=\"torrent-table-date\">%s</td>\n\t<td class=\"torrent-table-date\">Фильм</td>\n"+
		"\t<td class=\"torrent-table-href\">\n\t\t<a target=\"_blank\" href=\"/%s/%s-film-2026.html\"\n\t\t\t>%s \n"+
		"\t\t\t<span style=\"font-weight: bold;\">(ПМ) [BDRip]</span></a\n\t\t>\n\t</td>\n"+
		"\t<td class=\"torrent-table-magnet\"><a target=\"_blank\" href=\"magnet:?xt=urn:btih:&xl=%d&dn=%s&tr=http%%3A%%2F%%2Fu\"></a></td>"+
		"<td class=\"torrent-table-size\">5.48 Gb</td>"+
		"<td class=\"torrent-table-size\"><span data-clipboard-text=\"https://www.kinopoisk.ru/film/12935331\">x</span></td>"+
		"<td class=\"torrent-table-size\"><span data-clipboard-text=\"https://www.imdb.com/title/tt38807532/\">y</span></td>\n</tr>\n",
		date, sec, news, title, xl, dn)
}

func udTestTorrent(id int, hash string, xl int64, dn string) string {
	return fmt.Sprintf(`<div id="torrent_%d_info" class="torrent"><div class="title"><a href="/index.php?do=download&id=%d">`+
		`<div class="info_d1">%s</div></a></div><div><a href="magnet:?xt=urn:btih:%s&xl=%d&dn=%s&tr=http%%3A%%2F%%2Fu" title="m"></a></div></div>`,
		id, id, dn, hash, xl, dn)
}

func TestUltradox(t *testing.T) {
	list := "<table><tbody>" +
		udTestRow("10-12-2026, 15:12", "nerufilm", "59560", "Бэтмен (2026)", 5887913457, "Batman.2026.Pa.BDRip.1O8Op.mkv.torrent") +
		udTestRow("Сегодня, 11:55", "serial-hd", "59508", "Сериал (1 сезон)", 3764752011, "Show.S01.720p.Ru.Ultradox.torrent") +
		`</tbody></table><div class="pages"><a href="/hd/page/2/">2</a></div>`
	h1, h2 := "8EC4B27159DB530833994A9D7285D37548437401", "BB9F0034B0BA345B68899E9C52943E97ACE8D55D"
	page := `<link rel="canonical" href="/serial-hd/57058-novosti-1-sezon.html"><h1>Новости (1 сезон) скачать торрент</h1>` +
		`<section class="full-story__torrent">` + udTestTorrent(1, h1, 12895440584, "Novosti.S01.WEB-DL.1080p.torrent") +
		udTestTorrent(2, h2, 4410540032, "Novosti.S01.WEB-DL.400p.torrent") + `</section>`
	search := `<a href="/serial-hd/57058-novosti-1-sezon.html">x</a><a href="/serial-hd/57058-novosti-1-sezon.html">x</a>`
	var referers []string
	drv := ultradox{}
	s := testSession(t, drv, func(r *http.Request) []byte {
		referers = append(referers, r.Header.Get("Referer"))
		switch {
		case r.URL.Path == "/go/":
			return nil
		case r.URL.Query().Get("newsid") != "":
			return []byte(page)
		case r.URL.Query().Get("do") == "search":
			return []byte(search)
		}
		return []byte(list)
	})
	s.refererURL = drv.Info().RefererURL

	rels, next, err := drv.List(context.Background(), s, "hd", "")
	if err != nil || next != "2" || len(rels) != 2 {
		t.Fatalf("list: %v next %q %d", err, next, len(rels))
	}
	r := rels[0]
	if r.Ref != "59560-5887913457" || r.Title != "Бэтмен (2026) (ПМ) [BDRip] [1080p]" || r.Cat != "hd" || r.Size != 5887913457 ||
		r.InfoHash != "" || r.Extra["kp"] != "12935331" || r.Extra["imdb"] != "tt38807532" || r.Date.Day() != 10 ||
		!strings.HasSuffix(r.Details, "/nerufilm/59560-film-2026.html") {
		t.Fatalf("row: %+v", r)
	}
	if rels[1].Cat != "serial-hd" || rels[1].Ref != "59508-3764752011" {
		t.Fatalf("row 2: %+v", rels[1])
	}

	found, err := drv.Search(context.Background(), s, Query{Text: "новости"})
	if err != nil || len(found) != 2 {
		t.Fatalf("search: %v %d", err, len(found))
	}
	if found[1].Ref != "57058-4410540032" || found[1].InfoHash != h2 || found[1].Title != "Новости (1 сезон) [400p]" ||
		found[1].Cat != "serial-hd" || !strings.HasPrefix(found[1].Magnet, "magnet:?xt=urn:btih:"+h2) {
		t.Fatalf("search: %+v", found[1])
	}

	d, err := drv.Download(context.Background(), s, "57058-12895440584")
	if err != nil || !strings.Contains(d.Magnet, h1) {
		t.Fatalf("download: %v %+v", err, d)
	}
	if _, err := drv.Download(context.Background(), s, "57058-1"); err == nil {
		t.Fatal("a torrent no longer on the page must fail")
	}
	for _, ref := range referers {
		if ref != "https://www.google.com/" {
			t.Fatalf("referer %q", ref)
		}
	}
}

// a redirect keeps the site's Referer (Go's client would set the page it came from)
func TestRefererOnRedirect(t *testing.T) {
	var got []string
	drv := ultradox{}
	var s *Session
	s = testSession(t, drv, func(r *http.Request) []byte {
		got = append(got, r.URL.Path+" "+r.Header.Get("Referer"))
		return []byte("ok")
	})
	s.refererURL = "https://www.google.com/"
	srv := s.Base().String()
	redirect := &http.Client{Transport: s.client.Transport, CheckRedirect: s.client.CheckRedirect}
	req, _ := http.NewRequest("GET", srv+"start", nil)
	if _, err := redirect.Do(req); err != nil {
		t.Fatal(err)
	}
	req2, _ := http.NewRequest("GET", srv+"next", nil)
	req2.Header.Set("Referer", srv+"start") // as Go's client sets it on a redirect
	if _, err := redirect.Do(req2); err != nil {
		t.Fatal(err)
	}
	for _, g := range got {
		if !strings.HasSuffix(g, " https://www.google.com/") {
			t.Fatalf("got %v", got)
		}
	}
}
