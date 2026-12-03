package kinodb

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

// cardFull: a card with every field, as the master hands it
const cardFull = `{"has_kinoapi":true,"has_tmdb":true,"type":"movie","tmdb":438631,"kinopoisk":409424,"imdb":"tt1160419",
"shikimori":5,"mal":6,"title_ru":"Дюна","title_en":"Dune","title_orig":"Dune","about_ru":"Про пустыню","about_en":"About sand",
"about_short":"Пески","tagline_ru":"Страх убивает","tagline_en":"Fear is the mind-killer","year":2021,"year_kp":2021,
"date":"2021-09-15","date_kp":"2021-09-16","status":"Released","runtime":155,"age":"PG-13","ru_age":12,"adult":true,
"poster":"/p.jpg","backdrop":"/b.jpg","cover":"ya:get-ott/1/c/orig","logo":"/l.png","kp_poster":"kpu:kp/409424.jpg",
"kp_logo":"ya:get-ott/1/l/orig","posters":["/p.jpg","/p2.jpg"],"backdrops":["/b.jpg"],
"tmdb_rating":7.8,"tmdb_votes":13000,"kp_rating":7.7,"kp_votes":500000,"imdb_rating":8,"imdb_votes":900000,"mal_rating":8.1,
"shikimori_rating":8.2,"genres":["фантастика","драма"],"genre_ids":[878,18],"countries":["США","Канада"],
"voiceovers":["Дубляж","LostFilm"],"anime":true,"anime_genres":["Сэйнэн"],"anime_studios":["MAPPA"],
"crew":true,"updated_at":"2026-12-01T10:00:00Z"}`

// same: two JSON documents equal as values
func same(t *testing.T, want, got []byte) {
	t.Helper()
	var a, b any
	if err := json.Unmarshal(want, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(got, &b); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("not the same:\nwant %s\n got %s", want, got)
	}
}

// putTest: a card kept (false: an older one, not)
func putTest(t *testing.T, d *DB, x int64, raw string, cardAt, tmdbAt int64) bool {
	t.Helper()
	kept, err := d.PutCard(context.Background(), x, []byte(raw), nil, nil, cardAt, tmdbAt)
	ok(t, err)
	return kept
}

// srcAt: when a title's card's part was taken (0 — none)
func srcAt(t *testing.T, d *DB, x int64, src string) int64 {
	t.Helper()
	var at int64
	d.db.QueryRow(`SELECT updated FROM title_src WHERE title = ? AND src = ?`, x, src).Scan(&at)
	return at
}

// TestCards: a card kept and read whole, with its trailers and related; an older one does not go over a newer one, a
// broken one is not kept
func TestCards(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 438631))
	yes := true
	trailers := []Trailer{{Key: "abc", Lang: "ru"}, {Key: "def", Name: "Trailer", Lang: "en"}}
	related := []Related{{TMDB: 5, Type: "movie", Title: "Дюна 2", Year: "2024", Rating: 8.1, Kids: &yes}, {TMDB: 6, Type: "tv", Title: "Пески"}}
	if kept, err := d.PutCard(ctx, x, []byte(cardFull), trailers, related, 100, 200); err != nil || !kept {
		t.Fatal("not kept", err)
	}
	if tr, _ := d.Trailers(ctx, x); !reflect.DeepEqual(tr, trailers) {
		t.Fatalf("trailers: %+v", tr)
	}
	if rel, _ := d.Related(ctx, x); len(rel) != 2 || rel[0].Kids == nil || !*rel[0].Kids || rel[1].Kids != nil || rel[0].Title != "Дюна 2" {
		t.Fatalf("related: %+v", rel)
	}
	c, found, err := d.Card(ctx, x)
	ok(t, err)
	got, _ := json.Marshal(c)
	if !found {
		t.Fatal("not found")
	}
	same(t, []byte(cardFull), got)
	if srcAt(t, d, x, "kinoapi") != 100 || srcAt(t, d, x, "tmdb") != 200 {
		t.Fatal("the parts' times")
	}
	if putTest(t, d, x, `{"has_kinoapi":true,"has_tmdb":true,"tmdb":1}`, 50, 200) || putTest(t, d, x, `not json`, 500, 500) ||
		putTest(t, d, x, `{"tmdb":1}`, 500, 500) {
		t.Fatal("an older, broken or empty card kept")
	}
	// a part newer: the card over, a part it has not any more gone
	if !putTest(t, d, x, `{"has_kinoapi":true,"tmdb":438631}`, 300, 0) || srcAt(t, d, x, "tmdb") != 0 {
		t.Fatal("a newer card not kept, or TMDB's part left")
	}
	if c, _, _ := d.Card(ctx, x); c.RuAge != -1 || c.TitleRu != "" {
		t.Fatalf("the old card's fields left: %+v", c)
	}
	if tr, _ := d.Trailers(ctx, x); len(tr) != 0 {
		t.Fatalf("the old trailers left: %+v", tr)
	}
	// a merged title's card goes where it was merged, when that one has none
	y := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 5))
	tx, err := d.db.BeginTx(ctx, nil)
	ok(t, err)
	ok(t, moveCards(ctx, tx, x, y))
	ok(t, tx.Commit())
	if _, found, _ := d.Card(ctx, y); !found || srcAt(t, d, y, "kinoapi") != 300 {
		t.Fatal("not moved")
	}
	if _, found, _ := d.Card(ctx, x); found {
		t.Fatal("left behind")
	}
}

// TestLayout: step 25 over a database that kept JSON — the cards dropped (taken again from the master), the column
// gone; no facts or ratings tables after step 26
func TestLayout(t *testing.T) {
	d := testDB(t)
	ctx := context.Background()
	x := lnk(t, d, "kinoapi", prioKinoAPI, "movie", TMDB("movie", 438631))
	exec := func(q string, args ...any) {
		t.Helper()
		_, err := d.db.ExecContext(ctx, q, args...)
		ok(t, err)
	}
	exec(`ALTER TABLE title_src ADD COLUMN data BLOB NOT NULL DEFAULT x''`)
	exec(`INSERT INTO title_src (title, src, data, updated) VALUES (?, 'kinoapi', ?, 100)`, x, gz([]byte(`{"id":{"tmdb":1}}`)))
	conn, err := d.db.Conn(ctx)
	ok(t, err)
	ok(t, layout(ctx, conn))
	if hasColumn(ctx, conn, "title_src", "data") {
		t.Fatal("title_src.data kept")
	}
	conn.Close()
	if srcAt(t, d, x, "kinoapi") != 0 {
		t.Fatal("a card kept whole left")
	}
	var n int
	d.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'table'
	AND name IN ('facts', 'facts_items', 'person_facts', 'person_facts_items', 'ratings', 'card_kinoapi', 'card_tmdb')`).Scan(&n)
	if n != 0 {
		t.Fatalf("%d old tables left", n)
	}
}

// gz: a card gzipped, as KinoDB kept it before step 25
func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write(b)
	w.Close()
	return buf.Bytes()
}
