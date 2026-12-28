package trackers

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// Kinozal: login, cp1251, kinozal.me (kinozal.tv is behind a Cloudflare challenge).
// The account has a daily .torrent limit: when the site refuses, the magnet is built from the info hash
// on the details page. Our .torrent cache keeps repeated plays off the limit.
type kinozal struct{}

func init() { registerDriver(func() Driver { return kinozal{} }) }

func (kinozal) Info() Info {
	return Info{ID: "kinozal", Name: "Kinozal", Site: "https://kinozal.me/", Charset: "windows-1251",
		Type: "semi-private", Cats: kinozalCats, Freeleech: true, Rev: 1}
}

func kinozalLoggedIn(p *Page) bool {
	return p.Doc.Find(`a[href*="logout.php?hash4u="]`).Length() > 0
}

func (kinozal) Login(ctx context.Context, s *Session) error {
	p, err := s.PostForm(ctx, "takelogin.php", url.Values{"username": {s.Account.Username}, "password": {s.Account.Password}})
	if err != nil {
		return err
	}
	if kinozalLoggedIn(p) {
		return nil
	}
	if p, err = s.Get(ctx, "my.php", ""); err == nil && kinozalLoggedIn(p) {
		return nil
	}
	msg := "no logged-in marker after login"
	if p != nil {
		if m := clean(p.Doc.Find("div.bx1 div.red").Text()); m != "" {
			msg = m
		}
	}
	return fmt.Errorf("%s", msg)
}

var kinozalKeywords = regexp.MustCompile(`[^\p{L}\p{N}]+`)

func (kinozal) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	v := url.Values{"c": {"0"}, "g": {"0"}, "v": {"0"}, "d": {"0"}, "w": {"0"}, "f": {"0"}}
	if q.Text != "" {
		v.Set("s", strings.TrimSpace(kinozalKeywords.ReplaceAllString(q.Text, " ")))
		v.Set("t", "1") // seeders
	} else {
		v.Set("t", "0") // created
	}
	p, err := s.Get(ctx, "browse.php", s.Encode(v))
	if err != nil {
		return nil, err
	}
	if !kinozalLoggedIn(p) {
		return nil, ErrLoggedOut
	}
	return kinozalRows(s, p), nil
}

func kinozalRows(s *Session, p *Page) []Release {
	now := time.Now().In(msk)
	var out []Release
	p.Doc.Find("tr:has(td.bt)").Each(func(_ int, row *goquery.Selection) {
		a := row.Find(`td.nam a[href*="details.php?"]`).First()
		id := queryParam(a.AttrOr("href", ""), "id")
		if id == "" {
			return
		}
		r := Release{
			Title:    clean(a.Text()),
			Ref:      id,
			Details:  s.URL("details.php?id=" + id),
			Cat:      strings.Trim(intRe.FindString(row.Find("td.bt img").AttrOr("onclick", "")), "-"),
			Size:     parseSize(row.Find("td:nth-child(4)").Text()),
			Seeders:  atoi(row.Find("td:nth-child(5)").Text()),
			Leechers: atoi(row.Find("td:nth-child(6)").Text()),
			Date:     kinozalDate(row.Find("td:nth-child(7)").Text(), now),
		}
		// the title link's class: r1 — gold (free), r2 — silver (half), r0 — counted
		fl := ""
		switch {
		case a.HasClass("r1"):
			fl = "gold"
		case a.HasClass("r2"):
			fl = "silver"
		}
		setFL(&r, fl)
		out = append(out, r)
	})
	return out
}

var kinozalDateRe = regexp.MustCompile(`(?:(\d{1,2})\.(\d{1,2})\.(\d{4})|сегодня|вчера)\s*в\s*(\d{1,2}):(\d{2})`)

// kinozalDate: "25.11.2026 в 12:34", "сегодня в 12:34", "вчера в 01:02".
func kinozalDate(s string, now time.Time) time.Time {
	m := kinozalDateRe.FindStringSubmatch(s)
	if m == nil {
		return time.Time{}
	}
	y, mo, d := now.Date()
	switch {
	case m[3] != "":
		y, mo, d = atoi(m[3]), time.Month(atoi(m[2])), atoi(m[1])
	case strings.Contains(s, "вчера"):
		y, mo, d = now.AddDate(0, 0, -1).Date()
	}
	return time.Date(y, mo, d, atoi(m[4]), atoi(m[5]), 0, 0, msk)
}

func (kinozal) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	data, _, err := s.Fetch(ctx, "download.php?id="+url.QueryEscape(ref))
	if err == nil && strings.HasPrefix(string(data), "d") {
		return &Download{Torrent: data}, nil
	}
	// limit reached or the file is unavailable: magnet from the info hash
	p, perr := s.Get(ctx, "get_srv_details.php", "id="+url.QueryEscape(ref)+"&action=2")
	if perr != nil {
		return nil, perr
	}
	h := infoHash(string(p.Body))
	if h == "" {
		if !kinozalLoggedIn(p) && strings.Contains(string(p.Body), "takelogin") {
			return nil, ErrLoggedOut
		}
		if strings.Contains(string(p.Body), "Торрент файл не найден") {
			return nil, ErrGone
		}
		return nil, fmt.Errorf("no .torrent (%v) and no info hash", err)
	}
	return &Download{Magnet: "magnet:?xt=urn:btih:" + h + "&tr=http%3A%2F%2Fretracker.local%2Fannounce"}, nil
}
