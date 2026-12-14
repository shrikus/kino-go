package trackers

// Ultradox (ultradox.vip): a DataLife Engine site, public, UTF-8. ultradox.vip answers 307 to a numbered mirror; its
// nginx lets in only visitors that come from a search engine (a Google Referer on every request, redirects too; its
// own address gets 503).
//
// A section (serial-hd/, hd/, rufilm/…, page/<n>/ from 2) lists one row a release page: its newest torrent, with a
// magnet that has no info hash (but its exact size and file name), size, Kinopoisk and IMDb ids. A release page
// (index.php?newsid=<id>) holds its torrents, each with its full magnet. A release here is one torrent: ref
// "<news id>-<exact size>" (as the master's index keeps it). Search finds pages, no torrents: the first few are read.

import (
	"context"
	"errors"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type ultradox struct{}

func init() { registerDriver(func() Driver { return ultradox{} }) }

func (ultradox) Info() Info {
	return Info{ID: "ultradox", Name: "Ultradox", Site: "https://ultradox.vip/", Type: "public", Cats: udCats,
		RefererURL: "https://www.google.com/", Rev: 1}
}

var udCats = []Cat{
	{"serial-hd", 5000, "Сериалы"}, {"hd", 2000, "HDRip / BDRip"}, {"rufilm", 2000, "Наше кино"},
	{"webrips", 2000, "WEB-DL"}, {"camrip", 2000, "CAMRip / TS"}, {"anime", 5070, "Аниме"},
}

// a release page's section in its address -> the list it is in
var udSectionOf = map[string]string{"serial-hd": "serial-hd", "serialhd": "serial-hd", "nerufilm": "hd", "hd": "hd",
	"rufilm": "rufilm", "webrips": "webrips", "camrip": "camrip", "anime": "anime"}

const udSearchPages = 5 // release pages read for a search

var (
	udRowSplit = regexp.MustCompile(`<tr>\s*<td class="torrent-table-date">`)
	udRowDate  = regexp.MustCompile(`^\s*([^<]+?)\s*</td>`)
	udRowHref  = regexp.MustCompile(`(?s)<td class="torrent-table-href">\s*<a[^>]+href="(/([a-z-]+)/(\d+)-[^"#]*\.html)"[^>]*>(.*?)</a`)
	udMagnet   = regexp.MustCompile(`href="(magnet:\?xt=urn:btih:[^"]*)"`)
	udKP       = regexp.MustCompile(`data-clipboard-text="https://www\.kinopoisk\.ru/film/(\d+)`)
	udIMDB     = regexp.MustCompile(`data-clipboard-text="https://www\.imdb\.com/title/(tt\d+)`)
	udTags     = regexp.MustCompile(`<[^>]+>`)
	udXL       = regexp.MustCompile(`[?&]xl=(\d+)`)
	udDN       = regexp.MustCompile(`[?&]dn=([^&]+)`)
	udDate     = regexp.MustCompile(`(\d{2})-(\d{2})-(\d{4}),?\s*(\d{2}):(\d{2})`)
	udWhen     = regexp.MustCompile(`(?i)(сегодня|вчера),?\s*(\d{2}):(\d{2})`)
	udTorrent  = regexp.MustCompile(`<div id="torrent_\d+_info" class="torrent">`)
	udH1       = regexp.MustCompile(`<h1[^>]*>([^<]+)`)
	udCanon    = regexp.MustCompile(`<link rel="canonical" href="([^"]+)"`)
	udSection  = regexp.MustCompile(`^(?:https?://[^/]+)?/([a-z-]+)/`)
	udDownload = regexp.MustCompile(`(?i)\s*скачать торрент.*$`)
	udRes      = regexp.MustCompile(`(?:^|[^0-9A-Za-z])([0-9O]{3,4})[pр](?:[^0-9A-Za-z]|$)`)
	udNews     = regexp.MustCompile(`href="(?:https?://[^/"]+)?/([a-z-]+)/(\d+)-[^"]*\.html"`)
)

// udParseDate: "10-12-2026, 15:12", "Сегодня, 15:12", "Вчера, 09:00"
func udParseDate(s string, now time.Time) time.Time {
	if m := udDate.FindStringSubmatch(s); m != nil {
		return time.Date(atoi(m[3]), time.Month(atoi(m[2])), atoi(m[1]), atoi(m[4]), atoi(m[5]), 0, 0, msk)
	}
	if m := udWhen.FindStringSubmatch(s); m != nil {
		n := now.In(msk)
		day := time.Date(n.Year(), n.Month(), n.Day(), atoi(m[2]), atoi(m[3]), 0, 0, msk)
		if strings.EqualFold(m[1], "вчера") {
			day = day.AddDate(0, 0, -1)
		}
		return day
	}
	return time.Time{}
}

// udRef: "<news id>-<exact size>" ("" without the size)
func udRef(news, magnet string) string {
	if m := udXL.FindStringSubmatch(magnet); m != nil {
		return news + "-" + m[1]
	}
	return ""
}

// udTagged: a title with its torrent's resolution ("…1080p.torrent"; the site writes 1080p as 1O8Op at times),
// unless the title names it
func udTagged(title, magnet string) string {
	m := udDN.FindStringSubmatch(magnet)
	if m == nil {
		return title
	}
	dn, err := url.QueryUnescape(m[1])
	if err != nil {
		dn = m[1]
	}
	r := udRes.FindStringSubmatch(dn)
	if r == nil {
		return title
	}
	res := strings.ReplaceAll(r[1], "O", "0") + "p"
	if strings.Contains(strings.ToLower(title), res) {
		return title
	}
	return title + " [" + res + "]"
}

func udSize(ref string) int64 {
	_, x, _ := strings.Cut(ref, "-")
	n, _ := strconv.ParseInt(x, 10, 64)
	return n
}

// udListRows: the rows of a section's page (one a release page: its newest torrent, no info hash)
func udListRows(s *Session, body []byte, listing string) []Release {
	now := time.Now()
	var out []Release
	for _, row := range udRowSplit.Split(string(body), -1)[1:] {
		h := udRowHref.FindStringSubmatch(row)
		mag := udMagnet.FindStringSubmatch(row)
		if h == nil || mag == nil {
			continue
		}
		magnet := html.UnescapeString(mag[1])
		ref := udRef(h[3], magnet)
		if ref == "" {
			continue
		}
		cat := udSectionOf[h[2]]
		if cat == "" {
			cat = listing
		}
		title := clean(html.UnescapeString(udTags.ReplaceAllString(h[4], " ")))
		r := Release{Title: udTagged(title, magnet), Ref: ref, Details: s.URL(h[1]), Cat: cat, Size: udSize(ref)}
		if d := udRowDate.FindStringSubmatch(row); d != nil {
			r.Date = udParseDate(d[1], now)
		}
		x := map[string]string{}
		if m := udKP.FindStringSubmatch(row); m != nil {
			x["kp"] = m[1]
		}
		if m := udIMDB.FindStringSubmatch(row); m != nil {
			x["imdb"] = m[1]
		}
		if len(x) > 0 {
			r.Extra = x
		}
		out = append(out, r)
	}
	return out
}

// udPageTorrents: a release page's torrents, each with its hash and magnet; the title is the page's own with the
// torrent's resolution
func udPageTorrents(s *Session, body []byte, news string) []Release {
	b := string(body)
	base := ""
	if m := udH1.FindStringSubmatch(b); m != nil {
		base = udDownload.ReplaceAllString(clean(html.UnescapeString(m[1])), "")
	}
	path, cat := "", ""
	if m := udCanon.FindStringSubmatch(b); m != nil {
		path = m[1]
		if sec := udSection.FindStringSubmatch(path); sec != nil {
			cat = udSectionOf[sec[1]]
		}
	}
	var out []Release
	for _, part := range udTorrent.Split(b, -1)[1:] {
		mag := udMagnet.FindStringSubmatch(part)
		if mag == nil {
			continue
		}
		magnet := html.UnescapeString(mag[1])
		h := infoHash(magnet)
		ref := udRef(news, magnet)
		if h == "" || ref == "" {
			continue
		}
		r := Release{Title: udTagged(base, magnet), Ref: ref, Magnet: magnet, InfoHash: h, Cat: cat, Size: udSize(ref)}
		if path != "" {
			r.Details = s.URL(path)
		}
		out = append(out, r)
	}
	return out
}

func (d ultradox) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	if q.Text == "" {
		var out []Release
		for _, l := range []string{"serial-hd", "hd", "rufilm", "webrips"} {
			rels, _, err := d.List(ctx, s, l, "")
			if err != nil {
				return out, err
			}
			out = append(out, rels...)
		}
		return out, nil
	}
	v := url.Values{"do": {"search"}, "subaction": {"search"}, "story": {q.Text}}
	p, err := s.Get(ctx, "index.php", v.Encode())
	if err != nil {
		return nil, err
	}
	var news []string
	seen := map[string]bool{}
	for _, m := range udNews.FindAllStringSubmatch(string(p.Body), -1) {
		if _, ok := udSectionOf[m[1]]; ok && !seen[m[2]] {
			seen[m[2]] = true
			news = append(news, m[2])
		}
	}
	var out []Release
	for i, id := range news {
		if i >= udSearchPages {
			break
		}
		page, err := s.Get(ctx, "index.php", "newsid="+id)
		if err != nil {
			if len(out) > 0 {
				break
			}
			return nil, err
		}
		out = append(out, udPageTorrents(s, page.Body, id)...)
	}
	return out, nil
}

// List walks <section>/page/<n>/ from 2, newest first.
func (ultradox) List(ctx context.Context, s *Session, listing, cursor string) ([]Release, string, error) {
	page := max(atoi(cursor), 1)
	path := listing + "/"
	if page > 1 {
		path = listing + "/page/" + strconv.Itoa(page) + "/"
	}
	p, err := s.Get(ctx, path, "")
	if err != nil {
		return nil, "", err
	}
	rels := udListRows(s, p.Body, listing)
	next := ""
	if len(rels) > 0 && strings.Contains(string(p.Body), "/"+listing+"/page/"+strconv.Itoa(page+1)+"/") {
		next = strconv.Itoa(page + 1)
	}
	return rels, next, nil
}

var errNoTorrent = errors.New("the torrent is no longer on the release page")

// Download: the release page's magnet of the torrent (by its exact size)
func (ultradox) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	news, _, ok := strings.Cut(ref, "-")
	if !ok {
		return nil, errNoTorrent
	}
	p, err := s.Get(ctx, "index.php", "newsid="+url.QueryEscape(news))
	if err != nil {
		return nil, err
	}
	for _, r := range udPageTorrents(s, p.Body, news) {
		if r.Ref == ref {
			return &Download{Magnet: r.Magnet}, nil
		}
	}
	return nil, errNoTorrent
}
