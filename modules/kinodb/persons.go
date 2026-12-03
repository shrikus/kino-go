package kinodb

// People: the actors and the crew of KinoDB's titles, as they come from the master database with a title (kino-db
// asks the aggregator for them).
//
// A person is known by TMDB's id (the aggregator's people are TMDB's). A title's credits are taken whole: the newer
// fetch (credits_at) replaces the older one. The aggregator lists actors and
// directors only: the writers and a series' creators come from TMDB's card (the master adds them), and a list without
// them leaves them be.

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
)

const personsSchema = `
CREATE TABLE IF NOT EXISTS persons (
	id      INTEGER PRIMARY KEY,
	tmdb    INTEGER NOT NULL UNIQUE CHECK (tmdb > 0),
	ru      TEXT    NOT NULL DEFAULT '',
	en      TEXT    NOT NULL DEFAULT '',
	photo   TEXT    NOT NULL DEFAULT '',  -- TMDB's path (/abc.jpg)
	birth   TEXT    NOT NULL DEFAULT ''   -- 1963-12-18
);
-- a title's people: who, as what (actor, director …), whom they played, in the credits' order
CREATE TABLE IF NOT EXISTS credits (
	title     INTEGER NOT NULL REFERENCES titles(id),
	person    INTEGER NOT NULL REFERENCES persons(id),
	job       TEXT    NOT NULL DEFAULT '',
	role_ru   TEXT    NOT NULL DEFAULT '',
	role_en   TEXT    NOT NULL DEFAULT '',
	ord       INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (title, person, job)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS credits_person ON credits(person);
CREATE VIRTUAL TABLE IF NOT EXISTS persons_fts USING fts5(ru, en, content='', contentless_delete=1, tokenize='unicode61 remove_diacritics 2');
`

// Credit: one person of a title's credits, as the sync hands it
type Credit struct {
	TMDB   int    `json:"tmdb"`
	Ru     string `json:"ru,omitempty"`
	En     string `json:"en,omitempty"`
	Photo  string `json:"photo,omitempty"`
	Birth  string `json:"birth,omitempty"`
	Job    string `json:"job,omitempty"`
	RoleRu string `json:"role_ru,omitempty"`
	RoleEn string `json:"role_en,omitempty"`
	Ord    int    `json:"ord,omitempty"`
}

// crewJobs: the jobs the aggregator never lists — a title's writers and a series' creators, from TMDB's card
const crewJobs = `'writer', 'creator'`

func isCrew(job string) bool { return job == "writer" || job == "creator" }

// PutCredits: a title's credits, whole, fetched at (an older fetch than the kept one changes nothing); whether it did.
// A list with no writers or creators (the aggregator's, an older server's) leaves those kept (TMDB's) as they
// are.
func (d *DB) PutCredits(ctx context.Context, t int64, list []Credit, at int64) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var kept int64
	if err := tx.QueryRowContext(ctx, `SELECT credits_at FROM titles WHERE id = ?`, t).Scan(&kept); err != nil {
		return false, err
	}
	if at <= kept {
		return false, nil
	}
	del := `DELETE FROM credits WHERE title = ?`
	if !slices.ContainsFunc(list, func(c Credit) bool { return isCrew(c.Job) }) {
		del += ` AND job NOT IN (` + crewJobs + `)`
	}
	if _, err := tx.ExecContext(ctx, del, t); err != nil {
		return false, err
	}
	for _, c := range list {
		if c.TMDB <= 0 {
			continue
		}
		p, err := putPerson(ctx, tx, c, true)
		if err != nil {
			return false, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO credits (title, person, job, role_ru, role_en, ord) VALUES (?, ?, ?, ?, ?, ?)`,
			t, p, c.Job, c.RoleRu, c.RoleEn, c.Ord); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET credits_at = ? WHERE id = ?`, at, t); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// putPerson: a credit's person, its row's id — added when new; a known one's names, photo, birth renewed by the
// credit's (over: the aggregator's, whose names are KinoDB's own) or only filled where empty (TMDB's crew: its
// "Russian" name may be the English one)
func putPerson(ctx context.Context, tx *sql.Tx, c Credit, over bool) (int64, error) {
	var p int64
	var ru, en, photo, birth string
	err := tx.QueryRowContext(ctx, `SELECT id, ru, en, photo, birth FROM persons WHERE tmdb = ?`, c.TMDB).Scan(&p, &ru, &en, &photo, &birth)
	if err == nil {
		keep := func(n, o string) string {
			if n = strings.TrimSpace(n); n != "" && (over || o == "") {
				return n
			}
			return o
		}
		nru, nen := keep(c.Ru, ru), keep(c.En, en)
		if nru != ru || nen != en || keep(c.Photo, photo) != photo || keep(c.Birth, birth) != birth {
			if _, err := tx.ExecContext(ctx, `UPDATE persons SET ru = ?, en = ?, photo = ?, birth = ? WHERE id = ?`,
				nru, nen, keep(c.Photo, photo), keep(c.Birth, birth), p); err != nil {
				return 0, err
			}
			if nru != ru || nen != en {
				tx.ExecContext(ctx, `DELETE FROM persons_fts WHERE rowid = ?`, p)
				if _, err := tx.ExecContext(ctx, `INSERT INTO persons_fts (rowid, ru, en) VALUES (?, ?, ?)`, p, searchText(nru), searchText(nen)); err != nil {
					return 0, err
				}
			}
		}
		return p, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO persons (tmdb, ru, en, photo, birth) VALUES (?, ?, ?, ?, ?)`,
		c.TMDB, strings.TrimSpace(c.Ru), strings.TrimSpace(c.En), c.Photo, c.Birth)
	if err != nil {
		return 0, err
	}
	p, _ = res.LastInsertId()
	if _, err := tx.ExecContext(ctx, `INSERT INTO persons_fts (rowid, ru, en) VALUES (?, ?, ?)`, p, searchText(c.Ru), searchText(c.En)); err != nil {
		return 0, err
	}
	return p, nil
}

// crewOrd: where TMDB's writers and creators stand in a title's credits — past the aggregator's people
const crewOrd = 100000

// Credits: a title's people in the credits' order (nil — none known)
func (d *DB) Credits(ctx context.Context, t int64) ([]Credit, int64, error) {
	var at int64
	if err := d.db.QueryRowContext(ctx, `SELECT credits_at FROM titles WHERE id = ?`, t).Scan(&at); err != nil || at == 0 {
		return nil, 0, err
	}
	rows, err := d.db.QueryContext(ctx, `SELECT p.tmdb, p.ru, p.en, p.photo, p.birth, c.job, c.role_ru, c.role_en, c.ord
FROM credits c JOIN persons p ON p.id = c.person WHERE c.title = ? ORDER BY c.ord, p.tmdb, c.job`, t)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Credit{}
	for rows.Next() {
		var c Credit
		if rows.Scan(&c.TMDB, &c.Ru, &c.En, &c.Photo, &c.Birth, &c.Job, &c.RoleRu, &c.RoleEn, &c.Ord) == nil {
			out = append(out, c)
		}
	}
	return out, at, rows.Err()
}

// --- the walk: the next titles without credits, from this server's own place

// Person: one of a title's people as a card shows them — Russian name and role first
type Person struct {
	TMDB  int
	Name  string
	Photo string // TMDB's path
	Role  string // an actor's character; a maker's job: director | writer | creator
}

// People: a title's actors and makers (directors, writers, creators) from KinoDB, by any of its ids — false: KinoDB
// has not its credits (yet): the card's own source then
func People(ctx context.Context, kind string, tmdb, kp int, imdb string) (actors, makers []Person, ok bool) {
	m := current.Load()
	if m == nil {
		return nil, nil, false
	}
	var ids []ID
	if tmdb > 0 && (kind == "movie" || kind == "tv") {
		ids = append(ids, TMDB(kind, tmdb))
	}
	if kp > 0 {
		ids = append(ids, KP(kp))
	}
	if i := IMDb(imdb); i.ok() {
		ids = append(ids, i)
	}
	for _, i := range ids {
		t, err := m.resolve(ctx, i)
		if err != nil || t == 0 {
			continue
		}
		list, at, err := m.db.Credits(ctx, t)
		if err == nil && at == 0 && ask(ctx, 4*time.Second, func(ctx context.Context, s Source) error { return s.Credits(ctx, t) }) {
			list, at, err = m.db.Credits(ctx, t) // not here yet: asked now (a few seconds at most), kept
		}
		if err != nil || at == 0 || len(list) == 0 {
			return nil, nil, false
		}
		name := func(ru, en string) string {
			if ru != "" {
				return ru
			}
			return en
		}
		seen := map[string]bool{}
		for _, c := range list {
			job := strings.ToLower(c.Job)
			switch {
			case job == "actor" || job == "acting":
				if len(actors) < 20 {
					actors = append(actors, Person{c.TMDB, name(c.Ru, c.En), c.Photo, name(c.RoleRu, c.RoleEn)})
				}
			case job == "director" || job == "writer" || job == "screenplay" || job == "creator":
				role := job
				if role == "screenplay" {
					role = "writer"
				}
				if k := role + strconv.Itoa(c.TMDB); !seen[k] {
					seen[k] = true
					makers = append(makers, Person{c.TMDB, name(c.Ru, c.En), c.Photo, role})
				}
			}
		}
		return actors, makers, len(actors)+len(makers) > 0
	}
	return nil, nil, false
}

// Work: one of a person's titles in KinoDB, as their filmography lists it — the title's TMDB id, its names and list
// look, and what they were there: an actor (whom they played) or a director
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

// PersonCard: a person as KinoDB knows them (no biography: the aggregator gives none)
type PersonCard struct {
	Name, Photo, Birth string
}

// Works: a person's titles by their TMDB id — those whose credits KinoDB has (a title without them yet is not here:
// a filmography from it alone is short); false — KinoDB off, or no such person here
func Works(ctx context.Context, tmdb int) (PersonCard, []Work, bool) {
	m := current.Load()
	if m == nil || tmdb <= 0 {
		return PersonCard{}, nil, false
	}
	return m.db.Works(ctx, tmdb)
}

func (d *DB) Works(ctx context.Context, tmdb int) (PersonCard, []Work, bool) {
	var p int64
	var ru, en string
	var card PersonCard
	if err := d.db.QueryRowContext(ctx, `SELECT id, ru, en, photo, birth FROM persons WHERE tmdb = ?`, tmdb).
		Scan(&p, &ru, &en, &card.Photo, &card.Birth); err != nil {
		return PersonCard{}, nil, false
	}
	card.Name = ru
	if card.Name == "" {
		card.Name = en
	}
	rows, err := d.db.QueryContext(ctx, `SELECT t.kind, i.val, t.ru, t.en, t.orig, t.year, t.poster, t.rating, t.votes, c.job, c.role_ru, c.role_en
FROM credits c JOIN titles t ON t.id = c.title JOIN ids i ON i.title = t.id AND i.sys = 'tmdb:' || t.kind
WHERE c.person = ? AND t.merged_into = 0 AND t.deleted = 0 AND t.kind != ''
ORDER BY t.votes DESC`, p)
	if err != nil {
		return card, nil, false
	}
	defer rows.Close()
	out := []Work{}
	seen := map[string]bool{}
	for rows.Next() {
		var w Work
		var val, roleRu, roleEn string
		if rows.Scan(&w.Kind, &val, &w.Ru, &w.En, &w.Orig, &w.Year, &w.Poster, &w.Rating, &w.Votes, &w.Job, &roleRu, &roleEn) != nil {
			continue
		}
		w.TMDB, _ = strconv.Atoi(val)
		w.Job = strings.ToLower(w.Job)
		key := w.Job + "/" + w.Kind + "/" + val
		if w.TMDB <= 0 || seen[key] {
			continue
		}
		seen[key] = true
		w.Role = strings.TrimSpace(roleRu)
		if w.Role == "" {
			w.Role = strings.TrimSpace(roleEn)
		}
		out = append(out, w)
	}
	return card, out, rows.Err() == nil
}
