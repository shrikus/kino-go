package limit

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"kino-go/core"
)

func TestRate(t *testing.T) {
	now := time.Unix(1000, 0)
	r := &Rate{Burst: 3, Every: 10 * time.Second, now: func() time.Time { return now }}
	for i := 0; i < 3; i++ {
		if !r.Allow("a") {
			t.Fatal("within the burst", i)
		}
	}
	if r.Allow("a") || !r.Allow("b") {
		t.Fatal("over the burst, or another's counted")
	}
	now = now.Add(10 * time.Second)
	if !r.Allow("a") || r.Allow("a") {
		t.Fatal("one each period after")
	}
}

func TestSlots(t *testing.T) {
	s := &Slots{Max: 1}
	leave, ok := s.Take("a")
	if _, again := s.Take("a"); !ok || again {
		t.Fatal("one at once")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := s.Wait(ctx, "a"); err == nil {
		t.Fatal("waited past the time")
	}
	leave()
	leave() // twice: counted once
	if _, err := s.Wait(context.Background(), "a"); err != nil || s.n["a"] != 1 {
		t.Fatal("given back", err, s.n)
	}
}

func TestWho(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "203.0.113.5:1000"
	guest := r.WithContext(core.WithViewer(r.Context(), core.Viewer{Name: core.GuestName, Guest: true}))
	anna := r.WithContext(core.WithViewer(r.Context(), core.Viewer{Name: "anna"}))
	if Who(r) != "ip/203.0.113.5" || Who(guest) != Who(r) || Who(anna) != "user/anna" {
		t.Fatal(Who(r), Who(guest), Who(anna))
	}
	r.RemoteAddr = "[2001:db8:1:2:3::4]:1000"
	if Who(r) != "ip/2001:db8:1:2::/64" {
		t.Fatal(Who(r))
	}
}
