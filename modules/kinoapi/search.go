package kinoapi

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"
)

// A search asks the master for each of its trackers and for each of a title's names: a dozen questions of one moment.
// They go as one call, rel_search_many: up to 20 trackers by up to 5 texts, every pair answered.

const (
	manyTrackers = 20
	manyTexts    = 5
	manyTimeout  = 30 * time.Second
)

// manyWindow: how long the first question waits for the others
var manyWindow = 10 * time.Millisecond

type pair struct{ tracker, text string }

type found struct {
	rows json.RawMessage
	err  error
}

// searches: the questions gathered for the next call
type searches struct {
	mu      sync.Mutex
	limit   int
	pending map[pair][]chan found
}

func (r releases) Search(ctx context.Context, tracker, text string, limit int) (json.RawMessage, error) {
	s := &r.m.searches
	ch := make(chan found, 1)
	s.mu.Lock()
	if s.pending == nil {
		s.pending = map[pair][]chan found{}
		time.AfterFunc(manyWindow, r.searchMany)
	}
	s.limit = max(s.limit, limit)
	p := pair{tracker, text}
	s.pending[p] = append(s.pending[p], ch)
	s.mu.Unlock()
	select {
	case f := <-ch:
		return f.rows, f.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// searchMany: asks what has gathered
func (r releases) searchMany() {
	s := &r.m.searches
	s.mu.Lock()
	pending, limit := s.pending, s.limit
	s.pending, s.limit = nil, 0
	s.mu.Unlock()
	for _, c := range calls(pending) {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), manyTimeout)
			defer cancel()
			var out []struct {
				Tracker string          `json:"tracker"`
				Text    string          `json:"text"`
				Rows    json.RawMessage `json:"rows"`
			}
			err := r.m.rpc(ctx, "rel_search_many", map[string]any{"p_trackers": c.trackers, "p_texts": c.texts, "p_limit": limit}, &out)
			rows := map[pair]json.RawMessage{}
			for _, x := range out {
				rows[pair{x.Tracker, x.Text}] = x.Rows
			}
			for _, tracker := range c.trackers {
				for _, text := range c.texts {
					p := pair{tracker, text}
					f := found{rows[p], err}
					if err == nil && f.rows == nil {
						f.err = errors.New("kinoapi: rel_search_many: no answer for " + tracker)
					}
					for _, ch := range pending[p] {
						ch <- f
					}
				}
			}
		}()
	}
}

type call struct{ trackers, texts []string }

// calls: the pairs as few calls — the texts asked of the same trackers go together
func calls(pending map[pair][]chan found) []call {
	of := map[string][]string{} // a text's trackers
	for p := range pending {
		of[p.text] = append(of[p.text], p.tracker)
	}
	same := map[string]*call{}
	for text, trackers := range of {
		slices.Sort(trackers)
		key := strings.Join(trackers, "\n")
		if same[key] == nil {
			same[key] = &call{trackers: trackers}
		}
		same[key].texts = append(same[key].texts, text)
	}
	var out []call
	for _, c := range same {
		slices.Sort(c.texts)
		for trackers := range slices.Chunk(c.trackers, manyTrackers) {
			for texts := range slices.Chunk(c.texts, manyTexts) {
				out = append(out, call{trackers, texts})
			}
		}
	}
	return out
}
