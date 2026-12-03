package trackers

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// TeamHD: its login form wants Google's «Я не робот», so a login and a password log in through a real browser on the
// server (FlareSolverr's Chromium, browser.go), which keeps the session and its own User-Agent; else a browser's cookie
// bound to that browser's User-Agent (both set in Settings or the config).
type teamhd struct{}

func init() { registerDriver(func() Driver { return teamhd{} }) }

func (teamhd) Info() Info {
	return Info{ID: "teamhd", Name: "TeamHD", Site: "https://teamhd.org/", Type: "private", Cats: teamhdCats, Freeleech: true, Rev: 1}
}

// Login: through the server's browser — it ticks Google's box, the site lets it in, its cookies and User-Agent stay
func (teamhd) Login(ctx context.Context, s *Session) error {
	cookies, ua, err := browserLogin(ctx, browserForm{URL: s.URL("login.php"), User: `input[name="username"]`,
		Pass: `input[name="password"]`, LoggedIn: `a[href*="logout.php"]`}, s.Account.Username, s.Account.Password)
	if err != nil {
		return err
	}
	s.useBrowser(ctx, ua, cookies)
	return nil
}

func teamhdLoggedIn(p *Page) bool {
	return p.Doc.Find(`a[href*="logout.php"]`).Length() > 0
}

var (
	teamhdYear = regexp.MustCompile(` +(?:19|20)\d{2} *$`)
	teamhdCat  = regexp.MustCompile(`/browse/cat(\d+)`)
	teamhdID   = regexp.MustCompile(`/details/id(\d+)`)
)

func (teamhd) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	query := "incldead=1"
	if q.Text != "" {
		// the site matches words joined by % (as Jackett does); a trailing year breaks the search
		words := strings.Fields(teamhdYear.ReplaceAllString(q.Text, ""))
		for i, w := range words {
			words[i] = url.QueryEscape(w)
		}
		query += "&search=" + strings.Join(words, "%25")
	}
	p, err := s.Get(ctx, "browse", query)
	if err != nil {
		return nil, err
	}
	if !teamhdLoggedIn(p) {
		return nil, ErrLoggedOut
	}
	return teamhdRows(p, s), nil
}

// teamhdRows: the releases of a browse page (a search's, a section's)
func teamhdRows(p *Page, s *Session) []Release {
	// a freeleech for the whole site (paid for with the users' bonuses): every release gold while it lasts
	global := strings.Contains(string(p.Body), "Включен фрилич до")
	var out []Release
	p.Doc.Find("table.browse > tbody > tr").Each(func(_ int, row *goquery.Selection) {
		dl := queryParam(row.Find(`a[href^="download.php?id="]`).AttrOr("href", ""), "id")
		a := row.Find(`a[href^="/details/id"]`).First()
		m := teamhdID.FindStringSubmatch(a.AttrOr("href", ""))
		if dl == "" || m == nil {
			return
		}
		peers := strings.Split(row.Find("td:nth-child(4)").Text(), "|")
		r := Release{
			Title:   clean(a.Text()),
			Ref:     dl,
			Details: s.URL("details/id" + m[1]),
			Seeders: atoi(peers[0]),
			Date:    teamhdDate(row.Find("td > div > small").First().Text()),
		}
		if len(peers) > 1 {
			r.Leechers = atoi(peers[1])
		}
		if c := teamhdCat.FindStringSubmatch(row.Find(`a[href*="/browse/cat"]`).AttrOr("href", "")); c != nil {
			r.Cat = c[1]
		}
		sizeTd := row.Find("td:nth-child(5)")
		r.Grabs = atoi(sizeTd.Find("strong").Text())
		r.Size = parseSize(strings.Replace(sizeTd.Text(), sizeTd.Find("strong").Text(), "", 1))
		setFL(&r, teamhdFL(a, global))
		out = append(out, r)
	})
	return out
}

// teamhdFL: a release's freeleech by its link's colour and title ("Золотая раздача" #f2b101 — free, "Серебряная"
// #828b8b — half; "Бронзовая" #cd7f32 takes only a quarter off: not marked)
func teamhdFL(a *goquery.Selection, global bool) string {
	style, title := a.AttrOr("style", ""), a.AttrOr("title", "")
	switch {
	case global || strings.Contains(style, "#f2b101") || strings.Contains(title, "Золотая раздача"):
		return "gold"
	case strings.Contains(style, "#828b8b") || strings.Contains(title, "Серебряная раздача"):
		return "silver"
	}
	return ""
}

// teamhdDate: "01-08-2022 22:03".
func teamhdDate(s string) time.Time {
	t, err := time.ParseInLocation("02-01-2006 15:04", strings.TrimSpace(s), msk)
	if err != nil {
		return time.Time{}
	}
	return t
}

func (teamhd) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	// without a name parameter the site answers with an error page
	data, _, err := s.Fetch(ctx, "download.php?id="+url.QueryEscape(ref)+"&name="+url.QueryEscape(ref)+".torrent")
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(string(data), "d") {
		return nil, errors.New("not a torrent file (cookie expired?)")
	}
	return &Download{Torrent: data}, nil
}
