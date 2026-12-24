package watch

import (
	"slices"
	"testing"
)

func TestSearchTexts(t *testing.T) {
	for _, c := range []struct {
		texts   []string
		english string
		want    []string
	}{
		{[]string{"Матрица", "The Matrix"}, "The Matrix", []string{"Матрица", "The Matrix"}},
		{[]string{"Амели", "Le Fabuleux Destin d'Amélie Poulain"}, "Amélie", []string{"Амели", "Le Fabuleux Destin d'Amélie Poulain"}},
		{[]string{"Игра в кальмара", "오징어 게임"}, "Squid Game", []string{"Игра в кальмара", "Squid Game"}},
		{[]string{"Свадьба светлячков", "ホタルの嫁入り"}, "", []string{"Свадьба светлячков"}},
		{[]string{"Naruto", "ナルト"}, "Naruto", []string{"Naruto"}},
		{[]string{"ナルト"}, "Naruto", []string{"Naruto"}},
		{[]string{"ナルト"}, "", []string{"ナルト"}},
		{[]string{"1917"}, "1917", []string{"1917"}},
	} {
		if got := searchTexts(c.texts, c.english); !slices.Equal(got, c.want) {
			t.Errorf("%q, %q: %q", c.texts, c.english, got)
		}
	}
}
