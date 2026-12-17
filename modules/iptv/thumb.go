package iptv

// Channel previews: one frame of what a channel shows now, taken by ffmpeg from the live edge of its stream, small
// (480 px wide JPEG) and kept for a while, the same for every user. Taken only when asked (the client asks for the
// tiles on screen, when the user switched previews on) and at most two at a time: a provider counts connections
// per subscription. A channel being played stops them (the ones running are cut short, no new ones for two
// minutes): the stream must not be refused for frames taking the subscription's connections.

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

type thumb struct {
	jpg  []byte
	at   time.Time
	busy chan struct{} // closed when a frame being taken is ready
}

type thumbs struct {
	mu      sync.Mutex
	list    map[string]*thumb
	sem     chan struct{}
	quiet   time.Time                  // no frames until then: a channel is being played
	running map[int]context.CancelFunc // the frames being taken now
	seq     int
}

// hush: a channel starts playing — the frames being taken stop, no new ones for d
func (m *Module) hush(d time.Duration) {
	t := &m.thumbs
	t.mu.Lock()
	defer t.mu.Unlock()
	t.quiet = time.Now().Add(d)
	for _, cancel := range t.running {
		cancel()
	}
}

func (m *Module) hushed() bool {
	m.thumbs.mu.Lock()
	defer m.thumbs.mu.Unlock()
	return time.Now().Before(m.thumbs.quiet)
}

const (
	thumbMax  = 3000 // frames kept at most (a playlist has hundreds of channels)
	thumbTTL  = 10 * time.Minute
	thumbFail = 3 * time.Minute // a channel that gave no frame is not asked again for so long
	frameTime = 6 * time.Second // a dead channel holds a slot no longer than this
)

func (m *Module) handleThumb(w http.ResponseWriter, r *http.Request) {
	c := m.channel(r.Context(), r.PathValue("id"))
	if c == nil {
		http.NotFound(w, r)
		return
	}
	jpg, later := m.thumb(r.Context(), *c, m.lanOf(c.ID))
	if later { // not now (a channel is playing, or too many waiting): ask again in a while
		w.Header().Set("Retry-After", "30")
		w.Header().Set("Cache-Control", "no-store")
		http.Error(w, "later", http.StatusServiceUnavailable)
		return
	}
	if jpg == nil {
		w.Header().Set("Cache-Control", "max-age=120")
		http.Error(w, "no frame", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(jpg)))
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Write(jpg)
}

// lanOf: whether a channel's playlist was opened by an admin (its streams may be on the home network)
func (m *Module) lanOf(id string) bool {
	key, _, _ := strings.Cut(id, ".")
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.sources[key]
	return s != nil && s.lan
}

// prune: frames gone stale go; at the cap the oldest go too (t.mu held). false: all are being taken — no room
func (t *thumbs) prune() bool {
	for id, x := range t.list {
		if x.busy == nil && time.Since(x.at) > thumbTTL {
			delete(t.list, id)
		}
	}
	for len(t.list) >= thumbMax {
		oldest := ""
		for id, x := range t.list {
			if x.busy == nil && (oldest == "" || x.at.Before(t.list[oldest].at)) {
				oldest = id
			}
		}
		if oldest == "" {
			return false
		}
		delete(t.list, oldest)
	}
	return true
}

// thumb: the channel's frame, fresh or taken now (one taking per channel; others wait for it); lan — its stream
// may be on the home network
func (m *Module) thumb(ctx context.Context, c Channel, lan bool) (jpg []byte, later bool) {
	t := &m.thumbs
	t.mu.Lock()
	if t.list == nil {
		t.list, t.sem, t.running = map[string]*thumb{}, make(chan struct{}, 2), map[int]context.CancelFunc{}
	}
	e := t.list[c.ID]
	if e != nil && e.busy == nil && (time.Since(e.at) < thumbFail || e.jpg != nil && time.Since(e.at) < thumbTTL) {
		t.mu.Unlock()
		return e.jpg, false // a failure is remembered too (nil) until it is stale: no retry storms
	}
	if time.Now().Before(t.quiet) {
		t.mu.Unlock()
		return nil, true // a channel is playing: not now
	}
	if e != nil && e.busy != nil {
		busy := e.busy
		t.mu.Unlock()
		select {
		case <-busy:
		case <-ctx.Done():
			return nil, true
		}
		t.mu.Lock()
		defer t.mu.Unlock()
		if x := t.list[c.ID]; x != nil && x.busy == nil {
			return x.jpg, false
		}
		return nil, true // that one never got its turn
	}
	if !t.prune() {
		t.mu.Unlock()
		return nil, true
	}
	busy := make(chan struct{})
	t.list[c.ID] = &thumb{busy: busy}
	t.mu.Unlock()

	jpg, tried := m.takeFrame(context.WithoutCancel(ctx), c.url, lan)
	t.mu.Lock()
	if tried {
		t.list[c.ID] = &thumb{jpg: jpg, at: time.Now()}
	} else {
		delete(t.list, c.ID) // never got a turn: not the channel's fault, asked again next time
	}
	t.mu.Unlock()
	close(busy)
	return jpg, !tried
}

// takeFrame: one frame from the stream's newest segment; tried — ffmpeg ran (false: no free turn in time). The
// sample is fetched by this server (sample.go: a user's playlist reaches no home address, its redirects and
// segments included) and ffmpeg reads it from its stdin: it opens nothing by itself.
func (m *Module) takeFrame(ctx context.Context, url string, lan bool) (jpg []byte, tried bool) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil || !validURL(url) {
		return nil, true
	}
	if m.hushed() {
		return nil, false
	}
	select {
	case m.thumbs.sem <- struct{}{}:
		defer func() { <-m.thumbs.sem }()
	case <-ctx.Done():
		return nil, false
	case <-time.After(10 * time.Second): // too many waiting: this one gives up (the client asks again later)
		return nil, false
	}
	if m.hushed() {
		return nil, false
	}
	ctx, cancel := context.WithTimeout(ctx, frameTime)
	defer cancel()
	t := &m.thumbs
	t.mu.Lock()
	t.seq++
	id := t.seq
	t.running[id] = cancel // a channel that starts playing cuts it short (hush)
	t.mu.Unlock()
	defer func() {
		t.mu.Lock()
		delete(t.running, id)
		t.mu.Unlock()
	}()
	fetchCtx, done := context.WithTimeout(ctx, frameTime*2/3) // the rest of the time is ffmpeg's
	in, err := m.sample(fetchCtx, url, lan)
	done()
	if err != nil || len(in) == 0 {
		if m.hushed() {
			return nil, false
		}
		m.logger().Debug("thumb", "err", redact(fmt.Sprint(err)))
		return nil, true
	}
	var out bytes.Buffer
	cmd := exec.CommandContext(ctx, ffmpeg, "-hide_banner", "-loglevel", "error",
		"-protocol_whitelist", "pipe", "-analyzeduration", "1500000", "-probesize", "2000000", "-i", "pipe:0",
		"-frames:v", "1", "-vf", "scale=480:-2", "-q:v", "6", "-f", "image2", "-c:v", "mjpeg", "pipe:1")
	cmd.Stdin = bytes.NewReader(in)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil || out.Len() < 1000 {
		if m.hushed() {
			return nil, false // cut short for a channel being played: not this channel's fault
		}
		m.logger().Debug("thumb", "err", redact(fmt.Sprint(err)))
		return nil, true
	}
	return out.Bytes(), true
}
