// Package rank turns a release title into features (quality, voice-over, seasons/episodes, names, years),
// checks a release against a TMDB card and scores it for "Watch". Pure functions: the watch module and the
// trackers' Jackett API use them; the rank module only exposes them over HTTP for debugging.
package rank

import (
	"regexp"
	"strconv"
	"strings"
)

// Features of a release, parsed from its title.
type Features struct {
	Names    []string `json:"names,omitempty"` // normalised title candidates (ru / alt / orig)
	Years    [2]int   `json:"years"`           // year, or a from-to range; 0 = unknown
	Res      int      `json:"res"`             // 2160 | 1080 | 720 | 480; 0 = unknown
	HDR      string   `json:"hdr,omitempty"`   // dv | hdr10+ | hdr10; "" = SDR/unknown
	Audio    string   `json:"audio,omitempty"` // atmos | truehd | dtsx | dtshd | dts | ddp | ac3 | aac
	Source   string   `json:"source,omitempty"`
	Codec    string   `json:"codec,omitempty"` // hevc | avc | av1 | xvid | mpeg2
	Voice    string   `json:"voice,omitempty"` // dub | mvo | dvo | avo | vo | sub | orig; "" = unknown
	Stereo   string   `json:"3d,omitempty"`    // 3D: hsbs | sbs | hou | ou | mvc | 3d (format unknown); "" = 2D
	Seasons  [2]int   `json:"seasons"`         // from-to; 0 = no season marker
	Episodes [2]int   `json:"episodes"`        // from-to; 0 = no episode marker
	EpTotal  int      `json:"ep_total,omitempty"`
	Serial   bool     `json:"serial,omitempty"` // any season/episode marker
	Tracks   []Track  `json:"tracks,omitempty"` // every voice-over and subtitles the title lists (tracks.go)
	Voices   []string `json:"voices,omitempty"` // who voiced it: studios and authors the title names (tracks.go)
	Name     string   `json:"name,omitempty"`   // the names alone, for the list ("Гангстерленд / MobLand"; display.go)
	Editions []string `json:"editions,omitempty"`
}

// Sources, best for watching first. "disc" (BDMV/ISO) and "cam" are poor choices for streaming.
const (
	SrcRemux  = "remux"
	SrcWebDL  = "webdl"
	SrcBDRip  = "bdrip"
	SrcWebRip = "webrip"
	SrcHDTV   = "hdtv"
	SrcDisc   = "disc"
	SrcDVD    = "dvd"
	SrcHDRip  = "hdrip"
	SrcCam    = "cam"
)

func rx(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + s) }

var (
	res2160 = rx(`(?:^|[^\p{L}\p{N}])(?:2160[pi]?|4k|4к|uhd|ultra\s?hd)(?:[^\p{L}\p{N}]|$)|3840\s*[xх×]|4096\s*[xх×]`)
	res1080 = rx(`1080[pi]|full\s?hd|1920\s*[xх×]|1440p`)
	res720  = rx(`720p|1280\s*[xх×]`)
	resP    = rx(`(?:^|[^\d])(\d{3,4})p(?:[^\p{L}\p{N}]|$)`)
	resSD   = rx(`(?:^|[^\d])(?:480|576)p?(?:[^\d]|$)|\bsd\b|dvdrip|\bdvd\b`)

	hdrDV     = rx(`dolby\s?vision|(?:^|[^\p{L}])(?:dovi|dv)(?:[^\p{L}]|$)|hdr\s?dv`)
	hdr10Plus = rx(`hdr\s?10\s?\+|hdr\s?10\s?plus`)
	hdr10     = rx(`(?:^|[^\p{L}])hdr(?:10)?(?:[^\p{L}+]|$)`)

	audAtmos  = rx(`atmos`)
	audTrueHD = rx(`true\s?-?hd`)
	audDTSX   = rx(`dts[\s:-]?x(?:[^\p{L}]|$)`)
	audDTSHD  = rx(`dts[\s-]?hd|dts[\s-]?ma(?:[^\p{L}]|$)`)
	audDTS    = rx(`(?:^|[^\p{L}])dts(?:[^\p{L}]|$)`)
	audDDP    = rx(`dd\+|(?:^|[^\p{L}])ddp|[eе]-?ac-?3|dolby\s?digital\s?plus`)
	audAC3    = rx(`(?:^|[^\p{L}])ac-?3|(?:^|[^\p{L}])dd\s?[25]\.[01]|dolby\s?digital`)
	audAAC    = rx(`(?:^|[^\p{L}])aac`)

	srcCam    = rx(`(?:^|[^\p{L}])(?:cam-?rip|cam|telesync|telecine|hd-?ts|hd-?tc|ts-?rip|ts|tc)(?:[^\p{L}]|$)|звук\s+с\s+ts|экранка`)
	srcRemux  = rx(`remux`)
	srcDisc   = rx(`blu-?ray\s?disc|bdmv|(?:^|[^\p{L}])bd(?:25|50|66|100)(?:[^\p{L}\d]|$)|(?:^|[^\p{L}])iso(?:[^\p{L}]|$)|avchd|blu-?ray\s+(?:cee|eur|usa|rus)`)
	srcWebRip = rx(`web-?dl-?rip|web-?rip`)
	srcWebDL  = rx(`web-?dl|(?:^|[^\p{L}])web(?:[^\p{L}-]|$)|webdl`)
	srcBDRip  = rx(`bd-?rip|br-?rip|blu-?ray|bdrip`)
	srcHDTV   = rx(`hdtv|sat-?rip|dvb`)
	srcHDRip  = rx(`hd-?rip`)
	srcDVD    = rx(`dvd-?rip|dvd-?[59]|dvd-?r(?:[^\p{L}]|$)|(?:^|[^\p{L}])dvd(?:[^\p{L}]|$)|vhs-?rip|tv-?rip|sat`)

	codHEVC = rx(`hevc|h\.?265|x\.?265`)
	codAV1  = rx(`(?:^|[^\p{L}])av1(?:[^\p{L}\d]|$)`)
	codAVC  = rx(`(?:^|[^\p{L}])avc|h\.?264|x\.?264`)
	codXviD = rx(`xvid|divx`)
	codMPG2 = rx(`mpeg-?2`)

	threeD    = rx(`(?:^|[^\p{L}\d])3d(?:[^\p{L}]|$)|(?:^|[^\p{L}])3д(?:[^\p{L}]|$)|half[\s-]?(?:sbs|ou)|(?:^|[^\p{L}])(?:h-?sbs|sbs|h-?ou|over-?under|mvc)(?:[^\p{L}]|$)|blu-?ray\s?3d|bd3d`)
	stHalfSBS = rx(`half[\s-]?sbs|(?:^|[^\p{L}])h-?sbs(?:[^\p{L}]|$)`)
	stHalfOU  = rx(`half[\s-]?(?:ou|over-?under|tab)|(?:^|[^\p{L}])h-?ou(?:[^\p{L}]|$)`)
	stSBS     = rx(`(?:^|[^\p{L}])(?:full[\s-]?)?sbs(?:[^\p{L}]|$)|side[\s-]?by[\s-]?side`)
	stOU      = rx(`(?:^|[^\p{L}])(?:full[\s-]?)?(?:ou|tab)(?:[^\p{L}]|$)|over[\s-]?under|top[\s-]?and[\s-]?bottom`)
	stMVC     = rx(`(?:^|[^\p{L}])mvc(?:[^\p{L}]|$)|bd3d|blu-?ray\s?3d|3d\s?blu-?ray`)
)

// Voice-over markers. Rutor/Megapeer put codes after the last "|": D (dub), P (pro multi), P2 (pro two),
// P1 (pro single), L/L1/L2 (amateur), A (author), O (original), Sub.
var (
	vDub = rx(`дубляж|дублирован|дублирование|(?:^|[^\p{L}])(?:dub|duble)(?:[^\p{L}]|$)|movie\s+dubbing`)
	vMVO = rx(`многоголос|(?:^|[^\p{L}])mvo(?:[^\p{L}]|$)|lostfilm|amedia|hdrezka|jaskier|tvshows|newstudio|кубик\s+в\s+кубе|alexfilm|baibako|кураж|novafilm|coldfilm|ideafilm|red\s?head\s?sound|le-production|lafilm|sdi\s?media|paramount|пифагор|невафильм|nevafilm`)
	vDVO = rx(`двухголос|(?:^|[^\p{L}])dvo(?:[^\p{L}]|$)`)
	vAVO = rx(`авторск|(?:^|[^\p{L}])avo(?:[^\p{L}]|$)|гоблин|goblin|пучков|сербин|гаврилов|володарск|михал[её]в|живов|дохалов|визгунов|яроцкий|карповский|есарев|санаев|гранкин|горчаков`)
	vVO  = rx(`одноголос|(?:^|[^\p{L}])vo(?:[^\p{L}]|$)`)
	vSub = rx(`(?:^|[^\p{L}])(?:sub|subs|субтитры)(?:[^\p{L}]|$)`)
	// Kinozal's two-letter codes, case-sensitive ("ПО" is a code, "по" a preposition)
	kinozalVoice = regexp.MustCompile(`(?:^|[^\p{L}])(ДБ|ПМ|ЛМ|ПД|ЛД|АП|ПО|ЛО|СТ)(?:[^\p{L}]|$)`)
	kinozalCode  = map[string]string{"ДБ": "dub", "ПМ": "mvo", "ЛМ": "mvo", "ПД": "dvo", "ЛД": "dvo", "АП": "avo", "ПО": "vo", "ЛО": "vo", "СТ": "sub"}
	vOrig        = rx(`(?:^|[^\p{L}])(?:original|оригинал)(?:[^\p{L}]|$)`)

	rutorCodes = regexp.MustCompile(`\|\s*((?:[DPLAO]\d?|Sub)(?:\s*,\s*(?:[DPLAO]\d?|Sub))*)\s*(?:\||$)`)
	// uploaders type Cyrillic look-alikes in the codes: "| D, Р |"
	codeLookalikes = strings.NewReplacer("Р", "P", "А", "A", "О", "O", "Д", "D", "Л", "L")
)

// Seasons and episodes.
var (
	seSxE      = rx(`(?:^|[^\p{L}])s(\d{1,2})(?:\s*-\s*s?(\d{1,2}))?\s*e(\d{1,4})(?:-e?(\d{1,4}))?`) // "E01-04", never "E05 - 1080p"
	seS        = rx(`(?:^|[^\p{L}])s(\d{1,2})(?:\s*-\s*s?(\d{1,2}))?(?:[^\p{L}\d]|$)`)
	seSeason   = rx(`(?:сезон[ыа]?|season[s]?)\s*:?\s*(\d{1,2})(?:\s*[-–]\s*(\d{1,2}))?`)
	seNSeason  = rx(`(?:^|[^\d])(\d{1,2})(?:\s*[-–]\s*(\d{1,2}))?(?:-?[йя])?\s*(?:сезон|season|st season|nd season|rd season|th season)`)
	seTV       = rx(`(?:тв|tv)-(\d)(?:[^\d]|$)`)
	seEpisodes = rx(`(?:сери[ияй]|эпизод[ыа]?|выпуск[иа]?|episodes?)\s*:?\s*(\d{1,4})(?:\s*[-–]\s*(\d{1,4}))?(?:\s*(?:из|of)\s*(\d{1,4}|[x×?]+))?`)
	seNEp      = rx(`(?:^|[^\d])(\d{1,4})(?:\s*[-–]\s*(\d{1,4}))?\s*(?:сери[ийя]|эпизод|выпуск)(?:[а-я]*)?(?:\s*из\s*(\d{1,4}))?`)
	seOf       = rx(`(?:^|[^\d])(\d{1,4})(?:\s*[-–]\s*(\d{1,4}))?\s*(?:из|of)\s*(\d{1,4})(?:[^\d]|$)`)
	seXxY      = rx(`(?:^|[^\d])(\d{1,2})[xх](\d{1,3})(?:\s*-\s*(\d{1,3}))?(?:[^\d]|$)`)
	seXMin     = rx(`\d[xх]\d{1,3}\s*мин`)
)

var (
	yearRange = regexp.MustCompile(`(?:^|[^\d])((?:19|20)\d{2})(?:\s*[-–]\s*((?:19|20)\d{2}))?(?:[^\d]|$)`)
	// a year in brackets ("[2024, США", "(1999-2007)") or a whole " / 1999-2004 / " segment beats a year in a name ("1917")
	yearBracket = regexp.MustCompile(`[\[(]\s*((?:19|20)\d{2})(?:\s*[-–]\s*((?:19|20)\d{2}))?\s*[,.)\]\s]`)
	yearSegment = regexp.MustCompile(`/\s*((?:19|20)\d{2})(?:\s*[-–]\s*((?:19|20)\d{2}))?\s*(?:/|$)`)
	nameCut     = regexp.MustCompile(`[(\[|]`)
	notName     = regexp.MustCompile(`[^\p{L}\p{N}]+`)
)

// Normalize is how names are compared: lower case, ё -> е, letters and digits only.
func Normalize(s string) string {
	s = strings.NewReplacer("ё", "е", "Ё", "е").Replace(strings.ToLower(s))
	return notName.ReplaceAllString(s, "")
}

// Parse extracts the features of a release title.
func Parse(title string) Features {
	t := strings.NewReplacer(" ", " ", " ", " ").Replace(title)
	f := Features{}

	switch {
	case res2160.MatchString(t):
		f.Res = 2160
	case res1080.MatchString(t):
		f.Res = 1080
	case res720.MatchString(t):
		f.Res = 720
	}
	if f.Res == 0 {
		if m := resP.FindStringSubmatch(t); m != nil {
			f.Res = bucket(atoi(m[1]))
		} else if resSD.MatchString(t) {
			f.Res = 480
		}
	}

	switch {
	case hdrDV.MatchString(t):
		f.HDR = "dv"
	case hdr10Plus.MatchString(t):
		f.HDR = "hdr10+"
	case hdr10.MatchString(t):
		f.HDR = "hdr10"
	}

	for _, a := range []struct {
		re *regexp.Regexp
		v  string
	}{{audAtmos, "atmos"}, {audTrueHD, "truehd"}, {audDTSX, "dtsx"}, {audDTSHD, "dtshd"}, {audDTS, "dts"},
		{audDDP, "ddp"}, {audAC3, "ac3"}, {audAAC, "aac"}} {
		if a.re.MatchString(t) {
			f.Audio = a.v
			break
		}
	}

	for _, s := range []struct {
		re *regexp.Regexp
		v  string
	}{{srcRemux, SrcRemux}, {srcDisc, SrcDisc}, {srcWebRip, SrcWebRip}, {srcWebDL, SrcWebDL}, {srcBDRip, SrcBDRip},
		{srcHDTV, SrcHDTV}, {srcHDRip, SrcHDRip}, {srcDVD, SrcDVD}} {
		if s.re.MatchString(t) {
			f.Source = s.v
			break
		}
	}
	if srcCam.MatchString(t) {
		f.Source = SrcCam
	}

	switch {
	case codHEVC.MatchString(t):
		f.Codec = "hevc"
	case codAV1.MatchString(t):
		f.Codec = "av1"
	case codAVC.MatchString(t):
		f.Codec = "avc"
	case codXviD.MatchString(t):
		f.Codec = "xvid"
	case codMPG2.MatchString(t):
		f.Codec = "mpeg2"
	}
	if threeD.MatchString(t) {
		switch {
		case stHalfSBS.MatchString(t):
			f.Stereo = "hsbs"
		case stHalfOU.MatchString(t):
			f.Stereo = "hou"
		case stMVC.MatchString(t):
			f.Stereo = "mvc"
		case stSBS.MatchString(t):
			f.Stereo = "sbs"
		case stOU.MatchString(t):
			f.Stereo = "ou"
		default:
			f.Stereo = "3d"
		}
	}
	f.Voice = parseVoice(t)
	f.Tracks = parseTracks(t)
	f.Voices = parseVoices(t)
	f.Name = DisplayName(t)
	f.Editions = Editions(t)
	parseSeasons(t, &f)
	f.Names, f.Years = parseNames(t)
	return f
}

// bucket maps a frame height to a resolution class: 1608p (3840x1608 scope) is 4K, 800p (1920x800) is Full HD.
func bucket(h int) int {
	switch {
	case h >= 1500:
		return 2160
	case h >= 780:
		return 1080
	case h >= 650:
		return 720
	case h > 0:
		return 480
	}
	return 0
}

var voiceRank = map[string]int{"dub": 7, "mvo": 6, "dvo": 5, "avo": 4, "vo": 3, "sub": 2, "orig": 1}

func better(a, b string) string {
	if voiceRank[b] > voiceRank[a] {
		return b
	}
	return a
}

func parseVoice(t string) string {
	v := ""
	if m := rutorCodes.FindStringSubmatch(codeLookalikes.Replace(t)); m != nil {
		for _, c := range strings.Split(m[1], ",") {
			switch c = strings.TrimSpace(c); {
			case c == "D":
				v = better(v, "dub")
			case c == "P" || c == "L" || c == "L2" || c == "P3":
				v = better(v, "mvo")
			case c == "P2":
				v = better(v, "dvo")
			case c == "A":
				v = better(v, "avo")
			case c == "P1" || c == "L1":
				v = better(v, "vo")
			case c == "Sub":
				v = better(v, "sub")
			case c == "O":
				v = better(v, "orig")
			}
		}
	}
	for _, m := range kinozalVoice.FindAllStringSubmatch(t, -1) {
		v = better(v, kinozalCode[m[1]])
	}
	for _, x := range []struct {
		re *regexp.Regexp
		v  string
	}{{vDub, "dub"}, {vMVO, "mvo"}, {vDVO, "dvo"}, {vAVO, "avo"}, {vVO, "vo"}, {vSub, "sub"}, {vOrig, "orig"}} {
		if voiceRank[x.v] > voiceRank[v] && x.re.MatchString(t) {
			v = x.v
		}
	}
	return v
}

func parseSeasons(t string, f *Features) {
	set := func(dst *[2]int, a, b string) {
		if dst[0] != 0 {
			return
		}
		from, to := atoi(a), atoi(b)
		if from == 0 {
			return
		}
		if to < from {
			to = from
		}
		dst[0], dst[1] = from, to
	}
	if m := seSxE.FindStringSubmatch(t); m != nil {
		set(&f.Seasons, m[1], m[2])
		set(&f.Episodes, m[3], m[4])
	}
	// "1 сезон: 1-13 серии" (Kinozal) — the number before "сезон" first, or "сезон: 1-13" takes the episodes
	for _, re := range []*regexp.Regexp{seNSeason, seSeason, seS} {
		if m := re.FindStringSubmatch(t); m != nil {
			set(&f.Seasons, m[1], m[2])
		}
	}
	if m := seTV.FindStringSubmatch(t); m != nil {
		set(&f.Seasons, m[1], "")
	}
	for _, re := range []*regexp.Regexp{seEpisodes, seNEp, seOf} {
		if m := re.FindStringSubmatch(t); m != nil && f.Episodes[0] == 0 {
			set(&f.Episodes, m[1], m[2])
			if len(m) > 3 && f.EpTotal == 0 {
				f.EpTotal = atoi(m[3])
			}
		}
	}
	if f.Episodes[0] == 0 && !seXMin.MatchString(t) {
		if m := seXxY.FindStringSubmatch(t); m != nil {
			set(&f.Seasons, m[1], "")
			set(&f.Episodes, m[2], m[3])
		}
	}
	f.Serial = f.Seasons[0] > 0 || f.Episodes[0] > 0
}

// parseNames: the title's " / "-separated segments, each cut at "(", "[" or "|" (and also at " - "), are the
// name candidates — "Клан Сопрано / Семья Сопрано / The Sopranos / Сезон: 1 [1999, ...]". Junk candidates
// (quality, voice) are harmless: matching needs equality with a card title.
func parseNames(t string) ([]string, [2]int) {
	var names []string
	seen := map[string]bool{}
	add := func(s string) {
		n := Normalize(s)
		if len([]rune(n)) < 1 || seen[n] {
			return
		}
		seen[n] = true
		names = append(names, n)
	}
	for i, seg := range strings.Split(t, " / ") {
		if i > 5 {
			break
		}
		if loc := nameCut.FindStringIndex(seg); loc != nil {
			seg = seg[:loc[0]]
		}
		add(seg)
		if j := strings.Index(seg, " - "); j > 0 {
			add(seg[:j])
		}
		// "Дюна: Часть вторая 2024" / "The Sopranos S01" — also without a trailing year or season
		add(strings.TrimSpace(yearRange.ReplaceAllString(seg, " ")))
		if loc := seS.FindStringIndex(seg); loc != nil && loc[0] > 0 {
			add(seg[:loc[0]])
		}
	}
	var years [2]int
	for _, re := range []*regexp.Regexp{yearBracket, yearSegment, yearRange} {
		if m := re.FindStringSubmatch(t); m != nil {
			years[0] = atoi(m[1])
			years[1] = years[0]
			if m[2] != "" {
				years[1] = atoi(m[2])
			}
			break
		}
	}
	return names, years
}

func atoi(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}
