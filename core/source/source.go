// Package source defines the common model for everything that can be watched: torrent trackers now,
// online balancers later. Ranking and "Watch" work on []Item from all sources regardless of kind.
package source

import (
	"context"
	"sort"
	"sync"
	"time"
)

type Kind int

const (
	Torrent Kind = iota
	Stream
)

func (k Kind) String() string {
	if k == Stream {
		return "stream"
	}
	return "torrent"
}

// Query describes what to look for. Text is a free-text search; the other fields come from the TMDB card
// when the search is made for a specific title.
type Query struct {
	Text       string
	Categories []int // Newznab categories (2000 movies, 5000 TV, 5070 anime, 6000 XXX, ...); empty = any
	Title      string
	OrigTitle  string
	Year       int
	Serial     bool
	Season     int
	Episode    int
	// IndexFirst: a source with an index of its own answers from it when it has releases (at once), its live search
	// refreshing it behind for the next time; none there — searched live
	IndexFirst bool
}

// Item is one playable option: a torrent release or an online stream.
type Item struct {
	Source  string // source id: "rutracker", "kinozal", later "vokino"
	Title   string
	Quality Quality
	Torrent *TorrentInfo // Kind == Torrent
	Stream  *StreamInfo  // Kind == Stream
}

type TorrentInfo struct {
	Size       int64
	Seeders    int
	Leechers   int
	Grabs      int
	Date       time.Time
	Details    string // topic page on the tracker
	Link       string // our /dl/ link: .torrent or redirect to magnet
	Magnet     string // when the tracker lists it directly
	InfoHash   string
	Categories []int  // Newznab + custom (100000 + tracker category id), as Jackett reports them
	Category   string // tracker's own category id
	Freeleech  string // "gold" (the download is not counted), "silver" (half), "" (counted or not known)
}

// StreamInfo is a placeholder for online sources (stage "online", not implemented yet).
type StreamInfo struct {
	Voice string
	URL   string
}

// Quality is filled by the ranking module (stage 2).
type Quality struct {
	Resolution int
	HDR        string
	Audio      string
	Origin     string
}

type Source interface {
	ID() string
	Name() string
	Kind() Kind
	Tags() []string
	Search(ctx context.Context, q Query) ([]Item, error)
}

// Registry holds all sources registered by modules.
type Registry struct {
	mu      sync.RWMutex
	sources map[string]Source
}

func NewRegistry() *Registry { return &Registry{sources: map[string]Source{}} }

func (r *Registry) Add(s Source) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources[s.ID()] = s
}

func (r *Registry) Get(id string) Source {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.sources[id]
}

// All returns sources sorted by id.
func (r *Registry) All() []Source {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Source, 0, len(r.sources))
	for _, s := range r.sources {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func HasTag(s Source, tag string) bool {
	for _, t := range s.Tags() {
		if t == tag {
			return true
		}
	}
	return false
}
