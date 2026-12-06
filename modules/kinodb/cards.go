package kinodb

// A title's card: what the master database knows of it, each field once (kino-db's kdb_card — the aggregator's
// card and TMDB's put together there). It comes as JSON with the title (the sync) and is kept in one table, a field
// a column, a list as JSON. title_src notes when its parts were taken: «kinoapi» the aggregator's, «tmdb» TMDB's.

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"

	"kino-go/core"
)

// Card: a title's card, as the master database hands it
type Card struct {
	HasKinoapi bool   `json:"has_kinoapi,omitempty"` // the aggregator's card taken
	HasTMDB    bool   `json:"has_tmdb,omitempty"`    // TMDB's card taken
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
	Poster    string   `json:"poster,omitempty"` // TMDB's first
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

	// Kinopoisk's (the aggregator's): its age, IMAX and 3D, a series' last year, the Russian critics, the good reviews'
	// share, the reviews, the frames (short: "ya:")
	KPAge           int      `json:"kp_age,omitempty"`
	IMAX            bool     `json:"imax,omitempty"`
	ThreeD          bool     `json:"three_d,omitempty"`
	YearEnd         int      `json:"year_end,omitempty"`
	RFCritics       float64  `json:"rf_critics,omitempty"`
	RFCriticsVotes  int      `json:"rf_critics_votes,omitempty"`
	GoodReview      int      `json:"good_review,omitempty"` // %
	GoodReviewVotes int      `json:"good_review_votes,omitempty"`
	Reviews         int      `json:"reviews,omitempty"`
	Stills          []string `json:"stills,omitempty"`
	// the money (its currency: USD most often) and the premieres ("2006-01-02"), from the title's extras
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

	Crew      bool   `json:"crew,omitempty"`       // TMDB's writers and creators kept (in the credits)
	UpdatedAt string `json:"updated_at,omitempty"` // the aggregator's own time of its card
}

// Trailer: a title's trailer, a YouTube video's key (the aggregator's first, then TMDB's)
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

// parseCard: a card from its JSON (false: not one)
func parseCard(raw []byte) (Card, bool) {
	c := Card{RuAge: -1}
	if len(raw) == 0 || json.Unmarshal(raw, &c) != nil || (!c.HasKinoapi && !c.HasTMDB) {
		return Card{}, false
	}
	return c, true
}

// ids: the card's ids in the other systems
func (c Card) ids() []ID {
	var out []ID
	if c.TMDB > 0 && (c.Type == "movie" || c.Type == "tv") {
		out = append(out, TMDB(c.Type, c.TMDB))
	}
	if c.Kinopoisk > 0 {
		out = append(out, KP(c.Kinopoisk))
	}
	if c.IMDb != "" {
		out = append(out, IMDb(c.IMDb))
	}
	return out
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

// --- kept: a table, a field a column (a list of values: JSON); the trailers and the related a table each

// cardCols: the table's columns and the card's fields, in one order
var cardCols = []struct {
	name, typ string
	field     func(c *Card) any
}{
	{"has_kinoapi", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.HasKinoapi }},
	{"has_tmdb", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.HasTMDB }},
	{"type", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Type }},
	{"tmdb", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.TMDB }},
	{"kinopoisk", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Kinopoisk }},
	{"imdb", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.IMDb }},
	{"shikimori", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Shikimori }},
	{"mal", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.MAL }},
	{"title_ru", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.TitleRu }},
	{"title_en", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.TitleEn }},
	{"title_orig", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.TitleOrig }},
	{"about_ru", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.AboutRu }},
	{"about_en", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.AboutEn }},
	{"about_short", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.AboutShort }},
	{"tagline_ru", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.TaglineRu }},
	{"tagline_en", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.TaglineEn }},
	{"year", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Year }},
	{"year_kp", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.YearKP }},
	{"date", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Date }},
	{"date_kp", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.DateKP }},
	{"status", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Status }},
	{"runtime", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Runtime }},
	{"age", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Age }},
	{"ru_age", "INTEGER NOT NULL DEFAULT -1", func(c *Card) any { return &c.RuAge }},
	{"adult", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Adult }},
	{"poster", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Poster }},
	{"backdrop", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Backdrop }},
	{"cover", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Cover }},
	{"logo", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.Logo }},
	{"kp_poster", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.KPPoster }},
	{"kp_logo", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.KPLogo }},
	{"posters", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.Posters} }},
	{"backdrops", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.Backdrops} }},
	{"tmdb_rating", "REAL NOT NULL DEFAULT 0", func(c *Card) any { return &c.TMDBRating }},
	{"tmdb_votes", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.TMDBVotes }},
	{"kp_rating", "REAL NOT NULL DEFAULT 0", func(c *Card) any { return &c.KPRating }},
	{"kp_votes", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.KPVotes }},
	{"imdb_rating", "REAL NOT NULL DEFAULT 0", func(c *Card) any { return &c.IMDbRating }},
	{"imdb_votes", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.IMDbVotes }},
	{"mal_rating", "REAL NOT NULL DEFAULT 0", func(c *Card) any { return &c.MALRating }},
	{"shikimori_rating", "REAL NOT NULL DEFAULT 0", func(c *Card) any { return &c.ShikimoriRating }},
	{"genres", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.Genres} }},
	{"genre_ids", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.GenreIDs} }},
	{"countries", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.Countries} }},
	{"voiceovers", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.Voiceovers} }},
	{"anime", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Anime }},
	{"anime_genres", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.AnimeGenres} }},
	{"anime_studios", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.AnimeStudios} }},
	{"kp_age", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.KPAge }},
	{"imax", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.IMAX }},
	{"three_d", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.ThreeD }},
	{"year_end", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.YearEnd }},
	{"rf_critics", "REAL NOT NULL DEFAULT 0", func(c *Card) any { return &c.RFCritics }},
	{"rf_critics_votes", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.RFCriticsVotes }},
	{"good_review", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.GoodReview }},
	{"good_review_votes", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.GoodReviewVotes }},
	{"reviews", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Reviews }},
	{"stills", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &jsonCol{&c.Stills} }},
	{"budget", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Budget }},
	{"budget_cur", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.BudgetCur }},
	{"gross_world", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.GrossWorld }},
	{"gross_us", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.GrossUS }},
	{"gross_ru", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.GrossRU }},
	{"gross_cur", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.GrossCur }},
	{"prem_world", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.PremWorld }},
	{"prem_ru", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.PremRU }},
	{"prem_digital", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.PremDigital }},
	{"prem_dvd", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.PremDVD }},
	{"prem_bluray", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.PremBluray }},
	{"crew", "INTEGER NOT NULL DEFAULT 0", func(c *Card) any { return &c.Crew }},
	{"updated_at", "TEXT NOT NULL DEFAULT ''", func(c *Card) any { return &c.UpdatedAt }},
}

// jsonCol: a list kept as JSON (” — none)
type jsonCol struct{ v any }

func (j *jsonCol) Value() (driver.Value, error) {
	b, err := json.Marshal(j.v)
	if err != nil || string(b) == "null" || string(b) == "[]" {
		return "", err
	}
	return string(b), nil
}

func (j *jsonCol) Scan(src any) error {
	var b []byte
	switch s := src.(type) {
	case string:
		b = []byte(s)
	case []byte:
		b = s
	}
	if len(b) == 0 {
		return nil
	}
	return json.Unmarshal(b, j.v)
}

// cardSchema: the card's tables (step 29)
func cardSchema() string {
	var b strings.Builder
	b.WriteString("CREATE TABLE IF NOT EXISTS card (\n\ttitle INTEGER PRIMARY KEY REFERENCES titles(id)")
	for _, c := range cardCols {
		b.WriteString(",\n\t" + c.name + " " + c.typ)
	}
	b.WriteString("\n);\n")
	b.WriteString(`CREATE TABLE IF NOT EXISTS trailers (
	title INTEGER NOT NULL REFERENCES titles(id),
	ord   INTEGER NOT NULL,
	key   TEXT    NOT NULL,
	name  TEXT    NOT NULL DEFAULT '',
	lang  TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (title, ord)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS related (
	title    INTEGER NOT NULL REFERENCES titles(id),
	ord      INTEGER NOT NULL,
	tmdb     INTEGER NOT NULL,
	type     TEXT    NOT NULL DEFAULT '',
	name     TEXT    NOT NULL DEFAULT '',
	original TEXT    NOT NULL DEFAULT '',
	year     TEXT    NOT NULL DEFAULT '',
	poster   TEXT    NOT NULL DEFAULT '',
	backdrop TEXT    NOT NULL DEFAULT '',
	rating   REAL    NOT NULL DEFAULT 0,
	kids     INTEGER,  -- fit for children (null: not judged)
	PRIMARY KEY (title, ord)
) WITHOUT ROWID;`)
	return b.String()
}

func cardFields(c *Card) (names string, ptrs []any) {
	n := make([]string, len(cardCols))
	ptrs = make([]any, len(cardCols))
	for i, col := range cardCols {
		n[i], ptrs[i] = col.name, col.field(c)
	}
	return strings.Join(n, ", "), ptrs
}

// putCard: a title's card with its trailers and related, its parts taken at cardAt (the aggregator's) and tmdbAt
// (TMDB's) — kept when a part is newer than the kept one; true — kept
func putCard(ctx context.Context, q core.Execer, t int64, c Card, trailers []Trailer, related []Related, cardAt, tmdbAt int64) (bool, error) {
	kept := map[string]int64{}
	rows, err := q.QueryContext(ctx, `SELECT src, updated FROM title_src WHERE title = ? AND src IN ('kinoapi', 'tmdb')`, t)
	if err != nil {
		return false, err
	}
	for rows.Next() {
		var src string
		var at int64
		if rows.Scan(&src, &at) == nil {
			kept[src] = at
		}
	}
	rows.Close()
	if !(c.HasKinoapi && cardAt > kept["kinoapi"]) && !(c.HasTMDB && tmdbAt > kept["tmdb"]) {
		return false, nil
	}
	names, ptrs := cardFields(&c)
	if _, err := q.ExecContext(ctx, `INSERT OR REPLACE INTO card (title, `+names+`) VALUES (?`+strings.Repeat(", ?", len(ptrs))+`)`,
		append([]any{t}, ptrs...)...); err != nil {
		return false, err
	}
	for _, tb := range []string{"trailers", "related"} {
		if _, err := q.ExecContext(ctx, `DELETE FROM `+tb+` WHERE title = ?`, t); err != nil {
			return false, err
		}
	}
	for i, v := range trailers {
		if _, err := q.ExecContext(ctx, `INSERT INTO trailers (title, ord, key, name, lang) VALUES (?,?,?,?,?)`,
			t, i, v.Key, v.Name, v.Lang); err != nil {
			return false, err
		}
	}
	for i, r := range related {
		if _, err := q.ExecContext(ctx, `INSERT INTO related (title, ord, tmdb, type, name, original, year, poster, backdrop, rating, kids)
	VALUES (?,?,?,?,?,?,?,?,?,?,?)`, t, i, r.TMDB, r.Type, r.Title, r.Original, r.Year, r.Poster, r.Backdrop, r.Rating, r.Kids); err != nil {
			return false, err
		}
	}
	for src, at := range map[string]int64{"kinoapi": cardAt, "tmdb": tmdbAt} {
		has := c.HasKinoapi
		if src == "tmdb" {
			has = c.HasTMDB
		}
		if !has {
			at = 0
		}
		if at <= 0 {
			if _, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE title = ? AND src = ?`, t, src); err != nil {
				return false, err
			}
			continue
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO title_src (title, src, updated) VALUES (?,?,?)
ON CONFLICT(title, src) DO UPDATE SET updated = excluded.updated`, t, src, at); err != nil {
			return false, err
		}
	}
	return true, nil
}

// card: a title's card, and when its parts were taken (false — none)
func card(ctx context.Context, q core.Execer, t int64) (Card, bool, error) {
	c := Card{RuAge: -1}
	names, ptrs := cardFields(&c)
	switch err := q.QueryRowContext(ctx, `SELECT `+names+` FROM card WHERE title = ?`, t).Scan(ptrs...); {
	case errors.Is(err, sql.ErrNoRows):
		return Card{}, false, nil
	case err != nil:
		return Card{}, false, err
	}
	return c, true, nil
}

// trailersOf: a title's trailers
func trailersOf(ctx context.Context, q core.Execer, t int64) ([]Trailer, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, name, lang FROM trailers WHERE title = ? ORDER BY ord`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Trailer
	for rows.Next() {
		var v Trailer
		if rows.Scan(&v.Key, &v.Name, &v.Lang) == nil {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// relatedOf: the titles related to a title
func relatedOf(ctx context.Context, q core.Execer, t int64) ([]Related, error) {
	rows, err := q.QueryContext(ctx, `SELECT tmdb, type, name, original, year, poster, backdrop, rating, kids
FROM related WHERE title = ? ORDER BY ord`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Related
	for rows.Next() {
		var r Related
		var kids sql.NullBool
		if rows.Scan(&r.TMDB, &r.Type, &r.Title, &r.Original, &r.Year, &r.Poster, &r.Backdrop, &r.Rating, &kids) == nil {
			if kids.Valid {
				r.Kids = &kids.Bool
			}
			out = append(out, r)
		}
	}
	return out, rows.Err()
}

// moveCards: a merged title's card (its trailers, its related) to the title it went into, when that one has none;
// else dropped
func moveCards(ctx context.Context, q core.Execer, from, to int64) error {
	var has int
	q.QueryRowContext(ctx, `SELECT COUNT(*) FROM card WHERE title = ?`, to).Scan(&has)
	tables := []string{"card", "trailers", "related", "extras"}
	if has == 0 {
		for _, tb := range tables {
			if _, err := q.ExecContext(ctx, `DELETE FROM `+tb+` WHERE title = ?`, to); err != nil {
				return err
			}
			if _, err := q.ExecContext(ctx, `UPDATE `+tb+` SET title = ? WHERE title = ?`, to, from); err != nil {
				return err
			}
		}
		if _, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE title = ? AND src IN ('kinoapi', 'tmdb')`, to); err != nil {
			return err
		}
		if _, err := q.ExecContext(ctx, `UPDATE title_src SET title = ? WHERE title = ? AND src IN ('kinoapi', 'tmdb')`, to, from); err != nil {
			return err
		}
	}
	for _, tb := range tables {
		if _, err := q.ExecContext(ctx, `DELETE FROM `+tb+` WHERE title = ?`, from); err != nil {
			return err
		}
	}
	_, err := q.ExecContext(ctx, `DELETE FROM title_src WHERE title = ?`, from)
	return err
}
