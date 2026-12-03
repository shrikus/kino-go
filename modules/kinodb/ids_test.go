package kinodb

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"kino-go/core"
)

func testDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "kinodb.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// ok: a step that must not fail
func ok(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func lnk(t *testing.T, d *DB, src string, prio int, kind string, ids ...ID) int64 {
	t.Helper()
	x, err := d.Link(context.Background(), src, prio, kind, ids)
	ok(t, err)
	return x
}

func lnkUID(t *testing.T, d *DB, uid string, kind string, ids ...ID) int64 {
	t.Helper()
	x, err := d.LinkUID(context.Background(), "sync", prioKinoAPI, kind, uid, ids)
	ok(t, err)
	return x
}

func res(t *testing.T, d *DB, i ID) int64 {
	t.Helper()
	x, err := d.Resolve(context.Background(), i)
	ok(t, err)
	return x
}

func uidOf(t *testing.T, d *DB, x int64) string {
	t.Helper()
	u, err := d.UID(context.Background(), x)
	ok(t, err)
	return u
}

func byUID(t *testing.T, d *DB, u string) int64 {
	t.Helper()
	x, err := d.ByUID(context.Background(), u)
	ok(t, err)
	return x
}

func title(t *testing.T, d *DB, x int64) Title {
	t.Helper()
	tt, err := d.Title(context.Background(), x)
	ok(t, err)
	return tt
}

func conflicts(t *testing.T, d *DB) int {
	t.Helper()
	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM conflicts`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestLinkAndUID: a title made once, from any of its ids; the client's id is KinoDB's own, the same however asked
func TestLinkAndUID(t *testing.T) {
	d := testDB(t)
	a := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 550), KP(361), IMDb("tt0137523"))
	b := lnk(t, d, "kp", prioKP, "", KP(361), IMDb("TT0137523"))
	if a != b {
		t.Fatalf("one title made twice: %d %d", a, b)
	}
	uid := uidOf(t, d, a)
	if !isUID(uid) {
		t.Fatalf("uid %q", uid)
	}
	if got := byUID(t, d, uid); got != a {
		t.Fatalf("ByUID: %d", got)
	}
	// an older client's ids (a bookmark): TMDB's number with its kind, kp-…
	for _, legacy := range []struct{ id, kind string }{{"550", "movie"}, {"kp-361", ""}, {"tt0137523", ""}} {
		i, ok := Legacy(legacy.id, legacy.kind)
		if !ok {
			t.Fatalf("Legacy(%q) not understood", legacy.id)
		}
		if got := res(t, d, i); got != a {
			t.Fatalf("Legacy(%q) -> %d, want %d", legacy.id, got, a)
		}
	}
	if _, ok := Legacy("550", ""); ok {
		t.Fatal("TMDB's number without a kind taken")
	}
}

// TestMerge: two titles one catalog says are one — merged, the survivor the one with TMDB's id, the other's ids and
// KinoDB id lead there
func TestMerge(t *testing.T) {
	d := testDB(t)
	kpOnly := lnk(t, d, "kp", prioKP, "movie", KP(777))            // a Kinopoisk title, not on TMDB then
	tmdb := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 9)) // TMDB's, its Kinopoisk id unknown
	oldUID := uidOf(t, d, kpOnly)
	got := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 9), KP(777))
	if got != tmdb {
		t.Fatalf("survivor %d, want the TMDB one %d", got, tmdb)
	}
	if r := byUID(t, d, oldUID); r != tmdb {
		t.Fatalf("the merged title's KinoDB id leads to %d", r)
	}
	if r := res(t, d, KP(777)); r != tmdb {
		t.Fatalf("kp-777 -> %d", r)
	}
}

// TestSeriesBySeason: Kinopoisk keeps some series an entry a season — several Kinopoisk ids of one series are fine
func TestSeriesBySeason(t *testing.T) {
	d := testDB(t)
	s := lnk(t, d, "kinoapi", prioKinoAPI, "tv", TMDB("tv", 1399), KP(464963))
	s2 := lnk(t, d, "kp", prioKP, "", KP(1100), TMDB("tv", 1399)) // its 2nd season's entry
	if s2 != s || res(t, d, KP(1100)) != s {
		t.Fatal("a season's Kinopoisk entry not with its series")
	}
	if conflicts(t, d) != 0 {
		t.Fatal("a conflict noted")
	}
}

// TestKinds: an id is never both a film's and a series' — not linked, a conflict noted
func TestKinds(t *testing.T) {
	d := testDB(t)
	film := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 1), IMDb("tt0000001"))
	got := lnk(t, d, "kinoapi", prioKinoAPI, "tv", IMDb("tt0000001"), KP(5))
	if got != film {
		t.Fatalf("got %d", got)
	}
	if r := res(t, d, KP(5)); r != 0 {
		t.Fatal("a series' id linked to a film")
	}
	if conflicts(t, d) == 0 {
		t.Fatal("no conflict noted")
	}
}

// TestKPNeverMerges: Kinopoisk's ids pointing at two titles merge nothing — the link goes with the surer one, a
// conflict noted
func TestKPNeverMerges(t *testing.T) {
	d := testDB(t)
	a := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 10), IMDb("tt0000010"))
	b := lnk(t, d, "kp", prioKP, "movie", KP(20))
	got := lnk(t, d, "kp", prioKP, "", KP(20), IMDb("tt0000010"))
	if got != a {
		t.Fatalf("the link went with %d, want the TMDB-linked one %d", got, a)
	}
	if res(t, d, KP(20)) != b {
		t.Fatal("the other title lost its id")
	}
	if conflicts(t, d) == 0 {
		t.Fatal("no conflict noted")
	}
}

// TestDeleted: gone only after a source said so twice, an hour apart; still opens by its id; a catalog naming it
// again under another id brings it back as that one
func TestDeleted(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	x := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 42), KP(4200))
	ok(t, d.Names(ctx, x, "Ответ", "Answer", "Answer", 2001, 10, 1))
	ok(t, d.Missing(ctx, TMDB("movie", 42)))
	if title(t, d, x).Deleted != 0 {
		t.Fatal("deleted at the first «no»")
	}
	d.db.Exec(`UPDATE titles SET missing = missing - 3601 WHERE id = ?`, x) // an hour later
	ok(t, d.Missing(ctx, TMDB("movie", 42)))
	if title(t, d, x).Deleted == 0 {
		t.Fatal("not deleted at the second «no» an hour later")
	}
	if r := res(t, d, TMDB("movie", 42)); r != x {
		t.Fatal("a deleted title no longer opens")
	}
	// TMDB merged it into another id: the catalog says so — the live one takes it
	y := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 43))
	got := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 43), KP(4200))
	if got != y || res(t, d, TMDB("movie", 42)) != y {
		t.Fatalf("the deleted one did not lead to the live one: %d", got)
	}
}

// TestOtherServer: a title another server's KinoDB knows under its own id — the same here when the ids match, its
// KinoDB id an alias; a new one keeps the other's KinoDB id
func TestOtherServer(t *testing.T) {
	d := testDB(t)
	here := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 7))
	got := lnkUID(t, d, "01jdz3k8m2q7x4aa", "movie", TMDB("movie", 7))
	if got != here || byUID(t, d, "01jdz3k8m2q7x4aa") != here {
		t.Fatal("the other server's KinoDB id does not open ours")
	}
	n := lnkUID(t, d, "01jdz3k8m2q7x4bb", "movie", TMDB("movie", 8))
	if uidOf(t, d, n) != "01jdz3k8m2q7x4bb" {
		t.Fatal("a title new here did not keep the other server's KinoDB id")
	}
}

// TestSearchNames: what lists show and the search finds; an empty name keeps the known one
func TestSearchNames(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 1))
	ok(t, d.Names(ctx, x, "Ёлки", "Yolki", "Ёлки", 2010, 5, 1))
	ok(t, d.Names(ctx, x, "", "", "", 0, 3, 2))
	var n int
	if err := d.db.QueryRow(`SELECT COUNT(*) FROM titles_fts WHERE titles_fts MATCH '"елки"*'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("search by «елки»: %d %v", n, err)
	}
	if tt := title(t, d, x); tt.Ru != "Ёлки" || tt.Year != 2010 {
		t.Fatalf("names: %+v", tt)
	}
}

// TestNoRaceDuplicates: many asking at once for a title not here yet (the fill, viewers opening its card) — one title
func TestNoRaceDuplicates(t *testing.T) {
	d := testDB(t)
	var wg sync.WaitGroup
	got := make([]int64, 50)
	errs := make([]error, 50)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got[i], errs[i] = d.Link(context.Background(), "kinoapi", prioKinoAPI, "movie", []ID{TMDB("movie", 99), KP(9900)})
		}()
	}
	wg.Wait()
	for i := range got {
		ok(t, errs[i])
		if got[i] != got[0] {
			t.Fatalf("two titles made: %d and %d", got[0], got[i])
		}
	}
	var n int
	ok(t, d.db.QueryRow(`SELECT COUNT(*) FROM titles`).Scan(&n))
	if n != 1 {
		t.Fatalf("%d titles", n)
	}
}

// TestSchemaRefuses: the schema itself keeps out what the code must never write
func TestSchemaRefuses(t *testing.T) {
	d := testDB(t)
	bad := []string{
		`INSERT INTO titles (kind, uid) VALUES ('show', '01jdz3k8m2q7x4cc')`,             // no such kind
		`INSERT INTO titles (kind, uid) VALUES ('movie', 'short')`,                       // not a UUID
		`INSERT INTO ids (sys, val, title, prio, src) VALUES ('tmdb', '1', 1, 1, 'x')`,   // no such system
		`INSERT INTO ids (sys, val, title, prio, src) VALUES ('kp', '1', 12345, 1, 'x')`, // no such title
	}
	for _, q := range bad {
		if _, err := d.db.Exec(q); err == nil {
			t.Errorf("taken: %s", q)
		}
	}
}

// TestCheck: a clean database checks clean; leftovers of a merge and a deleted title in the search are put right
func TestCheck(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	a := lnk(t, d, "kp", prioKP, "movie", KP(1))
	ok(t, d.Names(ctx, a, "Один", "", "", 2000, 1, 1))
	b := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 2))
	lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 2), KP(1)) // merged into b
	r, err := d.Check(ctx, false)
	ok(t, err)
	if !r.OK() || r.MergedIDs != 0 || r.Search != 0 || r.DeadUIDs != 0 {
		t.Fatalf("a clean database: %+v", r)
	}
	// leftovers as a crash might leave them: an id still with the merged title, it still in the search
	ok(t, d.db.QueryRow(`SELECT 1`).Err())
	_, err = d.db.Exec(`INSERT INTO ids (sys, val, title, prio, src) VALUES ('imdb', 'tt0000001', ?, 1, 'x')`, a)
	ok(t, err)
	_, err = d.db.Exec(`INSERT INTO titles_fts (rowid, ru, en, orig) VALUES (?, 'один', '', '')`, a)
	ok(t, err)
	r, err = d.Check(ctx, true)
	ok(t, err)
	if r.MergedIDs == 0 || r.Search == 0 || r.Fixed == 0 {
		t.Fatalf("leftovers not seen: %+v", r)
	}
	if res(t, d, IMDb("tt0000001")) != b {
		t.Fatal("the leftover id not moved to the survivor")
	}
	r, err = d.Check(ctx, false)
	ok(t, err)
	if r.MergedIDs != 0 || r.Search != 0 {
		t.Fatalf("after the fix: %+v", r)
	}
}

// TestUIDForm: KinoDB's own id — 16 characters of its alphabet, in the order made
func TestUIDForm(t *testing.T) {
	a := newUID()
	time.Sleep(2 * time.Millisecond)
	b := newUID()
	if !isUID(a) || !isUID(b) || a >= b {
		t.Fatalf("ids %q, %q", a, b)
	}
	for _, s := range []string{"01a22d20-e864-79cc-b40f-902c334b89cb", "01jdz3k8m2q7x4a", "01jdz3k8m2q7x4al"} {
		if isUID(s) {
			t.Errorf("%q taken for an id", s)
		}
	}
}

// TestShortenUIDs: a database made with UUIDs (and before the list's columns) — opened, its titles keep their rows
// and ids, each with a short KinoDB id, the KinoDB ids' table and the foreign keys right
func TestShortenUIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "kinodb.db")
	old, err := core.OpenDB(path)
	ok(t, err)
	oldSchema := strings.NewReplacer("length(uid) = 16", "length(uid) = 36",
		"\tposter      TEXT    NOT NULL DEFAULT '',  -- a list's picture: TMDB's path (/abc.jpg), or the server's (Kinopoisk's)\n", "",
		"\trating      REAL    NOT NULL DEFAULT 0,   -- a list's rating: Kinopoisk's, else IMDb's, else TMDB's\n", "").Replace(schema)
	_, err = old.Exec(oldSchema)
	ok(t, err)
	if _, err := old.Exec(`SELECT poster FROM titles LIMIT 0`); err == nil {
		t.Fatal("the old schema still has the list's columns: the test would not test their adding")
	}
	_, err = old.Exec(`INSERT INTO titles (id, kind, uid, ru, year) VALUES (1, 'movie', '01a22d20-e864-79cc-b40f-902c334b89cb', 'Дюна', 2021),
	(2, 'movie', '01a22d20-e864-79cc-b40f-902c334b89cc', '', 0)`)
	ok(t, err)
	_, err = old.Exec(`UPDATE titles SET merged_into = 1 WHERE id = 2`)
	ok(t, err)
	_, err = old.Exec(`INSERT INTO uids (uid, title) VALUES ('01a22d20-e864-79cc-b40f-902c334b89cb', 1), ('01a22d20-e864-79cc-b40f-902c334b89cc', 2)`)
	ok(t, err)
	_, err = old.Exec(`INSERT INTO ids (sys, val, title, prio, src) VALUES ('tmdb:movie', '438631', 1, 4, 'tmdb'), ('kp', '409424', 2, 2, 'kp')`)
	ok(t, err)
	old.Close()

	d, err := Open(path, nil)
	ok(t, err)
	defer d.Close()
	one := uidOf(t, d, 1)
	if !isUID(one) || byUID(t, d, one) != 1 {
		t.Fatalf("title 1: %q", one)
	}
	if two := uidOf(t, d, 2); byUID(t, d, two) != 1 { // a merged one's id leads to where it was merged
		t.Fatalf("the merged title's id leads to %d", byUID(t, d, two))
	}
	if res(t, d, KP(409424)) != 1 || res(t, d, TMDB("movie", 438631)) != 1 {
		t.Fatal("the other systems' ids lost")
	}
	if tt := title(t, d, 1); tt.Ru != "Дюна" || tt.Year != 2021 {
		t.Fatalf("the title's fields: %+v", tt)
	}
	ok(t, d.Look(context.Background(), 1, "/x.jpg", 7.5)) // the list's columns there
	// a new title after the change: a short id too
	if n := lnk(t, d, "tmdb", prioTMDB, "movie", TMDB("movie", 1)); !isUID(uidOf(t, d, n)) {
		t.Fatal("a new title's id not short")
	}
}

// TestDropReleases: migration 4 — the releases' ids and sources go, a title only they knew goes (and the one merged
// into it), a title with a catalog's id too stays without them, a release picture is cleared
func TestDropReleases(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	kdb := func(kp int, ref string) int64 { // a title of a release alone, as an older KinoGo made it
		x := lnk(t, d, "kp", prioKP, "movie", KP(kp))
		_, err := d.db.ExecContext(ctx, `UPDATE ids SET sys = 'kdb', val = ?, prio = 1, src = 'kdb' WHERE title = ?`, ref, x)
		ok(t, err)
		return x
	}
	only := kdb(901, "rutor.1")
	alias := kdb(903, "rutor.3")
	_, err := d.db.ExecContext(ctx, `INSERT INTO title_src (title, src, updated) VALUES (?, 'kdb', 1)`, only)
	ok(t, err)
	ok(t, d.Look(ctx, only, "/m/trackers/kinodb/img/x.jpg", 0))
	_, err = d.db.ExecContext(ctx, `UPDATE titles SET merged_into = ? WHERE id = ?`, only, alias)
	ok(t, err)
	_, err = d.db.ExecContext(ctx, `DELETE FROM ids WHERE title = ?`, alias)
	ok(t, err)
	both := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 7))
	_, err = d.db.ExecContext(ctx, `INSERT INTO ids (sys, val, title, prio, src) VALUES ('kdb', 'rutor.2', ?, 1, 'kdb')`, both)
	ok(t, err)
	ok(t, d.Look(ctx, both, "/m/trackers/kinodb/img/y.jpg", 0))

	ok(t, dropReleases(ctx, d.db))
	var n int
	d.db.QueryRow(`SELECT COUNT(*) FROM titles WHERE id IN (?, ?)`, only, alias).Scan(&n)
	if n != 0 {
		t.Fatal("the releases' own titles stayed")
	}
	d.db.QueryRow(`SELECT COUNT(*) FROM ids WHERE sys = 'kdb'`).Scan(&n)
	if n != 0 {
		t.Fatal("kdb ids stayed")
	}
	d.db.QueryRow(`SELECT COUNT(*) FROM title_src WHERE src = 'kdb'`).Scan(&n)
	if n != 0 {
		t.Fatal("kdb sources stayed")
	}
	if res(t, d, TMDB("movie", 7)) != both {
		t.Fatal("the catalog's title lost")
	}
	var poster string
	d.db.QueryRow(`SELECT poster FROM titles WHERE id = ?`, both).Scan(&poster)
	if poster != "" {
		t.Fatalf("a release picture kept: %q", poster)
	}
	if r, err := d.Check(ctx, false); err != nil || r.Orphans+r.Loops+r.TMDBDups > 0 {
		t.Fatalf("check after: %+v %v", r, err)
	}
}

// TestTMDBApart: a card tying one TMDB film's id to another's Kinopoisk id glues nothing — it goes with its own TMDB
// title, the other's id stays there, a conflict noted; a deleted TMDB title still may (TestDeleted)
func TestTMDBApart(t *testing.T) {
	d := testDB(t)
	a := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 1), KP(10), IMDb("tt0000001"))
	b := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 2), KP(20))
	got := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 2), KP(10), IMDb("tt0000002"))
	if got != b || res(t, d, KP(10)) != a || res(t, d, TMDB("movie", 1)) != a || res(t, d, IMDb("tt0000002")) != b {
		t.Fatalf("glued: got %d, a %d, b %d", got, a, b)
	}
	if conflicts(t, d) == 0 {
		t.Fatal("no conflict noted")
	}
	// no TMDB id in the card: its ids at two TMDB titles merge nothing either
	if got := lnk(t, d, "kinoapi", prioKinoAPI, "movie", KP(10), KP(20)); got == 0 || res(t, d, KP(20)) != b || res(t, d, KP(10)) != a {
		t.Fatal("two TMDB titles merged by a card without TMDB")
	}
	// a new TMDB id with another's ids: a title of its own
	c := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 3), KP(20))
	if c == b || res(t, d, KP(20)) != b {
		t.Fatal("a third TMDB film glued to the second")
	}
}

// TestUnglue: a title glued from two TMDB films keeps what its own card says, the other ids let go
func TestUnglue(t *testing.T) {
	ctx := context.Background()
	d := testDB(t)
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 1), KP(10), IMDb("tt0000001"))
	putTest(t, d, x, `{"has_kinoapi":true,"tmdb":1,"kinopoisk":10,"imdb":"tt0000001","type":"movie"}`, 1, 0)
	for _, i := range []ID{TMDB("movie", 2), KP(20), IMDb("tt0000002")} { // glued in by an older KinoGo
		_, err := d.db.ExecContext(ctx, `INSERT INTO ids (sys, val, title, prio, src) VALUES (?, ?, ?, 3, 'kinoapi')`, i.Sys, i.Val, x)
		ok(t, err)
	}
	glued, err := d.Glued(ctx)
	ok(t, err)
	if len(glued) != 1 || glued[0] != x {
		t.Fatalf("glued: %v", glued)
	}
	keep, gone, err := d.Unglue(ctx, x)
	ok(t, err)
	if keep != TMDB("movie", 1) || len(gone) != 1 || gone[0] != TMDB("movie", 2) {
		t.Fatalf("keep %v, gone %v", keep, gone)
	}
	if res(t, d, KP(20)) != 0 || res(t, d, IMDb("tt0000002")) != 0 || res(t, d, KP(10)) != x {
		t.Fatal("the other film's ids not let go, or its own lost")
	}
	// its card fetched again: a title of its own
	y := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 2), KP(20), IMDb("tt0000002"))
	if y == x {
		t.Fatal("glued again")
	}
	if g, _ := d.Glued(ctx); len(g) != 0 {
		t.Fatal("still glued")
	}
}

// TestSurerTakes: an id a weaker source put on a title (the old release pages' guess: a film's ids on a series of its
// name) goes with the catalog's title when the catalog names it — the film gets its own title, no conflict
func TestSurerTakes(t *testing.T) {
	d := testDB(t)
	series := lnk(t, d, "kinoapi", prioKinoAPI, "tv", TMDB("tv", 4562))
	_, err := d.db.Exec(`INSERT INTO ids (sys, val, title, prio, src) VALUES ('kp', '4120', ?, 1, 'kdb'), ('imdb', 'tt0120828', ?, 1, 'kdb')`, series, series)
	ok(t, err)
	film := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 6068), KP(4120), IMDb("tt0120828"))
	if film == series || res(t, d, KP(4120)) != film || res(t, d, IMDb("tt0120828")) != film || res(t, d, TMDB("tv", 4562)) != series {
		t.Fatalf("film %d, series %d, kp at %d", film, series, res(t, d, KP(4120)))
	}
	if title(t, d, film).Kind != "movie" || conflicts(t, d) != 0 {
		t.Fatal("wrong kind or a conflict")
	}
	// the same rank does not take: a conflict as before
	other := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 1), KP(5))
	if got := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 2), KP(5)); got == other || res(t, d, KP(5)) != other {
		t.Fatal("an equal source took an id")
	}
}
