package trackers

import (
	"context"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
)

// Megapeer: open tracker, no account, cp1251; wants its own address as Referer. Search and category pages
// share the markup (tr.table_fon: date, title, size, seeders/leechers); the search stops at 500 results.
// Download: /download/<id> gives the .torrent. A search that finds nothing answers 404 (the search page, no rows).
type megapeer struct{}

func init() { registerDriver(func() Driver { return megapeer{} }) }

func (megapeer) Info() Info {
	return Info{ID: "megapeer", Name: "MegaPeer", Site: "https://megapeer.vip/", Charset: "windows-1251",
		Type: "public", Cats: megapeerCats, Referer: true}
}

var megapeerCats = []Cat{
	{"80", 2000, "Зарубежные фильмы"}, {"79", 2000, "Наши фильмы"},
	{"6", 5000, "Зарубежные сериалы"}, {"5", 5000, "Наши сериалы"},
	{"76", 2000, "Мультипликация"}, {"76", 5000, "Мультипликация"},
	{"57", 5000, "Телепередачи / Шоу / Юмор"}, {"55", 5080, "Документалистика"},
	{"89", 3020, "Концерты / Клипы"}, {"56", 8000, "Обучающее видео"}, {"58", 8000, "Прочее видео"},
	{"21", 5060, "Спорт"}, {"94", 3000, "Музыка"}, {"28", 4050, "Игры"}, {"29", 4000, "Софт"},
	{"41", 4040, "Мобильные устройства"}, {"52", 7000, "Книги / Журналы"}, {"59", 8000, "Разное"},
}

var megapeerID = regexp.MustCompile(`/torrent/(\d+)`)

func (d megapeer) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	if q.Text == "" {
		// the newest (the index's fresh job): browse.php without a query is a 404 there — the first page of
		// each category instead
		listings := q.Cats // the site's own category ids
		if len(listings) == 0 {
			listings = []string{"80", "79", "6", "5"} // films and series
		}
		var out []Release
		for _, listing := range listings {
			rels, _, err := d.List(ctx, s, listing, "0")
			if err != nil {
				return out, err
			}
			out = append(out, rels...)
		}
		return out, nil
	}
	// stype 0 = in the title, sort 3 = seeders, ascdesc 0 = descending
	query := s.Encode(map[string][]string{"search": {q.Text}, "stype": {"0"}, "sort": {"3"}, "ascdesc": {"0"}})
	p, err := s.Get(ctx, "browse.php", query)
	// nothing found is a 404 there — its own search page, the query on it, no rows
	if err != nil && p != nil && p.Status == 404 && s.shows(string(p.Body), q.Text) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return megapeerRows(s, p, ""), nil
}

func megapeerRows(s *Session, p *Page, cat string) []Release {
	var out []Release
	p.Doc.Find("tr.table_fon").Each(func(_ int, row *goquery.Selection) {
		a := row.Find("a.url").First()
		m := megapeerID.FindStringSubmatch(a.AttrOr("href", ""))
		if m == nil {
			return
		}
		out = append(out, Release{
			Title:   clean(a.Text()),
			Ref:     m[1],
			Details: s.URL(strings.TrimLeft(a.AttrOr("href", ""), "/")),
			Cat:     cat,
			// the last right-aligned cell: a release with comments has their count in one before it
			Size:     parseSize(row.Find(`td[align="right"]`).Last().Text()),
			Seeders:  atoi(row.Find(`font[color="#008000"]`).First().Text()),
			Leechers: atoi(row.Find(`font[color="#8b0000"]`).First().Text()),
			Date:     rutorDate(row.Find("td").First().Text()), // "26 Авг 26", the same format as RuTor
		})
	})
	return out
}

// List walks browse.php?cat=<id>&page=<n>; the pager tells whether there is a next page.
func (megapeer) List(ctx context.Context, s *Session, listing, cursor string) ([]Release, string, error) {
	page := atoi(cursor)
	p, err := s.Get(ctx, "browse.php", "cat="+listing+"&page="+strconv.Itoa(page))
	if err != nil {
		return nil, "", err
	}
	rels := megapeerRows(s, p, listing)
	next := ""
	if len(rels) > 0 && strings.Contains(string(p.Body), "page="+strconv.Itoa(page+1)+`"`) {
		next = strconv.Itoa(page + 1)
	}
	return rels, next, nil
}

func (megapeer) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	data, _, err := s.Fetch(ctx, "download/"+ref)
	if err != nil {
		if saysGone(data, "Раздача удалена") {
			return nil, ErrGone
		}
		return nil, err
	}
	return &Download{Torrent: data}, nil
}
