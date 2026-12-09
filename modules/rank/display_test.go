package rank

import (
	"slices"
	"testing"
)

func TestDisplayName(t *testing.T) {
	for _, c := range []struct{ title, want string }{
		{"Гангстерленд / MobLand / Сезон: 1 / Серии: 1-10 из 10 (Энтони Бирн, Лоуренс Гоф, Гай Ричи) [2025, США, Великобритания, криминал, драма, HDR10+, HDR10, Dolby Vision, WEB-DL 2160p, 4k] Dub (Red Head Sound) + 6 x MVO + DVO (Кубик в Кубе) + AVO (М. Яроцкий) + Original + Sub (Rus, Eng)", "Гангстерленд / MobLand"},
		{"Гангстерленд / MobLand [1 сезон] (2025) WEB-DL-HEVC 2160p | 4K | HDR10 | Dolby Vision P8 | D, P, P2, A, L", "Гангстерленд / MobLand"},
		{"Гангстерленд 2 сезон (1-10 из 10) / MobLand (2026) WEB-DL | RG Зарубежные сериалы", "Гангстерленд / MobLand"},
		{"Гангстерленд (1 сезон: 1-10 серии из 10) / MobLand / 2025 / ДБ, 5 х ПМ, ПД, АП, ЛМ, СТ / 4K, HEVC, HDR, HDR10+, Dolby Vision P8 / WEB-DL (2160p)", "Гангстерленд / MobLand"},
		{"Всё везде и сразу / Everything Everywhere All at Once (2022) WEB-DL 1080p от ExKinoRay | D, P, P2, A | Локализованная версия", "Всё везде и сразу / Everything Everywhere All at Once"},
		{`Шетланд / Shetland / Сезон: 1 / Серии: 1-2 из 2 (Peter Hoar) [2013, Великобритания, Детектив, HDTVRip] MVO (студия "Gramalant") + Original`, "Шетланд / Shetland"},
		{"Spider.Man.Brand.New.Day.2026.WEB-DL.MA.HDR10P.DV.2160p-SOFCJ", "Spider Man Brand New Day"},
		{"Бойцовский клуб / Fight Club (1999) BDRip 1080p | 10th Anniversary Edition", "Бойцовский клуб / Fight Club"},
		{"Одиссея / The Odyssey (2026) UHD BDRemux 2160p | 4K | HDR10 | D, P, P2, A | Продубляж, WinMedia", "Одиссея / The Odyssey"},
		{"Человек-паук: Новый день / Spider-Man: Brand New Day (Дестин Дэниел Креттон) [2026, фантастика, BDRemux 2160p] [HDR10, Dolby Vision] [DUB|MovieDalen, Red Head Sound]", "Человек-паук: Новый день / Spider-Man: Brand New Day"},
	} {
		if got := DisplayName(c.title); got != c.want {
			t.Errorf("%q:\n got  %q\n want %q", c.title, got, c.want)
		}
	}
	if e := Editions("Бойцовский клуб (1999) UHD BDRemux 2160p IMAX [Open Matte] Director's Cut"); len(e) != 3 {
		t.Errorf("editions: %v", e)
	}
	for _, title := range []string{
		"Бегущий по лезвию / Blade Runner [1982, UHD BDRemux 2160p] [Hybrid] [The Final Cut] Dub",
		"Бегущий по лезвию (Финальная версия) / Blade Runner (Final Cut) / 1982 / ДБ / Blu-Ray Remux (2160p)",
		"Бегущий по лезвию / Blade Runner (1982) UHD BDRip [H.265/2160p] [Финальная версия]",
	} {
		if e := Editions(title); !slices.Contains(e, "Финальная") {
			t.Errorf("%q: editions %v, no final cut", title, e)
		}
	}
}
