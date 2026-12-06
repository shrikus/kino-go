package kinodb

import (
	"context"
	"encoding/json"
	"testing"
	"time"
)

// pass: everything a changed after (since, after) into b; how many changed something there, the cursor after
func pass(t *testing.T, a, b *DB, since, after int64) (int, int64, int64) {
	t.Helper()
	total := 0
	for {
		list, s, af, err := a.Export(context.Background(), since, after, 2)
		ok(t, err)
		n, err := b.Import(context.Background(), list)
		ok(t, err)
		total += n
		since, after = s, af
		if len(list) < 2 {
			return total, since, after
		}
	}
}

// TestSync: titles go from one server's KinoDB to another's — ids, KinoDB id, card, names, deleted, merged — and
// what comes back unchanged changes nothing there (no titles handed back and forth)
func TestSync(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour // every change at once in a test
	ctx := context.Background()
	a, b := testDB(t), testDB(t)

	dune := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 438631), KP(409424), IMDb("tt1160419"))
	putTest(t, a, dune, `{"has_kinoapi":true,"tmdb":438631}`, 100, 0)
	ok(t, a.Names(ctx, dune, "Дюна", "Dune", "Dune", 2021, 900, 100))
	ok(t, a.Look(ctx, dune, "/dune.jpg", 7.7))
	gone := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 1))
	a.db.Exec(`UPDATE titles SET deleted = 50 WHERE id = ?`, gone)
	old := lnk(t, a, "kp", prioKP, "movie", KP(777))
	oldUID := uidOf(t, a, old)
	lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 5), KP(777)) // merges the Kinopoisk-only one into it

	n, since, after := pass(t, a, b, 0, 0)
	if n == 0 {
		t.Fatal("nothing taken")
	}
	bd := res(t, b, KP(409424))
	if bd == 0 || res(t, b, TMDB("movie", 438631)) != bd || uidOf(t, b, bd) != uidOf(t, a, dune) {
		t.Fatal("the title or its KinoDB id not taken")
	}
	if tt := title(t, b, bd); tt.Ru != "Дюна" || tt.Year != 2021 {
		t.Fatalf("names: %+v", tt)
	}
	if c, found, _ := b.Card(ctx, bd); !found || c.TMDB != 438631 || srcAt(t, b, bd, "kinoapi") != 100 {
		t.Fatalf("card: %+v", c)
	}
	if title(t, b, res(t, b, TMDB("movie", 1))).Deleted == 0 {
		t.Fatal("deleted not taken")
	}
	if byUID(t, b, oldUID) != res(t, b, TMDB("movie", 5)) {
		t.Fatal("a merged title's KinoDB id does not lead to the one it was merged into")
	}

	// b hands it all back: nothing changes in a, and a's own cursor stays
	if n, _, _ := pass(t, b, a, 0, 0); n != 0 {
		t.Fatalf("the echo changed %d titles", n)
	}
	// a newer card in a goes over; an older one from b does not
	putTest(t, a, dune, `{"has_kinoapi":true,"tmdb":438631,"title_ru":"v2"}`, 200, 0)
	ok(t, a.Names(ctx, dune, "Дюна: Часть первая", "", "", 0, 0, 200))
	a.db.Exec(`UPDATE titles SET changed = changed + 10, edited = edited + 10 WHERE id = ?`, dune) // a later second
	if n, _, _ := pass(t, a, b, since, after); n != 1 {
		t.Fatalf("the change: %d", n)
	}
	if tt := title(t, b, bd); tt.Ru != "Дюна: Часть первая" {
		t.Fatalf("newer names not taken: %+v", tt)
	}
	// b made the same title on its own (another KinoDB id): found by its ids, a's id an alias there
	c := testDB(t)
	mine := lnk(t, c, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 438631))
	pass(t, a, c, 0, 0)
	if res(t, c, KP(409424)) != mine || byUID(t, c, uidOf(t, a, dune)) != mine {
		t.Fatal("not found by its ids, or a's KinoDB id not an alias")
	}
	if g, _ := c.Glued(ctx); len(g) != 0 {
		t.Fatal("glued")
	}
}

// TestSyncGuards: a card from a clock ahead is not believed; a merge handed before its title waits for it
func TestSyncGuards(t *testing.T) {
	ctx := context.Background()
	b := testDB(t)
	x := lnk(t, b, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 9))
	putTest(t, b, x, `{"has_kinoapi":true,"title_ru":"v1"}`, 100, 0)
	ok(t, b.Names(ctx, x, "Наше", "", "", 2000, 1, 100))
	uid := uidOf(t, b, x)
	future := time.Now().Add(48 * time.Hour).Unix()
	_, err := b.Import(ctx, []syncTitle{{UID: uid, Kind: "movie", Ru: "Чужое", IDs: []syncID{{"tmdb:movie", "9", 3}},
		Card: []byte(`{"has_kinoapi":true,"title_ru":"v2"}`), CardAt: future, Deleted: future}})
	ok(t, err)
	if tt := title(t, b, x); tt.Ru != "Наше" || tt.Deleted != 0 {
		t.Fatalf("a card from the future believed: %+v", tt)
	}
	// a merged title first, the one it leads to in a later take
	_, err = b.Import(ctx, []syncTitle{{UID: "0000000000000001", Merged: "0000000000000002", Kind: "movie"}})
	ok(t, err)
	if byUID(t, b, "0000000000000001") != 0 {
		t.Fatal("led somewhere before its title came")
	}
	_, err = b.Import(ctx, []syncTitle{{UID: "0000000000000002", Kind: "movie", IDs: []syncID{{"tmdb:movie", "10", 3}}}})
	ok(t, err)
	if to := res(t, b, TMDB("movie", 10)); to == 0 || byUID(t, b, "0000000000000001") != to {
		t.Fatal("the waiting merge not made when its title came")
	}
}

// TestBackFromDeleted: a title found gone, named by the catalog again — alive and in the search
func TestBackFromDeleted(t *testing.T) {
	d := testDB(t)
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 77))
	d.db.Exec(`UPDATE titles SET deleted = 5, missing = 5 WHERE id = ?`, x)
	if lnk(t, d, "sync", prioKinoAPI, "movie", TMDB("movie", 77)); title(t, d, x).Deleted == 0 {
		t.Fatal("another server's mention brought it back (only a catalog's does)")
	}
	lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 77))
	if title(t, d, x).Deleted != 0 {
		t.Fatal("still deleted though the catalog names it")
	}
}

// TestSyncFillsGaps: a picture the other server has for the same card fills ours when we have none; ours stays
func TestSyncFillsGaps(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour
	ctx := context.Background()
	a, b := testDB(t), testDB(t)
	x := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 3))
	putTest(t, a, x, `{"has_kinoapi":true}`, 100, 0)
	ok(t, a.Names(ctx, x, "Три", "", "", 2000, 1, 100))
	pass(t, a, b, 0, 0)
	ok(t, a.Look(ctx, x, "/three.jpg", 7)) // a found its picture later, the card the same
	pass(t, a, b, 0, 0)
	var poster string
	b.db.QueryRow(`SELECT poster FROM titles WHERE id = ?`, res(t, b, TMDB("movie", 3))).Scan(&poster)
	if poster != "/three.jpg" {
		t.Fatalf("the picture not taken: %q", poster)
	}
	if n, _, _ := pass(t, b, a, 0, 0); n != 0 {
		t.Fatalf("the echo changed %d", n)
	}
	// more votes and their rating, the edit the same: taken; the echo of fewer changes nothing
	_, err := a.db.Exec(`UPDATE titles SET votes = 900, rating = 8.5 WHERE id = ?`, x)
	ok(t, err)
	pass(t, a, b, 0, 0)
	var votes int
	var rating float64
	b.db.QueryRow(`SELECT votes, rating FROM titles WHERE id = ?`, res(t, b, TMDB("movie", 3))).Scan(&votes, &rating)
	if votes != 900 || rating != 8.5 {
		t.Fatalf("more votes not taken: %d %v", votes, rating)
	}
	_, err = b.db.Exec(`UPDATE titles SET votes = 1000 WHERE id = ?`, res(t, b, TMDB("movie", 3)))
	ok(t, err)
	pass(t, a, b, 0, 0)
	b.db.QueryRow(`SELECT votes FROM titles WHERE id = ?`, res(t, b, TMDB("movie", 3))).Scan(&votes)
	if votes != 1000 {
		t.Fatalf("votes went down: %d", votes)
	}
}

// TestSyncLastEditWins: any edit goes over — a name, the picture, a deletion and back — the later one winning,
// whichever server made it; an older one changes nothing
func TestSyncLastEditWins(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour
	ctx := context.Background()
	a, b := testDB(t), testDB(t)
	x := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 4))
	ok(t, a.Names(ctx, x, "Старое", "", "", 2000, 1, 1))
	pass(t, a, b, 0, 0)
	y := res(t, b, TMDB("movie", 4))
	// b renames it later: a takes it
	ok(t, b.Names(ctx, y, "Новое", "", "", 2000, 1, 1))
	b.db.Exec(`UPDATE titles SET edited = edited + 100, changed = changed + 100 WHERE id = ?`, y)
	pass(t, b, a, 0, 0)
	if tt := title(t, a, x); tt.Ru != "Новое" {
		t.Fatalf("a later rename not taken: %+v", tt)
	}
	// a's older picture of before: b keeps its later state
	a.db.Exec(`UPDATE titles SET edited = 5, deleted = 7 WHERE id = ?`, x)
	pass(t, a, b, 0, 0)
	if title(t, b, y).Deleted != 0 {
		t.Fatal("an older deletion won")
	}
	// a deletion later: taken, out of the search; back later: taken
	a.db.Exec(`UPDATE titles SET edited = unixepoch() + 1000, deleted = 9, changed = unixepoch() + 10 WHERE id = ?`, x)
	pass(t, a, b, 0, 0)
	if title(t, b, y).Deleted == 0 {
		t.Fatal("a later deletion not taken")
	}
	var n int
	b.db.QueryRow(`SELECT COUNT(*) FROM titles_fts WHERE titles_fts MATCH 'новое'`).Scan(&n)
	if n != 0 {
		t.Fatal("a deleted title still found")
	}
	a.db.Exec(`UPDATE titles SET edited = unixepoch() + 2000, deleted = 0, changed = unixepoch() + 20 WHERE id = ?`, x)
	pass(t, a, b, 0, 0)
	if title(t, b, y).Deleted != 0 {
		t.Fatal("brought back not taken")
	}
	if n, _, _ := pass(t, b, a, 0, 0); n != 0 {
		t.Fatalf("the echo changed %d", n)
	}
}

// TestCredits: a title's people kept whole, a newer fetch over an older one, synced with the title; a person once
// (by TMDB's id) whatever titles they are in; found by name; merged titles keep them
func TestCredits(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour
	ctx := context.Background()
	a, b := testDB(t), testDB(t)
	x := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 550))
	y := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 807))
	pitt := Credit{TMDB: 287, Ru: "Брэд Питт", En: "Brad Pitt", Photo: "/p.jpg", Job: "actor", RoleRu: "Тайлер Дёрден", Ord: 1}
	norton := Credit{TMDB: 819, Ru: "Эдвард Нортон", En: "Edward Norton", Job: "actor", Ord: 0}
	if done, err := a.PutCredits(ctx, x, []Credit{norton, pitt}, 100); err != nil || !done {
		t.Fatal(done, err)
	}
	ok2, _ := a.PutCredits(ctx, y, []Credit{{TMDB: 287, Ru: "Брэд Питт", Job: "actor"}}, 100)
	if done, _ := a.PutCredits(ctx, x, nil, 50); done || !ok2 {
		t.Fatal("an older fetch went over")
	}
	var persons int
	a.db.QueryRow(`SELECT COUNT(*) FROM persons`).Scan(&persons)
	if persons != 2 {
		t.Fatalf("persons: %d", persons)
	}
	cr, at, _ := a.Credits(ctx, x)
	if len(cr) != 2 || cr[0].TMDB != 819 || at != 100 || cr[1].RoleRu != "Тайлер Дёрден" {
		t.Fatalf("credits: %+v", cr)
	}
	var found int
	a.db.QueryRow(`SELECT COUNT(*) FROM persons_fts WHERE persons_fts MATCH 'питт'`).Scan(&found)
	if found != 1 {
		t.Fatal("not found by name")
	}
	pass(t, a, b, 0, 0)
	bc, bat, _ := b.Credits(ctx, res(t, b, TMDB("movie", 550)))
	if len(bc) != 2 || bat != 100 || bc[1].Photo != "/p.jpg" {
		t.Fatalf("not synced: %+v", bc)
	}
	if n, _, _ := pass(t, b, a, 0, 0); n != 0 {
		t.Fatalf("the echo changed %d", n)
	}
	// merged: the survivor has them
	z := lnk(t, a, "kp", prioKP, "movie", KP(361))
	a.PutCredits(ctx, z, []Credit{pitt}, 200)
	got := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 550), KP(361))
	if c, _, _ := a.Credits(ctx, got); len(c) == 0 {
		t.Fatal("a merge lost the people")
	}
}

// TestPeople: a card's people from KinoDB by any id of the title — Russian names and roles first, makers by job;
// none known — false (the card's own source)
func TestPeople(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	m := &Module{db: d}
	current.Store(m)
	defer current.Store(nil)
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 550), KP(361))
	if _, _, ok := People(ctx, "movie", 550, 0, ""); ok {
		t.Fatal("people before any credits")
	}
	d.PutCredits(ctx, x, []Credit{
		{TMDB: 7467, Ru: "Дэвид Финчер", En: "David Fincher", Job: "director"},
		{TMDB: 287, En: "Brad Pitt", Job: "actor", RoleRu: "Тайлер", RoleEn: "Tyler", Ord: 1},
		{TMDB: 819, Ru: "Эдвард Нортон", Job: "actor", Ord: 0},
	}, 100)
	actors, makers, ok := People(ctx, "", 0, 361, "")
	if !ok || len(actors) != 2 || actors[0].Name != "Эдвард Нортон" || actors[1].Name != "Brad Pitt" || actors[1].Role != "Тайлер" ||
		len(makers) != 1 || makers[0].Role != "director" || makers[0].Name != "Дэвид Финчер" {
		t.Fatalf("%+v %+v %v", actors, makers, ok)
	}
}

// TestSeasons: a series' seasons and episodes kept (a newer fetch over an older one), synced with the series, an echo
// changing nothing; a season given to a card by TMDB's id
func TestSeasons(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour
	ctx := context.Background()
	a, b := testDB(t), testDB(t)
	x := lnk(t, a, "kinoapi", prioKinoAPI, "tv", TMDB("tv", 1399))
	if done, _ := a.PutSeasons(ctx, x, []Season{{N: 1, NameRu: "Сезон 1", Count: 2}, {N: 2, NameRu: "Сезон 2", Count: 1}}, 100); !done {
		t.Fatal("seasons not kept")
	}
	a.PutEpisodes(ctx, x, 1, []Episode{{N: 1, NameRu: "Зима близко", Still: "/s.jpg"}, {N: 2, NameRu: "Королевский тракт"}}, 100)
	if done, _ := a.PutEpisodes(ctx, x, 1, nil, 50); done {
		t.Fatal("an older fetch went over")
	}
	pass(t, a, b, 0, 0)
	ss, at, _ := b.Seasons(ctx, res(t, b, TMDB("tv", 1399)), true)
	if at != 100 || len(ss) != 2 || len(ss[0].Episodes) != 2 || ss[0].Episodes[0].NameRu != "Зима близко" || ss[1].At != 0 {
		t.Fatalf("not synced: %+v", ss)
	}
	if n, _, _ := pass(t, b, a, 0, 0); n != 0 {
		t.Fatalf("the echo changed %d", n)
	}
	current.Store(&Module{db: a})
	defer current.Store(nil)
	name, eps, ok := SeasonEpisodes(ctx, 1399, 0, 1)
	if !ok || name != "Сезон 1" || len(eps) != 2 {
		t.Fatalf("%q %+v %v", name, eps, ok)
	}
	if _, _, ok := SeasonEpisodes(ctx, 1399, 0, 2); ok {
		t.Fatal("a season not fetched given")
	}
}

// TestNoEchoOfAliases: a title another server made on its own, synced here — its KinoDB id an alias of ours — is no
// change to hand on: the next export from here has nothing (the whole catalog went back once)
func TestNoEchoOfAliases(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour
	ctx := context.Background()
	a, b := testDB(t), testDB(t)
	lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 11))
	lnk(t, b, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 11)) // b made it too, its own KinoDB id
	b.db.Exec(`UPDATE titles SET changed = changed - 100`)        // before the take, a second ago and more
	_, since, after := pass(t, b, b, 0, 0)                        // b's cursor over itself: at its end
	pass(t, a, b, 0, 0)                                           // a's title: b adds a's KinoDB id as an alias
	if list, _, _, _ := b.Export(ctx, since, after, 100); len(list) != 0 {
		t.Fatalf("an alias added handed on: %d titles", len(list))
	}
}

// TestCrew: a title's writers and creators (TMDB's, the master adds them) kept with its credits; a list without a crew (the aggregator's, an older server's) leaves it, one with a crew replaces it; synced with the
// title
func TestCrew(t *testing.T) {
	defer func(d time.Duration) { syncSettle = d }(syncSettle)
	syncSettle = -time.Hour
	ctx := context.Background()
	a, b := testDB(t), testDB(t)
	x := lnk(t, a, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 278))
	darabont := Credit{TMDB: 4027, Ru: "Фрэнк Дарабонт", En: "Frank Darabont", Job: "director"}
	crew := []Credit{{TMDB: 4027, En: "Frank Darabont", Photo: "/d.jpg", Job: "writer"}, {TMDB: 3027, Ru: "Стивен Кинг", Job: "writer"}}

	a.PutCredits(ctx, x, append([]Credit{darabont}, crew...), 1000)
	if cr, at, _ := a.Credits(ctx, x); len(cr) != 3 || at != 1000 {
		t.Fatalf("credits: %+v at %d", cr, at)
	}
	// the aggregator's list again: the crew stays
	a.PutCredits(ctx, x, []Credit{darabont, {TMDB: 504, Ru: "Тим Роббинс", Job: "actor"}}, 3000)
	if cr, _, _ := a.Credits(ctx, x); len(cr) != 4 {
		t.Fatalf("the crew lost: %+v", cr)
	}
	// to another server with the title
	pass(t, a, b, 0, 0)
	bx, _ := b.Resolve(ctx, TMDB("movie", 278))
	if cr, _, _ := b.Credits(ctx, bx); len(cr) != 4 {
		t.Fatalf("synced: %+v", cr)
	}
	// a list with a crew of its own replaces it
	a.PutCredits(ctx, x, []Credit{darabont, {TMDB: 3027, Ru: "Стивен Кинг", Job: "writer"}}, 4000)
	if cr, _, _ := a.Credits(ctx, x); len(cr) != 2 {
		t.Fatalf("replaced: %+v", cr)
	}
}

// syncSettle: only titles unchanged this long go out (kino-db's export, as here)
var syncSettle = 2 * time.Minute

// Export: kino-db's side of a title's sync (master/publish), here to hand titles from one test database to another.
func (d *DB) Export(ctx context.Context, since, after int64, limit int) ([]syncTitle, int64, int64, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT t.id, t.changed, t.uid, t.kind, t.ru, t.en, t.orig, t.year, t.votes, t.poster,
	t.rating, t.deleted, t.edited, COALESCE((SELECT uid FROM titles WHERE id = t.merged_into), '')
FROM titles t WHERE (t.changed > ? OR (t.changed = ? AND t.id > ?)) AND t.changed <= ?
ORDER BY t.changed, t.id LIMIT ?`, since, since, after, time.Now().Add(-syncSettle).Unix(), limit)
	if err != nil {
		return nil, since, after, err
	}
	type row struct {
		id int64
		t  syncTitle
	}
	var list []row
	for rows.Next() {
		var r row
		var changed int64
		if err := rows.Scan(&r.id, &changed, &r.t.UID, &r.t.Kind, &r.t.Ru, &r.t.En, &r.t.Orig, &r.t.Year, &r.t.Votes,
			&r.t.Poster, &r.t.Rating, &r.t.Deleted, &r.t.Edited, &r.t.Merged); err != nil {
			rows.Close()
			return nil, since, after, err
		}
		list = append(list, r)
		since, after = changed, r.id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, since, after, err
	}
	out := make([]syncTitle, 0, len(list))
	for _, r := range list {
		t := r.t
		if t.Merged == "" {
			ids, err := d.db.QueryContext(ctx, `SELECT sys, val, prio FROM ids WHERE title = ? ORDER BY sys, val`, r.id)
			if err != nil {
				return nil, since, after, err
			}
			for ids.Next() {
				var i syncID
				if ids.Scan(&i.Sys, &i.Val, &i.Prio) == nil {
					t.IDs = append(t.IDs, i)
				}
			}
			ids.Close()
			if c, found, err := d.Card(ctx, r.id); err == nil && found {
				t.Card, _ = json.Marshal(c)
				t.Trailers, _ = d.Trailers(ctx, r.id)
				t.Related, _ = d.Related(ctx, r.id)
				d.db.QueryRowContext(ctx, `SELECT COALESCE((SELECT updated FROM title_src WHERE title = ? AND src = 'kinoapi'), 0),
	COALESCE((SELECT updated FROM title_src WHERE title = ? AND src = 'tmdb'), 0)`, r.id, r.id).Scan(&t.CardAt, &t.TMDBAt)
			}
			if cr, at, err := d.Credits(ctx, r.id); err == nil && at > 0 {
				t.Credits, t.CreditsAt = cr, at
			}
			if ss, at, err := d.Seasons(ctx, r.id, true); err == nil && len(ss) > 0 {
				t.Seasons, t.SeasonsAt = ss, at
			}
			if mk, err := d.AllMarks(ctx, r.id); err == nil {
				t.Marks = mk
			}
		}
		uids, err := d.db.QueryContext(ctx, `SELECT uid FROM uids WHERE title = ? AND uid != ? ORDER BY uid`, r.id, t.UID)
		if err != nil {
			return nil, since, after, err
		}
		for uids.Next() {
			var u string
			if uids.Scan(&u) == nil {
				t.UIDs = append(t.UIDs, u)
			}
		}
		uids.Close()
		out = append(out, t)
	}
	return out, since, after, nil
}
