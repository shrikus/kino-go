package trackers

// What the index keeps: films and series (an adult tracker's: its own sections) — not books, music, games or
// software. A release of a section outside the indexed ones is not stored; one of no known section (RuTor's search
// names none) is, unless its title says it is a book or music. A daily routine drops what got in anyway (gathered
// before the rule, a section's set changed in the config), and KinoDB's pages of releases gone.

import (
	"context"
	"regexp"
	"strings"
	"time"
)

// nonVideoTitle: a title that is plainly no film: e-books, comics, audio books, music, software. MP3 is often typed in
// Cyrillic (МР3); Go's \b knows only ASCII letters, so the word's edges are spelled out.
var nonVideoTitle = regexp.MustCompile(`(?i)(?:^|[^\p{L}\p{N}_])(?:fb2|epub|pdf|djvu|mobi|azw3|[mм][pр]3|flac|ape|alac|m4b|cbr|cbz|wav|aiff?|dsd|dsf|dff|ogg)(?:[^\p{L}\p{N}_]|$)|аудиокниг|дискографи|discography`)

// gameTitle: a game or a program, whatever section it came in (SeleZen guesses a film of any title): "(2024) PC",
// "(2012) XBOX360", "/ 2024 / PC", "RePack от …", "+ Portable", "[v 1.2 + DLCs]"; PC and PS are often typed in Cyrillic (РС)
var gameTitle = regexp.MustCompile(`(?i)(?:\(\d{4}(?:-\d{4})?\)|/\s*\d{4}\s*/)\s*(?:\[[^\]]*\]\s*)?(?:[PР][CС]|Xbox(?:\s?(?:360|One|Series))?|[PР]S\s?[1-5]|PS\s?Vita|PlayStation(?:\s?\d)?|(?:Nintendo\s)?(?:Switch|Wii(?:\sU)?))(?:[\s|/,]|$)|\b(?:RePack|Portable)\s+(?:от|by)\s|\+\s*Portable(?:[\s|/,(\[]|$)|\[v\s?\d[^\]]*\+\s*DLC`)

// families: the Newznab families the tracker indexes (2 films, 5 TV; 6 an adult tracker's)
func (t *Tracker) families() map[int]bool {
	fam := map[int]bool{}
	for _, c := range t.indexCats {
		if c < customBase {
			fam[c/1000] = true
		}
	}
	return fam
}

// indexable: the releases the index keeps (a new slice: the caller's still goes to the searcher whole)
func (t *Tracker) indexable(rels []Release) []Release {
	fam := t.families()
	out := make([]Release, 0, len(rels))
	for _, r := range rels {
		if t.keeps(fam, r.Cat, r.Title) {
			out = append(out, r)
		}
	}
	return out
}

func (t *Tracker) keeps(fam map[int]bool, cat, title string) bool {
	if gameTitle.MatchString(title) {
		return false
	}
	if cat == "" {
		return !nonVideoTitle.MatchString(title)
	}
	for _, n := range t.cats[cat] {
		if fam[n/1000] {
			return true
		}
	}
	return false
}

// purgeNonVideo: the routine — the releases in the index it would not keep now, and KinoDB's pages of them
func (m *Module) purgeNonVideo(ctx context.Context) error {
	start := time.Now()
	total, err := m.purge(ctx)
	if total > 0 {
		m.h.Log().Info("index: not films or series dropped", "releases", total, "seconds", int(time.Since(start).Seconds()))
	}
	return err
}

func (m *Module) purge(ctx context.Context) (int, error) {
	if len(m.trackers) == 0 || m.trackers[0].index == nil {
		return 0, nil
	}
	db := m.trackers[0].index.db
	total := 0
	for _, t := range m.trackers {
		fam := t.families()
		var drop []string // the sections it does not keep
		for _, c := range t.info.Cats {
			if !t.keeps(fam, c.ID, "") {
				drop = append(drop, c.ID)
			}
		}
		if len(drop) > 0 {
			args := []any{t.ID()}
			for _, c := range drop {
				args = append(args, c)
			}
			// in batches: one statement over a million releases (and the full-text index's trigger for each) held the
			// database's writer long enough for a sync's import to give up (SQLITE_BUSY)
			q := `DELETE FROM trackers_releases WHERE rowid IN (SELECT rowid FROM trackers_releases WHERE tracker = ? AND cat IN (?` +
				strings.Repeat(",?", len(drop)-1) + `) LIMIT 500)`
			for {
				res, err := db.ExecContext(ctx, q, args...)
				if err != nil {
					return total, err
				}
				n, _ := res.RowsAffected()
				total += int(n)
				if n < 500 {
					break
				}
				time.Sleep(50 * time.Millisecond) // the other writers' turn
			}
		}
		// no section known: by the title
		rows, err := db.QueryContext(ctx, `SELECT rowid, title FROM trackers_releases WHERE tracker = ? AND cat = ''`, t.ID())
		if err != nil {
			return total, err
		}
		var ids []int64
		for rows.Next() {
			var id int64
			var title string
			if rows.Scan(&id, &title) == nil && !t.keeps(fam, "", title) {
				ids = append(ids, id)
			}
		}
		rows.Close()
		for _, id := range ids {
			db.ExecContext(ctx, `DELETE FROM trackers_releases WHERE rowid = ?`, id)
		}
		total += len(ids)
	}
	return total, nil
}
