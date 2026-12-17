package trackers

import (
	"sync"
	"sync/atomic"
	"testing"
)

// the server's browsers: no more than remoteMax at once however many start together, one per person
func TestRemoteSlots(t *testing.T) {
	var got atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			if reserveRemote(string(rune('a' + i))) {
				got.Add(1)
			}
		}(i)
	}
	wg.Wait()
	if n := got.Load(); n != remoteMax {
		t.Fatalf("%d browsers started at once", n)
	}
	for i := 0; i < 20; i++ {
		releaseRemote(string(rune('a' + i)))
	}
	if !reserveRemote("ann") || reserveRemote("ann") {
		t.Fatal("one per person")
	}
	releaseRemote("ann")
}
