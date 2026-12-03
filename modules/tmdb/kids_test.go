package tmdb

import (
	"net/url"
	"testing"
)

func TestKids(t *testing.T) {
	if !kidsFit([]int{16, 35}, false) || !kidsFit([]int{10751}, false) {
		t.Fatal("animation and family fit")
	}
	if kidsFit([]int{16, 27}, false) || kidsFit([]int{18}, false) || kidsFit([]int{16}, true) {
		t.Fatal("horror, drama, adult do not")
	}
	p := kidsParams(url.Values{"with_genres": {"16"}, "sort_by": {"popularity.desc"}}, true, 6)
	if p.Get("with_genres") != kidsGenres || p.Get("without_genres") != kidsNotGenres || p.Get("sort_by") != "popularity.desc" ||
		p.Get("certification_country") != "RU" || p.Get("certification.lte") != "6+" {
		t.Fatalf("params: %v", p)
	}
	if p := kidsParams(url.Values{}, false, 6); p.Get("certification.lte") != "" {
		t.Fatalf("series have no rating filter: %v", p)
	}
	if ratingAge("12+") != 12 || ratingAge("") != -1 {
		t.Fatal("ratings")
	}
}
