package trackers

import (
	"context"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Pornolab: a RuTracker clone (TorrentPier), login, cp1251. Tag it "adult" in the config.
// Empty query = latest releases (the Pornolab screen and the previews filler use that).
type pornolab struct{}

func init() { registerDriver(func() Driver { return pornolab{} }) }

func (pornolab) Info() Info {
	return Info{ID: "pornolab", Name: "PornoLab", Site: "https://pornolab.cc/", Charset: "windows-1251",
		Type: "semi-private", Cats: pornolabCats, SiteCats: true, Tags: []string{"adult"}}
}

func pornolabLoggedIn(p *Page) bool {
	b := string(p.Body)
	return strings.Contains(b, `id="logged-in-username"`) || p.Doc.Find(`a[onclick*="logout"]`).Length() > 0
}

func (pornolab) Login(ctx context.Context, s *Session) error {
	return tpLogin(ctx, s, "forum/login.php", url.Values{
		"login_username": {s.Account.Username},
		"login_password": {s.Account.Password},
		"login":          {"Вход"},
	}, pornolabLoggedIn)
}

func (pornolab) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	v := url.Values{}
	if q.Text != "" {
		v.Set("nm", q.Text)
	}
	v.Set("o", "1") // registration date
	v.Set("s", "2") // desc
	for _, c := range q.Cats {
		v.Add("f[]", c)
	}
	p, err := s.Get(ctx, "forum/tracker.php", s.Encode(v))
	if err != nil {
		return nil, err
	}
	if !pornolabLoggedIn(p) {
		return nil, ErrLoggedOut
	}
	var out []Release
	p.Doc.Find("table#tor-tbl > tbody > tr").Each(func(_ int, row *goquery.Selection) {
		if row.Find("a.tr-dl").Length() == 0 {
			return
		}
		a := row.Find("a.tLink").First()
		topic := queryParam(a.AttrOr("href", ""), "t")
		if topic == "" {
			return
		}
		out = append(out, Release{
			Title:    clean(a.Text()),
			Ref:      topic,
			Details:  s.URL("forum/viewtopic.php?t=" + topic),
			Cat:      queryParam(row.Find("a.f").AttrOr("href", ""), "f"),
			Size:     tsInt(row.Find("td:nth-child(6)")),
			Seeders:  atoi(row.Find("td.seedmed > b").Text()),
			Leechers: atoi(row.Find("td.leechmed > b").Text()),
			Grabs:    atoi(row.Find("td:nth-child(9)").Text()),
			Date:     tsTime(row.Find("td:nth-child(11)")),
		})
	})
	return out, nil
}

func (pornolab) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	data, _, err := s.Fetch(ctx, "forum/dl.php?t="+url.QueryEscape(ref))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(string(data), "d") {
		return nil, ErrLoggedOut
	}
	return &Download{Torrent: data}, nil
}
