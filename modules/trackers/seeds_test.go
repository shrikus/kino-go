package trackers

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
)

type fakeSeedsMaster struct {
	Master
	got  [][]SeedRow
	rels [][]ReleaseRow
	fail bool
}

func (f *fakeSeedsMaster) Search(context.Context, string, string, int) (json.RawMessage, error) {
	return json.RawMessage(`[]`), nil
}
func (f *fakeSeedsMaster) Counts(context.Context) (map[string]int, error) { return nil, nil }
func (f *fakeSeedsMaster) Seeds(_ context.Context, rows []SeedRow) (int, error) {
	f.got = append(f.got, append([]SeedRow(nil), rows...))
	return len(rows), nil
}
func (f *fakeSeedsMaster) Releases(_ context.Context, rows []ReleaseRow) (int, error) {
	f.rels = append(f.rels, append([]ReleaseRow(nil), rows...))
	if f.fail {
		return 0, context.DeadlineExceeded
	}
	return len(rows), nil
}

// a live search's seeders go to the master in batches; the same release not again within seedsAgain
func TestSeedsToMaster(t *testing.T) {
	f := &fakeSeedsMaster{}
	SetMaster(f)
	defer SetMaster(nil)
	seeds.Lock()
	seeds.pending, seeds.sent = nil, nil
	seeds.Unlock()
	seeds.once.Do(func() {}) // no background loop in the test: sent by hand

	rels := make([]Release, 0, seedsBatch+5)
	for i := range seedsBatch + 5 {
		rels = append(rels, Release{Ref: "r" + strconv.Itoa(i), Seeders: i, Leechers: 1})
	}
	rels = append(rels, Release{Ref: "", Seeders: 9}) // no ref: not sent
	noteSeeds("rt", rels, nil)
	sendSeeds(context.Background())
	if len(f.got) != 2 || len(f.got[0])+len(f.got[1]) != seedsBatch+5 {
		t.Fatalf("batches: %d", len(f.got))
	}
	noteSeeds("rt", rels[:3], nil) // just sent: not again
	noteSeeds("nnm", []Release{{Ref: "x", Seeders: 2}}, nil)
	sendSeeds(context.Background())
	if len(f.got) != 3 || len(f.got[2]) != 1 || f.got[2][0] != (SeedRow{Tracker: "nnm", Ref: "x", Seeders: 2}) {
		t.Fatalf("after: %+v", f.got[2:])
	}
}
