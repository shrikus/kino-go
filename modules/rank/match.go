package rank

import (
	"regexp"
	"strings"
)

// Card is what the client knows about the title: TMDB card plus what the viewer wants to watch.
type Card struct {
	Titles  []string `json:"titles"` // title, original title (and alternatives)
	Year    int      `json:"year"`   // release year, or the first air year of a series
	Serial  bool     `json:"serial"`
	Season  int      `json:"season,omitempty"`  // wanted season; 0 = any
	Episode int      `json:"episode,omitempty"` // wanted episode; 0 = any
}

// Match is the verdict of checking a release against a card.
type Match struct {
	OK     bool   `json:"ok"`
	Exact  bool   `json:"exact,omitempty"`  // a release name equals a card title (not just a prefix)
	Reason string `json:"reason,omitempty"` // why the release does not fit
	Pack   string `json:"pack,omitempty"`   // series: season | seasons | episode
}

var sceneTail = regexp.MustCompile(`^(?:(?:19|20)\d{2}|s\d|сезон|season|\d{3,4}p)`)

// Check tells whether a release (its features and its Newznab category kind: "movie" | "tv" | "") is the card.
// Names must match exactly after normalisation (substrings bring in sequels and namesakes);
// scene names ("Dune.Part.Two.2024.2160p…") match by prefix followed by a year, season or resolution.
func (c Card) Check(f Features, kind string) Match {
	m := Match{OK: true}
	if titles := normTitles(c.Titles); len(titles) > 0 {
		name := false
		for _, n := range f.Names {
			for _, t := range titles {
				if n == t {
					name, m.Exact = true, true
				} else if !name && strings.HasPrefix(n, t) && sceneTail.MatchString(n[len(t):]) {
					name = true
				}
			}
		}
		if !name {
			return Match{Reason: "name"}
		}
	}
	if c.Year > 0 && f.Years[0] > 0 {
		if c.Serial {
			// later seasons come out later; a series that ended before the card's start is another one
			if f.Years[1] < c.Year-1 {
				return Match{Reason: "year"}
			}
		} else if c.Year < f.Years[0]-1 || c.Year > f.Years[1]+1 {
			return Match{Reason: "year"}
		}
	}
	if !c.Serial {
		if f.Serial {
			return Match{Reason: "serial release for a movie"}
		}
		return m
	}
	// series
	if !f.Serial {
		if kind == "movie" {
			return Match{Reason: "movie release for a series"}
		}
		m.Pack = "seasons" // no markers: assume the whole series
		return m
	}
	seasons := f.Seasons
	if seasons[0] == 0 {
		seasons = [2]int{1, 1} // episodes without a season are season 1
	}
	if c.Season > 0 && (c.Season < seasons[0] || c.Season > seasons[1]) {
		return Match{Reason: "season"}
	}
	switch {
	case seasons[1] > seasons[0]:
		m.Pack = "seasons" // multi-season packs number episodes their own way: no episode check
		return m
	case f.Episodes[0] == 0 || (f.EpTotal > 0 && f.Episodes[0] == 1 && f.Episodes[1] >= f.EpTotal):
		m.Pack = "season"
	default:
		m.Pack = "episode"
		if f.Episodes[1] > f.Episodes[0] {
			m.Pack = "season" // a partial season (ongoing)
		}
	}
	if c.Episode > 0 && f.Episodes[0] > 0 && (c.Episode < f.Episodes[0] || c.Episode > f.Episodes[1]) {
		return Match{Reason: "episode"}
	}
	return m
}

func normTitles(ts []string) []string {
	var out []string
	for _, t := range ts {
		if n := Normalize(t); n != "" {
			out = append(out, n)
		}
	}
	return out
}

// KindOf tells "movie" or "tv" by Newznab categories ("" when neither).
func KindOf(cats []int) string {
	for _, c := range cats {
		switch c / 1000 {
		case 2:
			return "movie"
		case 5:
			return "tv"
		}
	}
	return ""
}
