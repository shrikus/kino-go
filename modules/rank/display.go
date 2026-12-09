package rank

// What a release list shows instead of a tracker's whole title: the names only ("Гангстерленд / MobLand") — the
// year, the season and episodes, quality, HDR, voices and sizes are shown apart (badges, chips), so the title loses
// what it repeats: brackets ("(Энтони Бирн) [2025, США, драма, WEB-DL 2160p]"), voice-over chains and codes
// ("Dub (…) + 6 x MVO", "| D, P, P2, A |"), quality and codec words, an uploader's tail ("| RG Зарубежные сериалы"),
// "2 сезон". Editions (IMAX, a director's cut, Open Matte…) are kept apart too, as badges.

import (
	"regexp"
	"strings"
)

var (
	groups      = regexp.MustCompile(`\([^()]*\)|\[[^\[\]]*\]|\{[^{}]*\}`)
	seasonWords = rx(`(?:\d{1,2}\s*(?:-|–|й|-?й)?\s*сезон\w*|сезон\w*\s*:?\s*\d{1,2}(?:\s*[-–]\s*\d{1,2})?|season\s*\d{1,2}|\bs\d{1,2}(?:e\d{1,3})?\b|серии?\s*:?\s*[\d\s,–-]+(?:из\s*\d+)?)`)
	// where the name ends: the first quality, source or codec word
	qualityTail = rx(`(?:^|\s)(?:web-?dl\w*|web-?rip|bd-?remux|bd-?rip|blu-?ray|uhd|hdtv\w*|hdrip|dvd\w*|remux|2160p|1080[pi]|720p|480p|4k|hevc|h\.?26[45]|x26[45]|avc|av1|xvid|10-?bit|hdr\w*|dolby|sdr|imax|open\s+matte|hybrid)(?:[^\p{L}]|$)`)
	yearOnly    = regexp.MustCompile(`^\s*(?:19|20)\d{2}\s*$`)
	dotted      = regexp.MustCompile(`^[\p{L}\d'&:-]+(?:\.[\p{L}\d'&:-]+){2,}`)
	editions    = []struct {
		re   *regexp.Regexp
		name string
	}{
		{rx(`(?:^|[^\p{L}])imax(?:[^\p{L}]|$)`), "IMAX"},
		{rx(`director'?s\s*cut|режисс[её]рская`), "Режиссёрская"},
		{rx(`final\s*cut|финальн\p{L}*\s+верси`), "Финальная"},
		{rx(`(?:^|[^\p{L}])extended(?:[^\p{L}]|$)|расширенн`), "Расширенная"},
		{rx(`open\s*matte`), "Open Matte"},
		{rx(`(?:^|[^\p{L}])hybrid(?:[^\p{L}]|$)`), "Hybrid"},
		{rx(`remaster|ремастер`), "Remastered"},
		{rx(`(?:^|[^\p{L}])(?:uncut|unrated)(?:[^\p{L}]|$)|без\s+цензуры`), "Без цензуры"},
		{rx(`theatrical|театральн`), "Театральная"},
		{rx(`колориз`), "Колоризация"},
	}
)

// DisplayName: the release's names as its title gives them ("" — none found: show the title as it is)
func DisplayName(t string) string {
	s := t
	if !strings.Contains(s, " ") && dotted.MatchString(s) {
		s = strings.ReplaceAll(s, ".", " ") // Spider.Man.Brand.New.Day.2026.WEB-DL…
	}
	for i := 0; i < 3; i++ {
		s = groups.ReplaceAllString(s, " ") // nested brackets: inner first
	}
	if i := strings.Index(s, "|"); i >= 0 {
		s = s[:i]
	}
	var names []string
	for _, part := range strings.Split(s, "/") {
		part = strings.TrimSpace(part)
		if yearOnly.MatchString(part) {
			break // "Name / Orig / 2025 / ДБ, ПМ / 4K…": after the year come the details
		}
		low := strings.ToLower(part)
		if strings.HasPrefix(low, "сезон") || strings.HasPrefix(low, "серии") || strings.HasPrefix(low, "серия") {
			continue
		}
		if loc := qualityTail.FindStringIndex(part); loc != nil {
			part = part[:loc[0]]
		}
		if loc := firstYear.FindStringIndex(part); loc != nil {
			part = part[:loc[0]] // "Spider Man Brand New Day 2026"
		}
		part = seasonWords.ReplaceAllString(part, " ")
		part = strings.Trim(strings.Join(strings.Fields(part), " "), " .,:;-–—")
		if part == "" || chainPart.MatchString(" "+part+" ") && len([]rune(part)) < 40 && strings.ContainsAny(part, "+") {
			continue
		}
		names = append(names, part)
		if len(names) == 3 {
			break
		}
	}
	return strings.Join(names, " / ")
}

// Editions: the release's edition marks (IMAX, a director's cut…)
func Editions(t string) []string {
	var out []string
	for _, e := range editions {
		if e.re.MatchString(t) {
			out = append(out, e.name)
		}
	}
	return out
}
