package rank

// Every voice-over a title lists, not only the best one (parseVoice): how many dubs, multi-voice, author's tracks,
// in which language, the original and subtitles — for the release list ("Дубляж ×4 · MVO ×3 · Авторский ·
// Оригинал · Субтитры"). From what uploaders write: RuTracker's chain ("4x Dub (…) + 3x MVO + AVO (…) + Dub Ukr +
// Sub Rus, Eng + Original Eng"), RuTor's codes ("| D, P, P2, A |"), Kinozal's ("ДБ, ПМ, АП"), and plain words
// ("Профессиональный (дублирование)") when there is nothing else. What a title does not say is not known: the real
// tracks come from TorrServer once the release is opened.

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Track is one kind of audio (or subtitles) the title lists: Kind as in Features.Voice (dub | mvo | dvo | avo | vo |
// orig | sub) or "amateur" (an amateur voice-over: RuTor's L, Kinozal's ЛМ/ЛД/ЛО), Lang "" for Russian, else a short
// code (ukr, eng, kaz…), N how many such tracks (at least 1)
type Track struct {
	Kind string `json:"kind"`
	Lang string `json:"lang,omitempty"`
	N    int    `json:"n"`
}

var (
	// RuTracker: "[2x ]Kind[ Lang][ (studios)]" joined by "+"
	chainPart = rx(`(?:^|[^\p{L}\d])(?:(\d{1,2})\s*[xх×]\s*)?(dub|mvo|dvo|avo|vo|sub|original)\b(?:\s*\(([^)]*)\))?(?:\s+(rus|ukr|eng|kaz|bel|ger|fre|spa|ita|jap|jpn|kor|chi))?`)
	langWords = map[string]string{"rus": "", "ukr": "ukr", "eng": "eng", "kaz": "kaz", "bel": "bel", "ger": "ger",
		"fre": "fre", "spa": "spa", "ita": "ita", "jap": "jpn", "jpn": "jpn", "kor": "kor", "chi": "chi"}
	ukrWord = rx(`(?:^|[^\p{L}])(?:укр|ukr|українськ)`)
	// RuTor's codes after the last "|": letter + optional count digit ("P2" is two-voice, not two tracks)
	codeKinds = map[string]string{"D": "dub", "P": "mvo", "L": "amateur", "L2": "amateur", "P3": "mvo", "P2": "dvo", "A": "avo",
		"P1": "vo", "L1": "amateur", "Sub": "sub", "O": "orig"}
	kindOrder = map[string]int{"dub": 0, "mvo": 1, "dvo": 2, "avo": 3, "vo": 4, "amateur": 5, "orig": 6, "sub": 7}
	// Kinozal's codes as kinds here (its ЛМ/ЛД/ЛО are amateur ones)
	kinozalKind = map[string]string{"ДБ": "dub", "ПМ": "mvo", "ЛМ": "amateur", "ПД": "dvo", "ЛД": "amateur", "АП": "avo",
		"ПО": "vo", "ЛО": "amateur", "СТ": "sub"}
	chainKind = map[string]string{"dub": "dub", "mvo": "mvo", "dvo": "dvo", "avo": "avo", "vo": "vo", "sub": "sub", "original": "orig"}
	plusSplit = regexp.MustCompile(`\s\+\s`)
	// Kinozal's codes with their counts: "ДБ, 5 х ПМ, ПД, 10 х АП" (case-sensitive, as kinozalVoice)
	kinozalCounted = regexp.MustCompile(`(?:^|[^\p{L}])(?:(\d{1,2})\s*[xх×]\s*)?(ДБ|ПМ|ЛМ|ПД|ЛД|АП|ПО|ЛО|СТ)(?:[^\p{L}]|$)`)
)

// parseTracks lists the title's audio tracks and subtitles (nil: it says nothing about them)
func parseTracks(t string) []Track {
	counts := map[[2]string]int{}
	add := func(kind, lang string, n int) {
		if kind == "" {
			return
		}
		if n < 1 {
			n = 1
		}
		if kind == "sub" || kind == "orig" {
			n = 1 // "Sub Rus, Eng" is one mark; the original is one track
		}
		counts[[2]string{kind, lang}] += n
	}
	// RuTracker's chain: only parts joined by " + " (a lone "Dub" in a name is not a list)
	if parts := plusSplit.Split(t, -1); len(parts) > 1 || chainPart.MatchString(t) {
		for _, p := range parts {
			m := chainPart.FindStringSubmatch(p)
			if m == nil {
				continue
			}
			n, _ := strconv.Atoi(m[1])
			kind := chainKind[strings.ToLower(m[2])]
			lang := langWords[strings.ToLower(m[4])]
			if kind == "orig" {
				lang = ""
			}
			if kind != "sub" && kind != "orig" && lang == "" && ukrWord.MatchString(m[3]) {
				lang = "ukr"
			}
			add(kind, lang, n)
		}
	}
	if len(counts) == 0 {
		if m := rutorCodes.FindStringSubmatch(codeLookalikes.Replace(t)); m != nil {
			for _, c := range strings.Split(m[1], ",") {
				add(codeKinds[strings.TrimSpace(c)], "", 1)
			}
		}
	}
	if len(counts) == 0 {
		for _, m := range kinozalCounted.FindAllStringSubmatch(t, -1) {
			n, _ := strconv.Atoi(m[1])
			add(kinozalKind[m[2]], "", n)
		}
	}
	if len(counts) == 0 {
		// plain words: the best voice the title names, as one track
		if v := parseVoice(t); v != "" {
			add(v, "", 1)
		}
	}
	if len(counts) == 0 {
		return nil
	}
	out := make([]Track, 0, len(counts))
	for k, n := range counts {
		out = append(out, Track{Kind: k[0], Lang: k[1], N: n})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if (a.Lang == "") != (b.Lang == "") {
			return a.Lang == "" // Russian first
		}
		if kindOrder[a.Kind] != kindOrder[b.Kind] {
			return kindOrder[a.Kind] < kindOrder[b.Kind]
		}
		return a.Lang < b.Lang
	})
	return out
}

// Who voiced it: the studios and authors a title names — RuTracker's "Dub (Red Head Sound) + DVO (Кубик в Кубе)",
// RuTor's names after the codes ("| D, P | MovieDalen, Red Head Sound"), "Профессиональный (дублирование): CPI Films",
// and, wherever they stand, the names of the studios and authors seen most often.
var (
	parenNames = rx(`(?:^|[^\p{L}])(?:\d{1,2}\s*[xх×]\s*)?(?:dub|mvo|dvo|avo|vo)\b(?:\s+(?:rus|ukr))?\s*\(([^)]{2,120})\)`)
	afterCodes = regexp.MustCompile(`\|\s*(?:[DPLAO]\d?|Sub)(?:\s*,\s*(?:[DPLAO]\d?|Sub))*\s*\|\s*([^|]{2,200})`)
	afterKind  = rx(`(?:дублирование|дубляж|многоголосый|двухголосый|одноголосый|авторский)[^):|]{0,30}\)?\s*:\s*([^|\[\]]{2,120})`)
	knownVoice = rx(`(?:^|[^\p{L}])(red\s?head\s?sound|rhs|кубик\s+в\s+кубе|jaskier|lostfilm|hdrezka(?:\s+studio)?|tvshows|newstudio|alexfilm|baibako|amedia|кураж-бамбей|coldfilm|ideafilm|le-production|novafilm|movie\s?dubbing|moviedalen|продубляж|cpi\s+films|sdi\s+media|bravo\s+records|flarrow\s+films|ultradox|gears\s+media|viruseproject|winmedia|dragon\s+money\s+studio|пифагор|невафильм|позитив-мультимедиа|мосфильм-мастер|видеосервис|гоблин|пучков|яроцкий|сербин|гаврилов|володарский|живов|дохалов|визгунов|карповский|есарев|санаев|горчаков|михал[её]в|котов|кашкин)(?:[^\p{L}]|$)`)
	notAName   = rx(`^(?:rus|ukr|eng|kaz|multi|\d+|original|оригинал|sub|subs|субтитры|лицензия|license|itunes|netflix|amazon|hdr\d*|dv|imax)$`)
	// a source or quality word after the codes ("| D, P | Blu-Ray"): not who voiced it
	sourceWord = rx(`^(?:blu-?ray|bd-?rip|bd-?remux|bd|web-?dl|web-?rip|hdtv\w*|hdrip|dvd\w*|remux|uhd|4k|2160p|1080[pi]|720p|hevc|sdr|hdr10\+?)$`)
)

// parseVoices: the names of who voiced the release, as the title writes them (at most 12, no repeats)
func parseVoices(t string) []string {
	var out []string
	seen := map[string]bool{}
	add := func(list string) {
		for _, n := range regexp.MustCompile(`\s*[,;/]\s*|\s+и\s+`).Split(list, -1) {
			n = cleanName(n)
			key := strings.ToLower(n)
			if len([]rune(n)) < 2 || len([]rune(n)) > 40 || seen[key] || notAName.MatchString(n) || sourceWord.MatchString(n) || len(Editions(n)) > 0 || len(out) >= 12 {
				continue
			}
			seen[key] = true
			out = append(out, n)
		}
	}
	for _, m := range parenNames.FindAllStringSubmatch(t, -1) {
		add(m[1])
	}
	if m := afterCodes.FindStringSubmatch(codeLookalikes.Replace(t)); m != nil {
		// the same span of the original title (the look-alike replacement keeps lengths in runes, not in bytes)
		if i := strings.Index(t, strings.TrimSpace(m[1])); i >= 0 {
			add(strings.TrimSpace(m[1]))
		} else if j := afterCodes.FindStringSubmatchIndex(t); j != nil {
			add(t[j[2]:j[3]])
		}
	}
	for _, m := range afterKind.FindAllStringSubmatch(t, -1) {
		add(m[1])
	}
	// the names of studios and authors wherever they stand: the built-in list (voicelist.go), else knownVoice;
	// a known name that is part of one already found ("Яроцкий" in "М. Яроцкий") adds nothing
	known := knownIn(afterYear(t))
	if known == nil {
		for _, m := range knownVoice.FindAllStringSubmatch(t, -1) {
			known = append(known, m[1])
		}
	}
	for _, k := range known {
		part := false
		for _, n := range out {
			if strings.Contains(strings.ToLower(n), strings.ToLower(k)) {
				part = true
			}
		}
		if !part {
			add(k)
		}
	}
	return out
}

// a name's wrapping: «студия "Gramalant"», «от Scarabey», quotes of any kind
var namePrefix = rx(`^(?:студи[яиейю]|от)\s+`)

func cleanName(n string) string {
	n = strings.Trim(strings.TrimSpace(n), ".-–— ")
	n = namePrefix.ReplaceAllString(n, "")
	return strings.TrimSpace(strings.Trim(n, "\"'«»„“”`"))
}

// afterYear: where a title may name voices — from its first year on (before it trackers put the title and the
// director: «Шетланд (Peter Hoar) [2013, …]», «Белорусский вокзал (Андрей Смирнов) [1971]»), plus a leading "[…]";
// a title without a year: all of it
var firstYear = regexp.MustCompile(`(?:^|[^\d])(19[2-9]\d|20[0-4]\d)(?:[^\d]|$)`)

func afterYear(t string) string {
	loc := firstYear.FindStringIndex(t)
	if loc == nil {
		return t
	}
	lead := ""
	if strings.HasPrefix(t, "[") {
		if i := strings.Index(t, "]"); i > 0 && i < loc[0] {
			lead = t[:i+1] + " "
		}
	}
	return lead + t[loc[0]:]
}

// TrackVoice: the short name an audio track's title stands for — a listed studio or author
// ("Jaskier [многоголосый закадровый, 640 kbps]" → "Jaskier"), "Дубляж" for a dub, else "" (the title as it is)
func TrackVoice(title string) string {
	if title == "" {
		return ""
	}
	if k := knownIn(title); len(k) > 0 {
		return cleanName(k[0])
	}
	if l := strings.ToLower(strings.TrimSpace(title)); l == "d" || strings.Contains(l, "dub") || strings.Contains(l, "дубляж") || strings.Contains(l, "дублир") {
		return "Дубляж"
	}
	return ""
}
