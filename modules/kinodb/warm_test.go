package kinodb

import (
	"strconv"
	"testing"
	"time"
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

// a panic warming one series costs that one: the worker goes on and stops cleanly
func TestWarmPanic(t *testing.T) {
	was := warmOne
	var done []string
	warmOne = func(p string) {
		defer func() { recover() }()
		if p == "/series/bad" {
			panic("boom")
		}
		done = append(done, p)
	}
	defer func() { warmOne = was }()
	warmAhead([]string{"/series/bad", "/series/ok"})
	deadline := time.Now().Add(5 * time.Second)
	for {
		warming.Lock()
		running := warming.running
		warming.Unlock()
		if !running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the worker never stopped")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(done) != 1 || done[0] != "/series/ok" {
		t.Fatalf("done: %v", done)
	}
}
