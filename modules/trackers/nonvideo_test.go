package trackers

import "testing"

func TestNonVideoTitle(t *testing.T) {
	for title, want := range map[string]bool{
		"Хью Хауи - Укрытие 3. Пыль (2024) МР3": true, // Cyrillic М and Р
		"Book (2020) MP3":                                   true,
		"Some - Album (2019) [FLAC]":                        true,
		"Автор - Книга (2021) fb2, epub":                    true,
		"Аудиокнига: Мастер и Маргарита":                    true,
		"Тени исчезают в полдень (1971) DVDRip":             false,
		"Змеиный полдень [1-8 серии из 8] (2024) WEB-DLRip": false,
		"Mp3шка (2020) WEB-DL":                              false,
		"Escape (2023) WEB-DL 1080p":                        false,
		"The Portable Door (2023) BDRip 1080p":              false,
		"Movie.2020.REPACK.1080p.WEB-DL":                    false,
		"Комиксы - Хранители: Начало. Before Watchmen [3 тома] (2016-2022) CBR": true,
		"Комиксы: Непобежденные / Comic Books: Unbound (2008) HDTVRip":          false,
		// lossless and other audio formats as whole words; film words around them stay films
		"Rap Allstars feat. Leroy Daniels - Last Christmas (1998) WAV": true,
		"Artist - Album (2001) [AIFF]":                                 true,
		"Artist - Album (2015) DSD64 / DSF":                            true,
		"Artist - Single (2020) OGG":                                   true,
		"Волна / The Wave (2015) BDRip":                                false,
		"Opus (2025) WEB-DL":                                           false,
		"Фильм (2020) BDRip 1080p DTS-HD MA 24bit":                     false,
		"Шторм / Wavelength (2019) WEB-DLRip":                          false,
	} {
		if got := nonVideoTitle.MatchString(title); got != want {
			t.Errorf("%q: %v, want %v", title, got, want)
		}
	}
}

func TestGameTitle(t *testing.T) {
	for title, want := range map[string]bool{
		"Euro Truck Simulator 2 [v 1.61.1.1s + DLCs] (2012) PC | RePack от селезень": true,
		"Helic: Action Shooter (2013) PC | Лицензия":                                 true,
		"JetBrains RustRover 2025.2 (x64-arm64) Repack by Sitego [2025, En]":         true,
		"Игра / 2014 / PC": true,
		"Tom Clancy's Ghost Recon: Future Soldier (2012) XBOX360":                             true,
		"Tom Clancy's Ghost Recon: Future Soldier (2012) PS3":                                 true,
		"Mortal Kombat 1 (2023) Nintendo Switch":                                              true,
		"Media Player Classic Home Cinema / MPC-HC 2.8.6 [Unofficial] (2026) РС | + Portable": true,
		"Zombie Shooter (2007) РС":                                                            true,
		"Hard Disk Sentinel PRO 6.30 Build 13191 + Portable [Multi/Ru]":                       true,
		"The Switch / Больше чем друг (2010) BDRip 1080p":                                     false,
		"Xbox: Power On (2021) WEB-DL":                                                        false,
		"Бюро магических услуг / The Portable Door (2023) BDRip 1080p":                        false,
		"Прочь / Get Out (2017) BDRip 1080p | D, P | Лицензия":                                false,
		"Movie.2020.REPACK.1080p.WEB-DL":                                                      false,
	} {
		if got := gameTitle.MatchString(title); got != want {
			t.Errorf("%q: %v, want %v", title, got, want)
		}
	}
}
