package kinodb

// A title's extras, as the master database hands them (kino-db asks the aggregator with include=): its awards, the
// distributors, Kinopoisk's relations (sequels, prequels, remakes, the similar…) and Kinopoisk's people with their
// roles and the dubbing, taken at «at». Kept in one row a title, each list as JSON (the card's money and premieres
// are the card's own columns).

import (
	"context"
	"database/sql"
	"time"

	"kino-go/core"
)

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

// KPRelation: a title Kinopoisk relates to this one — by its Kinopoisk id; KinoDB's title when the master has it
// (its kind, TMDB id, names, poster), else Kinopoisk's names and poster
type KPRelation struct {
	Type     string  `json:"type"` // SEQUEL, PREQUEL, REMAKE, SPIN_OFF, SIMILAR…
	KP       int     `json:"kp"`
	UID      string  `json:"uid,omitempty"`
	Kind     string  `json:"kind,omitempty"` // movie | tv (known when the master has it)
	TMDB     int     `json:"tmdb,omitempty"`
	IMDb     string  `json:"imdb,omitempty"`
	Title    string  `json:"title,omitempty"`
	Original string  `json:"original,omitempty"`
	Year     int     `json:"year,omitempty"`
	Poster   string  `json:"poster,omitempty"` // short (TMDB's path, "kpu:", "ya:")
	Rating   float64 `json:"rating,omitempty"`
	GenreIDs []int   `json:"genre_ids,omitempty"` // TMDB's (a children's profile is judged by them)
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

// Extras: a title's extras (At: when kino-db asked for them; 0 — never)
type Extras struct {
	At           int64
	Awards       []Award
	Distributors []Distributor
	Relations    []KPRelation
	Staff        []KPPerson
}

// extrasSchema: the extras' table (step 31)
const extrasSchema = `CREATE TABLE IF NOT EXISTS extras (
	title        INTEGER PRIMARY KEY REFERENCES titles(id),
	at           INTEGER NOT NULL DEFAULT 0,
	awards       TEXT    NOT NULL DEFAULT '',
	distributors TEXT    NOT NULL DEFAULT '',
	relations    TEXT    NOT NULL DEFAULT '',
	staff        TEXT    NOT NULL DEFAULT ''
);`

// PutExtras: a title's extras asked at at — kept when newer than the kept ones (true: they were)
func (d *DB) PutExtras(ctx context.Context, title int64, x Extras) (bool, error) {
	if x.At <= 0 || x.At > time.Now().Unix()+3600 {
		return false, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.ExecContext(ctx, `INSERT INTO extras (title, at, awards, distributors, relations, staff) VALUES (?, ?, ?, ?, ?, ?)
ON CONFLICT(title) DO UPDATE SET at = excluded.at, awards = excluded.awards, distributors = excluded.distributors,
	relations = excluded.relations, staff = excluded.staff WHERE excluded.at > extras.at`,
		title, x.At, &jsonCol{&x.Awards}, &jsonCol{&x.Distributors}, &jsonCol{&x.Relations}, &jsonCol{&x.Staff})
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// extrasOf: a title's extras (At 0 — none kept)
func extrasOf(ctx context.Context, q core.Execer, title int64) (Extras, error) {
	var x Extras
	err := q.QueryRowContext(ctx, `SELECT at, awards, distributors, relations, staff FROM extras WHERE title = ?`, title).Scan(
		&x.At, &jsonCol{&x.Awards}, &jsonCol{&x.Distributors}, &jsonCol{&x.Relations}, &jsonCol{&x.Staff})
	if err == sql.ErrNoRows {
		return Extras{}, nil
	}
	return x, err
}

// Extras: a title's extras
func (d *DB) Extras(ctx context.Context, title int64) (Extras, error) {
	return extrasOf(ctx, d.db, title)
}
