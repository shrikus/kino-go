package watch

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino-go/core"
	"kino-go/core/source"
	"kino-go/modules/rank"
)

func TestLinkKey(t *testing.T) {
	bg := context.Background()
	if k := linkKey(core.WithViewer(bg, core.Viewer{Name: "anna", Key: "ka"})); k != "ka" {
		t.Fatalf("a user's links: %q", k)
	}
	if k := linkKey(core.WithViewer(bg, core.Viewer{Name: core.GuestName, Guest: true})); k != "" {
		t.Fatalf("a guest got a key: %q", k)
	}
	if k := linkKey(bg); k != "" {
		t.Fatalf("nobody's links: %q", k)
	}
}

// the de-duplication key is not the link's key: every link carries the viewer's. One torrent on two trackers stays
// on both (the client shows them as one release); twice on one tracker — once
func TestRankItemsLinks(t *testing.T) {
	items := []source.Item{
		{Source: "a", Title: "Film 2020 1080p", Torrent: &source.TorrentInfo{Link: "/dl/a/1", InfoHash: "abc", Seeders: 5}},
		{Source: "a", Title: "Film 2020 1080p", Torrent: &source.TorrentInfo{Link: "/dl/a/9", InfoHash: "abc", Seeders: 2}},
		{Source: "b", Title: "Film 2020 1080p", Torrent: &source.TorrentInfo{Link: "/dl/b/2", InfoHash: "ABC", Seeders: 9}},
		{Source: "c", Title: "Film 2020 720p", Torrent: &source.TorrentInfo{Link: "/dl/c/3", Seeders: 1}},
		{Source: "d", Title: "Film 2020 720p", Torrent: &source.TorrentInfo{Link: "/dl/d/4?x=1", Seeders: 1}},
	}
	m := &Module{}
	out := m.rankItems(items, rank.Card{Titles: []string{"Film"}, Year: 2020}, rank.Prefs{}, "https://kino", "ka", nil)
	if len(out) != 4 {
		t.Fatalf("one release on two trackers: %d items", len(out))
	}
	links := map[string]bool{}
	for _, it := range out {
		links[it.Link] = true
	}
	for _, want := range []string{"https://kino/dl/a/1?apikey=ka", "https://kino/dl/b/2?apikey=ka", "https://kino/dl/c/3?apikey=ka", "https://kino/dl/d/4?x=1&apikey=ka"} {
		if !links[want] {
			t.Fatalf("no %s in %v", want, links)
		}
	}
	// a guest: no key added — a public file's link comes signed from the tracker
	guest := []source.Item{{Source: "d", Title: "Film 2020", Torrent: &source.TorrentInfo{Link: "/dl/d/4?apikey=pub-x"}}}
	out = m.rankItems(guest, rank.Card{Titles: []string{"Film"}}, rank.Prefs{}, "https://kino", "", nil)
	if out[0].Link != "https://kino/dl/d/4?apikey=pub-x" || strings.Count(out[0].Link, "apikey") != 1 {
		t.Fatalf("a guest's signed link: %s", out[0].Link)
	}
}

func TestRankItemsMagnet(t *testing.T) {
	out := (&Module{}).rankItems([]source.Item{{Source: "a", Title: "Film 2020 1080p",
		Torrent: &source.TorrentInfo{Link: "/dl/a/1", Magnet: "magnet:?xt=urn:btih:abc", Details: "https://x.invalid/1"}}},
		rank.Card{Titles: []string{"Film"}}, rank.Prefs{}, "https://kino", "", nil)
	if out[0].Magnet != "magnet:?xt=urn:btih:abc" || out[0].Details != "https://x.invalid/1" {
		t.Fatalf("%q %q", out[0].Magnet, out[0].Details)
	}
}

// a children's profile searches for a card it was shown, never a title typed by hand
func TestKidsSearchNeedsCard(t *testing.T) {
	m := &Module{}
	r := httptest.NewRequest("GET", "/m/watch/search?title=Пила&year=2004", nil)
	r = r.WithContext(core.WithViewer(r.Context(), core.Viewer{Name: "kid", Kids: true, Age: 12}))
	w := httptest.NewRecorder()
	m.handleSearch(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("a title by hand: %d", w.Code)
	}
}
