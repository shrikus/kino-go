package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNameFrom(t *testing.T) {
	for in, want := range map[string]string{
		"newbie":                               "newbie",
		"Иван Петров":                          "Иван_Петров",
		"  @x!y ":                              "xy",
		"🙂":                                    "user",
		"guest":                                "user",
		"a_very_long_name_that_goes_on_and_on": "a_very_long_name_that_goes_on_an",
		// a Cyrillic letter is two bytes: cut to 32 bytes at most
		"Александр Константинович": "Александр_Конста",
	} {
		if got := nameFrom(in); got != want {
			t.Errorf("nameFrom(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestAccountsCreateLogin(t *testing.T) {
	a, h := testAuth(t)
	x := &Accounts{a}
	ctx := context.Background()
	if _, err := a.createUser(ctx, "boss", "secret-1", true); err != nil {
		t.Fatal(err)
	}
	n1, err := x.Create(ctx, "ann")
	if err != nil || n1 != "ann" {
		t.Fatalf("%q %v", n1, err)
	}
	n2, _ := x.Create(ctx, "ann")
	if n2 != "ann-2" {
		t.Fatalf("second: %q", n2)
	}
	// a long Cyrillic name with no username (a Telegram first and last name): cut to fit, a number fits too
	long := "Константин Александрович Иван" // 27 letters and 2 spaces: 29
	l1, err := x.Create(ctx, long)
	if err != nil || !validName(l1) {
		t.Fatalf("long: %q %v", l1, err)
	}
	l2, err := x.Create(ctx, long)
	if err != nil || !validName(l2) || l2 == l1 || !strings.HasSuffix(l2, "-2") {
		t.Fatalf("long, again: %q %v", l2, err)
	}
	if u, ok := x.Get("ann"); !ok || u.Admin || u.Kids {
		t.Fatalf("made %+v", u)
	}
	// a module's login: the device gets a session of its own, as a password login gives
	mux := http.NewServeMux()
	mux.HandleFunc("POST /m/x/login", func(w http.ResponseWriter, r *http.Request) {
		if err := x.Login(w, r, "ann", "test"); err != nil {
			t.Error(err)
		}
	})
	mux.Handle("/", h)
	rec := call(a.wrap(mux), "POST", "/m/x/login", "", "203.0.113.5", "", nil)
	if rec.Code != 401 {
		t.Fatalf("a /m/ path without a session is closed: %d", rec.Code)
	}
	open := http.NewServeMux()
	open.HandleFunc("POST /api/auth/x", func(w http.ResponseWriter, r *http.Request) {
		if err := x.Login(w, r, "ann", "test"); err != nil {
			t.Error(err)
		}
	})
	open.Handle("/", h)
	rec = call(a.wrap(open), "POST", "/api/auth/x", "", "203.0.113.5", "", nil)
	cookies := rec.Result().Cookies()
	if got := call(h, "GET", "/m/x/who", "", "203.0.113.5", "", cookies).Body.String(); got != "who:ann" {
		t.Fatalf("after the login: %q", got)
	}
	if err := x.Login(httptest.NewRecorder(), httptest.NewRequest("POST", "/", nil), "nobody", "test"); err == nil {
		t.Fatal("a login as nobody")
	}
}
