package trackers

// Torrent.by (torrent.by): public, UTF-8, Belarusian. A section (films/, serials/…) lists 100 releases a page
// (?page=N from 0), each row with its magnet (the exact size in it), the date ("Сегодня", "Вчера", "2026-12-11"),
// size and peers; search (search/?search=) gives the same rows with no section. Every page starts with a short table
// of releases that need seeding (the same on all pages): skipped. The .torrent is d/?id=<id>, no account needed.
// An address it suspects gets a page asking for a code from a picture instead (a 200 with no rows): errCaptcha.
// The code is read by tesseract (captcha_ocr.go) and submitted to /ban_free/ automatically; the page asked for is
// requested again. If OCR fails or the answer is wrong twice, errCaptcha as before.
// The site serves its certificate without the intermediate that signed it: certs/lencr-y.pem is trusted for it.

import (
	"bytes"
	"context"
	"errors"
	"html"
	"log/slog"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type torrentby struct{}

func init() { registerDriver(func() Driver { return torrentby{} }) }

func (torrentby) Info() Info {
	return Info{ID: "torrentby", Name: "Torrent.by", Site: "https://torrent.by/", Type: "public", Cats: tbyCats,
		CA: "lencr-y.pem", Rev: 1}
}

var tbyCats = []Cat{
	{"films", 2000, "Зарубежные фильмы"}, {"movies", 2000, "Наши фильмы"},
	{"serials", 5000, "Зарубежные сериалы"}, {"series", 5000, "Наши сериалы"},
	{"cartoons", 2000, "Мультфильмы"}, {"cartoons", 5000, "Мультфильмы"},
	{"anime", 5070, "Аниме"}, {"tv", 5000, "Телевизор"}, {"humor", 5000, "Юмор"},
	{"sport", 5060, "Спорт"},
}

// the sections whose first pages are the newest (the "today" page names no section: games, music)
var tbyNewest = []string{"films", "movies", "serials", "series", "cartoons", "anime"}

var (
	tbyRow     = regexp.MustCompile(`(?s)<tr class="ttable_col\d">(.*?)</tr>`)
	tbyDate    = regexp.MustCompile(`<td style="white-space:nowrap;text-align:center;">\s*([^<]+?)\s*</td>`)
	tbyMagnet  = regexp.MustCompile(`<a class="magnet" href="(magnet:\?xt=urn:btih:[^"]+)"`)
	tbyTitle   = regexp.MustCompile(`<a name="search_select"[^>]*href="/((\d+)/[^"]*)">([^<]+)</a>`)
	tbySize    = regexp.MustCompile(`<td style="white-space:nowrap;">([\d.,]+\s*[KMGT]?B)</td>`)
	tbySeeds   = regexp.MustCompile(`<font color="green">&uarr;\s*(\d+)`)
	tbyPeers   = regexp.MustCompile(`<font color="red">&darr;\s*(\d+)`)
	tbyXL      = regexp.MustCompile(`[?&]xl=(\d+)`)
	tbyHelp    = regexp.MustCompile(`(?s)<h2><a href="/help/">.*?</table>`)
	tbyCaptcha = regexp.MustCompile(`(?i)подозрительные\s+запросы|проверочный\s+код`)
	tbyDay     = regexp.MustCompile(`^(\d{4})-(\d{2})-(\d{2})$`)
)

// tbyDate: "Сегодня", "Вчера", "2026-12-11" (the site's day: Minsk's, as Moscow's)
func tbyParseDate(s string, now time.Time) time.Time {
	s = strings.ToLower(strings.TrimSpace(s))
	n := now.In(msk)
	today := time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, msk)
	switch s {
	case "сегодня":
		return today
	case "вчера":
		return today.AddDate(0, 0, -1)
	}
	if m := tbyDay.FindStringSubmatch(s); m != nil {
		return time.Date(atoi(m[1]), time.Month(atoi(m[2])), atoi(m[3]), 0, 0, 0, 0, msk)
	}
	return time.Time{}
}

// tbyAsksCode: the page is the one asking for a code (any other has the help table, a search with no results too: the
// words searched for are not taken for it)
func tbyAsksCode(body []byte) bool {
	return !tbyPage(body) && tbyCaptcha.Match(body)
}

// tbyPage: the site's usual page
func tbyPage(body []byte) bool { return bytes.Contains(body, []byte(`href="/help/"`)) }

// AsksCode implements codeAsker: one section's page asked for; neither that page nor the code's (maintenance, a
// provider's stub) is an error
func (torrentby) AsksCode(ctx context.Context, s *Session) (bool, error) {
	p, err := s.Get(ctx, "films/", "")
	if err != nil {
		return false, err
	}
	asks := tbyAsksCode(p.Body)
	if !asks && !tbyPage(p.Body) {
		return false, errors.New("not the site's usual page")
	}
	return asks, nil
}

const tbySolveAttempts = 2

// tbySolveCaptcha fetches the captcha image, reads it with tesseract, and submits the answer. True if the site let
// this address in (the next request will get the real page).
func tbySolveCaptcha(ctx context.Context, s *Session) bool {
	for attempt := range tbySolveAttempts {
		imgBytes, _, err := s.Fetch(ctx, "captcha_no_bd.png")
		if err != nil {
			return false
		}
		code := ocrCaptcha(imgBytes)
		if len(code) != 4 {
			slog.Info("captcha OCR gave unexpected result", "module", "trackers", "tracker", "torrentby",
				"code", code, "attempt", attempt+1)
			continue
		}
		slog.Info("captcha OCR", "module", "trackers", "tracker", "torrentby",
			"code", code, "attempt", attempt+1)
		p, err := s.PostForm(ctx, "ban_free/", url.Values{"captcha": {code}})
		if err != nil {
			return false
		}
		if !tbyAsksCode(p.Body) {
			slog.Info("captcha solved", "module", "trackers", "tracker", "torrentby")
			return true
		}
		slog.Info("captcha answer wrong", "module", "trackers", "tracker", "torrentby",
			"attempt", attempt+1, "of", tbySolveAttempts)
	}
	return false
}

// tbyGet fetches a page with captcha solving: if the page is a captcha, solve it and retry the original request.
func tbyGet(ctx context.Context, s *Session, path, query string) (*Page, error) {
	p, err := s.Get(ctx, path, query)
	if err != nil {
		return nil, err
	}
	if tbyAsksCode(p.Body) {
		if tbySolveCaptcha(ctx, s) {
			p, err = s.Get(ctx, path, query)
			if err != nil {
				return nil, err
			}
		}
	}
	return p, nil
}

// tbyRows: the releases of a list or search page (the table of releases that need seeding left out)
func tbyRows(s *Session, body []byte, cat string) []Release {
	b := tbyHelp.ReplaceAllString(string(body), "")
	now := time.Now()
	var out []Release
	for _, m := range tbyRow.FindAllStringSubmatch(b, -1) {
		row := m[1]
		t := tbyTitle.FindStringSubmatch(row)
		mag := tbyMagnet.FindStringSubmatch(row)
		if t == nil || mag == nil {
			continue
		}
		magnet := html.UnescapeString(mag[1])
		r := Release{Title: clean(html.UnescapeString(t[3])), Ref: t[2], Details: s.URL(t[1]), Magnet: magnet,
			InfoHash: infoHash(magnet), Cat: cat}
		if x := tbyXL.FindStringSubmatch(magnet); x != nil {
			r.Size, _ = strconv.ParseInt(x[1], 10, 64)
		} else if sz := tbySize.FindStringSubmatch(row); sz != nil {
			r.Size = parseSize(sz[1])
		}
		if d := tbyDate.FindStringSubmatch(row); d != nil {
			r.Date = tbyParseDate(d[1], now)
		}
		if x := tbySeeds.FindStringSubmatch(row); x != nil {
			r.Seeders = atoi(x[1])
		}
		if x := tbyPeers.FindStringSubmatch(row); x != nil {
			r.Leechers = atoi(x[1])
		}
		out = append(out, r)
	}
	return out
}

func (d torrentby) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	if q.Text == "" {
		var out []Release
		for _, l := range tbyNewest {
			rels, _, err := d.List(ctx, s, l, "")
			if err != nil {
				return out, err
			}
			out = append(out, rels...)
		}
		return out, nil
	}
	p, err := tbyGet(ctx, s, "search/", "search="+url.QueryEscape(q.Text))
	if err != nil {
		return nil, err
	}
	if tbyAsksCode(p.Body) {
		return nil, errCaptcha
	}
	return tbyRows(s, p.Body, ""), nil
}

// List walks <section>/?page=<n> from 0, newest first; a page with no rows ends the section (the pager may run past
// the last one).
func (torrentby) List(ctx context.Context, s *Session, listing, cursor string) ([]Release, string, error) {
	page := atoi(cursor)
	query := ""
	if page > 0 {
		query = "page=" + strconv.Itoa(page)
	}
	p, err := tbyGet(ctx, s, listing+"/", query)
	if err != nil {
		return nil, "", err
	}
	if tbyAsksCode(p.Body) {
		return nil, "", errCaptcha
	}
	rels := tbyRows(s, p.Body, listing)
	if len(rels) == 0 {
		return nil, "", nil
	}
	return rels, strconv.Itoa(page + 1), nil
}

var errNotTorrent = errors.New("not a .torrent file")

func (torrentby) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	data, _, err := s.Fetch(ctx, "d/?id="+url.QueryEscape(ref))
	if err != nil {
		return nil, err
	}
	if tbyAsksCode(data) {
		// a .torrent download met the captcha: solve it and retry
		if tbySolveCaptcha(ctx, s) {
			data, _, err = s.Fetch(ctx, "d/?id="+url.QueryEscape(ref))
			if err != nil {
				return nil, err
			}
			if tbyAsksCode(data) {
				return nil, errCaptcha
			}
		} else {
			return nil, errCaptcha
		}
	}
	if len(data) == 0 || data[0] != 'd' {
		return nil, errNotTorrent
	}
	return &Download{Torrent: data}, nil
}
