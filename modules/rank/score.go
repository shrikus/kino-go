package rank

import (
	"math"
	"sort"
)

// Prefs: the viewer's preferences (per profile later; defaults suit a 4K TV with Dolby Vision and Atmos).
type Prefs struct {
	MaxRes     int  `json:"max_res"`     // highest resolution worth taking, default 2160
	MinSeeders int  `json:"min_seeders"` // below this a torrent won't stream, default 3
	Original   bool `json:"original"`    // original audio is fine (no penalty without a Russian track)
	// ThreeD: the viewer watches in 3D (projector) — 3D releases first. Otherwise they stay in lists with
	// a "3D" badge but "Watch" doesn't pick them.
	ThreeD bool `json:"3d"`
}

func (p Prefs) withDefaults() Prefs {
	if p.MaxRes == 0 {
		p.MaxRes = 2160
	}
	if p.MinSeeders == 0 {
		p.MinSeeders = 3
	}
	return p
}

// Score is a release's place in "Watch": higher is better; Badges are for the list, Reasons explain the score.
type Score struct {
	Value   int      `json:"score"`
	Badges  []string `json:"badges,omitempty"`
	Reasons []string `json:"reasons,omitempty"`
}

// Weights. Quality first (the point of "Watch": 4K, Dolby Vision, Atmos), then a Russian track, then a healthy
// swarm; a torrent without seeders or a camrip loses whatever its quality.
var (
	resPoints = map[int]int{2160: 400, 1080: 300, 720: 150, 480: 0, 0: 50}
	hdrPoints = map[string]int{"dv": 120, "hdr10+": 90, "hdr10": 70}
	audPoints = map[string]int{"atmos": 60, "truehd": 50, "dtsx": 50, "dtshd": 40, "dts": 20, "ddp": 15, "ac3": 10}
	srcPoints = map[string]int{SrcRemux: 80, SrcWebDL: 50, SrcBDRip: 40, SrcWebRip: 30, SrcHDTV: 10,
		SrcDisc: -150, SrcDVD: -60, SrcHDRip: -60, SrcCam: -1000}
	voicePoints = map[string]int{"dub": 100, "mvo": 70, "dvo": 40, "avo": 40, "vo": 10, "sub": -200, "orig": -300, "": -20}
)

// needSeeders: below this a stream of the resolution tends to stall
var needSeeders = map[int]int{2160: 15, 1080: 8}

var stereoBadge = map[string]string{"hsbs": "3D Half-SBS", "sbs": "3D SBS", "hou": "3D Half-OU", "ou": "3D OU",
	"mvc": "3D Blu-ray", "3d": "3D"}

var badgeNames = map[string]string{
	"dv": "DV", "hdr10+": "HDR10+", "hdr10": "HDR10",
	"atmos": "Atmos", "truehd": "TrueHD", "dtsx": "DTS:X", "dtshd": "DTS-HD",
	SrcRemux: "Remux", SrcWebDL: "WEB-DL",
	"dub": "Дубляж", "mvo": "MVO", "dvo": "DVO", "avo": "AVO",
}

// Rate scores a release that passed Check.
func Rate(f Features, m Match, seeders int, size int64, p Prefs) Score {
	p = p.withDefaults()
	s := Score{}
	add := func(points int, why string) {
		if points != 0 {
			s.Value += points
			s.Reasons = append(s.Reasons, why)
		}
	}
	res := f.Res
	if res > p.MaxRes {
		add(-200, "over max resolution")
		res = p.MaxRes
	}
	add(resPoints[res], "resolution")
	add(hdrPoints[f.HDR], "hdr")
	add(audPoints[f.Audio], "audio")
	add(srcPoints[f.Source], "source")
	if !p.Original {
		add(voicePoints[f.Voice], "voice")
	}
	switch {
	case f.Stereo != "" && p.ThreeD:
		add(500, "3d wanted")
	case f.Stereo != "":
		add(-500, "3d")
	case p.ThreeD:
		add(-300, "2d while 3d wanted")
	}
	if m.Exact {
		add(30, "exact name")
	}
	switch m.Pack {
	case "season":
		add(40, "season pack")
	case "seasons":
		add(10, "series pack")
	}
	// The swarm. Streaming needs seeders more than a download does: a few of them mean a slow start, stalls and
	// peers dropping away, and a 4K stream needs more of them than a 720p one. So the swarm weighs about as much as
	// a step of resolution: 6 seeders of a 1080p lose to 100+ of a 720p, 30 of a 1080p win.
	if seeders < p.MinSeeders {
		add(-600, "too few seeders")
	}
	add(int(math.Min(200, 40*math.Log2(1+float64(seeders)))), "seeders")
	if seeders < 10 {
		add(-(10-seeders)*20, "weak swarm")
	}
	if need := needSeeders[f.Res]; seeders < need {
		add(-(need-seeders)*15, "few seeders for the bitrate")
	}
	// a "4K" that is a few gigabytes is an upscale or a heavy re-encode
	if f.Res == 2160 && size > 0 && size < 6<<30 && !f.Serial {
		add(-80, "small for 4K")
	}

	switch {
	case f.Res == 2160:
		s.Badges = append(s.Badges, "4K")
	case f.Res == 1080:
		s.Badges = append(s.Badges, "1080p")
	case f.Res == 720:
		s.Badges = append(s.Badges, "720p")
	}
	if f.Stereo != "" {
		s.Badges = append(s.Badges, stereoBadge[f.Stereo])
	}
	for _, k := range []string{f.HDR, f.Audio, f.Source, f.Voice} {
		if b, ok := badgeNames[k]; ok {
			s.Badges = append(s.Badges, b)
		}
	}
	return s
}

// Candidate is a release with its verdict and score (the watch module fills Ref/Item for its own use).
type Candidate struct {
	Features Features `json:"features"`
	Match    Match    `json:"match"`
	Score    Score    `json:"score"`
	Seeders  int      `json:"-"`
}

// Sort orders fitting candidates by score, then by seeders; non-fitting ones go last.
func Sort[T any](items []T, get func(T) *Candidate) {
	sort.SliceStable(items, func(i, j int) bool {
		a, b := get(items[i]), get(items[j])
		if a.Match.OK != b.Match.OK {
			return a.Match.OK
		}
		if a.Score.Value != b.Score.Value {
			return a.Score.Value > b.Score.Value
		}
		return a.Seeders > b.Seeders
	})
}
