package trackers

import (
	"compress/gzip"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

// fixture serves a saved page (testdata/<name>.html.gz, already UTF-8).
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name+".html.gz"))
	if os.IsNotExist(err) {
		// the saved pages are the trackers' own (with their users' names): they stay out of the public repository
		t.Skip("no saved page " + name)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(z)
	return b
}

// testSession points a driver's session at a test server that answers with pages by path.
func testSession(t *testing.T, drv Driver, pages func(r *http.Request) []byte) *Session {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(pages(r))
	}))
	t.Cleanup(srv.Close)
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	info := drv.Info()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := newSession(info.ID, srv.URL, info.Charset, 2, Account{}, core.NewStore(db, t.TempDir(), "trackers"), 10*time.Second, nil, log)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestDriversParse(t *testing.T) {
	cases := []struct {
		id      string
		min     int
		noCat   bool
		magnets bool
	}{
		{"rutracker", 50, false, false},
		{"pornolab", 40, false, false},
		{"tapochek", 15, false, false},
		{"noname-club", 40, false, false},
		{"kinozal", 30, false, false},
		{"teamhd", 20, false, false},
		{"rutor", 90, true, true},
	}
	for _, c := range cases {
		t.Run(c.id, func(t *testing.T) {
			drv := drivers[c.id]()
			page := fixture(t, c.id)
			s := testSession(t, drv, func(*http.Request) []byte { return page })
			rels, err := drv.Search(context.Background(), s, Query{Text: "Дюна"})
			if err != nil {
				t.Fatal(err)
			}
			if len(rels) < c.min {
				t.Fatalf("%d releases, want >= %d", len(rels), c.min)
			}
			for i, r := range rels {
				if r.Title == "" || r.Ref == "" || r.Details == "" || r.Size <= 0 || r.Date.IsZero() {
					t.Fatalf("release %d incomplete: %+v", i, r)
				}
				if !c.noCat && r.Cat == "" {
					t.Fatalf("release %d without category: %+v", i, r)
				}
				if c.magnets && (r.Magnet == "" || r.InfoHash == "") {
					t.Fatalf("release %d without magnet: %+v", i, r)
				}
			}
			seeded := 0
			for _, r := range rels {
				if r.Seeders > 0 {
					seeded++
				}
			}
			if c.id != "pornolab" && seeded == 0 { // fresh Pornolab releases have no seeders yet
				t.Fatal("no release has seeders: seeders column not parsed")
			}
		})
	}
}

func TestLostFilmParse(t *testing.T) {
	drv := lostfilm{}
	// fixture skips the test when a page is missing, but t.Skip only works in the test's goroutine, not in the
	// server's handler: check them all up front
	for _, name := range []string{"lostfilm-search", "lostfilm-seasons", "lostfilm-vsearch", "lostfilm-release"} {
		fixture(t, name)
	}
	s := testSession(t, drv, func(r *http.Request) []byte {
		switch {
		case r.URL.Path == "/ajaxik.php":
			return fixture(t, "lostfilm-search")
		case strings.HasSuffix(r.URL.Path, "/seasons"):
			return fixture(t, "lostfilm-seasons")
		case r.URL.Path == "/v_search.php":
			return fixture(t, "lostfilm-vsearch")
		case r.URL.Path == "/V/":
			return fixture(t, "lostfilm-release")
		}
		return []byte("not found")
	})
	rels, err := drv.Search(context.Background(), s, Query{Text: "Пингвин"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rels) != 3 {
		t.Fatalf("%d releases, want 3 (season pack in three qualities)", len(rels))
	}
	for _, r := range rels {
		if !strings.Contains(r.Title, "The Penguin - S01 -") || r.Size <= 0 || r.Date.IsZero() || !strings.HasPrefix(r.Ref, "868-1-999-") {
			t.Fatalf("bad release %+v", r)
		}
	}
}

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{
		"1.37 GB":        1471026298,
		"1,37 ГБ":        1471026298,
		"734 MB":         769654784,
		"4.5 TB":         4947802324992,
		"123456":         123456,
		"25.30 ГБ":       27165668147,
		"700 kB":         716800,
		"   512 bytes  ": 512,
	} {
		if got := parseSize(in); got != want {
			t.Errorf("parseSize(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestDates(t *testing.T) {
	now := time.Date(2026, 11, 25, 15, 0, 0, 0, msk)
	for in, want := range map[string]time.Time{
		"сегодня в 12:34":    time.Date(2026, 11, 25, 12, 34, 0, 0, msk),
		"вчера в 01:02":      time.Date(2026, 11, 24, 1, 2, 0, 0, msk),
		"03.10.2024 в 15:19": time.Date(2024, 10, 3, 15, 19, 0, 0, msk),
	} {
		if got := kinozalDate(in, now); !got.Equal(want) {
			t.Errorf("kinozalDate(%q) = %v, want %v", in, got, want)
		}
	}
	if got := rutorDate("25 Ноя 26"); !got.Equal(time.Date(2026, 11, 25, 0, 0, 0, 0, msk)) {
		t.Errorf("rutorDate = %v", got)
	}
	if got := teamhdDate("01-08-2022 22:03"); !got.Equal(time.Date(2022, 8, 1, 22, 3, 0, 0, msk)) {
		t.Errorf("teamhdDate = %v", got)
	}
}

func TestCategories(t *testing.T) {
	set := expandCats([]int{5000})
	if !set[5070] || !set[5000] || set[2000] {
		t.Fatalf("expandCats(5000) = %v", set)
	}
	if !matchCats([]int{5020, 100504}, set) || matchCats([]int{2040}, set) || !matchCats(nil, set) {
		t.Fatal("matchCats")
	}
	if !matchCats([]int{6000, 101768}, expandCats([]int{101768})) {
		t.Fatal("custom category must match")
	}
	tr := &Tracker{info: rutracker{}.Info(), cats: map[string][]int{}}
	for _, c := range tr.info.Cats {
		tr.cats[c.ID] = append(tr.cats[c.ID], c.Newznab)
	}
	if got := tr.categories("22"); len(got) != 2 || got[0] != 2000 || got[1] != 100022 {
		t.Fatalf("categories(22) = %v", got)
	}
	sc := tr.siteCats([]int{2000})
	if len(sc) < 50 {
		t.Fatalf("siteCats(2000) = %d forums", len(sc))
	}
}

// TestFreeleech: how TeamHD, Kinozal and Tapochek mark the releases whose download is not counted
func TestFreeleech(t *testing.T) {
	count := func(id string, page []byte) map[string]int {
		drv := drivers[id]()
		s := testSession(t, drv, func(*http.Request) []byte { return page })
		rels, err := drv.Search(context.Background(), s, Query{Text: "Дюна"})
		if err != nil {
			t.Fatal(err)
		}
		n := map[string]int{}
		for _, r := range rels {
			if _, ok := r.Extra["fl"]; !ok {
				t.Fatalf("%s: a release without its freeleech said: %+v", id, r)
			}
			n[r.Extra["fl"]]++
		}
		return n
	}
	// TeamHD: the link's colour — gold #f2b101, silver #828b8b (bronze #cd7f32 not marked)
	if n := count("teamhd", fixture(t, "teamhd")); n["gold"] != 6 || n["silver"] != 7 {
		t.Fatalf("teamhd: %v", n)
	}
	// TeamHD's freeleech for the whole site: every release gold
	global := strings.Replace(string(fixture(t, "teamhd")), "<body", `<div class="justify-content-center">Включен фрилич до 01.12.2026</div><body`, 1)
	if n := count("teamhd", []byte(global)); n["gold"] == 0 || n[""] != 0 || n["silver"] != 0 {
		t.Fatalf("teamhd global freeleech: %v", n)
	}
	// Kinozal: the title link's class r1 gold, r2 silver
	if n := count("kinozal", fixture(t, "kinozal")); n["gold"] == 0 || n["silver"] == 0 || n[""] == 0 {
		t.Fatalf("kinozal: %v", n)
	}
	// Tapochek: a gold or a silver icon in the row
	if n := count("tapochek", fixture(t, "tapochek")); n["gold"] != 8 || n["silver"] != 3 {
		t.Fatalf("tapochek: %v", n)
	}
}
