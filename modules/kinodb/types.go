package kinodb

import "strings"

// Card: a title's card as the client's catalog draws it — the master's (kinoapi's: TMDB's and Kinopoisk's in one)
type Card struct {
	HasKinoapi bool   `json:"has_kinoapi,omitempty"` // the master's card taken
	HasTMDB    bool   `json:"has_tmdb,omitempty"`    // TMDB's part in it
	Type       string `json:"type,omitempty"`        // movie | tv
	TMDB       int    `json:"tmdb,omitempty"`
	Kinopoisk  int    `json:"kinopoisk,omitempty"`
	IMDb       string `json:"imdb,omitempty"`
	Shikimori  int    `json:"shikimori,omitempty"`
	MAL        int    `json:"mal,omitempty"`

	TitleRu    string `json:"title_ru,omitempty"`
	TitleEn    string `json:"title_en,omitempty"`
	TitleOrig  string `json:"title_orig,omitempty"`
	AboutRu    string `json:"about_ru,omitempty"`
	AboutEn    string `json:"about_en,omitempty"`
	AboutShort string `json:"about_short,omitempty"`
	TaglineRu  string `json:"tagline_ru,omitempty"`
	TaglineEn  string `json:"tagline_en,omitempty"`

	Year    int    `json:"year,omitempty"`
	YearKP  int    `json:"year_kp,omitempty"`
	Date    string `json:"date,omitempty"` // "2006-01-02" (a series: its first episode)
	DateKP  string `json:"date_kp,omitempty"`
	Status  string `json:"status,omitempty"`  // TMDB's words: Released, Ended, Returning Series, Post Production…
	Runtime int    `json:"runtime,omitempty"` // minutes (a series: an episode's)
	Age     string `json:"age,omitempty"`     // the MPAA rating
	RuAge   int    `json:"ru_age"`            // the Russian rating's age (-1: none)
	Adult   bool   `json:"adult,omitempty"`

	// the pictures, short: TMDB's path ("/abc.jpg"), "ya:" a Yandex picture's path (https://avatars.mds.yandex.net/…),
	// "kpu:" kinopoiskapiunofficial.tech's (…/images/posters/…), else the address whole
	Poster    string   `json:"poster,omitempty"`
	Backdrop  string   `json:"backdrop,omitempty"`
	Cover     string   `json:"cover,omitempty"`
	Logo      string   `json:"logo,omitempty"`
	KPPoster  string   `json:"kp_poster,omitempty"`
	KPLogo    string   `json:"kp_logo,omitempty"`
	Posters   []string `json:"posters,omitempty"`
	Backdrops []string `json:"backdrops,omitempty"`

	TMDBRating      float64 `json:"tmdb_rating,omitempty"`
	TMDBVotes       int     `json:"tmdb_votes,omitempty"`
	KPRating        float64 `json:"kp_rating,omitempty"`
	KPVotes         int     `json:"kp_votes,omitempty"`
	IMDbRating      float64 `json:"imdb_rating,omitempty"`
	IMDbVotes       int     `json:"imdb_votes,omitempty"`
	MALRating       float64 `json:"mal_rating,omitempty"`
	ShikimoriRating float64 `json:"shikimori_rating,omitempty"`

	Genres       []string `json:"genres,omitempty"`
	GenreIDs     []int    `json:"genre_ids,omitempty"` // TMDB's (a children's profile is judged by them)
	Countries    []string `json:"countries,omitempty"`
	Voiceovers   []string `json:"voiceovers,omitempty"`
	Anime        bool     `json:"anime,omitempty"`
	AnimeGenres  []string `json:"anime_genres,omitempty"`
	AnimeStudios []string `json:"anime_studios,omitempty"`

	// Kinopoisk's: its age, IMAX and 3D, a series' last year, the Russian critics, the good reviews' share, the
	// reviews, the frames (short: "ya:")
	KPAge           int      `json:"kp_age,omitempty"`
	IMAX            bool     `json:"imax,omitempty"`
	ThreeD          bool     `json:"three_d,omitempty"`
	YearEnd         int      `json:"year_end,omitempty"`
	RFCritics       float64  `json:"rf_critics,omitempty"` // of 10
	RFCriticsVotes  int      `json:"rf_critics_votes,omitempty"`
	GoodReview      int      `json:"good_review,omitempty"` // %
	GoodReviewVotes int      `json:"good_review_votes,omitempty"`
	Reviews         int      `json:"reviews,omitempty"`
	Stills          []string `json:"stills,omitempty"`
	// the money (its currency: USD most often) and the premieres ("2006-01-02")
	Budget      int64  `json:"budget,omitempty"`
	BudgetCur   string `json:"budget_cur,omitempty"`
	GrossWorld  int64  `json:"gross_world,omitempty"`
	GrossUS     int64  `json:"gross_us,omitempty"`
	GrossRU     int64  `json:"gross_ru,omitempty"`
	GrossCur    string `json:"gross_cur,omitempty"`
	PremWorld   string `json:"prem_world,omitempty"`
	PremRU      string `json:"prem_ru,omitempty"`
	PremDigital string `json:"prem_digital,omitempty"`
	PremDVD     string `json:"prem_dvd,omitempty"`
	PremBluray  string `json:"prem_bluray,omitempty"`

	UpdatedAt string `json:"updated_at,omitempty"` // the master's own time of its card
}

// Trailer: a title's trailer, a YouTube video's key
type Trailer struct {
	Key  string `json:"key"`
	Name string `json:"name,omitempty"`
	Lang string `json:"lang,omitempty"`
}

// Related: a title TMDB relates to one
type Related struct {
	TMDB     int     `json:"tmdb"`
	Type     string  `json:"type"`
	Title    string  `json:"title"`
	Original string  `json:"original,omitempty"`
	Year     string  `json:"year,omitempty"`
	Poster   string  `json:"poster,omitempty"`
	Backdrop string  `json:"backdrop,omitempty"`
	Rating   float64 `json:"rating,omitempty"`
	Kids     *bool   `json:"kids,omitempty"` // fit for children (nil: not judged)
}

// Season: one of a series' seasons (its episodes: SeasonEpisodes)
type Season struct {
	N       int    `json:"n"`
	NameRu  string `json:"name_ru,omitempty"`
	NameEn  string `json:"name_en,omitempty"`
	AboutRu string `json:"about_ru,omitempty"`
	AboutEn string `json:"about_en,omitempty"`
	Count   int    `json:"episodes,omitempty"`
	AirDate string `json:"air_date,omitempty"`
	Poster  string `json:"poster,omitempty"`
}

// Episode: one of a season's
type Episode struct {
	N       int     `json:"n"`
	NameRu  string  `json:"name_ru,omitempty"`
	NameEn  string  `json:"name_en,omitempty"`
	AboutRu string  `json:"about_ru,omitempty"`
	AboutEn string  `json:"about_en,omitempty"`
	AirDate string  `json:"air_date,omitempty"`
	Runtime int     `json:"runtime,omitempty"`
	Still   string  `json:"still,omitempty"`
	Rating  float64 `json:"rating,omitempty"`
}

// Award: one of a title's awards or nominations, the people it names (Kinopoisk's ids)
type Award struct {
	Name       string        `json:"name,omitempty"`       // «Оскар»
	Nomination string        `json:"nomination,omitempty"` // «Лучший звук»
	Year       int           `json:"year,omitempty"`
	Win        bool          `json:"win,omitempty"`
	Image      string        `json:"image,omitempty"` // short ("ya:")
	People     []AwardPerson `json:"people,omitempty"`
}

type AwardPerson struct {
	KP int    `json:"kp,omitempty"`
	Ru string `json:"ru,omitempty"`
	En string `json:"en,omitempty"`
}

// Distributor: who released the title where (role: THEATRE, DVD, BLURAY, DIGITAL…)
type Distributor struct {
	Name string `json:"name"`
	Role string `json:"role,omitempty"`
}

// KPRelation: a title Kinopoisk relates to this one — by its Kinopoisk id; its TMDB id when the master knows it
type KPRelation struct {
	Type     string  `json:"type"` // SEQUEL, PREQUEL, REMAKE, SPIN_OFF, SIMILAR…
	KP       int     `json:"kp"`
	Kind     string  `json:"kind,omitempty"` // movie | tv (when known)
	TMDB     int     `json:"tmdb,omitempty"`
	IMDb     string  `json:"imdb,omitempty"`
	Title    string  `json:"title,omitempty"`
	Original string  `json:"original,omitempty"`
	Year     int     `json:"year,omitempty"`
	Poster   string  `json:"poster,omitempty"` // short (TMDB's path, "kpu:", "ya:")
	Rating   float64 `json:"rating,omitempty"`
	GenreIDs []int   `json:"genre_ids,omitempty"`
	Adult    bool    `json:"adult,omitempty"`
}

// KPPerson: one of a title's Kinopoisk people — job: DIRECTOR, ACTOR, VOICE_DIRECTOR, VOICE_MALE, TRANSLATOR, WRITER…;
// role: an actor's character, a dubbing actor's part, else the job's detail
type KPPerson struct {
	KP    int    `json:"kp"`
	Ru    string `json:"ru,omitempty"`
	En    string `json:"en,omitempty"`
	Photo string `json:"photo,omitempty"`
	Job   string `json:"job"`
	Role  string `json:"role,omitempty"`
}

// Extras: a title's Kinopoisk extras (At: when the master took them; 0 — none)
type Extras struct {
	At           int64
	Awards       []Award
	Distributors []Distributor
	Relations    []KPRelation
	Staff        []KPPerson
}

// Person: one of a title's people as a card shows them — Russian name and role first
type Person struct {
	TMDB  int
	Name  string
	Photo string // TMDB's path
	Role  string // an actor's character; a maker's job: director | writer | creator
}

// Work: one of a person's titles, as their filmography lists it — the title's TMDB id, its names and list look, and
// what they were there: an actor (whom they played) or a director
type Work struct {
	Kind   string // movie | tv
	TMDB   int
	Ru, En string
	Orig   string
	Year   int
	Poster string // TMDB's path, or the server's (Kinopoisk's)
	Rating float64
	Votes  int
	Job    string // actor | director
	Role   string // whom they played, Russian first
}

// PersonCard: a person as the master knows them
type PersonCard struct {
	Name, Photo, Birth string
	En                 string // the Latin name ("" — none)
	Died, Place        string
}

// Names: what a title is known by — for another module (Watch: the names releases may carry)
type Names struct {
	Kind         string
	Ru, En, Orig string
	Year         int
}

// Picture: a title's pictures as its card shows them
type Picture struct {
	Poster   string // the list's poster: TMDB's path
	Backdrop string // the card's backdrop, TMDB's path ("" — none)
}

// TitlePage: what a title's page shows — its card, its list's picture, a series' seasons (without episodes)
type TitlePage struct {
	Card
	ListPoster string // the list's picture: TMDB's path, or Kinopoisk's through the server ("/m/…")
	Trailers   []Trailer
	Related    []Related
	Seasons    []Season // a series'
	Extras     Extras   // awards, distributors, Kinopoisk's relations and people
}

// TMDBPath: a TMDB picture's path ("/abc.jpg"; the client sizes it) — kept so, or from its address; another site's
// — none
func TMDBPath(u string) string {
	if strings.HasPrefix(u, "/") {
		return u
	}
	if _, p, ok := strings.Cut(u, "image.tmdb.org/t/p/"); ok {
		if i := strings.IndexByte(p, '/'); i >= 0 {
			return p[i:]
		}
	}
	return ""
}
