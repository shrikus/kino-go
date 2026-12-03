package rank

import (
	"slices"
	"testing"
)

// Real titles from our trackers (2026-11-25) and a few traps.
var (
	tDuneRemux  = "Дюна: Часть вторая / Dune: Part Two (Дени Вильнёв / Denis Villeneuve) [2024, США, Канада, боевик, приключения, драма, UHD BDRemux 2160p, HDR10, Dolby Vision] 4x Dub (Bravo Records Georgia, RHS, Jaskier, HDrezka) + 3x MVO + AVO (Юрий Сербин) + VO + Dub Ukr + Sub Rus, Ukr, Eng, Multi 4 + Original Eng"
	tDuneWebRip = "Дюна: Часть вторая / Dune: Part Two (Дени Вильнёв / Denis Villeneuve) [2024, США, Канада, фантастика, боевик, драма, приключения, WEB-DLRip-AVC] Dub (Movie Dubbing) + MVO (LostFilm) + Sub (Rus, Eng) + Original (Eng)"
	tSopRT      = "Клан Сопрано / Семья Сопрано / The Sopranos / Сезон: 1 / Серии: 1-13 из 13 (Дэвид Чейз) [1999, США, криминал, драма, BDRip-AVC] AVO (Дмитрий «Goblin» Пучков) + Original + Sub (Rus, Eng)"
	tSopKZ      = "Клан Сопрано (1-6 сезоны: 1-86 серии из 86) / The Sopranos / 1999-2004 / АП (Пучков) / WEB-DL (1080p)"
	tSopKZ1     = "Клан Сопрано (1 сезон: 1-13 серии из 13) / The Sopranos / 1999 / ДБ, 3 x ПМ, АП (Карповский, Сербин, Пучков), СТ / HEVC / BDRip (1080p)"
	tSopRutor   = "Клан Сопрано / The Sopranos [S01-06] (1999-2006) BDRip | Пучков"
	tSopRutorS1 = "Сопрано / Клан Сопрано / The Sopranos [S01] (1999) BDRip-HEVC 1080p от RIPS CLUB | D, P, A"
	tSopNNM     = "Клан Сопрано / The Sopranos (1999-2007) BDRip [H.265/1080p] [10-bit] (S1-6E1-86 of 86) Дмитрий «Goblin» Пучков"
	tSopTeamHD  = "Сопрано / Семья Сопрано / Клан Сопрано / The Sopranos [Season 6] (2006) BDRip 1080p"
	tPenguinLF  = "Пингвин / The Penguin - S01 - 1080p WEB-DLRip (LostFilm)"
	tWickerBR   = "Плетёный муж / Wicker (2026) WEB-DL 2160p SDR, 8-bit | Любительский (многоголосый): Dragon Money Studio"
	tDune21BR   = "Дюна / Dune: Part One (2021) WEB-DL 2160p Dolby Vision TV, Profile 5, 10-bit | Профессиональный (дублирование): Пифагор"
	tDune84     = "Дюна / Dune (Дэвид Линч / David Lynch) [1984, США, фантастика, BDRip 1080p] MVO + AVO (Гаврилов)"
	t1917       = "1917 (2019) BDRip 1080p | Лицензия"
	tCam        = "Аватар: Пламя и пепел (2025) CAMRip | Звук с TS"
	t3D         = "Тест / Test (2020) BDRip 1080p Half-SBS 3D | D"
	tKZDune     = "Дюна (2021) / Dune / 2021 / ДБ, ПМ / UHD BDRemux (2160p) / HDR10, Dolby Vision, Atmos"
	tChem       = "Уроки химии 3 сезон (1- из 4) (2026) WEBRip 576p Aleksan55"
	tScene      = "Dune.Part.Two.2024.2160p.WEB-DL.DDP5.1.Atmos.DV.HDR.H.265-FLUX"
	tEpisode    = "Пингвин / The Penguin - S01E05 - 1080p WEB-DLRip (LostFilm)"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		title string
		check func(f Features) bool
	}{
		{tDuneRemux, func(f Features) bool {
			return f.Res == 2160 && f.HDR == "dv" && f.Source == SrcRemux && f.Voice == "dub" && f.Years == [2]int{2024, 2024} &&
				!f.Serial && slices.Contains(f.Names, "дюначастьвторая") && slices.Contains(f.Names, "duneparttwo")
		}},
		{tDuneWebRip, func(f Features) bool {
			return f.Res == 0 && f.Source == SrcWebRip && f.Codec == "avc" && f.Voice == "dub"
		}},
		{tSopRT, func(f Features) bool {
			return f.Seasons == [2]int{1, 1} && f.Episodes == [2]int{1, 13} && f.EpTotal == 13 && f.Voice == "avo" &&
				f.Years[0] == 1999 && slices.Contains(f.Names, "thesopranos") && f.Serial
		}},
		{tSopKZ, func(f Features) bool {
			return f.Seasons == [2]int{1, 6} && f.Episodes == [2]int{1, 86} && f.EpTotal == 86 && f.Years == [2]int{1999, 2004} &&
				f.Voice == "avo" && f.Res == 1080 && f.Source == SrcWebDL && slices.Contains(f.Names, "клансопрано")
		}},
		{tSopKZ1, func(f Features) bool {
			return f.Seasons == [2]int{1, 1} && f.Episodes == [2]int{1, 13} && f.Voice == "dub" && f.Codec == "hevc"
		}},
		{tSopRutor, func(f Features) bool {
			return f.Seasons == [2]int{1, 6} && f.Years == [2]int{1999, 2006} && f.Source == SrcBDRip && f.Voice == "avo"
		}},
		{tSopRutorS1, func(f Features) bool {
			return f.Seasons == [2]int{1, 1} && f.Res == 1080 && f.Codec == "hevc" && f.Voice == "dub"
		}},
		{tSopNNM, func(f Features) bool {
			return f.Seasons == [2]int{1, 6} && f.Episodes == [2]int{1, 86} && f.Res == 1080 && f.Codec == "hevc" && f.Voice == "avo"
		}},
		{tSopTeamHD, func(f Features) bool { return f.Seasons == [2]int{6, 6} && f.Years[0] == 2006 }},
		{tPenguinLF, func(f Features) bool {
			return f.Seasons == [2]int{1, 1} && f.Res == 1080 && f.Source == SrcWebRip && f.Voice == "mvo" &&
				slices.Contains(f.Names, "пингвин") && slices.Contains(f.Names, "thepenguin")
		}},
		{tWickerBR, func(f Features) bool { return f.Res == 2160 && f.HDR == "" && f.Source == SrcWebDL && f.Voice == "mvo" }},
		{tDune21BR, func(f Features) bool { return f.Res == 2160 && f.HDR == "dv" && f.Voice == "dub" }},
		{t1917, func(f Features) bool { return f.Years[0] == 2019 && slices.Contains(f.Names, "1917") }},
		{tCam, func(f Features) bool { return f.Source == SrcCam }},
		{t3D, func(f Features) bool { return f.Stereo == "hsbs" && f.Voice == "dub" }},
		{"Аватар / Avatar (2009) BDRemux 1080p 3D MVC | D", func(f Features) bool { return f.Stereo == "mvc" }},
		{"Гравитация / Gravity (2013) BDRip 1080p 3D Over-Under", func(f Features) bool { return f.Stereo == "ou" }},
		{"Тихоокеанский рубеж 3D (2013) BDRip 1080p", func(f Features) bool { return f.Stereo == "3d" }},
		{tDuneRemux, func(f Features) bool { return f.Stereo == "" }},
		{tKZDune, func(f Features) bool {
			return f.Res == 2160 && f.HDR == "dv" && f.Audio == "atmos" && f.Source == SrcRemux && f.Voice == "dub" && f.Years[0] == 2021
		}},
		{tChem, func(f Features) bool { return f.Seasons == [2]int{3, 3} && f.Res == 480 }},
		{tScene, func(f Features) bool {
			return f.Res == 2160 && f.HDR == "dv" && f.Audio == "atmos" && f.Source == SrcWebDL && f.Codec == "hevc"
		}},
		{tEpisode, func(f Features) bool { return f.Seasons == [2]int{1, 1} && f.Episodes == [2]int{5, 5} }},
		{"Надежда / Hope (2026) WEB-DL-HEVC 2160p | 4K | HDR | HDR 10+ | D, Р | LostFilm, HDrezka Studio", func(f Features) bool {
			return f.Res == 2160 && f.HDR == "hdr10+" && f.Voice == "dub" && f.Source == SrcWebDL && f.Codec == "hevc"
		}},
	} {
		if f := Parse(c.title); !c.check(f) {
			t.Errorf("Parse(%q) = %+v", c.title, f)
		}
	}
}

func TestCheck(t *testing.T) {
	dune2 := Card{Titles: []string{"Дюна: Часть вторая", "Dune: Part Two"}, Year: 2024}
	dune21 := Card{Titles: []string{"Дюна", "Dune"}, Year: 2021}
	dune84 := Card{Titles: []string{"Дюна", "Dune"}, Year: 1984}
	sop := Card{Titles: []string{"Клан Сопрано", "The Sopranos"}, Year: 1999, Serial: true, Season: 2, Episode: 3}
	penguin := Card{Titles: []string{"Пингвин", "The Penguin"}, Year: 2024, Serial: true, Season: 1, Episode: 3}
	y1917 := Card{Titles: []string{"1917"}, Year: 2019}
	for _, c := range []struct {
		card  Card
		title string
		ok    bool
		exact bool
	}{
		{dune2, tDuneRemux, true, true},
		{dune2, tScene, true, false}, // scene name: prefix + year
		{dune2, tDune84, false, false},
		{dune21, tDune21BR, true, true}, // "Dune: Part One" ≠ "Dune", but "Дюна" = "Дюна"
		{dune84, tDune21BR, false, false},
		{dune84, tDune84, true, true},
		{dune21, tSopRT, false, false},
		{sop, tSopRT, false, false},      // season 1 only
		{sop, tSopKZ, true, true},        // 1-6
		{sop, tSopRutorS1, false, false}, // S01
		{sop, tSopTeamHD, false, false},  // S06
		{sop, tSopNNM, true, true},
		{sop, tSopRutor, true, true},
		{penguin, tPenguinLF, true, true},
		{penguin, tEpisode, false, false}, // S01E05, wanted E03
		{dune2, tPenguinLF, false, false},
		{y1917, t1917, true, true},
		{Card{Titles: []string{"Клан Сопрано"}, Year: 1999}, tSopRT, false, false}, // a movie card, a series release
	} {
		m := c.card.Check(Parse(c.title), "")
		if m.OK != c.ok || (c.ok && m.Exact != c.exact) {
			t.Errorf("%v / %q: %+v, want ok=%v exact=%v", c.card.Titles, c.title, m, c.ok, c.exact)
		}
	}
}

func TestRateOrder(t *testing.T) {
	card := Card{Titles: []string{"Дюна: Часть вторая", "Dune: Part Two"}, Year: 2024}
	type rel struct {
		title string
		seeds int
		size  int64
	}
	rels := []rel{
		{tDuneWebRip, 536, 4 << 30},
		{tDuneRemux, 443, 74 << 30},
		{tScene, 2, 30 << 30}, // best quality, no swarm, no Russian track
		{"Дюна: Часть вторая / Dune: Part Two (2024) BDRip 1080p | D", 400, 22 << 30},
		{"Дюна: Часть вторая / Dune: Part Two (2024) CAMRip | D", 900, 1 << 30},
	}
	type cand struct {
		c   Candidate
		idx int
	}
	var cs []cand
	for i, r := range rels {
		f := Parse(r.title)
		m := card.Check(f, "movie")
		cs = append(cs, cand{Candidate{Features: f, Match: m, Score: Rate(f, m, r.seeds, r.size, Prefs{}), Seeders: r.seeds}, i})
	}
	Sort(cs, func(c cand) *Candidate { return &c.c })
	var order []int
	for _, c := range cs {
		order = append(order, c.idx)
	}
	if want := []int{1, 3, 0, 2, 4}; !slices.Equal(order, want) {
		for _, c := range cs {
			t.Logf("%d %d %v %v", c.idx, c.c.Score.Value, c.c.Score.Badges, c.c.Score.Reasons)
		}
		t.Fatalf("order %v, want %v", order, want)
	}
	if b := cs[0].c.Score.Badges; !slices.Equal(b, []string{"4K", "DV", "Remux", "Дубляж"}) {
		t.Errorf("badges %v", b)
	}
}

func TestThreeD(t *testing.T) {
	card := Card{Titles: []string{"Тест"}, Year: 2020}
	f3, f2 := Parse(t3D), Parse("Тест / Test (2020) BDRip 1080p | D")
	m3, m2 := card.Check(f3, "movie"), card.Check(f2, "movie")
	if !m3.OK || !m2.OK {
		t.Fatalf("both must fit: %+v %+v", m3, m2)
	}
	if a, b := Rate(f3, m3, 50, 10<<30, Prefs{}), Rate(f2, m2, 50, 10<<30, Prefs{}); a.Value >= b.Value || !slices.Contains(a.Badges, "3D Half-SBS") {
		t.Errorf("2D viewer: 3D %d %v vs 2D %d", a.Value, a.Badges, b.Value)
	}
	if a, b := Rate(f3, m3, 50, 10<<30, Prefs{ThreeD: true}), Rate(f2, m2, 50, 10<<30, Prefs{ThreeD: true}); a.Value <= b.Value {
		t.Errorf("3D viewer: 3D %d vs 2D %d", a.Value, b.Value)
	}
}

// A weak swarm loses to a healthy one a resolution step below: 6 seeders of a 1080p series pack stall
// (The Mentalist S2 on Tapochek), 119 of a 720p season stream; with 30 seeders the 1080p wins again.
func TestSwarmOverResolution(t *testing.T) {
	f1080 := Features{Res: 1080, Source: SrcWebDL, Voice: "dub", Serial: true}
	f720 := Features{Res: 720, Source: SrcWebDL, Voice: "dub", Serial: true}
	pack := Match{OK: true, Exact: true, Pack: "seasons"}
	season := Match{OK: true, Exact: true, Pack: "season"}
	weak := Rate(f1080, pack, 6, 222<<30, Prefs{})
	healthy := Rate(f720, season, 119, 32<<30, Prefs{})
	if weak.Value >= healthy.Value {
		t.Errorf("1080p with 6 seeders (%d) should lose to 720p with 119 (%d): %v", weak.Value, healthy.Value, weak.Reasons)
	}
	if fine := Rate(f1080, season, 30, 40<<30, Prefs{}); fine.Value <= healthy.Value {
		t.Errorf("1080p with 30 seeders (%d) should beat 720p with 119 (%d)", fine.Value, healthy.Value)
	}
}
