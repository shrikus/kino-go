package trackers

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

func testIndex(t *testing.T) (*Index, *core.Store) {
	t.Helper()
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	x, err := openIndex(db)
	if err != nil {
		t.Fatal(err)
	}
	return x, core.NewStore(db, t.TempDir(), "trackers")
}

func TestIndexSearch(t *testing.T) {
	x, _ := testIndex(t)
	ctx := context.Background()
	x.Upsert(ctx, "rt", []Release{
		{Ref: "1", Title: "Клан Сопрано / The Sopranos / Сезон: 1 [1999, BDRip]", Seeders: 10},
		{Ref: "2", Title: "Дюна: Часть вторая / Dune: Part Two [2024, UHD BDRemux 2160p, HDR10, Dolby Vision]", Seeders: 400},
		{Ref: "3", Title: "Ёлки 5 (2016) WEB-DL 1080p", Seeders: 5},
		{Ref: "4", Title: "Дюна / Dune (1984) BDRip", Seeders: 50},
	})
	x.Upsert(ctx, "other", []Release{{Ref: "1", Title: "Дюна (2021)", Seeders: 1000}})
	for q, want := range map[string]string{
		"клан сопрано": "1",   // case
		"СОПРАНО":      "1",   // case, Cyrillic
		"Елки":         "3",   // ё = е
		"сопр":         "1",   // word prefix
		"dune two":     "2",   // all words, any order
		"дюна":         "2,4", // most seeded first, only this tracker
	} {
		rels, err := x.Search(ctx, "rt", q, 10)
		if err != nil {
			t.Fatal(err)
		}
		var refs []string
		for _, r := range rels {
			refs = append(refs, r.Ref)
		}
		if got := strings.Join(refs, ","); got != want {
			t.Errorf("Search(%q) = %s, want %s", q, got, want)
		}
	}
	if rels, _ := x.Search(ctx, "rt", "!!!", 10); len(rels) != 0 {
		t.Error("a query without words must find nothing")
	}
}

func TestIndexUpsertKeepsKnown(t *testing.T) {
	x, _ := testIndex(t)
	ctx := context.Background()
	date := time.Date(2024, 5, 1, 0, 0, 0, 0, msk)
	x.Upsert(ctx, "rutor", []Release{{Ref: "9", Title: "Old title", Cat: "1", Size: 100, Seeders: 1, Date: date,
		Magnet: "magnet:?xt=urn:btih:AA", Extra: map[string]string{"imdb": "tt1"}}})
	// a search page: no category, no date, no magnet; new title and seeders
	x.Upsert(ctx, "rutor", []Release{{Ref: "9", Title: "New title", Seeders: 7}})
	rels, _ := x.Search(ctx, "rutor", "new", 10)
	if len(rels) != 1 {
		t.Fatalf("the renamed release is not found by its new title: %v", rels)
	}
	r := rels[0]
	if r.Cat != "1" || r.Size != 100 || !r.Date.Equal(date) || r.Magnet == "" || r.Seeders != 7 || r.Extra["imdb"] != "tt1" {
		t.Fatalf("merge rules broken: %+v", r)
	}
	if old, _ := x.Search(ctx, "rutor", "old", 10); len(old) != 0 {
		t.Fatal("the old title is still in the full-text index")
	}
	if n := x.Count(ctx, "rutor"); n != 1 {
		t.Fatalf("count = %d", n)
	}
}

func TestMergeReleases(t *testing.T) {
	live := []Release{{Ref: "1", Title: "a", Seeders: 9}, {Ref: "2", Title: "b"}}
	indexed := []Release{{Ref: "2", Title: "b", Cat: "5", Seeders: 1}, {Ref: "3", Title: "c", Cat: "1"}}
	got := mergeReleases(live, indexed)
	if len(got) != 3 || got[0].Ref != "1" || got[1].Cat != "5" || got[2].Ref != "3" {
		t.Fatalf("merge = %+v", got)
	}
}

func TestMegapeerList(t *testing.T) {
	mp := megapeer{}
	page := fixture(t, "megapeer")
	s := testSession(t, mp, func(*http.Request) []byte { return page })
	rels, next, err := mp.List(context.Background(), s, "80", "1")
	if err != nil || len(rels) < 40 || next != "2" {
		t.Fatalf("megapeer: %d releases, next %q, %v", len(rels), next, err)
	}
	for _, r := range rels {
		if r.Title == "" || r.Ref == "" || r.Size <= 0 || r.Date.IsZero() || r.Cat != "80" {
			t.Fatalf("megapeer incomplete %+v", r)
		}
	}
}
