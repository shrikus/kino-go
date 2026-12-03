package kinodb

// Where what KinoDB has not got yet comes from. KinoDB itself fetches nothing: on a KinoGo it is the master database
// (remote.go: a replica). None — what is here only.

import (
	"context"
	"sync/atomic"
	"time"
)

// Source: what fills KinoDB's gaps when they are asked for
type Source interface {
	// Title: a title not here, by an id of it — made (0: no one knows it)
	Title(ctx context.Context, i ID) (int64, error)
	// Credits: a title's people
	Credits(ctx context.Context, t int64) error
	// Seasons: a series' list of seasons
	Seasons(ctx context.Context, t int64) error
	// Episodes: a season's episodes
	Episodes(ctx context.Context, t int64, n int) error
	// Marks: a film's markers, or a series' season's (every episode of it); durationMS — the file's, when known
	Marks(ctx context.Context, t int64, kind string, season int, durationMS int64) error
	// Schedule: a series' episodes to come
	Schedule(ctx context.Context, t int64) error
}

type sourceBox struct{ s Source }

var source atomic.Pointer[sourceBox]

// SetSource: what fills KinoDB's gaps (nil — nothing: what is here only)
func SetSource(s Source) {
	if s == nil {
		source.Store(nil)
		return
	}
	source.Store(&sourceBox{s})
}

func theSource() Source {
	if b := source.Load(); b != nil {
		return b.s
	}
	return nil
}

// SchedEp: a series' episode to come, as the schedule keeps it
type SchedEp struct {
	S      int    `json:"s"`
	E      int    `json:"e"`
	NameRu string `json:"name_ru,omitempty"`
	NameEn string `json:"name_en,omitempty"`
	Date   string `json:"date"`
}

// PutSchedule: a series' episodes to come, as asked at at (the ones kept before replaced)
func (d *DB) PutSchedule(ctx context.Context, t int64, list []SchedEp, at int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM schedule WHERE title = ?`, t); err != nil {
		return err
	}
	for _, e := range list {
		if _, err := tx.ExecContext(ctx, `INSERT OR REPLACE INTO schedule (title, season, episode, name_ru, name_en, day) VALUES (?,?,?,?,?,?)`,
			t, e.S, e.E, e.NameRu, e.NameEn, e.Date); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE titles SET schedule_at = ? WHERE id = ?`, at, t); err != nil {
		return err
	}
	return tx.Commit()
}

// Schedule: a series' episodes kept (from today on: all — past too) and when they were asked (0: never)
func (d *DB) Schedule(ctx context.Context, t int64, all bool) ([]SchedEp, int64, error) {
	var at int64
	d.db.QueryRowContext(ctx, `SELECT schedule_at FROM titles WHERE id = ?`, t).Scan(&at)
	from := time.Now().Format("2006-01-02")
	if all {
		from = ""
	}
	rows, err := d.db.QueryContext(ctx, `SELECT season, episode, name_ru, name_en, day FROM schedule
WHERE title = ? AND day >= ? ORDER BY day, season, episode`, t, from)
	if err != nil {
		return nil, at, err
	}
	defer rows.Close()
	var out []SchedEp
	for rows.Next() {
		var e SchedEp
		if rows.Scan(&e.S, &e.E, &e.NameRu, &e.NameEn, &e.Date) == nil {
			out = append(out, e)
		}
	}
	return out, at, rows.Err()
}

// PutCalendar: the titles coming out on a day, of a kind (the day's ones before replaced; the days past dropped)
func (d *DB) PutCalendar(ctx context.Context, day, kind string, titles []int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	tx, err := d.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar WHERE day = ? AND kind = ?`, day, kind); err != nil {
		return err
	}
	for _, t := range titles {
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO calendar (day, title, kind) VALUES (?, ?, ?)`, day, t, kind); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM calendar WHERE day < ?`, time.Now().Format("2006-01-02")); err != nil {
		return err
	}
	return tx.Commit()
}

// CalendarDay: a day's titles of the calendar, as KinoDB ids (the master publishes them)
type CalendarDay struct {
	Day  string   `json:"day"`
	Kind string   `json:"kind"`
	UIDs []string `json:"uids"`
}

// Calendar: the calendar kept, day by day (from today)
func (d *DB) Calendar(ctx context.Context) ([]CalendarDay, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT c.day, c.kind, t.uid FROM calendar c JOIN titles t ON t.id = c.title
WHERE c.day >= ? ORDER BY c.day, c.kind`, time.Now().Format("2006-01-02"))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CalendarDay
	for rows.Next() {
		var day, kind, uid string
		if rows.Scan(&day, &kind, &uid) != nil {
			continue
		}
		if n := len(out); n == 0 || out[n-1].Day != day || out[n-1].Kind != kind {
			out = append(out, CalendarDay{Day: day, Kind: kind})
		}
		out[len(out)-1].UIDs = append(out[len(out)-1].UIDs, uid)
	}
	return out, rows.Err()
}

// ask: a gap filled by the source now, within d (the viewer waits for it); false — no source, or it failed
func ask(ctx context.Context, d time.Duration, f func(ctx context.Context, s Source) error) bool {
	s := theSource()
	if s == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, d)
	defer cancel()
	return f(ctx, s) == nil
}
