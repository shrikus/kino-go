package trackers

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// RuTracker: login, cp1251. Search by forum list (f=1,2,3) sorted by seeders; the topic page gives a magnet
// without passkey (what Jackett does with "use magnet links"), .torrent is the fallback.
type rutracker struct{}

func init() { registerDriver(func() Driver { return rutracker{} }) }

func (rutracker) Info() Info {
	return Info{ID: "rutracker", Name: "RuTracker.org", Site: "https://rutracker.org/", Charset: "windows-1251",
		Type: "semi-private", Cats: rutrackerCats, SiteCats: true}
}

func (rutracker) Login(ctx context.Context, s *Session) error {
	return tpLogin(ctx, s, "forum/login.php", url.Values{
		"login_username": {s.Account.Username},
		"login_password": {s.Account.Password},
		"login":          {"вход"},
	}, rutrackerLoggedIn)
}

func rutrackerLoggedIn(p *Page) bool {
	return strings.Contains(string(p.Body), `id="logged-in-username"`)
}

// tpLogin posts a TorrentPier/phpBB login form and checks the result.
func tpLogin(ctx context.Context, s *Session, path string, form url.Values, ok func(*Page) bool) error {
	p, err := s.PostForm(ctx, path, form)
	if err != nil {
		return err
	}
	if ok(p) {
		return nil
	}
	if p.Doc.Find(`img[src*="captcha"], input[name^="cap_code"]`).Length() > 0 {
		return errors.New("the site asks for a captcha")
	}
	msg := clean(p.Doc.Find("h4.warnColor1, div.msg-main, .mrg_16").First().Text())
	if msg == "" {
		msg = "no logged-in marker after login"
	}
	return errors.New(msg)
}

func (rutracker) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	v := url.Values{}
	if q.Text != "" {
		v.Set("nm", q.Text)
		v.Set("o", "10") // seeders
		v.Set("s", "2")  // desc
	}
	if len(q.Cats) > 0 {
		v.Set("f", strings.Join(q.Cats, ","))
	}
	p, err := s.Get(ctx, "forum/tracker.php", s.Encode(v))
	if err != nil {
		return nil, err
	}
	if !rutrackerLoggedIn(p) {
		return nil, ErrLoggedOut
	}
	var out []Release
	p.Doc.Find("table#tor-tbl > tbody > tr").Each(func(_ int, row *goquery.Selection) {
		if row.Find("td.tor-size a.tr-dl").Length() == 0 { // not yet approved by moderators
			return
		}
		a := row.Find("div.t-title > a.tLink").First()
		topic := queryParam(a.AttrOr("href", ""), "t")
		if topic == "" {
			return
		}
		r := Release{
			Title:    clean(a.Text()),
			Ref:      topic,
			Details:  s.URL("forum/viewtopic.php?t=" + topic),
			Cat:      queryParam(row.Find("div.f-name > a").AttrOr("href", ""), "f"),
			Size:     tsInt(row.Find("td.tor-size")),
			Leechers: atoi(row.Find("td:nth-child(8)").Text()),
			Grabs:    atoi(row.Find("td:nth-child(9)").Text()),
			Date:     tsTime(row.Find("td:nth-child(10)")),
		}
		if seeds := row.Find("td:nth-child(7)"); !strings.Contains(seeds.Text(), "дн") {
			r.Seeders = atoi(seeds.Find("b").Text())
		}
		out = append(out, r)
	})
	return out, nil
}

// tsInt / tsTime read TorrentPier's sortable cell values.
// tsInt: the cell as a number — data-ts_text, data-sort-value in the newer ones (tapochek), or
// the hidden <u> number
func tsInt(sel *goquery.Selection) int64 {
	v, ok := sel.Attr("data-ts_text")
	if !ok {
		v, ok = sel.Attr("data-sort-value")
	}
	if !ok {
		v = sel.Find("u").First().Text()
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(v), 10, 64)
	return n
}

func tsTime(sel *goquery.Selection) time.Time {
	n := tsInt(sel)
	if n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).In(msk)
}

func (rutracker) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	p, err := s.Get(ctx, "forum/viewtopic.php", "t="+url.QueryEscape(ref))
	if err != nil {
		return nil, err
	}
	if m := p.Doc.Find(`a.magnet-link[href^="magnet:"]`).AttrOr("href", ""); m != "" {
		return &Download{Magnet: m}, nil
	}
	if !rutrackerLoggedIn(p) {
		return nil, ErrLoggedOut
	}
	if saysGone(p.Body, "Тема не найдена") || saysGone(p.Body, "Тема находится в мусорке") {
		return nil, ErrGone
	}
	data, _, err := s.Fetch(ctx, "forum/dl.php?t="+url.QueryEscape(ref))
	if err != nil {
		return nil, fmt.Errorf("no magnet on the topic page, .torrent: %w", err)
	}
	return &Download{Torrent: data}, nil
}
