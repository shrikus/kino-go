package torrserver

// Tracks found in releases' files, kept for everybody: a release's audio and subtitle tracks are the same whoever
// opened it, so once a client has read them from its TorrServer (the client adds the release, reads TorrServer's
// ffprobe of the file's head, removes it again) they show in everybody's release list. Found by the info hash, and
// by the release's ref ("<source>|<path>" — a private tracker's file is known only after its .torrent is fetched).
//
//	POST /m/torrserver/probe   {"hash", "ref"?, "file": name, "probe": TorrServer's /ffp answer, "files": [file_stats],
//	                           "clpi"?: a Blu-ray's clip information, base64 (bdmv.go: its tracks' languages)}
//	                           -> the Probe kept (a guest's is parsed but not kept)
//	POST /m/torrserver/probes  {"hashes": [...], "refs": [...]} -> {"hash": {hash: Probe}, "ref": {ref: Probe}}

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"kino-go/core"
	"kino-go/modules/rank"
)

// Probe is what a release's file holds
type Probe struct {
	Hash     string  `json:"hash"`
	File     string  `json:"file,omitempty"`
	Clpi     bool    `json:"clpi,omitempty"` // a Blu-ray's: its clip information was read (bdmv.go)
	Duration float64 `json:"duration,omitempty"`
	Video    string  `json:"video,omitempty"`
	Audio    []Track `json:"audio"`
	Subs     []Track `json:"subs"`
	At       int64   `json:"at"`
	// what the release holds, from its file list: video files, the seasons and the episodes numbered in their names
	Videos   int    `json:"videos,omitempty"`
	Seasons  [2]int `json:"seasons,omitempty"`
	Episodes [2]int `json:"episodes,omitempty"`
	EpCount  int    `json:"ep_count,omitempty"` // distinct episodes
}

// contents: the release's video files and the seasons and episodes they are
func contents(files []tsFile) (videos int, seasons, episodes [2]int, count int) {
	seen := map[[2]int]bool{}
	widen := func(r *[2]int, n int) {
		if n <= 0 {
			return
		}
		if r[0] == 0 || n < r[0] {
			r[0] = n
		}
		if n > r[1] {
			r[1] = n
		}
	}
	for _, f := range describe(files) {
		if !f.Video {
			continue
		}
		videos++
		widen(&seasons, f.Season)
		widen(&episodes, f.Episode)
		if f.Episode > 0 && !seen[[2]int{f.Season, f.Episode}] {
			seen[[2]int{f.Season, f.Episode}] = true
			count++
		}
	}
	return
}

func (m *Module) handleProbe(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hash  string          `json:"hash"`
		Ref   string          `json:"ref"`
		File  string          `json:"file"`
		Probe json.RawMessage `json:"probe"`
		Files []tsFile        `json:"files"`
		Clpi  []byte          `json:"clpi"` // a Blu-ray's: the probed .m2ts's clip information (base64; bdmv.go)
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&req); err != nil || len(req.Probe) == 0 {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "probe is required"})
		return
	}
	req.Hash = strings.ToLower(req.Hash)
	if !hashRe.MatchString(req.Hash) {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad hash"})
		return
	}
	v, ok := core.ViewerOf(r.Context())
	p, found := m.saveProbe(r.Context(), req.Hash, req.Ref, req.File, req.Probe, req.Files, req.Clpi, ok && !v.Guest)
	if !found {
		core.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "no tracks in the probe"})
		return
	}
	core.WriteJSON(w, 200, p)
}

// what is kept of one torrent at most: its tracks go to everybody who sees the release
const (
	maxAudio  = 64
	maxSubs   = 128
	maxTracks = 64 << 10 // as JSON, bytes
)

// saveProbe: a release's tracks from TorrServer's ffprobe answer and its file list — kept for everybody when keep
// (a guest's are parsed, not kept); found false: no tracks in the answer
func (m *Module) saveProbe(ctx context.Context, hash, ref, file string, raw json.RawMessage, files []tsFile, clpi []byte, keep bool) (Probe, bool) {
	orig := raw // as it came: the master reads the languages from the clip information itself
	if len(clpi) > 0 && len(clpi) < 1<<20 {
		raw = withLangs(raw, clpiLangs(clpi)) // its tracks' languages, kept with the answer
	}
	t := tracksFrom(raw, files, false)
	if len(t.Audio) == 0 && t.Video == "" {
		return Probe{}, false
	}
	if len(t.Audio) > maxAudio || len(t.Subs) > maxSubs {
		keep = false // no film has so many: not for everybody
	}
	if b, err := json.Marshal(t); err != nil || len(b) > maxTracks {
		keep = false
	}
	if keep {
		submit(probeIn{Hash: hash, Ref: ref, File: file, Probe: orig, Files: files, Clpi: clpi}) // master.go: to the master too
	}
	p := Probe{Hash: hash, File: file, Duration: t.Duration, Video: t.Video, Audio: t.Audio, Subs: t.Subs, At: time.Now().Unix(),
		Clpi: len(clpi) > 0}
	p.Videos, p.Seasons, p.Episodes, p.EpCount = contents(files)
	if keep {
		if err := m.storeProbe(ctx, p, ref); err != nil {
			m.logger().Warn("torrserver: tracks not kept", "hash", hash, "err", err)
		}
	}
	return p, true
}

func (m *Module) probeOf(r *http.Request, hash string) (Probe, bool) {
	p, ok := m.keptProbe(r.Context(), hash)
	if !ok {
		return p, false
	}
	for i := range p.Audio {
		if p.Audio[i].Voice == "" {
			p.Audio[i].Voice = rank.TrackVoice(p.Audio[i].Title) // kept before tracks had it
		}
	}
	return p, true
}

// discUnread: a Blu-ray read before its clip information was (no track's language): not known, to be read again
func (p Probe) discUnread() bool {
	if p.Clpi || !strings.HasSuffix(strings.ToLower(p.File), ".m2ts") || len(p.Audio) == 0 {
		return false
	}
	for _, a := range p.Audio {
		if a.Lang != "" {
			return false
		}
	}
	return true
}

func (m *Module) handleProbes(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Hashes []string `json:"hashes"`
		Refs   []string `json:"refs"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil || len(req.Hashes)+len(req.Refs) > 1000 {
		core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
		return
	}
	out := struct {
		Hash map[string]Probe `json:"hash"`
		Ref  map[string]Probe `json:"ref"`
	}{map[string]Probe{}, map[string]Probe{}}
	for _, h := range req.Hashes {
		h = strings.ToLower(h)
		if hashRe.MatchString(h) {
			if p, ok := m.probeOf(r, h); ok && !p.discUnread() {
				out.Hash[h] = p
			}
		}
	}
	var lackH, lackR []string // not known here: the master's (master.go)
	for _, h := range req.Hashes {
		if h = strings.ToLower(h); hashRe.MatchString(h) {
			if _, ok := out.Hash[h]; !ok {
				lackH = append(lackH, h)
			}
		}
	}
	for _, ref := range req.Refs {
		if h := m.refHash(r.Context(), ref); h != "" {
			if p, ok := m.probeOf(r, h); ok && !p.discUnread() {
				out.Ref[ref] = p
				continue
			}
		}
		if ref != "" && len(ref) < 2048 {
			lackR = append(lackR, ref)
		}
	}
	byHash, byRef := m.fromMaster(r.Context(), lackH, lackR)
	for h, p := range byHash {
		if !p.discUnread() {
			out.Hash[h] = p
		}
	}
	for ref, p := range byRef {
		if !p.discUnread() {
			out.Ref[ref] = p
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	core.WriteJSON(w, 200, out)
}

// handleProbesCount: the releases with their tracks known, and the tracks they hold (sound, subtitles)
func (m *Module) handleProbesCount(w http.ResponseWriter, r *http.Request) {
	if v, ok := core.ViewerOf(r.Context()); !ok || !v.Admin { // the server's own count: an admin's (Status)
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	var n, audio, subs int
	m.store.DB.QueryRowContext(r.Context(), `SELECT (SELECT COUNT(*) FROM torrserver_probes),
	(SELECT COUNT(*) FROM torrserver_tracks WHERE kind = 'audio'), (SELECT COUNT(*) FROM torrserver_tracks WHERE kind = 'sub')`).Scan(&n, &audio, &subs)
	out := map[string]any{"probes": n, "audio": audio, "subs": subs}
	if mc := theMasterCounts(); mc != nil {
		out["master"] = mc
	}
	core.WriteJSON(w, 200, out)
}
