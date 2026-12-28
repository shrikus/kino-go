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

// RuTor: public, UTF-8. Search lists magnets directly. Search results have no category column: they pass
// any (non-adult) category filter unless the index knows their category from the category listings.
type rutor struct{}

func init() { registerDriver(func() Driver { return rutor{} }) }

func (rutor) Info() Info {
	return Info{ID: "rutor", Name: "RuTor", Site: "https://rutor.info/", Type: "public", Cats: rutorCats, Rev: 1}
}

// RuTor's categories (the site's own numbering); search results carry none — the index knows them from listings.
var rutorCats = []Cat{
	{"1", 2000, "Зарубежные фильмы"}, {"5", 2000, "Наши фильмы"}, {"17", 2000, "Иностранные релизы"},
	{"4", 5000, "Зарубежные сериалы"}, {"16", 5000, "Наши сериалы"}, {"6", 5000, "Телевизор"}, {"15", 5000, "Юмор"},
	{"7", 2000, "Мультипликация"}, {"7", 5000, "Мультипликация"}, {"10", 5070, "Аниме"},
	{"12", 5080, "Научно-популярное"}, {"13", 5060, "Спорт и Здоровье"},
	{"2", 3000, "Музыка"}, {"8", 4050, "Игры"}, {"9", 4000, "Софт"}, {"11", 7000, "Книги"},
	{"14", 8000, "Хозяйство и Быт"}, {"3", 8000, "Другое"},
}

var rutorIDRe = regexp.MustCompile(`/torrent/(\d+)`)

func (rutor) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	path := "/"
	if q.Text != "" {
		// /search/<page>/<category>/<method>/<sort>/<query>; method 100 = words in the title, sort 2 = seeders desc
		path = "search/0/0/100/2/" + url.PathEscape(q.Text)
	}
	p, err := s.Get(ctx, path, "")
	if err != nil {
		return nil, err
	}
	out := rutorRows(s, p, "")
	if len(out) == 0 && p.Doc.Find(`a[href^="/torrent/"]`).Length() == 0 && !strings.Contains(string(p.Body), "rutor") {
		return nil, errors.New("unexpected page")
	}
	return out, nil
}

func rutorRows(s *Session, p *Page, cat string) []Release {
	var out []Release
	p.Doc.Find(`tr:has(a[href^="magnet:?xt="])`).Each(func(_ int, row *goquery.Selection) {
		a := row.Find(`a[href^="/torrent/"]`).First()
		m := rutorIDRe.FindStringSubmatch(a.AttrOr("href", ""))
		if m == nil {
			return
		}
		magnet := row.Find(`a[href^="magnet:?xt="]`).AttrOr("href", "")
		r := Release{
			Title:    clean(a.Text()),
			Ref:      m[1],
			Details:  s.URL(a.AttrOr("href", "")),
			Magnet:   magnet,
			InfoHash: infoHash(magnet),
			Seeders:  atoi(row.Find("span.green").Text()),
			Leechers: atoi(row.Find("span.red").Text()),
			Date:     rutorDate(row.Find("td").First().Text()),
			Cat:      cat,
		}
		row.Find("td").Each(func(i int, td *goquery.Selection) {
			if i >= 2 && r.Size == 0 && rutorSizeRe.MatchString(td.Text()) {
				r.Size = parseSize(td.Text())
			}
		})
		out = append(out, r)
	})
	return out
}

var rutorSizeRe = regexp.MustCompile(`^\s*[\d.]+\x{a0}(TB|GB|MB|kB|B)\s*$`)

// rutorDate parses "25 Ноя 26".
func rutorDate(s string) time.Time {
	f := strings.Fields(strings.ReplaceAll(s, " ", " "))
	if len(f) != 3 {
		return time.Time{}
	}
	mon := ruMonth(f[1])
	if mon == 0 {
		return time.Time{}
	}
	return time.Date(2000+atoi(f[2]), mon, atoi(f[0]), 0, 0, 0, 0, msk)
}

func (rutor) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	data, _, err := s.Fetch(ctx, "https://d.rutor.info/download/"+ref)
	if saysGone(data, "Раздача не существует") {
		return nil, ErrGone
	}
	if err != nil {
		return nil, err
	}
	return &Download{Torrent: data}, nil
}
