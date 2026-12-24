package torrserver

// The tracks walk: the server reads releases' tracks ahead through the owner's TorrServer — as a client does at
// «Узнать озвучки» (add the release, await its file list, TorrServer's ffprobe of the main file's head, remove it
// again) — so a release list shows its voices and subtitles before anybody opens it. The one place the server talks
// to TorrServer's API: the owner's own TorrServer, the owner's choice (off until an admin turns it on).
//
// Which releases: the public trackers' (a private tracker's passkey is never used in the background: the account's
// ratio and rules), with their info hash known, the most seeded first — with a master, the ones nobody read there yet
// (rel_unprobed), else this index's (trackers' probecand.go). A release read
// already (by a client, the master or the walk) is passed by; one that gave nothing (no peers, no file) is not tried again
// for a month. How much: so many releases an hour, only in a window of the day (the night by default), no more than
// so much traffic a day — what TorrServer took for it (its preload included); so many read at once (a step takes that
// many, side by side).
//
//	GET  /m/torrserver/probewalk   (an admin) {"settings", "state"}
//	POST /m/torrserver/probewalk   (an admin) {"on"?, "per_hour"?, "from"?, "to"?, "day_gb"?, "timeout"?, "parallel"?}
//	                               -> the same

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/modules/trackers"
)

const (
	probeWalkSettingsKey = "probewalk/settings"
	probeWalkStateKey    = "probewalk/state"
	probeFailFor         = 30 * 24 * time.Hour // a release that gave nothing: not tried again for a month
)

// probeWalkSettings: what an admin set
type probeWalkSettings struct {
	On       bool `json:"on"`
	PerHour  int  `json:"per_hour"` // releases an hour
	From     int  `json:"from"`     // the window's start hour (the server's time); From == To: all day
	To       int  `json:"to"`       // its end hour
	DayGB    int  `json:"day_gb"`   // traffic a day at most, GB (0: no limit)
	Timeout  int  `json:"timeout"`  // seconds a release may take to give its file list (no peers: passed by)
	Parallel int  `json:"parallel"` // releases read at once
}

func defaultProbeWalk() probeWalkSettings {
	return probeWalkSettings{PerHour: 30, From: 2, To: 8, DayGB: 20, Timeout: 60, Parallel: 5}
}

func (s probeWalkSettings) clamp() probeWalkSettings {
	c := func(v, lo, hi int) int { return max(lo, min(hi, v)) }
	s.PerHour, s.From, s.To = c(s.PerHour, 1, 600), c(s.From, 0, 23), c(s.To, 0, 23)
	s.DayGB, s.Timeout, s.Parallel = c(s.DayGB, 0, 10000), c(s.Timeout, 20, 600), c(s.Parallel, 1, 10)
	return s
}

// inWindow: the hour is in the window (it may run over midnight: 22 to 6)
func (s probeWalkSettings) inWindow(h int) bool {
	switch {
	case s.From == s.To:
		return true
	case s.From < s.To:
		return h >= s.From && h < s.To
	}
	return h >= s.From || h < s.To
}

// probeWalkState: where the walk stands (kept: a restart goes on)
type probeWalkState struct {
	Seeders int    `json:"seeders"` // the cursor: trackers' order (seeders, row)
	Row     int64  `json:"row"`
	Next    int64  `json:"next,omitempty"` // not before (unix): the pace, a pause
	Day     string `json:"day,omitempty"`  // today's count's day
	Today   int    `json:"today"`          // releases read today
	Bytes   int64  `json:"bytes"`          // TorrServer's traffic for them today
	Done    int    `json:"done"`           // read in all
	Failed  int    `json:"failed"`         // gave nothing in all
	Rounds  int    `json:"rounds"`         // the walks over all the releases done
	Last    string `json:"last,omitempty"` // the last release read
	Err     string `json:"err,omitempty"`  // why it stands (TorrServer down, no ffprobe there)
	Hash    string `json:"hash,omitempty"` // the master's cursor: (seeders, hash)
	ErrAt   int64  `json:"err_at,omitempty"`
}

func (m *Module) probeWalkSettings(ctx context.Context) probeWalkSettings {
	s := defaultProbeWalk()
	if b, ok, _ := m.store.KV(ctx, probeWalkSettingsKey); ok {
		json.Unmarshal(b, &s)
	}
	return s.clamp()
}

func (m *Module) probeWalkState(ctx context.Context) probeWalkState {
	st := probeWalkState{Seeders: math.MaxInt32}
	if b, ok, _ := m.store.KV(ctx, probeWalkStateKey); ok {
		json.Unmarshal(b, &st)
	}
	return st
}

func (m *Module) saveProbeWalkState(ctx context.Context, st probeWalkState) {
	b, _ := json.Marshal(st)
	m.store.SetKV(ctx, probeWalkStateKey, b)
}

// known: the release's tracks are read already, or it gave nothing lately
func (m *Module) known(ctx context.Context, hash string) bool {
	if p, ok := m.keptProbe(ctx, hash); ok && !p.discUnread() {
		return true
	}
	if b, ok, _ := m.store.KV(ctx, "probefail/"+hash); ok {
		if t, _ := strconv.ParseInt(string(b), 10, 64); time.Since(time.Unix(t, 0)) < probeFailFor {
			return true
		}
	}
	return false
}

// probeWalk: one step — the next releases not read yet (so many as are read at once), read side by side, at the set
// pace
func (m *Module) probeWalk(ctx context.Context) error {
	s := m.probeWalkSettings(ctx)
	if !s.On {
		return nil
	}
	now := time.Now()
	if !s.inWindow(now.Hour()) {
		return nil
	}
	st := m.probeWalkState(ctx)
	if day := now.Format("2006-01-02"); st.Day != day {
		st.Day, st.Today, st.Bytes = day, 0, 0
	}
	if now.Unix() < st.Next || (s.DayGB > 0 && st.Bytes >= int64(s.DayGB)<<30) {
		m.saveProbeWalkState(ctx, st)
		return nil
	}
	c := m.ownConf(context.Background()) // the owner's TorrServer (never a rented one: it is for watching)
	if c.URL == "" {
		st.Err, st.ErrAt = errNoAddress.Error(), now.Unix()
		st.Next = now.Add(10 * time.Minute).Unix()
		m.saveProbeWalkState(ctx, st)
		return nil
	}
	wait := func(stop tsDown) error { // TorrServer itself (down, no ffprobe): the same releases later, the walk waits
		st.Err, st.ErrAt = stop.Error(), now.Unix()
		st.Next = now.Add(stop.wait).Unix()
		m.log.Warn("torrserver: tracks walk waits", "err", stop.Error())
		m.saveProbeWalkState(ctx, st)
		return nil
	}
	inTS, err := m.tsReady(ctx, c)
	var stop tsDown
	if errors.As(err, &stop) {
		return wait(stop)
	}
	// the next releases to read: those read already, failed lately or in TorrServer now passed by (the cursor moves
	// past them)
	from := st
	var picks []trackers.ProbeCandidate
	seen := map[string]bool{}
	for len(picks) < s.Parallel {
		list, err := candidates(ctx, st)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			break
		}
		for i := range list {
			r := list[i]
			st.Seeders, st.Row, st.Hash = r.Seeders, r.Row, r.Hash
			h := strings.ToLower(r.Hash)
			if h == "" || seen[h] || inTS[h] || m.known(ctx, h) {
				continue
			}
			seen[h] = true
			picks = append(picks, r)
			if len(picks) == s.Parallel {
				break
			}
		}
	}
	if len(picks) == 0 { // a round over all of them done: again tomorrow (new releases, new seeders)
		st.Seeders, st.Row, st.Hash, st.Rounds = math.MaxInt32, 0, "", st.Rounds+1
		st.Next = now.Add(24 * time.Hour).Unix()
		m.saveProbeWalkState(ctx, st)
		return nil
	}
	type result struct {
		got     bool
		traffic int64
		err     error
	}
	res := make([]result, len(picks))
	var wg sync.WaitGroup
	for i, r := range picks {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, traffic, err := m.probeOn(ctx, c, r, time.Duration(s.Timeout)*time.Second)
			res[i] = result{got, traffic, err}
		}()
	}
	wg.Wait()
	var down *tsDown
	for i, r := range res {
		st.Bytes += r.traffic
		var stop tsDown
		switch {
		case errors.As(r.err, &stop):
			down = &stop // not marked: read again when TorrServer is back
		case r.err != nil || !r.got:
			st.Failed++
			m.store.SetKV(ctx, "probefail/"+strings.ToLower(picks[i].Hash), []byte(strconv.FormatInt(now.Unix(), 10)))
		default:
			st.Done++
			st.Today++
			st.Last = picks[i].Title
		}
	}
	if down != nil { // the cursor back: those read are passed by as known, the rest read again
		st.Seeders, st.Row, st.Hash = from.Seeders, from.Row, from.Hash
		return wait(*down)
	}
	st.Err = ""
	st.Next = max(now.Add(time.Duration(len(picks))*time.Hour/time.Duration(s.PerHour)).Unix(), time.Now().Unix())
	m.saveProbeWalkState(ctx, st)
	return nil
}

// walkTitle: the walk's torrents in TorrServer's list (its own left behind are known by it; the client's readings are
// «[KinoGo] …»)
const walkTitle = "[KinoGo · дорожки] "

// tsStatus: TorrServer answered with an HTTP status other than 200
type tsStatus struct{ code int }

func (e tsStatus) Error() string { return fmt.Sprintf("HTTP %d", e.code) }

// candidates: the next releases to read after the cursor — with a master, the ones nobody read yet there (of this
// server's public trackers that are on), else this index's
func candidates(ctx context.Context, st probeWalkState) ([]trackers.ProbeCandidate, error) {
	if mm := theMaster(); mm != nil {
		ids := trackers.PublicOn()
		if len(ids) == 0 {
			return nil, nil
		}
		return mm.Unprobed(ctx, ids, st.Seeders, st.Hash, 100)
	}
	return trackers.ProbeCandidates(ctx, st.Seeders, st.Row, 100)
}

// tsDown: TorrServer cannot read anything now — the walk waits, the release is not marked
type tsDown struct {
	msg  string
	wait time.Duration
}

func (e tsDown) Error() string { return e.msg }

// tsReady: TorrServer answers — the walk's own left behind (KinoGo stopped in the middle of a reading) taken out of it
// (asked before a step's readings, so none of the walk's is being read now), and the releases in it now (somebody
// watches them: not touched, read some other time), by lower-case hash
func (m *Module) tsReady(ctx context.Context, c conf) (map[string]bool, error) {
	var had []struct {
		Hash  string `json:"hash"`
		Title string `json:"title"`
	}
	if err := m.tsPost(ctx, c, map[string]any{"action": "list"}, &had); err != nil {
		return nil, tsDown{"TorrServer не отвечает: " + err.Error(), 10 * time.Minute}
	}
	in := map[string]bool{}
	for _, h := range had {
		if strings.HasPrefix(h.Title, walkTitle) {
			m.tsPost(ctx, c, map[string]any{"action": "rem", "hash": h.Hash}, nil)
			continue
		}
		in[strings.ToLower(h.Hash)] = true
	}
	return in, nil
}

// probeOn: a release's tracks read through TorrServer c and kept (got: some tracks were found), and TorrServer's
// traffic for it (tsReady asked before: it is not in TorrServer)
func (m *Module) probeOn(ctx context.Context, c conf, r trackers.ProbeCandidate, timeout time.Duration) (got bool, traffic int64, err error) {
	var added struct {
		Hash string `json:"hash"`
	}
	if err := m.tsPost(ctx, c, map[string]any{"action": "add", "link": r.Magnet, "title": walkTitle + r.Title, "save_to_db": false}, &added); err != nil {
		// added all the same (its answer lost): not left there
		m.tsPost(context.WithoutCancel(ctx), c, map[string]any{"action": "rem", "hash": r.Hash}, nil)
		var st tsStatus
		if errors.As(err, &st) && st.code < 500 {
			return false, 0, fmt.Errorf("TorrServer не принял раздачу: %w", err) // this release's: passed by
		}
		return false, 0, tsDown{"TorrServer не добавил раздачу: " + err.Error(), 10 * time.Minute}
	}
	hash := strings.ToLower(added.Hash)
	if hash == "" {
		hash = r.Hash
	}
	type status struct {
		Files     []tsFile `json:"file_stats"`
		BytesRead int64    `json:"bytes_read"`
	}
	var t status
	defer func() {
		// what it took (its last status), then out of TorrServer again
		var last status
		if m.tsPost(context.WithoutCancel(ctx), c, map[string]any{"action": "get", "hash": hash}, &last) == nil {
			traffic = last.BytesRead
		}
		m.tsPost(context.WithoutCancel(ctx), c, map[string]any{"action": "rem", "hash": hash}, nil)
	}()
	deadline := time.Now().Add(timeout)
	for len(t.Files) == 0 {
		if time.Now().After(deadline) {
			return false, 0, errors.New("нет пиров")
		}
		if err := sleepCtx(ctx, time.Second); err != nil {
			return false, 0, err
		}
		if err := m.tsPost(ctx, c, map[string]any{"action": "get", "hash": hash}, &t); err != nil {
			return false, 0, tsDown{"TorrServer не отвечает: " + err.Error(), 10 * time.Minute}
		}
	}
	pick := pickFile(describe(t.Files), 0, 0)
	if pick == nil {
		return false, 0, errors.New("нет видеофайла")
	}
	if strings.EqualFold(path.Ext(pick.Path), ".iso") {
		return false, 0, errors.New("образ диска: дорожки не читаются") // ffprobe reads no disc image
	}
	// TorrServer runs ffprobe itself: a slow file keeps it waiting — asked again a while
	var probe []byte
	for end := time.Now().Add(timeout); !bytes.Contains(probe, []byte(`"codec_type"`)); {
		b, status, err := m.tsGet(ctx, c, fmt.Sprintf("/ffp/%s/%d", hash, pick.ID))
		if err == nil && bytes.Contains(b, []byte(`"codec_type"`)) {
			probe = b
			break
		}
		if err != nil && status == 0 && ctx.Err() == nil { // TorrServer itself gone (not this file's fault)
			return false, 0, tsDown{"TorrServer не отвечает: " + err.Error(), 10 * time.Minute}
		}
		if ffprobeMissing.Match(b) {
			return false, 0, tsDown{"у TorrServer нет ffprobe — поставьте ffmpeg на машину с TorrServer", time.Hour}
		}
		if time.Now().After(end) {
			return false, 0, fmt.Errorf("файл не отдаёт начало (HTTP %d)", status)
		}
		if err := sleepCtx(ctx, 2500*time.Millisecond); err != nil {
			return false, 0, err
		}
	}
	_, found := m.saveProbe(ctx, hash, "", pick.Path, json.RawMessage(probe), t.Files, nil, true, true)
	return found, 0, nil
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

// ffprobeMissing: TorrServer says it has no ffprobe (as the client tells it: torr.ts)
var ffprobeMissing = regexp.MustCompile(`(?i)executable file not found|ffprobe.{0,40}(not found|no such file)|no such file.{0,40}ffprobe`)

var tsClient = &http.Client{Timeout: 90 * time.Second} // ffprobe of a slow file keeps TorrServer's answer waiting

// tsPost: TorrServer's /torrents (its JSON actions)
func (m *Module) tsPost(ctx context.Context, c conf, body, out any) error {
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.URL, "/")+"/torrents", bytes.NewReader(b))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Password)
	}
	resp, err := tsClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode != http.StatusOK {
		return tsStatus{resp.StatusCode}
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// tsGet: a TorrServer path's body and status
func (m *Module) tsGet(ctx context.Context, c conf, path string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(c.URL, "/")+path, nil)
	if err != nil {
		return nil, 0, err
	}
	if c.User != "" {
		req.SetBasicAuth(c.User, c.Password)
	}
	resp, err := tsClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode != http.StatusOK {
		return b, resp.StatusCode, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	return b, resp.StatusCode, err
}

func (m *Module) handleProbeWalk(w http.ResponseWriter, r *http.Request) {
	if v, ok := core.ViewerOf(r.Context()); !ok || !v.Admin {
		core.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "только для администратора"})
		return
	}
	ctx := r.Context()
	if r.Method == http.MethodPost {
		var req struct {
			On       *bool `json:"on"`
			PerHour  *int  `json:"per_hour"`
			From     *int  `json:"from"`
			To       *int  `json:"to"`
			DayGB    *int  `json:"day_gb"`
			Timeout  *int  `json:"timeout"`
			Parallel *int  `json:"parallel"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 4096)).Decode(&req); err != nil {
			core.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "bad request"})
			return
		}
		s := m.probeWalkSettings(ctx)
		set := func(dst *int, v *int) {
			if v != nil {
				*dst = *v
			}
		}
		if req.On != nil {
			s.On = *req.On
		}
		set(&s.PerHour, req.PerHour)
		set(&s.From, req.From)
		set(&s.To, req.To)
		set(&s.DayGB, req.DayGB)
		set(&s.Timeout, req.Timeout)
		set(&s.Parallel, req.Parallel)
		s = s.clamp()
		b, _ := json.Marshal(s)
		m.store.SetKV(ctx, probeWalkSettingsKey, b)
	}
	core.WriteJSON(w, 200, map[string]any{"settings": m.probeWalkSettings(ctx), "state": m.probeWalkState(ctx)})
}
