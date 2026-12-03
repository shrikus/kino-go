package kinodb

// Seasons and episodes of KinoDB's series: their Russian names and descriptions, air dates, stills. The aggregator
// gives a series' seasons one request and a season's episodes one more (no batch, no feed); kino-db asks for them,
// and a season opened here is taken from the master database at once (Source) and kept.

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"time"
)

var errNoRows = sql.ErrNoRows

const seasonsSchema = `
CREATE TABLE IF NOT EXISTS seasons (
	title    INTEGER NOT NULL REFERENCES titles(id),
	n        INTEGER NOT NULL,
	name_ru  TEXT    NOT NULL DEFAULT '',
	name_en  TEXT    NOT NULL DEFAULT '',
	about_ru TEXT    NOT NULL DEFAULT '',
	about_en TEXT    NOT NULL DEFAULT '',
	episodes INTEGER NOT NULL DEFAULT 0,  -- how many the series' list says
	air_date TEXT    NOT NULL DEFAULT '',
	poster   TEXT    NOT NULL DEFAULT '',  -- TMDB's path
	at       INTEGER NOT NULL DEFAULT 0,   -- its episodes fetched (0 — not yet)
	PRIMARY KEY (title, n)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS episodes (
	title    INTEGER NOT NULL REFERENCES titles(id),
	season   INTEGER NOT NULL,
	n        INTEGER NOT NULL,
	name_ru  TEXT    NOT NULL DEFAULT '',
	name_en  TEXT    NOT NULL DEFAULT '',
	about_ru TEXT    NOT NULL DEFAULT '',
	about_en TEXT    NOT NULL DEFAULT '',
	air_date TEXT    NOT NULL DEFAULT '',
	runtime  INTEGER NOT NULL DEFAULT 0,
	still    TEXT    NOT NULL DEFAULT '',
	rating   REAL    NOT NULL DEFAULT 0,
	PRIMARY KEY (title, season, n)
) WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS titles_seasons_changed AFTER UPDATE OF seasons_at ON titles
WHEN NEW.seasons_at != OLD.seasons_at BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.id;
END;
CREATE TRIGGER IF NOT EXISTS seasons_changed AFTER UPDATE OF at ON seasons WHEN NEW.at != OLD.at BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
`

// Season: one of a series' seasons as the sync hands it (its episodes when fetched: At > 0)
type Season struct {
	N        int       `json:"n"`
	NameRu   string    `json:"name_ru,omitempty"`
	NameEn   string    `json:"name_en,omitempty"`
	AboutRu  string    `json:"about_ru,omitempty"`
	AboutEn  string    `json:"about_en,omitempty"`
	Count    int       `json:"episodes,omitempty"`
	AirDate  string    `json:"air_date,omitempty"`
	Poster   string    `json:"poster,omitempty"`
	At       int64     `json:"at,omitempty"`
	Episodes []Episode `json:"list,omitempty"`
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

// PutSeasons: a series' list of seasons, fetched at (an older fetch than the kept one changes nothing); a season's
// episodes kept as they are
func (d *DB) PutSeasons(ctx context.Context, t int64, list []Season, at int64) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var kept int64
	if err := tx.QueryRowContext(ctx, `SELECT seasons_at FROM titles WHERE id = ?`, t).Scan(&kept); err != nil {
		return false, err
	}
	if at <= kept {
		return false, nil
	}
	for _, s := range list {
		if _, err := tx.ExecContext(ctx, `INSERT INTO seasons (title, n, name_ru, name_en, about_ru, about_en, episodes, air_date, poster)
VALUES (?,?,?,?,?,?,?,?,?) ON CONFLICT(title, n) DO UPDATE SET name_ru = excluded.name_ru, name_en = excluded.name_en,
	about_ru = excluded.about_ru, about_en = excluded.about_en, episodes = excluded.episodes, air_date = excluded.air_date,
	poster = excluded.poster`, t, s.N, s.NameRu, s.NameEn, s.AboutRu, s.AboutEn, s.Count, s.AirDate, s.Poster); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET seasons_at = ? WHERE id = ?`, at, t); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// PutEpisodes: a season's episodes, whole, fetched at (an older fetch changes nothing; the season made when the list
// has not come yet)
func (d *DB) PutEpisodes(ctx context.Context, t int64, n int, list []Episode, at int64) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()
	var kept int64
	err = tx.QueryRowContext(ctx, `SELECT at FROM seasons WHERE title = ? AND n = ?`, t, n).Scan(&kept)
	if errors.Is(err, errNoRows) {
		if _, err := tx.ExecContext(ctx, `INSERT INTO seasons (title, n, episodes) VALUES (?, ?, ?)`, t, n, len(list)); err != nil {
			return false, err
		}
	} else if err != nil {
		return false, err
	}
	if at <= kept {
		return false, nil
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM episodes WHERE title = ? AND season = ?`, t, n); err != nil {
		return false, err
	}
	for _, e := range list {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO episodes (title, season, n, name_ru, name_en, about_ru, about_en,
	air_date, runtime, still, rating) VALUES (?,?,?,?,?,?,?,?,?,?,?)`, t, n, e.N, e.NameRu, e.NameEn, e.AboutRu, e.AboutEn,
			e.AirDate, e.Runtime, e.Still, e.Rating); err != nil {
			return false, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE seasons SET at = ? WHERE title = ? AND n = ?`, at, t, n); err != nil {
		return false, err
	}
	return true, tx.Commit()
}

// Seasons: a series' seasons (with their episodes when withEpisodes), when the list was fetched (0 — not yet)
func (d *DB) Seasons(ctx context.Context, t int64, withEpisodes bool) ([]Season, int64, error) {
	var at int64
	if err := d.db.QueryRowContext(ctx, `SELECT seasons_at FROM titles WHERE id = ?`, t).Scan(&at); err != nil {
		return nil, 0, err
	}
	rows, err := d.db.QueryContext(ctx, `SELECT n, name_ru, name_en, about_ru, about_en, episodes, air_date, poster, at
FROM seasons WHERE title = ? ORDER BY n`, t)
	if err != nil {
		return nil, 0, err
	}
	var out []Season
	for rows.Next() {
		var s Season
		if rows.Scan(&s.N, &s.NameRu, &s.NameEn, &s.AboutRu, &s.AboutEn, &s.Count, &s.AirDate, &s.Poster, &s.At) == nil {
			out = append(out, s)
		}
	}
	rows.Close()
	if withEpisodes {
		for i := range out {
			if out[i].At > 0 {
				if out[i].Episodes, err = d.episodes(ctx, t, out[i].N); err != nil {
					return nil, 0, err
				}
			}
		}
	}
	return out, at, nil
}

func (d *DB) episodes(ctx context.Context, t int64, n int) ([]Episode, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT n, name_ru, name_en, about_ru, about_en, air_date, runtime, still, rating
FROM episodes WHERE title = ? AND season = ? ORDER BY n`, t, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Episode{}
	for rows.Next() {
		var e Episode
		if rows.Scan(&e.N, &e.NameRu, &e.NameEn, &e.AboutRu, &e.AboutEn, &e.AirDate, &e.Runtime, &e.Still, &e.Rating) == nil {
			out = append(out, e)
		}
	}
	return out, rows.Err()
}

// seasonOf: a season's episodes and its name, when fetched (at 0 — not yet)
func (d *DB) seasonOf(ctx context.Context, t int64, n int) ([]Episode, string, string, int64, error) {
	var ru, en string
	var at int64
	err := d.db.QueryRowContext(ctx, `SELECT name_ru, name_en, at FROM seasons WHERE title = ? AND n = ?`, t, n).Scan(&ru, &en, &at)
	if errors.Is(err, errNoRows) || at == 0 {
		return nil, ru, en, 0, nil
	}
	if err != nil {
		return nil, "", "", 0, err
	}
	eps, err := d.episodes(ctx, t, n)
	return eps, ru, en, at, err
}

// --- from the aggregator

// SeasonEpisodes: a season of a series by TMDB's or Kinopoisk's id from KinoDB — asked for now when not here yet (a
// few seconds at most) and kept; false — KinoDB has not got it (the card's own source then)
func SeasonEpisodes(ctx context.Context, tmdb, kp, n int) (name string, eps []Episode, ok bool) {
	m := current.Load()
	if m == nil {
		return "", nil, false
	}
	var t int64
	if tmdb > 0 {
		t, _ = m.resolve(ctx, TMDB("tv", tmdb))
	}
	if t == 0 && kp > 0 {
		t, _ = m.resolve(ctx, KP(kp))
	}
	if t == 0 {
		return "", nil, false
	}
	list, ru, en, at, err := m.db.seasonOf(ctx, t, n)
	if err == nil && at == 0 && ask(ctx, 5*time.Second, func(ctx context.Context, s Source) error { return s.Episodes(ctx, t, n) }) {
		list, ru, en, at, err = m.db.seasonOf(ctx, t, n)
	}
	if err != nil || at == 0 || len(list) == 0 {
		return "", nil, false
	}
	if ru == "" {
		ru = en
	}
	if ru == "" {
		ru = "Сезон " + strconv.Itoa(n)
	}
	return ru, list, true
}
