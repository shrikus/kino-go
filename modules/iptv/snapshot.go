package iptv

// A loaded playlist and its guide kept on disk: after a restart a playlist comes back from there at once — the
// channels and what is on — while it is loaded afresh in the background (a guide is tens of MB and takes a minute
// or two to download and read).

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// snapMax: an older snapshot is not used, whatever the refresh period — its guide was taken up to 36 h ahead
// (load.go), and what is on now must be in it
const snapMax = 30 * time.Hour

type snapChannel struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Logo    string `json:"logo,omitempty"`
	Group   string `json:"group"`
	Archive int    `json:"archive,omitempty"`
	TVG     string `json:"tvg,omitempty"`
	URL     string `json:"url"`
}

type snapshot struct {
	At       int64             `json:"at"`
	EPG      string            `json:"epg,omitempty"`
	Groups   []string          `json:"groups"`
	Channels []snapChannel     `json:"channels"`
	Guide    map[string][]Prog `json:"guide,omitempty"`
}

func (m *Module) snapPath(key string) string {
	return filepath.Join(m.store.Dir, "iptv", key+".json.gz")
}

// saveSnap writes a loaded playlist down (a whole file, then renamed: never half of one)
func (m *Module) saveSnap(key string, st *loaded) {
	m.mu.RLock()
	s := snapshot{At: st.at.Unix(), EPG: st.epg, Groups: st.groups, Guide: st.guide}
	for _, c := range st.channels {
		s.Channels = append(s.Channels, snapChannel{c.ID, c.Name, c.Logo, c.Group, c.Archive, c.tvg, c.url})
	}
	m.mu.RUnlock()
	path := m.snapPath(key)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return
	}
	gz := gzip.NewWriter(f)
	err = json.NewEncoder(gz).Encode(s)
	if cerr := gz.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return
	}
	os.Rename(tmp, path)
}

// dropSnap: a playlist no longer in use is not kept on disk either
func (m *Module) dropSnap(key string) { os.Remove(m.snapPath(key)) }

// loadSnap: a playlist as it was written down (ok false: none, or too old)
func (m *Module) loadSnap(key string) (*loaded, bool) {
	f, err := os.Open(m.snapPath(key))
	if err != nil {
		return nil, false
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, false
	}
	var s snapshot
	if json.NewDecoder(gz).Decode(&s) != nil || time.Since(time.Unix(s.At, 0)) > min(max(m.refresh(), 12*time.Hour), snapMax) || len(s.Channels) == 0 {
		return nil, false
	}
	st := &loaded{groups: s.Groups, epg: s.EPG, guide: s.Guide, at: time.Unix(s.At, 0)}
	for _, c := range s.Channels {
		st.channels = append(st.channels, Channel{ID: c.ID, Name: c.Name, Logo: c.Logo, Group: c.Group, Archive: c.Archive, tvg: c.TVG, url: c.URL})
	}
	return st, true
}
