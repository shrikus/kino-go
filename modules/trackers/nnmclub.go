package trackers

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// NoNaMe Club: public without an account, cp1251, search is a POST. Guests get the magnet from the topic page.
type nnmclub struct{}

func init() { registerDriver(func() Driver { return nnmclub{} }) }

func (nnmclub) Info() Info {
	return Info{ID: "noname-club", Name: "NoNaMe Club", Site: "https://nnmclub.to/", Charset: "windows-1251",
		Type: "public", Cats: nonameclubCats, SiteCats: true}
}

func (nnmclub) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	v := url.Values{
		"tm": {"-1"}, "shf": {"1"}, "sha": {"1"}, "ta": {"-1"}, "sns": {"-1"}, "s": {"2"},
		"nm": {q.Text}, "submit": {"Поиск"},
	}
	if q.Text != "" {
		v.Set("o", "10") // seeders
	} else {
		v.Set("o", "1") // created
	}
	if len(q.Cats) == 0 {
		v.Add("f[]", "-1")
	}
	for _, c := range q.Cats {
		v.Add("f[]", c)
	}
	p, err := s.PostForm(ctx, "forum/tracker.php", v)
	if err != nil {
		return nil, err
	}
	var out []Release
	p.Doc.Find(`table.forumline.tablesorter > tbody > tr`).Each(func(_ int, row *goquery.Selection) {
		a := row.Find(`a[href^="viewtopic.php?t="]`).First()
		topic := queryParam(a.AttrOr("href", ""), "t")
		if topic == "" {
			return
		}
		out = append(out, Release{
			Title:    clean(a.Text()),
			Ref:      topic,
			Details:  s.URL("forum/viewtopic.php?t=" + topic),
			Cat:      queryParam(row.Find(`a[href^="tracker.php?f="]`).AttrOr("href", ""), "f"),
			Size:     tsInt(row.Find("td:nth-child(6)")),
			Seeders:  atoi(row.Find("td.seedmed").Text()),
			Leechers: atoi(row.Find("td.leechmed").Text()),
			Grabs:    atoi(row.Find("td:nth-child(9)").Text()),
			Date:     tsTime(row.Find("td:last-child")),
		})
	})
	if len(out) == 0 && !strings.Contains(string(p.Body), "tracker.php") {
		return nil, fmt.Errorf("unexpected page")
	}
	return out, nil
}

func (nnmclub) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	p, err := s.Get(ctx, "forum/viewtopic.php", "t="+url.QueryEscape(ref))
	if err != nil {
		if p != nil && p.Status == 404 && saysGone(p.Body, "Темы, которую вы запросили, не существует") {
			return nil, ErrGone
		}
		return nil, err
	}
	if m := p.Doc.Find(`a[href^="magnet:"]`).First().AttrOr("href", ""); m != "" {
		return &Download{Magnet: m}, nil
	}
	// the topic closed to guests (taken down, moved to a closed section), while the site itself is open to them: there is
	// no account here to read it with
	if nnmLogin(p) {
		if home, err := s.Get(ctx, "forum/index.php", ""); err == nil && !nnmLogin(home) {
			return nil, ErrGone
		}
	}
	return nil, fmt.Errorf("no magnet on topic %s", ref)
}

// nnmLogin: the site led to its login page instead of the one asked for
func nnmLogin(p *Page) bool { return strings.HasSuffix(p.URL.Path, "/login.php") }
