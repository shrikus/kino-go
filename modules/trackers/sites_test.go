package trackers

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"kino-go/core"
)

func TestFailover(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("<html>ok</html>")) }))
	defer up.Close()
	down := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	downURL := down.URL + "/"
	down.Close() // nothing answers there now
	db, err := core.OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	st := core.NewStore(db, t.TempDir(), "trackers")
	s, err := newSession("mirrortest", downURL, "", 1, Account{}, st, 2*time.Second, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	tr := &Tracker{info: Info{ID: "mirrortest", Type: "public"}, s: s, own: &acct{s: s}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	mirrors["mirrortest"] = []string{downURL, up.URL + "/"}
	defer delete(mirrors, "mirrortest")
	tr.failover(context.Background())
	if got := tr.s.Base().String(); got != up.URL+"/" {
		t.Fatalf("moved to %s, want the answering one", got)
	}
	if b, ok, _ := st.KV(context.Background(), siteKey("mirrortest")); !ok || string(b) != up.URL+"/" {
		t.Fatalf("the new address not kept: %q", b)
	}
	// asked again at once: not looked for twice within 10 minutes
	tr.setSite(siteURL(downURL))
	tr.failover(context.Background())
	if tr.s.Base().String() != downURL {
		t.Fatal("a second failover within 10 minutes")
	}
}

// the address changes while the sessions work (go test -race); a user's session follows
func TestSetSiteWhileUsed(t *testing.T) {
	w := newWorld(t)
	side := w.priv.side(w.anna)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			side.s.URL("x")
			w.priv.Status()
		}
	}()
	for range 200 {
		w.priv.setSite(siteURL("https://other.invalid"))
	}
	<-done
	if u := side.s.URL("x"); u != "https://other.invalid/x" {
		t.Fatal(u)
	}
}
