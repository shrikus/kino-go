package kinodb

// Markers: where a film's or an episode's intro, recap and end credits are — the player's «Пропустить заставку». Asked
// of the master database when a title is played (a series' whole season in one request), kept with the title; a
// title it has none for is noted and asked again after a week (they are added over time).
//
//	GET /m/kinodb/markers?tmdb=&kp=&kind=movie|tv&season=&episode=&duration=   -> {"intro": [from, to], "recap": [...],
//	    "credits": [...], "preview": [...]} in seconds (a part not known: absent); {} — none known
//	GET /m/kinodb/markers/warm?items=1399:2,kp-123:1   a series' seasons asked ahead (the next one of an episode played,
//	    the ones of «Продолжить просмотр»): answered at once, fetched behind one at a time; a season asked within a
//	    week — not again

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

const markersSchema = `
CREATE TABLE IF NOT EXISTS markers (
	title   INTEGER NOT NULL REFERENCES titles(id),
	season  INTEGER NOT NULL,  -- 0 and 0: a film
	episode INTEGER NOT NULL,
	intro_s REAL NOT NULL DEFAULT 0, intro_e REAL NOT NULL DEFAULT 0,
	recap_s REAL NOT NULL DEFAULT 0, recap_e REAL NOT NULL DEFAULT 0,
	credits_s REAL NOT NULL DEFAULT 0, credits_e REAL NOT NULL DEFAULT 0,
	preview_s REAL NOT NULL DEFAULT 0, preview_e REAL NOT NULL DEFAULT 0,
	at      INTEGER NOT NULL,  -- asked (none known: all 0)
	PRIMARY KEY (title, season, episode)
) WITHOUT ROWID;
CREATE TRIGGER IF NOT EXISTS markers_new_changed AFTER INSERT ON markers BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
CREATE TRIGGER IF NOT EXISTS markers_changed AFTER UPDATE OF at ON markers WHEN NEW.at != OLD.at BEGIN
	UPDATE titles SET changed = unixepoch() WHERE id = NEW.title;
END;
`

// Marks: one film's or episode's parts, in seconds (0 and 0: not known)
type Marks struct {
	Season  int        `json:"season,omitempty"`
	Episode int        `json:"episode,omitempty"`
	Intro   [2]float64 `json:"intro"`
	Recap   [2]float64 `json:"recap"`
	Credits [2]float64 `json:"credits"`
	Preview [2]float64 `json:"preview"`
	At      int64      `json:"at"`
}

func (k Marks) none() bool {
	return k.Intro[1] == 0 && k.Recap[1] == 0 && k.Credits[0] == 0 && k.Preview[1] == 0
}

// PutMarks: markers asked at k.At (an older ask than the kept one changes nothing)
func (d *DB) PutMarks(ctx context.Context, t int64, k Marks) (bool, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	res, err := d.db.ExecContext(ctx, `INSERT INTO markers (title, season, episode, intro_s, intro_e, recap_s, recap_e, credits_s,
	credits_e, preview_s, preview_e, at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(title, season, episode) DO UPDATE SET intro_s = excluded.intro_s, intro_e = excluded.intro_e,
	recap_s = excluded.recap_s, recap_e = excluded.recap_e, credits_s = excluded.credits_s, credits_e = excluded.credits_e,
	preview_s = excluded.preview_s, preview_e = excluded.preview_e, at = excluded.at WHERE excluded.at > markers.at`,
		t, k.Season, k.Episode, k.Intro[0], k.Intro[1], k.Recap[0], k.Recap[1], k.Credits[0], k.Credits[1], k.Preview[0], k.Preview[1], k.At)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

// AllMarks: a title's markers (the sync)
func (d *DB) AllMarks(ctx context.Context, t int64) ([]Marks, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT season, episode, intro_s, intro_e, recap_s, recap_e, credits_s, credits_e,
	preview_s, preview_e, at FROM markers WHERE title = ? ORDER BY season, episode`, t)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Marks
	for rows.Next() {
		var k Marks
		if rows.Scan(&k.Season, &k.Episode, &k.Intro[0], &k.Intro[1], &k.Recap[0], &k.Recap[1], &k.Credits[0], &k.Credits[1],
			&k.Preview[0], &k.Preview[1], &k.At) == nil {
			out = append(out, k)
		}
	}
	return out, rows.Err()
}

// handleMarkers: a film's or an episode's markers for the player — kept ones, else asked for now (a few seconds)
func (m *Module) handleMarkers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	tmdb, _ := strconv.Atoi(q.Get("tmdb"))
	kp, _ := strconv.Atoi(q.Get("kp"))
	season, _ := strconv.Atoi(q.Get("season"))
	episode, _ := strconv.Atoi(q.Get("episode"))
	dur, _ := strconv.ParseFloat(q.Get("duration"), 64)
	kind := q.Get("kind")
	if kind != "tv" {
		kind, season, episode = "movie", 0, 0
	}
	ctx := r.Context()
	var t int64
	if tmdb > 0 {
		t, _ = m.resolve(ctx, TMDB(kind, tmdb))
	}
	if t == 0 && kp > 0 {
		t, _ = m.resolve(ctx, KP(kp))
	}
	out := map[string]any{}
	if t == 0 {
		core.WriteJSON(w, 200, out)
		return
	}
	k, ok := m.marks(ctx, t, season, episode)
	if !ok || (k.none() && time.Since(time.Unix(k.At, 0)) > 7*24*time.Hour) {
		if ask(ctx, 6*time.Second, func(ctx context.Context, s Source) error { return s.Marks(ctx, t, kind, season, int64(dur*1000)) }) {
			k, ok = m.marks(ctx, t, season, episode)
		}
	}
	if ok {
		for name, p := range map[string][2]float64{"intro": k.Intro, "recap": k.Recap, "credits": k.Credits, "preview": k.Preview} {
			if p[1] > p[0] || (name == "credits" && p[0] > 0) {
				out[name] = p
			}
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=600")
	core.WriteJSON(w, 200, out)
}

// asked: a series' season was asked of the aggregator within a week (its markers or none) — kept in markers_asked
func (d *DB) asked(ctx context.Context, t int64, season int) bool {
	var at int64
	d.db.QueryRowContext(ctx, `SELECT at FROM markers_asked WHERE title = ? AND season = ?`, t, season).Scan(&at)
	return time.Since(time.Unix(at, 0)) < 7*24*time.Hour
}

func (d *DB) noteAsked(ctx context.Context, t int64, season int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.db.ExecContext(ctx, `INSERT INTO markers_asked (title, season, at) VALUES (?, ?, ?)
ON CONFLICT(title, season) DO UPDATE SET at = excluded.at`, t, season, time.Now().Unix())
}

var warming sync.Mutex // one warm at a time: the next ones wait (a second device's day comes after the first's)

func (m *Module) handleWarm(w http.ResponseWriter, r *http.Request) {
	type want struct {
		t      int64
		season int
	}
	var list []want
	for n, it := range strings.Split(r.URL.Query().Get("items"), ",") {
		id, s, ok := strings.Cut(strings.TrimSpace(it), ":")
		season, _ := strconv.Atoi(s)
		if !ok || season <= 0 || n >= 40 {
			continue
		}
		if t := m.seriesOf(r.Context(), id); t > 0 && !m.db.asked(r.Context(), t, season) {
			list = append(list, want{t, season})
		}
	}
	core.WriteJSON(w, 200, map[string]int{"asked": len(list)})
	if len(list) == 0 || theSource() == nil {
		return
	}
	go func() {
		warming.Lock()
		defer warming.Unlock()
		for _, x := range list {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			if s := theSource(); s != nil && !m.db.asked(ctx, x.t, x.season) {
				s.Marks(ctx, x.t, "tv", x.season, 0)
			}
			cancel()
		}
	}()
}

func (d *DB) marks(ctx context.Context, t int64, season, episode int) (Marks, bool) {
	k := Marks{Season: season, Episode: episode}
	err := d.db.QueryRowContext(ctx, `SELECT intro_s, intro_e, recap_s, recap_e, credits_s, credits_e, preview_s, preview_e, at
FROM markers WHERE title = ? AND season = ? AND episode = ?`, t, season, episode).Scan(&k.Intro[0], &k.Intro[1], &k.Recap[0],
		&k.Recap[1], &k.Credits[0], &k.Credits[1], &k.Preview[0], &k.Preview[1], &k.At)
	return k, err == nil
}

func (m *Module) marks(ctx context.Context, t int64, season, episode int) (Marks, bool) {
	return m.db.marks(ctx, t, season, episode)
}
