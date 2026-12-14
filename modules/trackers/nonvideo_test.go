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
	} {
		if got := nonVideoTitle.MatchString(title); got != want {
			t.Errorf("%q: %v, want %v", title, got, want)
		}
	}
}
