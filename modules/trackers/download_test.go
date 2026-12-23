package trackers

import (
	"context"
	"strings"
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

// goneDrv: the site answers with a page instead of the file (RuTor's "the release does not exist")
type goneDrv struct{ *fakeDrv }

func (goneDrv) Download(context.Context, *Session, string) (*Download, error) {
	return &Download{Torrent: []byte("<html>")}, nil
}

func TestDownloadGoneByMagnet(t *testing.T) {
	w := newWorld(t)
	x, _ := testIndex(t)
	w.pub.index, w.priv.index = x, x
	w.pub.drv, w.priv.drv = goneDrv{w.drv}, goneDrv{w.drv}
	ctx := context.Background()
	hash := strings.Repeat("ab", 20)
	x.Upsert(ctx, "pub", []Release{{Ref: "1", Title: "Film", InfoHash: hash, Magnet: "magnet:?xt=urn:btih:" + hash + "&dn=Film"},
		{Ref: "2", Title: "Film 2", InfoHash: hash}, {Ref: "3", Title: "Film 3"}})
	x.Upsert(ctx, "priv", []Release{{Ref: "1", Title: "Film", InfoHash: hash}})
	for _, ref := range []string{"1", "2"} {
		if d, err := w.pub.download(w.anna, ref); err != nil || magnetHash(d.Magnet) != hash {
			t.Fatalf("%s: %+v %v", ref, d, err)
		}
	}
	if _, err := w.pub.download(w.anna, "3"); err == nil {
		t.Fatal("no hash known: the error stays")
	}
	if _, err := w.priv.download(ctx, "1"); err == nil {
		t.Fatal("a private tracker's needs its own file")
	}
}
