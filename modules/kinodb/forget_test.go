package kinodb

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// TestForget: a title nobody opened goes with its rows and its people left in no title; an opened one, a calendar's
// one, a person in a kept title stay
func TestForget(t *testing.T) {
	d, ctx := testDB(t), context.Background()
	old := lnk(t, d, "kinoapi", prioKinoAPI, "movie", ID{"tmdb:movie", "1"})
	kept := lnk(t, d, "kinoapi", prioKinoAPI, "movie", ID{"tmdb:movie", "2"})
	cal := lnk(t, d, "kinoapi", prioKinoAPI, "movie", ID{"tmdb:movie", "3"})
	_, err := d.PutCredits(ctx, old, []Credit{{TMDB: 10, Ru: "Один"}, {TMDB: 11, Ru: "Оба"}}, 1)
	ok(t, err)
	_, err = d.PutCredits(ctx, kept, []Credit{{TMDB: 11, Ru: "Оба"}}, 1)
	ok(t, err)
	ok(t, d.PutCalendar(ctx, "2099-01-01", "movie", []int64{cal}))
	month := time.Now().AddDate(0, 0, -40).Unix()
	_, err = d.db.ExecContext(ctx, `UPDATE titles SET seen = ? WHERE id IN (?, ?, ?)`, month, old, kept, cal)
	ok(t, err)
	d.Seen(ctx, kept)

	n, err := d.Forget(ctx, time.Now().AddDate(0, 0, -30).Unix())
	ok(t, err)
	if n != 1 {
		t.Fatalf("forgotten: %d, want 1", n)
	}
	if x := res(t, d, ID{"tmdb:movie", "1"}); x != 0 {
		t.Fatal("the title nobody opened is still found")
	}
	if res(t, d, ID{"tmdb:movie", "2"}) != kept || res(t, d, ID{"tmdb:movie", "3"}) != cal {
		t.Fatal("an opened or a calendar's title went")
	}
	count := func(q string) (c int) {
		ok(t, d.db.QueryRowContext(ctx, q).Scan(&c))
		return c
	}
	if c := count(`SELECT count(*) FROM persons`); c != 1 {
		t.Fatalf("persons left: %d, want 1 (the one in the kept title)", c)
	}
	if c := count(`SELECT count(*) FROM credits WHERE title = ` + strconv.FormatInt(old, 10)); c != 0 {
		t.Fatalf("the forgotten title's credits: %d", c)
	}
}
