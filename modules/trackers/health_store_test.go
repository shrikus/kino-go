package trackers

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

// TestHealthKept: a tracker's health taken once when it changed, back as it was after a restart (through its JSON);
// a search made before the restore keeps its own
func TestHealthKept(t *testing.T) {
	var h health
	if _, ok := h.take(); ok {
		t.Fatal("nothing happened, yet something to save")
	}
	h.record(nil, 200*time.Millisecond, 7)
	h.record(errors.New("timeout"), time.Second, 0)
	s, ok := h.take()
	if !ok || s.Searches != 2 || s.Fails != 1 || s.LastErr != "timeout" || s.LastOK.IsZero() || s.LastCount != 7 {
		t.Fatalf("taken: %v %+v", ok, s)
	}
	if _, ok := h.take(); ok {
		t.Fatal("taken twice")
	}
	b, _ := json.Marshal(map[string]savedHealth{"x": s})
	var back map[string]savedHealth
	if err := json.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	var fresh health
	fresh.restore(back["x"])
	if !fresh.lastOK.Equal(s.LastOK) || fresh.fails != 1 || fresh.searches != 2 || fresh.lastErr != "timeout" {
		t.Fatalf("restored: %+v", fresh.lastOK)
	}
	var busy health
	busy.record(nil, 0, 1)
	busy.restore(savedHealth{Fails: 5, Searches: 99})
	if busy.searches != 1 || busy.fails != 0 {
		t.Fatal("a search since the start overwritten")
	}
}
