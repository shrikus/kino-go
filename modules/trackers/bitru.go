package trackers

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Bitru: official JSON API (bitru.org/api.php), no account. Limit: 5 requests/s per IP or a ban for a day —
// our session runs at most 2 at a time and the walk is a few per minute.
// Some countries' ISPs cut its TLS (DPI): there the server needs a route to it through another country.
//
// The archive is walked by date: before_date=X returns items older than X, as the API docs say (checked
// 2026-11-25); the response's before_date is the oldest item on the page —
// the next cursor. Search matches descriptions too, so results are kept only when the title has the query's words.
type bitru struct{}

func init() { registerDriver(func() Driver { return bitru{} }) }

func (bitru) Info() Info {
	return Info{ID: "bitru", Name: "Bitru", Site: "https://bitru.org/", Type: "public", Cats: bitruCats, SiteCats: true, Rev: 1}
}

var bitruCats = []Cat{{"movie", 2000, "Кино"}, {"serial", 5000, "Сериалы"}, {"video", 5050, "Видео (шоу, концерты, док.)"}}

type bitruResp struct {
	Error  string `json:"error"`
	Result struct {
		AfterDate  json.Number `json:"after_date"`
		BeforeDate json.Number `json:"before_date"`
		Items      []struct {
			Item bitruItem `json:"item"`
		} `json:"items"`
	} `json:"result"`
}

type bitruItem struct {
	Torrent struct {
		ID       string      `json:"id"`
		Size     json.Number `json:"size"`
		Added    int64       `json:"added"`
		Seeders  json.Number `json:"seeders"`
		Leechers json.Number `json:"leechers"`
	} `json:"torrent"`
	Info struct {
		Name string `json:"name"`
		Year string `json:"year"`
	} `json:"info"`
	Template struct {
		Category          string `json:"category"`
		OrigName          string `json:"orig_name"`
		Other             string `json:"other"`
		Translation       string `json:"translation"`
		TranslationAuthor string `json:"translation_author"`
		Video             struct {
			Resolution string `json:"resolution"`
			Quality    string `json:"quality"`
		} `json:"video"`
		Kinopoisk struct {
			Link string `json:"link"`
		} `json:"kinopoisk"`
		IMDB struct {
			Link string `json:"link"`
		} `json:"imdb"`
	} `json:"template"`
}

// api calls api.php?get=torrents with JSON parameters.
func (bitru) api(ctx context.Context, s *Session, params map[string]any) (*bitruResp, error) {
	if _, ok := params["category"]; !ok {
		params["category"] = []string{"movie", "serial", "video"}
	}
	js, _ := json.Marshal(params)
	body, err := s.PostRaw(ctx, "api.php", url.Values{"get": {"torrents"}, "json": {string(js)}})
	if err != nil {
		return nil, err
	}
	var r bitruResp
	dec := json.NewDecoder(strings.NewReader(string(body)))
	dec.UseNumber()
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("api: %w (%.100q)", err, body)
	}
	// nothing found comes as an error: "torrent not found", "no result"
	if r.Error != "" && r.Error != "torrent not found" && r.Error != "no result" {
		return nil, fmt.Errorf("api: %s", r.Error)
	}
	return &r, nil
}

func (b bitru) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	params := map[string]any{"limit": 100}
	if q.Text != "" {
		t := []rune(q.Text)
		if len(t) > 100 {
			t = t[:100]
		}
		params["search"] = string(t)
	}
	if len(q.Cats) > 0 {
		params["category"] = q.Cats
	}
	r, err := b.api(ctx, s, params)
	if err != nil {
		return nil, err
	}
	rels := b.releases(s, r)
	if q.Text == "" {
		return rels, nil
	}
	words := ftsWord.FindAllString(searchText(q.Text), -1)
	var out []Release
	for _, r := range rels {
		title := searchText(r.Title)
		all := true
		for _, w := range words {
			if !strings.Contains(title, w) {
				all = false
				break
			}
		}
		if all {
			out = append(out, r)
		}
	}
	return out, nil
}

var (
	resHeight = regexp.MustCompile(`[xх×](\d{3,4})`)
	imdbID    = regexp.MustCompile(`tt\d+`)
	kpID      = regexp.MustCompile(`/(?:film|series)/(\d+)`)
)

func (bitru) releases(s *Session, r *bitruResp) []Release {
	var out []Release
	for _, it := range r.Result.Items {
		i := it.Item
		if i.Torrent.ID == "" || i.Info.Name == "" {
			continue
		}
		t := i.Template
		// the API's text comes with HTML entities (&quot;): decoded here, so the voice («Кириллица» in quotes) is not
		// split at the entity's semicolon into two voices
		un := html.UnescapeString
		i.Info.Name, t.OrigName, t.Other, t.Translation, t.TranslationAuthor = un(i.Info.Name), un(t.OrigName), un(t.Other), un(t.Translation), un(t.TranslationAuthor)
		// "Плетёный муж / Wicker (2026) WEB-DL 2160p SDR, 8-bit | Любительский (многоголосый): Dragon Money Studio"
		title := i.Info.Name
		if t.OrigName != "" && !strings.EqualFold(t.OrigName, i.Info.Name) {
			title += " / " + t.OrigName
		}
		if i.Info.Year != "" {
			title += " (" + i.Info.Year + ")"
		}
		if t.Video.Quality != "" {
			title += " " + t.Video.Quality
		}
		if m := resHeight.FindStringSubmatch(t.Video.Resolution); m != nil {
			title += " " + m[1] + "p"
		}
		if t.Other != "" {
			title += " " + strings.TrimSpace(strings.Split(t.Other, "|")[0])
		}
		if voice := strings.Trim(t.Translation+": "+t.TranslationAuthor, ": "); voice != "" {
			title += " | " + voice
		}
		size, _ := i.Torrent.Size.Int64()
		seeds, _ := i.Torrent.Seeders.Int64()
		leech, _ := i.Torrent.Leechers.Int64()
		rel := Release{
			Title:    clean(title),
			Ref:      i.Torrent.ID,
			Details:  s.URL("details.php?id=" + i.Torrent.ID),
			Cat:      t.Category,
			Size:     size,
			Seeders:  int(seeds),
			Leechers: int(leech),
			Extra:    map[string]string{},
		}
		if i.Torrent.Added > 0 {
			rel.Date = time.Unix(i.Torrent.Added, 0).In(msk)
		}
		kp := ""
		if m := kpID.FindStringSubmatch(t.Kinopoisk.Link); m != nil {
			kp = m[1]
		}
		for k, v := range map[string]string{
			"orig": t.OrigName, "year": i.Info.Year, "quality": t.Video.Quality, "resolution": t.Video.Resolution,
			"voice": strings.Trim(t.Translation+": "+t.TranslationAuthor, ": "),
			"imdb":  imdbID.FindString(t.IMDB.Link), "kp": kp,
		} {
			if v != "" {
				rel.Extra[k] = v
			}
		}
		out = append(out, rel)
	}
	return out
}

func (bitru) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	if _, err := strconv.Atoi(ref); err != nil {
		return nil, fmt.Errorf("bad ref %q", ref)
	}
	data, _, err := s.Fetch(ctx, "api.php?download="+ref)
	if saysGone(data, "torrent file not found") {
		return nil, ErrGone
	}
	if err != nil {
		return nil, err
	}
	return &Download{Torrent: data}, nil
}
