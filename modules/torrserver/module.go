// Package torrserver: what KinoGo's server knows about TorrServer. Nothing here talks to TorrServer's API (but the
// tracks walk, probewalk.go: the owner's own TorrServer, when an admin turns it on) — the
// client works with TorrServer itself (client/src/torr.ts): the device's own, or the user's whose
// address is kept here (every user has their own; there is no shared one). The server only helps with what needs no
// TorrServer, from what the client hands it, and remuxes audio for a browser from the user's one when it reaches it.
//
//	GET|POST /m/torrserver/settings  the user's TorrServer: address, public address, login (settings.go)
//	GET  /m/torrserver/where         that address as this client reaches it (direct.go)
//	POST /m/torrserver/pick          which file to play from TorrServer's file list (direct.go)
//	POST /m/torrserver/tracks        tracks from TorrServer's ffprobe answer (tracks.go)
//	GET  /m/torrserver/remux/{hash}/{file}  the user's TorrServer's file remuxed for a browser (remux.go)
//	POST /m/torrserver/probe, /probes        releases' tracks read by clients, kept for everybody (probes.go)
//	GET|POST /m/torrserver/probewalk         the tracks walk through the owner's TorrServer (probewalk.go; an admin's)
package torrserver

import (
	"context"
	"log/slog"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"kino-go/core"
)

func init() { core.Register("torrserver", func() core.Module { return &Module{} }) }

type Config struct {
	URL string `json:"url"` // the owner's TorrServer at home; empty = set it in the client's Settings
	// PublicURL: the owner's TorrServer as clients outside the home network reach it (https://torr.example.com through
	// a reverse proxy). Empty = the same address everywhere.
	PublicURL string `json:"public_url"`
	// User, Password: its basic auth (started with --httpauth); also settable in the client's Settings
	User     string `json:"user"`
	Password string `json:"password"`
}

type Module struct {
	cfg        Config
	store      *core.Store
	mu         sync.RWMutex
	users      map[string]local // the users' TorrServers as stored, by key (settings.go)
	remuxSlots chan struct{}
	log        *slog.Logger
	tablesOnce sync.Once // store.go: the tracks' tables
	tablesErr  error
}

func (m *Module) Manifest() core.Manifest {
	return core.Manifest{ID: "torrserver", Name: "TorrServer", Version: "2"}
}

func (m *Module) Init(ctx context.Context, h *core.Host) error {
	if err := h.Config(&m.cfg); err != nil {
		return err
	}
	m.cfg.URL = strings.TrimRight(m.cfg.URL, "/")
	m.store, m.log = h.Store(), h.Log()
	m.users = map[string]local{}
	if err := m.ready(ctx); err != nil {
		return err
	}
	core.OnUserRemoved(m.forget)
	core.OnUserRenamed(m.rename)
	m.remuxSlots = make(chan struct{}, 2)
	h.HTTP().HandleFunc("GET /settings", m.handleSettings)
	h.HTTP().HandleFunc("POST /settings", m.handleSetSettings)
	h.HTTP().HandleFunc("GET /where", m.handleWhere)
	h.HTTP().HandleFunc("POST /pick", m.handlePick)
	h.HTTP().HandleFunc("POST /tracks", m.handleTracksFrom)
	h.HTTP().HandleFunc("GET /remux/{hash}/{file}", m.handleRemux)
	h.HTTP().HandleFunc("POST /probe", m.handleProbe)
	h.HTTP().HandleFunc("POST /probes", m.handleProbes)
	h.HTTP().HandleFunc("GET /probes/count", m.handleProbesCount)
	h.HTTP().HandleFunc("GET /probewalk", m.handleProbeWalk) // probewalk.go: the tracks walk (an admin's)
	h.HTTP().HandleFunc("POST /probewalk", m.handleProbeWalk)
	h.Jobs().Every("torrserver-probewalk", 15*time.Second, 3*time.Minute, m.probeWalk)
	return nil
}

// tsFile is a file in TorrServer's answer (file_stats), as the client hands it over.
type tsFile struct {
	ID     int    `json:"id"`
	Path   string `json:"path"`
	Length int64  `json:"length"`
}

// File is a file of the torrent as the client sees it.
type File struct {
	ID      int    `json:"id"`
	Name    string `json:"name"`
	Path    string `json:"path"`
	Size    int64  `json:"size"`
	Video   bool   `json:"video"`
	Season  int    `json:"season,omitempty"`
	Episode int    `json:"episode,omitempty"`
}

// .iso: a disc's image (a Blu-ray, a 3D one) — a box's player opens it, the client says so elsewhere
var videoExt = map[string]bool{".iso": true, ".mkv": true, ".mp4": true, ".avi": true, ".m2ts": true, ".ts": true, ".mov": true,
	".webm": true, ".m4v": true, ".wmv": true, ".mpg": true, ".mpeg": true, ".vob": true}

var (
	reSxE    = regexp.MustCompile(`(?i)s(\d{1,2})[ ._-]?e(\d{1,4})`)
	reXxY    = regexp.MustCompile(`(?:^|[^\d])(\d{1,2})[xх](\d{1,3})(?:[^\d]|$)`)
	reEpWord = regexp.MustCompile(`(?i)(?:(\d{1,4})\s*(?:серия|series|эпизод))|(?:(?:серия|episode|(?:^|[^\p{L}])(?:эп\.?|ep\.?|e))\s*(\d{1,4}))`)
	// anime: «[Group] Title 01 [BDRip 1080p].mkv» — the group in brackets, a two-digit number before the brackets or the end
	reGroup   = regexp.MustCompile(`^\s*\[[^\]]*\][ ._-]*`)
	reTail    = regexp.MustCompile(`^(.*[^\d.,])(\d{2,3})(?:v\d)?(?:[ ._-]*[\[(].*)?$`)
	reSeason  = regexp.MustCompile(`(?i)(?:season|сезон|s)[ ._-]?(\d{1,2})(?:[^\d]|$)`)
	reLeading = regexp.MustCompile(`^(\d{1,3})(?:[ ._-]|$)`)
	reSample  = regexp.MustCompile(`(?i)sample|trailer|трейлер`)
)

// describe names the files and finds season/episode numbers in their names and folders.
func describe(files []tsFile) []File {
	out := make([]File, 0, len(files))
	type tail struct{ file, n int }
	tails := map[string][]tail{}
	for _, f := range files {
		name := path.Base(strings.ReplaceAll(f.Path, "\\", "/"))
		dir := path.Dir(strings.ReplaceAll(f.Path, "\\", "/"))
		x := File{ID: f.ID, Name: name, Path: f.Path, Size: f.Length,
			Video: videoExt[strings.ToLower(path.Ext(name))] && !reSample.MatchString(f.Path)}
		base := strings.TrimSuffix(name, path.Ext(name))
		bare := reGroup.ReplaceAllString(base, "") // without the group's name before the title
		switch {
		case reSxE.MatchString(base):
			m := reSxE.FindStringSubmatch(base)
			x.Season, x.Episode = atoi(m[1]), atoi(m[2])
		case reXxY.MatchString(base):
			m := reXxY.FindStringSubmatch(base)
			x.Season, x.Episode = atoi(m[1]), atoi(m[2])
		case reEpWord.MatchString(base):
			m := reEpWord.FindStringSubmatch(base)
			x.Episode = atoi(m[1] + m[2])
		case reLeading.MatchString(bare):
			x.Episode = atoi(reLeading.FindStringSubmatch(bare)[1])
		case x.Video && reTail.MatchString(bare):
			m := reTail.FindStringSubmatch(bare)
			key := dir + "/" + m[1]
			tails[key] = append(tails[key], tail{len(out), atoi(m[2])})
		}
		if x.Season == 0 {
			if m := reSeason.FindStringSubmatch(dir); m != nil {
				x.Season = atoi(m[1])
			}
		}
		out = append(out, x)
	}
	// such a number is an episode's only when the name goes on in other files beside it (a film may end in one too)
	for _, l := range tails {
		if len(l) > 1 {
			for _, t := range l {
				out[t.file].Episode = t.n
			}
		}
	}
	return out
}

// pickFile: an episode by its numbers (a season pack without season numbers in names counts as that season);
// otherwise the largest video. Episode files are numbered in order when names carry no numbers.
// severalVideos: a release of several big videos (a season, a few films), not one film beside its sample, trailer or
// extras — each at least 100 MB and 30% of the biggest; a disc (BDMV, VIDEO_TS) is one film whatever its files
func severalVideos(files []File) bool {
	var biggest int64
	for _, f := range files {
		p := strings.ToUpper(f.Path)
		if strings.Contains(p, "BDMV/") || strings.Contains(p, "VIDEO_TS/") {
			return false
		}
		if f.Video && f.Size > biggest {
			biggest = f.Size
		}
	}
	n := 0
	for _, f := range files {
		if f.Video && f.Size >= 100<<20 && f.Size*10 >= biggest*3 {
			n++
		}
	}
	return n >= 2
}

func pickFile(files []File, season, episode int) *File {
	var videos []File
	for _, f := range files {
		if f.Video {
			videos = append(videos, f)
		}
	}
	if len(videos) == 0 {
		return nil
	}
	if episode > 0 {
		for i, f := range videos {
			if f.Episode == episode && (f.Season == 0 || season == 0 || f.Season == season) {
				return &videos[i]
			}
		}
		numbered := 0
		for _, f := range videos {
			if f.Episode > 0 {
				numbered++
			}
		}
		if numbered == 0 && len(videos) > 1 {
			sort.Slice(videos, func(i, j int) bool { return videos[i].Path < videos[j].Path })
			if episode <= len(videos) {
				return &videos[episode-1]
			}
		}
		if len(videos) > 1 {
			return nil
		}
	}
	if episode == 0 && season > 0 {
		// a series' season with no episode asked («Смотреть» on a season): its first episode, not the biggest file
		var first *File
		for i, f := range videos {
			if f.Episode <= 0 || (f.Season != 0 && f.Season != season) {
				continue
			}
			if first == nil || f.Season < first.Season || (f.Season == first.Season && f.Episode < first.Episode) {
				first = &videos[i]
			}
		}
		if first != nil {
			return first
		}
		if len(videos) > 1 {
			// no numbers in the names: the first file by its path
			sort.Slice(videos, func(i, j int) bool { return videos[i].Path < videos[j].Path })
			return &videos[0]
		}
	}
	best := 0
	for i, f := range videos {
		if f.Size > videos[best].Size {
			best = i
		}
	}
	return &videos[best]
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

var hashRe = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
