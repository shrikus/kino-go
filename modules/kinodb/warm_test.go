package kinodb

import (
	"strconv"
	"testing"
)

// a burst of warm calls adds work to one queue — each path once, at most warmMax — not a goroutine per call
func TestWarmQueue(t *testing.T) {
	warming.Lock()
	warming.running = true // the worker is busy: nothing starts here
	warming.Unlock()
	defer func() {
		warming.Lock()
		warming.queue, warming.queued, warming.running = nil, nil, false
		warming.Unlock()
	}()
	var paths []string
	for i := 0; i < warmMax+50; i++ {
		paths = append(paths, "/series/"+strconv.Itoa(i%(warmMax+20)))
	}
	warmAhead(paths)
	warmAhead(paths)
	warming.Lock()
	defer warming.Unlock()
	if len(warming.queue) != warmMax || len(warming.queued) != warmMax {
		t.Fatalf("queue %d, queued %d", len(warming.queue), len(warming.queued))
	}
}
