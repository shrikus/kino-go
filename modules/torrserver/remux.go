package torrserver

// GET /m/torrserver/remux/{hash}/{file}?audio=N&t=SEC&hevc=1&ts=backup (from the backup TorrServer)
//
// The user's TorrServer's file remuxed for a browser by ffmpeg: video copied, the chosen audio track as AAC,
// fragmented MP4 from second t (seeking restarts the stream) — browsers can't switch MKV tracks or play
// AC3/DTS/TrueHD. The one thing here that reads from TorrServer: ffmpeg needs the stream. Not for a device's own
// TorrServer (this server may not reach it); the client turns it off in Settings -> Player.

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
	"kino-go/modules/limit"
)

func pathArgs(r *http.Request) (string, int, bool) {
	hash := strings.ToLower(r.PathValue("hash"))
	id, err := strconv.Atoi(r.PathValue("file"))
	return hash, id, hashRe.MatchString(hash) && err == nil
}

// withLogin puts TorrServer's login into an address for a player (basic auth from the URL).
func withLogin(base, user, password string) string {
	u, err := url.Parse(base)
	if user == "" || base == "" || err != nil || u.User != nil {
		return base
	}
	u.User = url.UserPassword(user, password)
	return u.String()
}

// handleRemux streams the file through ffmpeg for a browser: video copied, one audio track as AAC.
func (m *Module) handleRemux(w http.ResponseWriter, r *http.Request) {
	hash, id, ok := pathArgs(r)
	if !ok {
		http.NotFound(w, r)
		return
	}
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		http.Error(w, "ffmpeg is not installed", http.StatusNotImplemented)
		return
	}
	audio, _ := strconv.Atoi(r.URL.Query().Get("audio"))
	start, _ := strconv.ParseFloat(r.URL.Query().Get("t"), 64)
	v, _ := core.ViewerOf(r.Context())
	wait, done := context.WithTimeout(r.Context(), 5*time.Second)
	defer done()
	if !v.Admin { // one of the server's at a time (a seek's new one waits for the old to end)
		leave, err := remuxOf.Wait(wait, limit.Who(r))
		if err != nil {
			http.Error(w, "too many remux streams", http.StatusServiceUnavailable)
			return
		}
		defer leave()
	}
	select {
	case m.remuxSlots <- struct{}{}:
		defer func() { <-m.remuxSlots }()
	case <-wait.Done():
		http.Error(w, "too many remux streams", http.StatusServiceUnavailable)
		return
	}
	c := m.confOf(r.Context())
	if r.URL.Query().Get("ts") == "backup" && c.Backup != nil {
		c = *c.Backup // the client plays from the backup one (the first did not answer)
	}
	if c.URL == "" {
		http.Error(w, errNoAddress.Error(), http.StatusServiceUnavailable)
		return
	}
	// ffmpeg reads the stream through the relay: the address is the user's, so this server dials it only as a
	// user's address may go (into the home network only when it is the owner's own TorrServer there, the user is
	// an admin, or the user is at home themselves — their own TorrServer next to them; never the server's
	// loopback), and ffmpeg itself dials nothing but the loopback relay
	if u, err := url.Parse(c.URL); err != nil || !plainBase(u) {
		http.Error(w, "TorrServer: адрес вида http://192.168.1.10:8090", http.StatusBadRequest) // kept from before the check
		return
	}
	target := fmt.Sprintf("%s/stream/file?link=%s&index=%d&play", c.URL, hash, id)
	header := http.Header{}
	if c.User != "" {
		header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(c.User+":"+c.Password)))
	}
	src, stop, err := core.Relay(target, header, core.Outbound(v.Admin, core.HomeClient(r), m.ownersFor(r), 0))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer stop()
	// only media containers: a playlist (HLS, a concat list, …) would make ffmpeg fetch addresses by itself
	args := []string{"-hide_banner", "-loglevel", "error", "-nostdin", "-protocol_whitelist", "http,tcp",
		"-format_whitelist", remuxFormats}
	if start > 0 {
		args = append(args, "-ss", strconv.FormatFloat(start, 'f', 3, 64))
	}
	args = append(args, "-i", src,
		"-map", "0:v:0", "-map", fmt.Sprintf("0:a:%d?", audio),
		"-c:v", "copy", "-tag:v", "hvc1", "-bsf:v", "dovi_rpu=strip=1",
		"-c:a", "aac", "-ac", "2", "-b:a", "256k",
		"-sn", "-dn",
		"-f", "mp4", "-movflags", "frag_keyframe+empty_moov+default_base_moof", "pipe:1")
	// HEVC (the client knows the codec from the tracks: ?hevc=1): the hvc1 tag and no Dolby Vision metadata
	// (browsers refuse a DV-flagged stream; HDR10 underneath plays); other codecs get neither. The metadata's filter
	// is ffmpeg 7's: an older one (Debian 12's 5.1, the Docker image's) has none and stopped at once on it — it
	// writes no DV box into an MP4 anyway, so the stream plays without it
	hevc := r.URL.Query().Get("hevc") == "1"
	if !hevc || !hasDoviFilter(ffmpeg) {
		var kept []string
		for i := 0; i < len(args); i++ {
			if args[i] == "-bsf:v" || (!hevc && args[i] == "-tag:v") {
				i++
				continue
			}
			kept = append(kept, args[i])
		}
		args = kept
	}
	cmd := exec.CommandContext(r.Context(), ffmpeg, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("Cache-Control", "no-store")
	n, _ := io.Copy(w, stdout)
	if err := cmd.Wait(); err != nil && r.Context().Err() == nil {
		// its own words: a stream that ended empty told nothing to the viewer but the browser's «could not open»
		m.log.Warn("remux failed", "hash", hash, "file", id, "sent", n, "err", err, "ffmpeg", strings.TrimSpace(stderr.String()))
	}
}

// remuxOf: a user's streams at once
var remuxOf = limit.Slots{Max: 1}

// ownersFor: the owner's TorrServers when the request may reach them — the owner's, an admin's, or made at home; none for
// anybody else, who would only have to name the address
func (m *Module) ownersFor(r *http.Request) []netip.AddrPort {
	v, _ := core.ViewerOf(r.Context())
	owner := v.Name != "" && !v.Guest && v.Name == core.Owner() // on a children's device too: the account's own
	if !owner && !v.Admin && !core.HomeClient(r).IsValid() {
		return nil
	}
	return m.ownerTorrServers(r.Context())
}

// ownerTorrServers: the addresses of the owner's TorrServers (the config's, the owner's own and backup ones) — a
// family's users at home share the home one, which their address may reach though it is on the home network
func (m *Module) ownerTorrServers(ctx context.Context) []netip.AddrPort {
	owner := core.Owner()
	l := m.localOf(ctx, owner, true)
	var out []netip.AddrPort
	for _, u := range []string{m.cfg.URL, l.URL, l.BackupURL} {
		if u != "" {
			out = append(out, core.Resolve(ctx, u)...)
		}
	}
	return out
}

// hasDoviFilter: whether this ffmpeg has the dovi_rpu bitstream filter (asked once)
var doviFilter = struct {
	sync.Once
	ok bool
}{}

func hasDoviFilter(ffmpeg string) bool {
	doviFilter.Do(func() {
		out, err := exec.Command(ffmpeg, "-hide_banner", "-bsfs").Output()
		doviFilter.ok = err == nil && strings.Contains(string(out), "dovi_rpu")
	})
	return doviFilter.ok
}

// remuxFormats: ffmpeg's demuxers a TorrServer's file may be opened with (video containers of releases); never hls,
// concat, ffconcat or the like, which name more addresses
const remuxFormats = "matroska,webm,mov,mp4,m4a,3gp,3g2,mj2,avi,mpegts,mpeg,flv,asf"
