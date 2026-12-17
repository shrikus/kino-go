package tmdb

// A children's profile (core.Viewer.Kids) sees children's things only: animation and family films and series, not
// horror, thrillers, crime or war; nothing adult; films rated above the profile's age (Russian ratings 0+…18+, an
// admin sets 0, 6, 12 or 16) neither. The home screen is the cartoons' one whatever is asked; lists are filtered
// here, search in KinoDB (modules/kinodb: titles by the same rules, no people); a card of anything else is refused;
// people's pages are not offered; releases are searched for a children's card only (modules/watch); TorrServer's
// and the trackers' settings are not changed from the profile. (TMDB rates films only: series are held by their
// genres.)

import (
	"context"
	"net/url"
	"strconv"

	"kino-go/core"
)

const (
	kidsGenres    = "16|10751"       // animation or family (TMDB's OR)
	kidsNotGenres = "27,53,80,10752" // not horror, thriller, crime, war
	genreAnim     = 16
	genreFamily   = 10751
)

var kidsBanned = map[int]bool{27: true, 53: true, 80: true, 10752: true}

func kidsOf(ctx context.Context) bool {
	v, ok := core.ViewerOf(ctx)
	return ok && v.Kids
}

// kidsAge: the age limit of ctx's children's profile
func kidsAge(ctx context.Context) int {
	v, _ := core.ViewerOf(ctx)
	return v.Age
}

// ratingAge: a Russian rating ("6+", "12+") as years; unknown: -1
func ratingAge(cert string) int {
	switch cert {
	case "0+":
		return 0
	case "6+":
		return 6
	case "12+":
		return 12
	case "16+":
		return 16
	case "18+":
		return 18
	}
	return -1
}

// kidsFit: a title a children's profile may see, by its genres
func kidsFit(genres []int, adult bool) bool {
	if adult {
		return false
	}
	ok := false
	for _, g := range genres {
		if kidsBanned[g] {
			return false
		}
		if g == genreAnim || g == genreFamily {
			ok = true
		}
	}
	return ok
}

// kidsParams narrows a discover query to children's things; films (movie) also by the Russian rating
func kidsParams(p url.Values, movie bool, age int) url.Values {
	out := url.Values{}
	for k, v := range p {
		out[k] = v
	}
	if g := out.Get("with_genres"); g == "" || g == "16" || g == "10751" {
		out.Set("with_genres", kidsGenres)
	} else {
		out.Set("with_genres", g+","+kidsGenres) // what was asked, and children's
	}
	out.Set("without_genres", kidsNotGenres)
	out.Set("include_adult", "false")
	if movie {
		out.Set("certification_country", "RU")
		out.Set("certification.lte", strconv.Itoa(age)+"+")
	}
	return out
}
