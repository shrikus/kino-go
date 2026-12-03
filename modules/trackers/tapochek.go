package trackers

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Tapochek: TorrentPier, login form with hidden fields, UTF-8 (the site switched from cp1251).
// The site wants a gate cookie (tapochek_april_2026=1), as in Jackett's definition.
type tapochek struct{}

func init() { registerDriver(func() Driver { return tapochek{} }) }

func (tapochek) Info() Info {
	return Info{ID: "tapochek", Name: "Tapochek", Site: "https://tapochek.net/", Type: "semi-private",
		Cats: tapochekCats, SiteCats: true, Freeleech: true, Rev: 1}
}

func tapochekLoggedIn(p *Page) bool {
	return p.Doc.Find(`a[href="./login.php?logout=1"], a[href*="login.php?logout=1"]`).Length() > 0
}

func (tapochek) gate(s *Session) { s.SetCookie("tapochek_april_2026", "1") }

func (t tapochek) Login(ctx context.Context, s *Session) error {
	t.gate(s)
	return formLogin(ctx, s, "login.php", `form[action$="login.php"]`, map[string]string{
		"login_username": s.Account.Username,
		"login_password": s.Account.Password,
		"autologin":      "1",
		"redirect":       "index.php",
	}, tapochekLoggedIn)
}

// formLogin loads a login page, submits its form with all hidden fields plus the given values.
func formLogin(ctx context.Context, s *Session, path, formSel string, set map[string]string, ok func(*Page) bool) error {
	p, err := s.Get(ctx, path, "")
	if err != nil {
		return err
	}
	if ok(p) {
		return nil
	}
	form := p.Doc.Find(formSel).First()
	if form.Length() == 0 {
		return errors.New("login form not found")
	}
	if form.Find(`img[src*="captcha"], img[src*="confirm"]`).Length() > 0 {
		return errors.New("the site asks for a captcha")
	}
	v := url.Values{}
	form.Find("input[name]").Each(func(_ int, in *goquery.Selection) {
		typ := strings.ToLower(in.AttrOr("type", "text"))
		if (typ == "checkbox" || typ == "radio") && in.AttrOr("checked", "-") == "-" {
			return
		}
		if typ == "submit" && v.Has(in.AttrOr("name", "")) {
			return
		}
		v.Set(in.AttrOr("name", ""), in.AttrOr("value", ""))
	})
	for k, val := range set {
		v.Set(k, val)
	}
	action, err := p.URL.Parse(form.AttrOr("action", path))
	if err != nil {
		return err
	}
	res, err := s.PostForm(ctx, action.String(), v)
	if err != nil {
		return err
	}
	if !ok(res) {
		// some sites answer the POST with a redirect page; check the start page once more
		if again, err := s.Get(ctx, "", ""); err == nil && ok(again) {
			return nil
		}
		msg := clean(res.Doc.Find("h4, .warnColor1, .mrg_16, .error").First().Text())
		if msg == "" {
			msg = "no logged-in marker after login"
		}
		return errors.New(msg)
	}
	return nil
}

func (t tapochek) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	t.gate(s)
	v := url.Values{"tm": {"-1"}, "sns": {"-1"}, "s": {"2"}}
	if q.Text != "" {
		v.Set("nm", q.Text)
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
	p, err := s.Get(ctx, "tracker.php", s.Encode(v))
	if err != nil {
		return nil, err
	}
	if !tapochekLoggedIn(p) {
		return nil, ErrLoggedOut
	}
	var out []Release
	p.Doc.Find(`tr[id^="tor_"]`).Each(func(_ int, row *goquery.Selection) {
		dl := queryParam(row.Find(`a[href*="download.php?id="]`).AttrOr("href", ""), "id")
		a := row.Find("a.genmed, a.seedmed").First()
		topic := queryParam(a.AttrOr("href", ""), "t")
		if dl == "" || topic == "" {
			return
		}
		r := Release{
			Title:    clean(a.Text()),
			Ref:      dl,
			Details:  s.URL("viewtopic.php?t=" + topic),
			Cat:      queryParam(row.Find("a.gen").AttrOr("href", ""), "f"),
			Size:     tsInt(row.Find("td:nth-child(6)")),
			Seeders:  atoi(row.Find("td.seedmed").Text()),
			Leechers: atoi(row.Find("td.leechmed").Text()),
			Grabs:    atoi(row.Find("td:nth-child(9)").Text()),
			Date:     tsTime(row.Find("td:last-child")),
		}
		// a gold or a silver icon in the row (images/tor_gold.gif, tor_silver.gif)
		fl := ""
		switch {
		case row.Find(`img[src*="tor_gold"]`).Length() > 0:
			fl = "gold"
		case row.Find(`img[src*="tor_silver"]`).Length() > 0:
			fl = "silver"
		}
		setFL(&r, fl)
		out = append(out, r)
	})
	return out, nil
}

func (t tapochek) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	t.gate(s)
	data, _, err := s.Fetch(ctx, "download.php?id="+url.QueryEscape(ref))
	if err != nil {
		return nil, err
	}
	if !strings.HasPrefix(string(data), "d") {
		return nil, ErrLoggedOut
	}
	return &Download{Torrent: data}, nil
}
