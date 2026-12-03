package kinodb

// The release calendar and the series' schedules.
//
// The calendar: the films and series coming out in the next two months (kino-db takes it from the aggregator once
// a day; a KinoGo, from the master database) — their titles kept as any, the day each comes out kept apart. A series'
// schedule: its next episodes, asked of the source when a viewer's list or card wants it, kept twelve hours.
//
//	GET /m/kinodb/calendar?days=30&kind=movie|tv&known=1   the titles coming out, by day, the most voted first in a
//	                                               day (known: only those with a Russian name and a poster — the ones
//	                                               released here, not every festival short):
//	                                               [{"id": TMDB's number or "kp-…", "type", "title", "original"?,
//	                                               "year"?, "poster"?, "rating"?, "date"}]
//	GET /m/kinodb/next?ids=1399,kp-123             each series' next episode: {"1399": {"date", "s", "e", "name"?},
//	                                               "kp-123": {"ended": true}}
//	GET /m/kinodb/schedule?tmdb=&kp=               a series' episodes still to come: [{"s", "e", "name"?, "date"}]

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"kino-go/core"
)

const scheduleSchema = `
CREATE TABLE IF NOT EXISTS calendar (
	day   TEXT    NOT NULL,  -- 2026-12-05
	title INTEGER NOT NULL REFERENCES titles(id),
	kind  TEXT    NOT NULL,
	PRIMARY KEY (day, title)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS schedule (
	title   INTEGER NOT NULL REFERENCES titles(id),
	season  INTEGER NOT NULL,
	episode INTEGER NOT NULL,
	name_ru TEXT    NOT NULL DEFAULT '',
	name_en TEXT    NOT NULL DEFAULT '',
	day     TEXT    NOT NULL DEFAULT '',
	PRIMARY KEY (title, season, episode)
) WITHOUT ROWID;
`

const (
	calendarDays = 60
	scheduleKeep = 12 * time.Hour
)

// listItem: a title as the client's lists show it (TMDB's id, else Kinopoisk's "kp-…"; "" — neither)
func (m *Module) listItem(ctx context.Context, t int64) map[string]any {
	var kind, ru, en, orig, poster string
	var year int
	var rating float64
	if m.db.db.QueryRowContext(ctx, `SELECT kind, ru, en, orig, year, poster, rating FROM titles WHERE id = ?`, t).Scan(&kind, &ru, &en,
		&orig, &year, &poster, &rating) != nil {
		return nil
	}
	var id any
	ids, _ := m.db.IDs(ctx, t)
	for _, i := range ids {
		if i.Sys == "tmdb:"+kind {
			id, _ = strconv.Atoi(i.Val)
		}
	}
	for _, i := range ids {
		if id == nil && i.Sys == "kp" {
			id = "kp-" + i.Val
			if poster == "" {
				poster = "/m/ratings/kp/poster/" + i.Val
			}
		}
	}
	title := ru
	if title == "" {
		title = en
	}
	if id == nil || title == "" || (kind != "movie" && kind != "tv") {
		return nil
	}
	it := map[string]any{"id": id, "type": kind, "title": title}
	if orig != "" && orig != title {
		it["original"] = orig
	}
	if year > 0 {
		it["year"] = strconv.Itoa(year)
	}
	if poster != "" {
		it["poster"] = poster
	}
	if rating > 0 {
		it["rating"] = rating
	}
	return it
}

func (m *Module) handleCalendar(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if v, ok := core.ViewerOf(ctx); ok && v.Kids { // a children's profile: the calendar is not sorted for them
		core.WriteJSON(w, 200, []any{})
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > calendarDays {
		days = 30
	}
	kind := r.URL.Query().Get("kind")
	from := time.Now().Format("2006-01-02")
	to := time.Now().AddDate(0, 0, days).Format("2006-01-02")
	rows, err := m.db.db.QueryContext(ctx, `SELECT c.day, c.title FROM calendar c JOIN titles t ON t.id = c.title
WHERE c.day >= ? AND c.day <= ? AND (? = '' OR c.kind = ?) AND t.deleted = 0 AND t.merged_into = 0
ORDER BY c.day, t.votes DESC LIMIT 400`, from, to, kind, kind)
	if err != nil {
		core.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	type row struct {
		day string
		t   int64
	}
	var list []row
	for rows.Next() {
		var x row
		if rows.Scan(&x.day, &x.t) == nil {
			list = append(list, x)
		}
	}
	rows.Close()
	known := r.URL.Query().Get("known") == "1"
	out := []map[string]any{}
	for _, x := range list {
		if it := m.listItem(ctx, x.t); it != nil {
			if known && (it["poster"] == nil || !cyrillic(it["title"].(string))) {
				continue
			}
			it["date"] = x.day
			out = append(out, it)
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=600")
	core.WriteJSON(w, 200, out)
}

// cyrillic: a name in Russian letters (a title translated: released here)
func cyrillic(s string) bool {
	for _, c := range s {
		if c >= 'а' && c <= 'я' || c >= 'А' && c <= 'Я' || c == 'ё' || c == 'Ё' {
			return true
		}
	}
	return false
}

// --- the series' schedules

type nextEp struct {
	Date  string `json:"date,omitempty"`
	S     int    `json:"s,omitempty"`
	E     int    `json:"e,omitempty"`
	Name  string `json:"name,omitempty"`
	Ended bool   `json:"ended,omitempty"`
}

// seriesOf: a client's id of a series ("1399", "kp-123") as KinoDB's title (0 — not here)
func (m *Module) seriesOf(ctx context.Context, id string) int64 {
	var t int64
	if kp, ok := strings.CutPrefix(id, "kp-"); ok {
		if n, err := strconv.Atoi(kp); err == nil {
			t, _ = m.resolve(ctx, KP(n))
		}
	} else if n, err := strconv.Atoi(id); err == nil {
		t, _ = m.resolve(ctx, TMDB("tv", n))
	}
	return t
}

// schedule: a series' episodes to come — kept ones while fresh, else asked of the source now
func (m *Module) schedule(ctx context.Context, t int64) ([]nextEp, error) {
	_, at, _ := m.db.Schedule(ctx, t, false)
	if time.Since(time.Unix(at, 0)) > scheduleKeep {
		ask(ctx, 6*time.Second, func(ctx context.Context, s Source) error { return s.Schedule(ctx, t) })
	}
	list, _, err := m.db.Schedule(ctx, t, false)
	out := make([]nextEp, 0, len(list))
	for _, e := range list {
		name := e.NameRu
		if name == "" {
			name = e.NameEn
		}
		out = append(out, nextEp{S: e.S, E: e.E, Name: name, Date: e.Date})
	}
	return out, err
}

// ended: the series is over (its card's status)
func (m *Module) ended(ctx context.Context, t int64) bool {
	c, ok, err := m.db.Card(ctx, t)
	return err == nil && ok && (c.Status == "Ended" || c.Status == "Canceled")
}

func (m *Module) handleNext(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	out := map[string]nextEp{}
	for n, id := range strings.Split(r.URL.Query().Get("ids"), ",") {
		id = strings.TrimSpace(id)
		if id == "" || n >= 100 {
			continue
		}
		t := m.seriesOf(ctx, id)
		if t == 0 {
			continue
		}
		list, err := m.schedule(ctx, t)
		switch {
		case err == nil && len(list) > 0:
			out[id] = list[0]
		case m.ended(ctx, t):
			out[id] = nextEp{Ended: true}
		}
	}
	core.WriteJSON(w, 200, out)
}
