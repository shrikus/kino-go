package torrserver

// The master: releases' tracks kept elsewhere (the master, kinoapi: modules/kinoapi).
// With one set, every release's tracks this server reads (a client's, the tracks walk's) are handed to the master as
// they came (TorrServer's answer and the file list: the master reads them with its own parser), and the tracks of
// releases not known here are asked from it and kept here.

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"kino-go/modules/trackers"
)

// Master: the master's tracks (modules/master implements it)
type Master interface {
	// Probes: the tracks of torrents (hashes) and releases (sha1 of their refs, hex) -> Probe's JSON by each
	Probes(ctx context.Context, hashes, refs []string) (byHash, byRef map[string]json.RawMessage, err error)
	// Submit: a release's tracks as read here (probeIn's JSON)
	Submit(ctx context.Context, body json.RawMessage) error
	// Unprobed: releases of these trackers whose tracks nobody read yet, the most seeded first after the cursor
	// (seeders, hash: from the top — math.MaxInt32, "")
	Unprobed(ctx context.Context, ids []string, seeders int, hash string, limit int) ([]trackers.ProbeCandidate, error)
	// ProbeCounts: the master's releases with tracks and their sound and subtitle tracks
	ProbeCounts(ctx context.Context) (ProbeCounts, error)
}

// ProbeCounts: releases with their tracks known, and the tracks they hold
type ProbeCounts struct {
	Probes int `json:"probes"`
	Audio  int `json:"audio"`
	Subs   int `json:"subs"`
}

// masterCounts: the master's counts as last asked (Status shows them; asked again after countsFresh, in the
// background)
var masterCounts struct {
	sync.Mutex
	n    *ProbeCounts
	at   time.Time
	busy bool
	done chan struct{} // closed as the asking under way ends
}

// countsFresh: a minute — the master keeps the numbers ready
const countsFresh = time.Minute

// countsWait: how long the first asker waits for them (after a start there is nothing to show yet)
const countsWait = 2 * time.Second

// theMasterCounts: the master's counts (nil — no master, or not known yet). The first ones are waited for, countsWait at most
func theMasterCounts(ctx context.Context) *ProbeCounts {
	mm := theMaster()
	if mm == nil {
		return nil
	}
	c := &masterCounts
	c.Lock()
	defer c.Unlock()
	if time.Since(c.at) > countsFresh && !c.busy {
		c.busy, c.done = true, make(chan struct{})
		done := c.done
		go func() {
			defer close(done)
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			n, err := mm.ProbeCounts(ctx)
			c.Lock()
			defer c.Unlock()
			c.busy = false
			c.at = time.Now()
			if err != nil {
				c.at = time.Now().Add(time.Minute - countsFresh) // a miss: again in a minute
				return
			}
			c.n = &n
		}()
	}
	if c.n == nil && c.busy {
		done := c.done
		c.Unlock()
		select {
		case <-done:
		case <-ctx.Done():
		case <-time.After(countsWait):
		}
		c.Lock()
	}
	return c.n
}

type masterBox struct{ m Master }

var master atomic.Pointer[masterBox]

// SetMaster: the master the tracks go to and come from (nil — none)
func SetMaster(m Master) {
	if m == nil {
		master.Store(nil)
		return
	}
	master.Store(&masterBox{m})
}

func theMaster() Master {
	if b := master.Load(); b != nil {
		return b.m
	}
	return nil
}

// probeIn: a release's tracks as read (POST /probe's body): what goes to the master
type probeIn struct {
	Hash  string          `json:"hash"`
	Ref   string          `json:"ref,omitempty"`
	File  string          `json:"file,omitempty"`
	Probe json.RawMessage `json:"probe"`
	Files []tsFile        `json:"files,omitempty"`
	Clpi  []byte          `json:"clpi,omitempty"`
}

// submit: the tracks just read, to the master (behind: the viewer does not wait)
func submit(in probeIn) {
	mm := theMaster()
	if mm == nil {
		return
	}
	b, err := json.Marshal(in)
	if err != nil || len(b) > 3<<20 {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		mm.Submit(ctx, b)
	}()
}

// askedMaster: the hashes and refs the master was asked about lately and had not: not asked again for a while
var askedMaster struct {
	sync.Mutex
	until map[string]time.Time
}

const masterMissAgain = 15 * time.Minute

// fromMaster: the tracks of the hashes and refs not known here, from the master — kept here; what it had
func (m *Module) fromMaster(ctx context.Context, hashes, refs []string) (map[string]Probe, map[string]Probe) {
	byHash, byRef := map[string]Probe{}, map[string]Probe{}
	mm := theMaster()
	if mm == nil || len(hashes)+len(refs) == 0 {
		return byHash, byRef
	}
	now := time.Now()
	askedMaster.Lock()
	if askedMaster.until == nil {
		askedMaster.until = map[string]time.Time{}
	}
	var hs []string
	for _, h := range hashes {
		if now.After(askedMaster.until["h"+h]) {
			hs = append(hs, h)
			askedMaster.until["h"+h] = now.Add(masterMissAgain)
		}
	}
	refOf := map[string]string{} // sha1 -> the ref
	var rs []string
	for _, ref := range refs {
		k := refSha(ref)
		if now.After(askedMaster.until["r"+k]) {
			rs = append(rs, k)
			refOf[k] = ref
			askedMaster.until["r"+k] = now.Add(masterMissAgain)
		}
	}
	if len(askedMaster.until) > 200000 {
		askedMaster.until = map[string]time.Time{}
	}
	askedMaster.Unlock()
	if len(hs)+len(rs) == 0 {
		return byHash, byRef
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	gotH, gotR, err := mm.Probes(ctx, hs, rs)
	if err != nil {
		askedMaster.Lock()
		for _, h := range hs {
			delete(askedMaster.until, "h"+h)
		}
		for _, k := range rs {
			delete(askedMaster.until, "r"+k)
		}
		askedMaster.Unlock()
		m.log.Warn("torrserver: the master's tracks not asked", "err", err)
		return byHash, byRef
	}
	keep := func(raw json.RawMessage) (Probe, bool) {
		var p Probe
		if len(raw) > maxTracks || json.Unmarshal(raw, &p) != nil || !hashRe.MatchString(strings.ToLower(p.Hash)) ||
			p.At <= 0 || p.At > time.Now().Unix()+3600 || len(p.Audio) > maxAudio || len(p.Subs) > maxSubs {
			return p, false
		}
		p.Hash = strings.ToLower(p.Hash)
		if mine, ok := m.keptProbe(ctx, p.Hash); ok && mine.At >= p.At {
			return mine, true
		}
		if err := m.keepProbe(ctx, p); err != nil {
			m.log.Warn("torrserver: the master's tracks not kept", "err", err)
		}
		return p, true
	}
	for h, raw := range gotH {
		if p, ok := keep(raw); ok {
			byHash[strings.ToLower(h)] = p
		}
	}
	for k, raw := range gotR {
		if p, ok := keep(raw); ok {
			m.store.DB.ExecContext(ctx, `INSERT OR REPLACE INTO torrserver_refs (ref, hash) VALUES (?, ?)`, strings.ToLower(k), p.Hash)
			if ref, ok := refOf[strings.ToLower(k)]; ok {
				byRef[ref] = p
			}
		}
	}
	return byHash, byRef
}

func refSha(ref string) string {
	h := sha1.Sum([]byte(ref))
	return hex.EncodeToString(h[:])
}
