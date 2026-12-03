package trackers

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestSelezenParse(t *testing.T) {
	for _, name := range []string{"selezen-list", "selezen-search", "selezen-detail"} {
		fixture(t, name) // skips without the saved pages (they stay out of the public repository)
	}
	list := selezenCards(fixture(t, "selezen-list"))
	if len(list) != 10 {
		t.Fatalf("list: %d cards, want 10", len(list))
	}
	for _, r := range list {
		if r.Title == "" || r.Ref == "" || r.Size <= 0 || r.Date.IsZero() || !strings.HasPrefix(r.Details, "https://") || r.Cat == "" {
			t.Fatalf("list card: %+v", r)
		}
	}
	serial := 0
	for _, r := range list {
		if strings.HasPrefix(r.Cat, "tv-") {
			serial++
		}
	}
	if serial == 0 {
		t.Fatal("no series recognised ([S02], 01x01…)")
	}
	found := selezenCards(fixture(t, "selezen-search"))
	if len(found) != 10 || found[0].Seeders == 0 && found[0].Grabs == 0 {
		t.Fatalf("search: %d cards, first %+v", len(found), found)
	}

	drv := selezen{}
	s := testSession(t, drv, func(r *http.Request) []byte { return fixture(t, "selezen-detail") })
	d, err := drv.Download(context.Background(), s, "13262")
	if err != nil || !strings.HasPrefix(d.Magnet, "magnet:?xt=urn:btih:") || strings.Contains(d.Magnet, "&amp;") {
		t.Fatalf("download: %v %+v", err, d)
	}
}
