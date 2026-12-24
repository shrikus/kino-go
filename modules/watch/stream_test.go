package watch

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"kino-go/core"
	"kino-go/core/source"
)

// fakeSource: a tracker that answers once let go (nil — at once)
type fakeSource struct {
	id    string
	wait  chan struct{}
	items []source.Item
	err   error
}

func (s fakeSource) ID() string        { return s.id }
func (s fakeSource) Name() string      { return s.id }
func (s fakeSource) Kind() source.Kind { return source.Torrent }
func (s fakeSource) Tags() []string    { return nil }
func (s fakeSource) Search(ctx context.Context, q source.Query) ([]source.Item, error) {
	if s.wait != nil {
		select {
		case <-s.wait:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return s.items, s.err
}

var testHost *core.Host

type hostModule struct{}

func (hostModule) Manifest() core.Manifest { return core.Manifest{ID: "watchtest", Version: "1"} }
func (hostModule) Init(ctx context.Context, h *core.Host) error {
	testHost = h
	return nil
}

func init() { core.Register("watchtest", func() core.Module { return hostModule{} }) }

// the live search as a stream: a quick tracker's releases are there while a slow one is still asked, one that failed
// is told of, the last event says it is over
func TestSearchStream(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	off := map[string]json.RawMessage{} // the modules this one brings along: no real tracker is asked
	for _, id := range []string{"adult", "kinoapi", "kinodb", "tmdb", "telegram", "torrserver", "trackers", "watch"} {
		off[id] = json.RawMessage(`{"enabled": false}`)
	}
	app, err := core.New(ctx, &core.Config{DataDir: t.TempDir(), Modules: off}, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	if n := len(testHost.Sources().All()); n > 0 {
		t.Fatalf("%d real sources", n)
	}
	item := func(src, title, link string) source.Item {
		return source.Item{Source: src, Title: title, Torrent: &source.TorrentInfo{Link: link, Seeders: 5}}
	}
	slow := make(chan struct{})
	reg := testHost.Sources()
	reg.Add(fakeSource{id: "quick", items: []source.Item{item("quick", "Film (2020) 1080p", "/dl/q/1"), item("quick", "Another (1999) 1080p", "/dl/q/2")}})
	reg.Add(fakeSource{id: "broken", err: errors.New("down")})
	reg.Add(fakeSource{id: "slow", wait: slow, items: []source.Item{item("slow", "Film (2020) 720p", "/dl/s/1")}})
	m := &Module{h: testHost}
	srv := httptest.NewServer(http.HandlerFunc(m.handleSearch))
	defer srv.Close()
	resp, err := http.Get(srv.URL + "/?title=Film&original_title=Le+Film&year=2020&from=live&stream=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	in := bufio.NewReader(resp.Body)
	type event struct {
		Done    bool
		Found   int
		Sources []sourceState
		Items   []Item
	}
	next := func() (e event) {
		t.Helper()
		line, err := in.ReadString('\n')
		in.ReadString('\n')
		if err != nil || json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e) != nil {
			t.Fatalf("event %q: %v", line, err)
		}
		return e
	}
	got := map[string]event{}
	for range 2 { // the slow one is held: these two come before it
		e := next()
		got[e.Sources[0].ID] = e
	}
	if e := got["quick"]; len(e.Items) != 1 || !strings.Contains(e.Items[0].Link, "/dl/q/1") {
		t.Errorf("the quick one: %+v", e)
	}
	if e := got["broken"]; e.Sources[0].Error != "down" || len(e.Items) != 0 {
		t.Errorf("the broken one: %+v", e)
	}
	close(slow)
	if e := next(); e.Sources[0].ID != "slow" || len(e.Items) != 1 || e.Found != 3 {
		t.Errorf("the slow one: %+v", e)
	}
	if e := next(); !e.Done {
		t.Errorf("the end: %+v", e)
	}
}
