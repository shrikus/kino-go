package trackers

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// a live search's releases go to the master in batches, with the info hash and not the magnet; the same release not
// again within relsAgain; a failed batch waits for the next round
func TestReleasesToMaster(t *testing.T) {
	f := &fakeSeedsMaster{}
	SetMaster(f)
	defer SetMaster(nil)
	rels.Lock()
	rels.pending, rels.sent = nil, nil
	rels.Unlock()
	rels.once.Do(func() {}) // no background loop in the test: sent by hand

	found := make([]Release, 0, relsBatch+3)
	for i := range relsBatch + 3 {
		found = append(found, Release{Ref: "r" + strconv.Itoa(i), Title: " Фильм " + strconv.Itoa(i) + " ", Seeders: i})
	}
	found = append(found, Release{Ref: "", Title: "no ref"}, Release{Ref: "nt", Title: "  "}) // not sent
	found[0].Magnet = "magnet:?xt=urn:btih:ABCDEF0123456789ABCDEF0123456789ABCDEF01&tr=http%3A%2F%2Fx%2Fann%3Fpasskey%3Dsecret"
	found[0].Date = time.Unix(1700000000, 0)
	noteReleases("rt", found, nil)
	sendReleases(context.Background())
	if len(f.rels) != 2 || len(f.rels[0])+len(f.rels[1]) != relsBatch+3 {
		t.Fatalf("batches: %d", len(f.rels))
	}
	var first ReleaseRow
	for _, b := range f.rels {
		for _, r := range b {
			if r.Ref == "r0" {
				first = r
			}
		}
	}
	if first.InfoHash != "abcdef0123456789abcdef0123456789abcdef01" || first.Title != "Фильм 0" || first.Date != 1700000000 {
		t.Fatalf("row: %+v", first)
	}

	noteReleases("rt", found[:3], nil) // just sent: not again
	f.fail = true
	noteReleases("nnm", []Release{{Ref: "x", Title: "X"}}, nil)
	sendReleases(context.Background()) // fails: back in the queue
	f.fail = false
	sendReleases(context.Background())
	last := f.rels[len(f.rels)-1]
	if len(last) != 1 || last[0].Tracker != "nnm" || last[0].Ref != "x" {
		t.Fatalf("after: %+v", f.rels[2:])
	}
}
