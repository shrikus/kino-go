package rank

import (
	"fmt"
	"strings"
	"testing"
)

func show(ts []Track) string {
	out := ""
	for _, t := range ts {
		out += fmt.Sprintf("%s:%s:%d ", t.Kind, t.Lang, t.N)
	}
	return out
}

func TestTracks(t *testing.T) {
	for _, c := range []struct{ title, want string }{
		{tDuneRemux, "dub::4 mvo::3 avo::1 vo::1 orig::1 sub::1 dub:ukr:1 "},
		{tDuneWebRip, "dub::1 mvo::1 orig::1 sub::1 "},
		{tSopRT, "avo::1 orig::1 sub::1 "},
		{"Всё везде и сразу / Everything Everywhere All at Once (2022) WEB-DL 1080p от ExKinoRay | D, P, P2, A | Локализованная версия", "dub::1 mvo::1 dvo::1 avo::1 "},
		{"Всё везде и сразу (2022) WEB-DL 1040p селезень | Профессиональный (дублирование): CPI Films", "dub::1 "},
		{"Дюна (2021) BDRip 1080p | ДБ, ПМ, АП, СТ", "dub::1 mvo::1 avo::1 sub::1 "},
		{"Бойцовский клуб / Fight Club / 1999 / ДБ, 5 х ПМ, ПД, 10 х АП, ЛО, СТ / 4K, HEVC", "dub::1 mvo::5 dvo::1 avo::10 amateur::1 sub::1 "},
		{"Some.Movie.2020.1080p.WEB-DL", ""},
	} {
		if got := show(parseTracks(c.title)); got != c.want {
			t.Errorf("%q:\n got  %s\n want %s", c.title, got, c.want)
		}
	}
}

func TestVoices(t *testing.T) {
	for _, c := range []struct{ title, want string }{
		{"Гангстерленд / MobLand / Сезон: 1 [2025, WEB-DL 2160p] Dub (Red Head Sound) + 6 x MVO + DVO (Кубик в Кубе) + AVO (М. Яроцкий) + Original + Sub (Rus, Eng)",
			"Red Head Sound|Кубик в Кубе|М. Яроцкий"},
		{"Одиссея / The Odyssey (2026) UHD BDRemux 2160p | 4K | HDR10 | D, P, P2, A | Продубляж, WinMedia, TVShows, LostFilm, HDRezka Studio, Jaskier",
			"Продубляж|WinMedia|TVShows|LostFilm|HDRezka Studio|Jaskier"},
		{"Одиссея / The Odyssey (2026) BDRemux 2160p HDR10 | Профессиональный (дублирование): Продубляж", "Продубляж"},
		{tDuneRemux, "Bravo Records Georgia|RHS|Jaskier|HDrezka|Юрий Сербин"},
		{`Шетланд / Shetland / Сезон: 1 [2013, HDTVRip] MVO (студия "Gramalant") + Original`, "Gramalant"},
		// an edition or a source after the codes is not a voice
		{"Гарри Поттер и философский камень / Harry Potter and the Sorcerer's Stone (2001) WEB-DL 1080p | D, P, P2, A | Open Matte", ""},
		{"Гарри Поттер (2001) BDRip 1080p | D, P | Theatrical Cut, Blu-Ray, Гланц", "Гланц"},
		{"Сериал (2024) WEB-DL | DVO (студия «Кубик в Кубе»)", "Кубик в Кубе"},
		{"Some.Movie.2020.1080p.WEB-DL", ""},
	} {
		if got := strings.Join(parseVoices(c.title), "|"); got != c.want {
			t.Errorf("%q:\n got  %s\n want %s", c.title, got, c.want)
		}
	}
	if got := show(parseTracks("Гангстерленд / MobLand [1 сезон] (2025) WEB-DL-HEVC 2160p | 4K | D, P, P2, A, L")); got != "dub::1 mvo::1 dvo::1 avo::1 amateur::1 " {
		t.Errorf("L is amateur: %s", got)
	}
}

func TestVoiceList(t *testing.T) {
	got := strings.Join(parseVoices("Человек-паук / Spider-Man (2026) BDRemux 2160p [DUB|MovieDalen, Red Head Sound] HDR"), "|")
	if !strings.Contains(got, "MovieDalen") || !strings.Contains(got, "Red Head Sound") {
		t.Fatalf("names from the built-in list: %s", got)
	}
	if got := strings.Join(parseVoices("Some.Movie.2020.1080p.WEB-DL.HDR"), "|"); got != "" {
		t.Fatalf("no names in a plain title: %s", got)
	}
}

func TestAfterYearAndTrackVoice(t *testing.T) {
	if got := afterYear("Шетланд / Shetland (Peter Hoar) [2013, Великобритания] MVO"); got != "[2013, Великобритания] MVO" {
		t.Fatalf("after the year: %q", got)
	}
	if got := TrackVoice("Jaskier [многоголосый закадровый, 5.1, 640 kbps]"); got != "Jaskier" {
		t.Fatalf("a listed studio: %q", got)
	}
	if got := TrackVoice("Dub"); got != "Дубляж" {
		t.Fatalf("a dub: %q", got)
	}
}
