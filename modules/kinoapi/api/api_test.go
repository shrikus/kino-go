package api

import (
	"context"
	"testing"
	"time"
)

// TestPace: requests spread at PerSecond — 10 of them take about half a second, not an instant
func TestPace(t *testing.T) {
	start := time.Now()
	for i := 0; i < 10; i++ {
		if err := wait(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 400*time.Millisecond {
		t.Fatalf("10 requests in %v", d)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 50; i++ {
		wait(context.Background()) // a queue ahead
	}
	if wait(ctx) == nil {
		t.Fatal("an ended context waited its turn")
	}
}
