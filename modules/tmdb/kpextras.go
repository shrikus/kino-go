package tmdb

// Kinopoisk's part of a title's card (the master's, from Kinopoisk) — its age and MPAA rating, IMAX
// and 3D, a series' years, the Russian critics and the reviews, the frames, the money, the premieres and the
// distributors, the awards, Kinopoisk's relations and people. The pictures go through this server (/m/kp/ya/…,
// /m/ratings/kp/poster|staff/…). A children's profile gets the relations fit for it and no people (their pages are
// not theirs).

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"kino-go/modules/kinodb"
)

// KPInfo: Kinopoisk's part of a card
type KPInfo struct {
	Age          int                  `json:"age,omitempty"`  // Kinopoisk's age (18 for «18+»), else the Russian rating's
	MPAA         string               `json:"mpaa,omitempty"` // R, PG-13…
	IMAX         bool                 `json:"imax,omitempty"`
	ThreeD       bool                 `json:"three_d,omitempty"`
	YearEnd      int                  `json:"year_end,omitempty"` // a series' last year
	Critics      float64              `json:"critics,omitempty"`  // the Russian critics (of 10)
	CriticsVotes int                  `json:"critics_votes,omitempty"`
	Good         int                  `json:"good,omitempty"` // the good reviews' share, %
	GoodVotes    int                  `json:"good_votes,omitempty"`
	Reviews      int                  `json:"reviews,omitempty"`
	Stills       []Still              `json:"stills,omitempty"`
	Budget       *Money               `json:"budget,omitempty"`
	GrossWorld   *Money               `json:"gross_world,omitempty"`
	GrossUS      *Money               `json:"gross_us,omitempty"`
	GrossRU      *Money               `json:"gross_ru,omitempty"`
	Premieres    *Premieres           `json:"premieres,omitempty"`
	Distributors []kinodb.Distributor `json:"distributors,omitempty"`
	Awards       []KPAward            `json:"awards,omitempty"`
	Relations    []KPRelation         `json:"relations,omitempty"`
	Staff        []KPPerson           `json:"staff,omitempty"`
}

// Still: a frame, its preview and the picture whole (this server's addresses)
type Still struct {
	Small string `json:"small"`
	Big   string `json:"big"`
}

type Money struct {
	Amount   int64  `json:"amount"`
	Currency string `json:"currency,omitempty"` // USD, RUB…
}

type Premieres struct {
	World   string `json:"world,omitempty"` // "2006-01-02"
	RU      string `json:"ru,omitempty"`
	Digital string `json:"digital,omitempty"`
	DVD     string `json:"dvd,omitempty"`
	Bluray  string `json:"bluray,omitempty"`
}

type KPAward struct {
	Name       string   `json:"name"`
	Nomination string   `json:"nomination,omitempty"`
	Year       int      `json:"year,omitempty"`
	Win        bool     `json:"win,omitempty"`
	Image      string   `json:"image,omitempty"`
	People     []string `json:"people,omitempty"`
}

// KPRelation: a related title as a list's item — TMDB's id (a number) when known, else Kinopoisk's ("kp-…")
type KPRelation struct {
	ID       any     `json:"id"`
	Type     string  `json:"type"` // movie | tv
	Title    string  `json:"title"`
	Original string  `json:"original,omitempty"`
	Year     string  `json:"year,omitempty"`
	Poster   string  `json:"poster,omitempty"`
	Rating   float64 `json:"rating,omitempty"`
	Rel      string  `json:"rel"` // SEQUEL, PREQUEL, REMAKE, SPIN_OFF, SIMILAR…
}

// KPPerson: one of the title's Kinopoisk people — its page by Kinopoisk's id ("kp-…")
type KPPerson struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Photo string `json:"photo,omitempty"`
	Job   string `json:"job"`            // DIRECTOR, ACTOR, VOICE_MALE…
	Role  string `json:"role,omitempty"` // the character, the part dubbed
}

// yaPath: a Yandex picture's short path ("ya:get-kinopoisk-image/1/a/orig") as this server's address in a size ("300x",
// "orig"; "" — as it is); another — ""
var yaSize = regexp.MustCompile(`/[^/]+$`)

func yaPicture(short, size string) string {
	p, ok := strings.CutPrefix(short, "ya:")
	if !ok || !strings.HasPrefix(p, "get-") {
		return ""
	}
	if size != "" {
		p = yaSize.ReplaceAllString(p, "/"+size)
	}
	return "/m/kp/ya/" + p
}

// handleKPYa: a Yandex picture of Kinopoisk's by its path (its picture service), through the cache
func (m *Module) handleKPYa(w http.ResponseWriter, r *http.Request) {
	p := r.PathValue("path")
	if !strings.HasPrefix(p, "get-") || strings.Contains(p, "..") || strings.ContainsAny(p, "?#") {
		http.NotFound(w, r)
		return
	}
	u := "https://avatars.mds.yandex.net/" + p
	m.kpPicture(w, r, u, []string{u}, 1<<10)
}

func money(v int64, cur string) *Money {
	if v <= 0 {
		return nil
	}
	return &Money{v, cur}
}

// kpInfo: Kinopoisk's part of a KinoDB page (nil — none known); kids: for a children's profile
func kpInfo(ctx context.Context, p kinodb.TitlePage, kids bool) *KPInfo {
	k := &KPInfo{Age: p.KPAge, MPAA: p.Age, IMAX: p.IMAX, ThreeD: p.ThreeD, YearEnd: p.YearEnd, Critics: p.RFCritics,
		CriticsVotes: p.RFCriticsVotes, Good: p.GoodReview, GoodVotes: p.GoodReviewVotes, Reviews: p.Reviews,
		Budget: money(p.Budget, p.BudgetCur), GrossWorld: money(p.GrossWorld, p.GrossCur), GrossUS: money(p.GrossUS, p.GrossCur),
		GrossRU: money(p.GrossRU, p.GrossCur), Distributors: p.Extras.Distributors}
	if k.Age == 0 && p.RuAge > 0 {
		k.Age = p.RuAge
	}
	for _, s := range p.Stills {
		if small := yaPicture(s, "300x"); small != "" {
			k.Stills = append(k.Stills, Still{Small: small, Big: yaPicture(s, "orig")})
		}
	}
	if pr := (Premieres{p.PremWorld, p.PremRU, p.PremDigital, p.PremDVD, p.PremBluray}); pr != (Premieres{}) {
		k.Premieres = &pr
	}
	for _, a := range p.Extras.Awards {
		x := KPAward{Name: a.Name, Nomination: a.Nomination, Year: a.Year, Win: a.Win, Image: yaPicture(a.Image, "")}
		for _, who := range a.People {
			if n := first(who.Ru, who.En); n != "" {
				x.People = append(x.People, n)
			}
		}
		if x.Name != "" {
			k.Awards = append(k.Awards, x)
		}
	}
	for _, r := range p.Extras.Relations {
		if kids && (len(r.GenreIDs) == 0 || !kidsFit(r.GenreIDs, r.Adult)) {
			continue
		}
		it := KPRelation{Type: r.Kind, Title: r.Title, Rating: round1(r.Rating), Rel: r.Type}
		if r.Original != r.Title {
			it.Original = r.Original
		}
		if r.Year > 0 {
			it.Year = strconv.Itoa(r.Year)
		}
		switch {
		case r.TMDB > 0 && (r.Kind == "movie" || r.Kind == "tv"):
			it.ID = r.TMDB
			if kinodb.TMDBPath(r.Poster) != "" {
				it.Poster = r.Poster
			} else {
				it.Poster = "/m/ratings/kp/poster/" + strconv.Itoa(r.KP)
			}
		case kids:
			continue // a Kinopoisk-only title: not judged for children
		default:
			if it.Type == "" {
				it.Type = "movie" // its kind unknown: the Kinopoisk card says
			}
			it.ID, it.Poster = "kp-"+strconv.Itoa(r.KP), "/m/ratings/kp/poster/"+strconv.Itoa(r.KP)
		}
		if it.Title != "" {
			k.Relations = append(k.Relations, it)
		}
	}
	if !kids {
		for _, s := range p.Extras.Staff {
			if n := first(s.Ru, s.En); n != "" && s.KP > 0 {
				k.Staff = append(k.Staff, KPPerson{ID: "kp-" + strconv.Itoa(s.KP), Name: n,
					Photo: "/m/ratings/kp/staff/" + strconv.Itoa(s.KP), Job: s.Job, Role: s.Role})
			}
		}
	}
	if k.empty() {
		return nil
	}
	return k
}

func (k *KPInfo) empty() bool {
	return k.Age == 0 && k.MPAA == "" && !k.IMAX && !k.ThreeD && k.YearEnd == 0 && k.Critics == 0 && k.Good == 0 &&
		k.Reviews == 0 && len(k.Stills) == 0 && k.Budget == nil && k.GrossWorld == nil && k.GrossUS == nil && k.GrossRU == nil &&
		k.Premieres == nil && len(k.Distributors) == 0 && len(k.Awards) == 0 && len(k.Relations) == 0 && len(k.Staff) == 0
}
