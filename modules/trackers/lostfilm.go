package trackers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/PuerkitoBio/goquery"
)

// LostFilm: TV series only. Search: ajaxik.php finds series -> the series' /seasons page lists season packs
// and episodes -> v_search.php redirects to the release page (retre.org) with one .torrent per quality.
// Ref "<series>-<season>-<episode>-<quality>" (episode 999 = season pack); torrent links carry a hash and
// expire, so Download walks the chain again. Empty query: no results (latest releases are not needed).
// The index walks the series catalog (lostfilm.go's List): one series a step, its season packs.
type lostfilm struct{}

func init() { registerDriver(func() Driver { return lostfilm{} }) }

func (lostfilm) Info() Info {
	return Info{ID: "lostfilm", Name: "LostFilm.tv", Site: "https://www.lostfilm.tv/", Type: "semi-private",
		Cats: []Cat{{"1", 5000, "TV"}}, Parallel: 4, Rev: 2}
}

func (lostfilm) Login(ctx context.Context, s *Session) error {
	s.Get(ctx, "my_logout", "") // a stale session makes the login answer {"error":1}
	p, err := s.PostForm(ctx, "ajaxik.php", url.Values{
		"act": {"users"}, "type": {"login"}, "mail": {s.Account.Username}, "pass": {s.Account.Password}, "rem": {"1"},
	})
	if err != nil {
		return err
	}
	b := string(p.Body)
	switch {
	case strings.Contains(b, `"success":true`):
		return nil
	case strings.Contains(b, `"error":3`):
		return errors.New("wrong e-mail or password")
	case strings.Contains(b, `"error":1`), strings.Contains(b, `"error":2`), strings.Contains(b, `"error":4`):
		return errors.New("the site asks for a captcha")
	}
	return fmt.Errorf("login: %.200s", b)
}

type lfSeries struct {
	Title     string `json:"title"`
	TitleOrig string `json:"title_orig"`
	Link      string `json:"link"`
}

func (l lostfilm) Search(ctx context.Context, s *Session, q Query) ([]Release, error) {
	if q.Text == "" {
		return []Release{}, nil
	}
	series, err := l.findSeries(ctx, s, q.Text)
	if err != nil {
		return nil, err
	}
	// an exact title match wins over spin-offs ("Ходячие мертвецы" vs "Ходячие мертвецы: Город мертвых")
	var exact []lfSeries
	for _, sr := range series {
		if strings.EqualFold(sr.Title, q.Text) || strings.EqualFold(sr.TitleOrig, q.Text) {
			exact = append(exact, sr)
		}
	}
	if len(exact) > 0 {
		series = exact
	}
	if len(series) > 2 {
		series = series[:2]
	}
	var out []Release
	for _, sr := range series {
		rels, err := l.seriesReleases(ctx, s, sr, false)
		if err != nil {
			return nil, err
		}
		out = append(out, rels...)
	}
	return out, nil
}

// findSeries asks the site's search with the full title, then once more without a trailing year.
// (Jackett drops words from the end — that serves Sonarr's episode-title queries and finds wrong series
// for a plain title: "Клан Сопрано" -> "Клан Кеннеди".)
func (lostfilm) findSeries(ctx context.Context, s *Session, text string) ([]lfSeries, error) {
	full := strings.Join(strings.Fields(lfPunct.ReplaceAllString(text, " ")), " ")
	tries := []string{full}
	if noYear := strings.TrimSpace(lfYear.ReplaceAllString(full, "")); noYear != full && noYear != "" {
		tries = append(tries, noYear)
	}
	for _, q := range tries {
		p, err := s.PostForm(ctx, "ajaxik.php", url.Values{"act": {"common"}, "type": {"search"}, "val": {q}})
		if err != nil {
			return nil, err
		}
		var res struct {
			Data json.RawMessage `json:"data"`
		}
		if json.Unmarshal(p.Body, &res) != nil {
			return nil, fmt.Errorf("search: unexpected answer %.100q", p.Body)
		}
		var data struct {
			Series []lfSeries `json:"series"`
		}
		if json.Unmarshal(res.Data, &data) == nil && len(data.Series) > 0 {
			return data.Series, nil
		}
	}
	return nil, nil
}

var (
	lfPunct = regexp.MustCompile(`[^\p{L}\p{N}]+`)
	lfYear  = regexp.MustCompile(`\s(19|20)\d{2}$`)
)

var lfPlay = regexp.MustCompile(`PlayEpisode\('(\d+?)(\d{3})(\d{3})'\)`)

type lfTarget struct {
	series, season, episode int
	details                 string
	date                    time.Time
}

func (t lfTarget) label() string {
	if t.episode == 999 {
		return fmt.Sprintf("S%02d", t.season)
	}
	return fmt.Sprintf("S%02dE%02d", t.season, t.episode)
}

// seriesReleases: season packs where available, otherwise the season's episodes (packsOnly: the packs alone).
func (l lostfilm) seriesReleases(ctx context.Context, s *Session, sr lfSeries, packsOnly bool) ([]Release, error) {
	p, err := s.Get(ctx, strings.TrimLeft(sr.Link, "/")+"/seasons", "")
	if err != nil {
		return nil, err
	}
	if strings.Contains(string(p.Body), `href="/login"`) {
		return nil, ErrLoggedOut
	}
	var targets []lfTarget
	p.Doc.Find("div.serie-block").Each(func(_ int, block *goquery.Selection) {
		rows := block.Find("table.movie-parts-list > tbody > tr")
		btn := block.Find("div.movie-details-block > div.external-btn")
		if btn.Length() > 0 && !btn.HasClass("inactive") {
			if m := lfPlay.FindStringSubmatch(btn.AttrOr("onclick", "")); m != nil {
				targets = append(targets, lfTarget{atoi(m[1]), atoi(m[2]), 999, s.URL(strings.TrimLeft(sr.Link, "/") + "/seasons"),
					lfDate(rows.First().Find("td.delta"))})
				return
			}
		}
		if packsOnly {
			return
		}
		rows.Each(func(_ int, row *goquery.Selection) {
			if row.HasClass("not-available") {
				return
			}
			m := lfPlay.FindStringSubmatch(row.Find("td.zeta > div.external-btn").AttrOr("onclick", ""))
			if m == nil {
				return
			}
			delta := row.Find("td.delta")
			details := s.URL(strings.TrimLeft(sr.Link, "/") + "/seasons")
			if link := regexp.MustCompile(`'([^']+)'`).FindStringSubmatch(delta.AttrOr("onclick", "")); link != nil {
				details = s.URL(strings.TrimLeft(link[1], "/"))
			}
			targets = append(targets, lfTarget{atoi(m[1]), atoi(m[2]), atoi(m[3]), details, lfDate(delta)})
		})
	})
	if len(targets) > 40 {
		targets = targets[:40] // newest first on the page; keep the search bounded
	}
	results := make([][]Release, len(targets))
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	for i, t := range targets {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := l.releasePage(ctx, s, t.series, t.season, t.episode)
			if err != nil {
				errs[i] = err
				return
			}
			for _, it := range items {
				results[i] = append(results[i], Release{
					Title:   fmt.Sprintf("%s / %s - %s - %s (LostFilm)", sr.Title, sr.TitleOrig, t.label(), it.quality),
					Ref:     fmt.Sprintf("%d-%d-%d-%s", t.series, t.season, t.episode, it.key),
					Details: t.details,
					Cat:     "1",
					Size:    it.size,
					Seeders: 1, // the release page has no peer counts; Jackett reports 1 too
					Date:    t.date,
				})
			}
		}()
	}
	wg.Wait()
	var out []Release
	for i := range results {
		if errors.Is(errs[i], ErrLoggedOut) {
			return nil, ErrLoggedOut
		}
		out = append(out, results[i]...)
	}
	return out, nil
}

var lfDateRe = regexp.MustCompile(`(\d{2})\.(\d{2})\.(\d{4})`)

// lfDate: "Ru: 23.05.2017" / "Eng: 22.05.2017" — the Russian date when there are both.
func lfDate(td *goquery.Selection) time.Time {
	m := lfDateRe.FindStringSubmatch(td.Text())
	if m == nil {
		return time.Time{}
	}
	return time.Date(atoi(m[3]), time.Month(atoi(m[2])), atoi(m[1]), 0, 0, 0, 0, msk)
}

type lfItem struct {
	key, quality, link string
	size               int64
}

var lfDesc = regexp.MustCompile(`Видео:\s*(.+?)\.\s*Размер:\s*(.+?)\.\s*Перевод`)

// releasePage follows v_search.php to the release page and lists its .torrent files.
func (lostfilm) releasePage(ctx context.Context, s *Session, series, season, episode int) ([]lfItem, error) {
	p, err := s.Get(ctx, "v_search.php", fmt.Sprintf("c=%d&s=%d&e=%d", series, season, episode))
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(string(p.Body)) == "log in first" {
		return nil, ErrLoggedOut
	}
	// a meta refresh / location.replace page with a hashed link
	content := p.Doc.Find("meta[http-equiv]").AttrOr("content", "")
	target := ""
	if i := strings.Index(strings.ToLower(content), "url="); i >= 0 {
		target = strings.TrimSpace(content[i+4:])
	} else if m := regexp.MustCompile(`location\.replace\("([^"]+)"\)`).FindStringSubmatch(string(p.Body)); m != nil {
		target = m[1]
	}
	if target == "" {
		return nil, fmt.Errorf("v_search: no redirect")
	}
	rp, err := s.Get(ctx, target, "")
	if err != nil {
		return nil, err
	}
	var out []lfItem
	rp.Doc.Find("div.inner-box--item").Each(func(i int, row *goquery.Selection) {
		a := row.Find("div.inner-box--link a").First()
		link := a.AttrOr("href", "")
		if link == "" {
			return
		}
		it := lfItem{link: link, key: strconv.Itoa(i)}
		if m := lfDesc.FindStringSubmatch(clean(row.Find("div.inner-box--desc").Text())); m != nil {
			it.quality, it.size = strings.TrimSpace(m[1]), parseSize(m[2])
		}
		if lbl := clean(row.Find("div.inner-box--label").Text()); lbl != "" {
			it.key = strings.ToLower(strings.ReplaceAll(lbl, " ", ""))
			if it.quality == "" {
				it.quality = lbl
			}
		}
		out = append(out, it)
	})
	return out, nil
}

func (l lostfilm) Download(ctx context.Context, s *Session, ref string) (*Download, error) {
	parts := strings.SplitN(ref, "-", 4)
	if len(parts) != 4 {
		return nil, fmt.Errorf("bad ref %q", ref)
	}
	items, err := l.releasePage(ctx, s, atoi(parts[0]), atoi(parts[1]), atoi(parts[2]))
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if it.key == parts[3] {
			data, _, err := s.Fetch(ctx, it.link)
			if err != nil {
				return nil, err
			}
			return &Download{Torrent: data}, nil
		}
	}
	return nil, fmt.Errorf("quality %q is gone from the release page", parts[3])
}
