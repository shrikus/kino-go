package trackers

import (
	"context"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Driver is one tracker's parser: search page -> releases, release -> .torrent or magnet.
type Driver interface {
	Info() Info
	Search(ctx context.Context, s *Session, q Query) ([]Release, error)
	Download(ctx context.Context, s *Session, ref string) (*Download, error)
}

// Loginer is implemented by drivers that log in with a username and password.
type Loginer interface {
	Login(ctx context.Context, s *Session) error
}

type Info struct {
	ID      string
	Name    string
	Site    string // default site, overridden by config
	Charset string // "windows-1251" or "" (UTF-8) — for request parameters
	Type    string // public | semi-private | private
	Cats    []Cat
	// SiteCats: the driver filters by tracker categories on the site (Query.Cats); otherwise only locally
	SiteCats bool
	Parallel int  // concurrent requests to the site, default 2
	Rev      int  // parser revision: bump when parsing changes, so cached results of the old parser are not served
	Referer  bool // the site wants its own address as Referer
	// RefererURL: a Referer the site wants on every request, redirects too (Ultradox's gate lets in only visitors
	// from a search engine)
	RefererURL string
	// CA: a PEM file in certs/ trusted for this site besides the system's (Torrent.by serves no intermediate)
	CA   string
	Tags []string // default tags ("adult": kept out of general searches), the config's replace them
	// Freeleech: the site marks releases whose download is not counted ("gold") or half ("silver"): Extra["fl"]
	Freeleech bool
}

// Query as a driver sees it.
type Query struct {
	Text string
	Cats []string // tracker categories to search in (only when Info.SiteCats); empty = all
}

// atOnce: a search's n pages read at once (the session's Parallel holds them to what the site is given), their releases
// in the pages' order; a page that failed is left out, all of them — its error
func atOnce(n int, read func(i int) ([]Release, error)) ([]Release, error) {
	if n <= 0 {
		return nil, nil
	}
	pages, errs := make([][]Release, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { pages[i], errs[i] = read(i) })
	}
	wg.Wait()
	for _, err := range errs {
		if err == nil {
			return slices.Concat(pages...), nil
		}
	}
	return nil, errs[0]
}

// Release is one search result as parsed from the tracker.
type Release struct {
	Title    string    `json:"t"`
	Ref      string    `json:"r"` // what Download takes: topic/torrent id
	Details  string    `json:"d"` // absolute URL of the topic page
	Magnet   string    `json:"m,omitempty"`
	InfoHash string    `json:"h,omitempty"`
	Cat      string    `json:"c,omitempty"` // tracker category id; "" = unknown
	Size     int64     `json:"s"`
	Seeders  int       `json:"se"`
	Leechers int       `json:"le"`
	Grabs    int       `json:"g,omitempty"`
	Date     time.Time `json:"dt"`
	// Extra: metadata some sources give (Bitru: orig, year, imdb, kp, quality, voice) — for matching in stage 2
	Extra map[string]string `json:"x,omitempty"`
}

// setFL: a release's freeleech as its site marks it — "gold" (the download is not counted), "silver" (half), ""
// (counted). Kept in Extra, so the index keeps it and a sync hands it on; set always for such a site, "" too, so a
// release that lost its gold loses it in the index as well.
func setFL(r *Release, kind string) {
	if r.Extra == nil {
		r.Extra = map[string]string{}
	}
	r.Extra["fl"] = kind
}

// Download: a .torrent file or a magnet link.
type Download struct {
	Torrent []byte
	Magnet  string
	Name    string // file name for Content-Disposition
}

var drivers = map[string]func() Driver{}

func registerDriver(f func() Driver) { drivers[f().Info().ID] = f }

// ---- parsing helpers shared by drivers ----

var sizeRe = regexp.MustCompile(`(?i)([\d.,\s\x{a0}]+)\s*([KMGT]?i?B|[КМГТ]?Б|байт|bytes?)`)

// parseSize understands "1.37 GB", "1,37 ГБ", "734 MB", "4.5&nbsp;TB", "123456 bytes".
func parseSize(s string) int64 {
	m := sizeRe.FindStringSubmatch(strings.ReplaceAll(s, " ", " "))
	if m == nil {
		n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64)
		return n
	}
	num := strings.NewReplacer(" ", "", ",", ".").Replace(strings.TrimSpace(m[1]))
	v, err := strconv.ParseFloat(num, 64)
	if err != nil {
		return 0
	}
	unit := strings.ToUpper(m[2])
	mult := 1.0
	switch {
	case strings.HasPrefix(unit, "K"), strings.HasPrefix(unit, "К"):
		mult = 1 << 10
	case strings.HasPrefix(unit, "M"), strings.HasPrefix(unit, "М"):
		mult = 1 << 20
	case strings.HasPrefix(unit, "G"), strings.HasPrefix(unit, "Г"):
		mult = 1 << 30
	case strings.HasPrefix(unit, "T"), strings.HasPrefix(unit, "Т"):
		mult = 1 << 40
	}
	return int64(v * mult)
}

var intRe = regexp.MustCompile(`-?\d+`)

// atoi takes the first integer in s ("  12 ", "Сиды: 5"); 0 when none.
func atoi(s string) int {
	m := intRe.FindString(strings.ReplaceAll(s, " ", ""))
	n, _ := strconv.Atoi(m)
	return n
}

var hashRe = regexp.MustCompile(`(?i)\b([a-f0-9]{40})\b`)

func infoHash(magnet string) string {
	if m := hashRe.FindStringSubmatch(magnet); m != nil {
		return strings.ToUpper(m[1])
	}
	return ""
}

var msk = time.FixedZone("MSK", 3*3600)

var ruMonths = map[string]time.Month{
	"янв": 1, "фев": 2, "мар": 3, "апр": 4, "май": 5, "мая": 5, "июн": 6, "июл": 7, "авг": 8, "сен": 9, "окт": 10, "ноя": 11, "дек": 12,
	"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6, "jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

func ruMonth(s string) time.Month {
	s = strings.ToLower(s)
	if len([]rune(s)) > 3 {
		s = string([]rune(s)[:3])
	}
	return ruMonths[s]
}

func queryParam(href, name string) string {
	if i := strings.IndexByte(href, '?'); i >= 0 {
		href = href[i+1:]
	}
	for _, kv := range strings.Split(href, "&") {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v
		}
	}
	return ""
}

func clean(s string) string { return strings.Join(strings.Fields(s), " ") }
