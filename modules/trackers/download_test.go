package trackers

import (
	"context"
	"testing"
)

// A release updated in place (a series' new episode: the same topic, a new title, a new .torrent) is fetched again;
// the same release is served from the cache.
func TestDownloadRefetchesUpdatedRelease(t *testing.T) {
	w := newWorld(t)
	x, _ := testIndex(t)
	w.pub.index = x
	ctx := context.Background()
	x.Upsert(ctx, "pub", []Release{{Ref: "7", Title: "Сериал / Сезон: 1 / Серии: 1-6 из 8 [2026, WEBRip 2160p]"}})
	dls := func() int { w.drv.mu.Lock(); defer w.drv.mu.Unlock(); return w.drv.dls }
	for i := 0; i < 2; i++ {
		if _, err := w.pub.download(w.anna, "7"); err != nil {
			t.Fatal(err)
		}
	}
	if n := dls(); n != 1 {
		t.Fatalf("the same release: %d downloads, want 1 (cached)", n)
	}
	x.Upsert(ctx, "pub", []Release{{Ref: "7", Title: "Сериал / Сезон: 1 / Серии: 1-7 из 8 [2026, WEBRip 2160p]"}})
	if _, err := w.pub.download(w.anna, "7"); err != nil {
		t.Fatal(err)
	}
	if n := dls(); n != 2 {
		t.Fatalf("the release updated: %d downloads, want 2 (fetched again)", n)
	}
}
