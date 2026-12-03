package trackers

import (
	"context"
	"math"
	"strings"
	"testing"
)

func TestMagnetHash(t *testing.T) {
	for in, want := range map[string]string{
		"magnet:?xt=urn:btih:0123456789ABCDEF0123456789abcdef01234567&dn=x": "0123456789abcdef0123456789abcdef01234567",
		"magnet:?xt=urn:btih:AERUKZ4JVPG66AJDIVTYTK6N54ASGRLH":              "0123456789abcdef0123456789abcdef01234567",
		"magnet:?xt=urn:btih:nothex":                                        "",
		"https://example.org/x.torrent":                                     "",
	} {
		if got := magnetHash(in); got != want {
			t.Errorf("magnetHash(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestProbeCandidates: the tracks walk's releases — the public trackers' that are on, with a hash, enough seeders and
// size, the most seeded first from the cursor (its index made as the module makes it at its start)
func TestProbeCandidates(t *testing.T) {
	x, store := testIndex(t)
	if _, err := x.db.Exec(probeIndex); err != nil {
		t.Fatal(err)
	}
	pub := &Tracker{info: Info{ID: "pub", Type: "public"}}
	pub.on.Store(true)
	priv := &Tracker{info: Info{ID: "priv", Type: "private"}}
	priv.on.Store(true)
	defer active.Store(nil)
	active.Store(&Module{trackers: []*Tracker{pub, priv}, index: x})
	_ = store
	ctx := context.Background()
	h := func(c byte) string { return strings.Repeat(string(c), 40) }
	x.Upsert(ctx, "pub", []Release{
		{Ref: "a", Title: "A", InfoHash: h('a'), Seeders: 50, Size: 4 << 30},
		{Ref: "b", Title: "B", Magnet: "magnet:?xt=urn:btih:" + h('b'), Seeders: 90, Size: 8 << 30},
		{Ref: "c", Title: "C", InfoHash: h('c'), Seeders: 1, Size: 8 << 30},    // too few seeders
		{Ref: "d", Title: "D", InfoHash: h('d'), Seeders: 70, Size: 100 << 20}, // too small
		{Ref: "e", Title: "E", Seeders: 80, Size: 8 << 30},                     // no hash
	})
	x.Upsert(ctx, "priv", []Release{{Ref: "p", Title: "P", InfoHash: h('f'), Seeders: 99, Size: 8 << 30}})
	list, err := ProbeCandidates(ctx, math.MaxInt32, 0, 10)
	if err != nil || len(list) != 2 || list[0].Hash != h('b') || list[1].Hash != h('a') || !strings.HasPrefix(list[1].Magnet, "magnet:?xt=urn:btih:") {
		t.Fatalf("%v %+v", err, list)
	}
	if rest, _ := ProbeCandidates(ctx, list[0].Seeders, list[0].Row, 10); len(rest) != 1 || rest[0].Hash != h('a') {
		t.Fatalf("after the cursor: %+v", rest)
	}
}
