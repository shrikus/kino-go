package trackers

// SeleZen (selezen.org): a release group's own DataLife Engine site — films and series, mostly WEB-DLRip/BDRip.
// Searching, the release lists and the magnet links on release pages need no account. A release is a card
// (div.card…overflow-hidden): title, date "27.11.2026 21:11", seeders/leechers/grabs, size "1.53 Gb"; the
// magnet is on the release page (index.php?newsid=<id> leads there). The quality sections (1080p/, 720p/, sd/)
// are what the index walks. Its seeder counts run high.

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

type selezen struct{}

var errNoMagnet = errors.New("no magnet on the release page")

func init() { registerDriver(func() Driver { return selezen{} }) }

func (selezen) Info() Info {
	return Info{ID: "selezen", Name: "SeleZen", Site: "https://open.selezen.org/", Type: "public", Cats: selezenCats, Rev: 1}
}

// virtual categories: the kind (from the title) and the quality (from the card's sections)
var selezenCats = []Cat{
	{"film-hd", 2040, "Фильмы HD"}, {"film-sd", 2030, "Фильмы SD"},
	{"tv-hd", 5040, "Сериалы HD"}, {"tv-sd", 5030, "Сериалы SD"},
}

var (
	selezenCard   = regexp.MustCompile(`<div class="card[^"]*overflow-hidden`)
	selezenTitle  = regexp.MustCompile(`<a href="(https?://[^"]+/(\d+)-[^"]*\.html)"><h4 class="card-title">([^<]+)</h4>`)
	selezenDate   = regexp.MustCompile(`bx-calendar"></span>\s*(\d{2})\.(\d{2})\.(\d{4}) (\d{2}):(\d{2})`)
	selezenSeeds  = regexp.MustCompile(`bx-chevrons-up"></i>\s*([\d ]+)`)
	selezenPeers  = regexp.MustCompile(`bx-chevrons-down"></i>\s*([\d ]+)`)
	selezenGrabs  = regexp.MustCompile(`bx-save"></i>\s*([\d ]+)`)
	selezenSize   = regexp.MustCompile(`bx-download"></span>\s*([^<]+)<`)
	selezenSerial = regexp.MustCompile(`(?i)\[S\d+\]|\[\d+[xх]\d+|TVShows|сезон|\bсери[ия]`)
	selezenFound  = regexp.MustCompile(`найдено (\d+) ответ`)
	selezenMagnet = regexp.MustCompile(`href="(magnet:\?xt=urn:btih:[^"]+)"`)
)

// selezenCards parses the release cards of a list or search page.
func selezenCards(body []byte) []Release {
	var out []Release
	for _, c := range selezenCard.Split(string(body), -1)[1:] {
		t := selezenTitle.FindStringSubmatch(c)
		if t == nil {
			continue
		}
		title := clean(html.UnescapeString(t[3]))
		r := Release{Title: title, Ref: t[2], Details: t[1]}
		if m := selezenDate.FindStringSubmatch(c); m != nil {
			y, mo, d, h, mi := atoi(m[3]), atoi(m[2]), atoi(m[1]), atoi(m[4]), atoi(m[5])
			r.Date = time.Date(y, time.Month(mo), d, h, mi, 0, 0, msk)
		}
		if m := selezenSeeds.FindStringSubmatch(c); m != nil {
			r.Seeders = atoi(m[1])
		}
		if m := selezenPeers.FindStringSubmatch(c); m != nil {
			r.Leechers = atoi(m[1])
		}
		if m := selezenGrabs.FindStringSubmatch(c); m != nil {
			r.Grabs = atoi(m[1])
		}
		if m := selezenSize.FindStringSubmatch(c); m != nil {
			r.Size = parseSize(strings.Replace(m[1], "Gb", "GB", 1))
		}
		kind := "film"
		if selezenSerial.MatchString(title) {
			kind = "tv"
		}
		q := "sd"
		if strings.Contains(c, "/1080p/") || strings.Contains(c, "/720p/") || strings.Contains(title, "1080p") || strings.Contains(title, "720p") {
			q = "hd"
		}
		r.Cat = kind + "-" + q
		out = append(out, r)
	}
	return out
}

func (d selezen) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	if q.Text == "" {
		// no text: the newest, the first page of every quality section
		var out []Release
		for _, l := range []string{"1080p/", "720p/", "sd/"} {
			rels, _, err := d.List(ctx, s, l, "")
			if err != nil {
				return out, err
			}
			out = append(out, rels...)
		}
		return out, nil
	}
	// DataLife Engine's search: 10 results a page; up to three pages, the second and the third at once (the site takes
	// 2–3 s for each)
	get := func(page int) ([]Release, int, error) {
		v := url.Values{"do": {"search"}, "subaction": {"search"}, "story": {q.Text}}
		if page > 1 {
			v.Set("search_start", strconv.Itoa(page))
			v.Set("result_from", strconv.Itoa((page-1)*10+1))
		}
		p, err := s.Get(ctx, "index.php", v.Encode())
		if err != nil {
			return nil, 0, err
		}
		found := 0
		if m := selezenFound.FindSubmatch(p.Body); m != nil {
			found = atoi(string(m[1]))
		}
		return selezenCards(p.Body), found, nil
	}
	out, found, err := get(1)
	if err != nil {
		return nil, err
	}
	rest, _ := atOnce(min((found+9)/10, 3)-1, func(i int) ([]Release, error) {
		rels, _, err := get(i + 2)
		return rels, err
	})
	return append(out, rest...), nil
}

// List walks <section>page/<n>/, newest first; a page with no cards ends the section.
func (selezen) List(ctx context.Context, s *Session, listing, cursor string) ([]Release, string, error) {
	page := max(atoi(cursor), 1)
	path := listing
	if page > 1 {
		path = listing + "page/" + strconv.Itoa(page) + "/"
	}
	p, err := s.Get(ctx, path, "")
	if err != nil {
		return nil, "", err
	}
	rels := selezenCards(p.Body)
	next := ""
	if len(rels) > 0 && strings.Contains(string(p.Body), "/page/"+strconv.Itoa(page+1)+"/") {
		next = strconv.Itoa(page + 1)
	}
	return rels, next, nil
}

// Download: the magnet on the release page
func (selezen) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	p, err := s.Get(ctx, "index.php", "newsid="+url.QueryEscape(ref))
	if err != nil {
		if p != nil && p.Status == 404 && saysGone(p.Body, "dle_") { // the site's own page, not a gate's before it
			return nil, ErrGone
		}
		return nil, err
	}
	m := selezenMagnet.FindSubmatch(p.Body)
	if m == nil {
		return nil, errNoMagnet
	}
	return &Download{Magnet: html.UnescapeString(string(m[1]))}, nil
}
