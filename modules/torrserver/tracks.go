package torrserver

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"kino-go/modules/rank"
)

// Track is an audio or subtitle stream, or a subtitle file of the torrent.
type Track struct {
	N        int    `json:"n"` // ordinal among tracks of its kind (ffmpeg's 0:a:N); for files — the file id
	Lang     string `json:"lang,omitempty"`
	Title    string `json:"title,omitempty"`
	Voice    string `json:"voice,omitempty"` // the studio or author the title stands for ("Jaskier", "Дубляж"; rank.TrackVoice)
	Codec    string `json:"codec,omitempty"`
	Channels int    `json:"channels,omitempty"`
	Kbps     int    `json:"kbps,omitempty"` // the bit rate, when the file says it
	Profile  string `json:"profile,omitempty"`
	Default  bool   `json:"default,omitempty"`
	File     bool   `json:"file,omitempty"`   // a separate subtitle file
	Forced   bool   `json:"forced,omitempty"` // forced subtitles: only the signs and foreign speech
}

// forcedName: a subtitle track's or file's name says it is a forced one
var forcedName = regexp.MustCompile(`(?i)forced|форс|надпис|\bsigns?\b`)

type Tracks struct {
	Duration float64 `json:"duration"`
	Video    string  `json:"video,omitempty"` // "HEVC Main 10 3832×1600"
	Audio    []Track `json:"audio"`
	Subs     []Track `json:"subs"`
	Browser  bool    `json:"browser"` // the browser can likely play the file as is (MP4/WebM with AAC/Opus/MP3)
	Remux    bool    `json:"remux"`   // ffmpeg is available for remuxing
}

var subExt = map[string]bool{".srt": true, ".vtt": true, ".ass": true, ".ssa": true}

// tracksFrom reads TorrServer's ffprobe answer (its /ffp) and the torrent's files: the video, audio and subtitle
// tracks, subtitle files next to the video, whether a browser plays the file as is.
func tracksFrom(data []byte, files []tsFile, remux bool) Tracks {
	var probe struct {
		Streams []struct {
			Type     string            `json:"codec_type"`
			Codec    string            `json:"codec_name"`
			Profile  string            `json:"profile"`
			Channels int               `json:"channels"`
			Width    int               `json:"width"`
			Height   int               `json:"height"`
			Tags     map[string]string `json:"tags"`
			Disp     map[string]int    `json:"disposition"`
			BitRate  string            `json:"bit_rate"`
			Transfer string            `json:"color_transfer"`
			SideData []struct {
				Type string `json:"side_data_type"`
			} `json:"side_data_list"`
		} `json:"streams"`
		Format struct {
			Name     string `json:"format_name"`
			Duration string `json:"duration"`
		} `json:"format"`
	}
	out := Tracks{Audio: []Track{}, Subs: []Track{}}
	if json.Unmarshal(data, &probe) == nil {
		out.Duration, _ = strconv.ParseFloat(probe.Format.Duration, 64)
		browserVideo, browserAudio := false, true
		for _, s := range probe.Streams {
			t := Track{Lang: s.Tags["language"], Title: s.Tags["title"], Codec: s.Codec, Channels: s.Channels,
				Profile: s.Profile, Default: s.Disp["default"] == 1}
			switch s.Type {
			case "video":
				if out.Video == "" && s.Disp["attached_pic"] == 0 {
					out.Video = strings.TrimSpace(fmt.Sprintf("%s %s %d×%d", strings.ToUpper(s.Codec), s.Profile, s.Width, s.Height))
					if hdr := hdrOf(s.Transfer, s.SideData); hdr != "" {
						out.Video += " " + hdr
					}
					browserVideo = s.Codec == "h264" || s.Codec == "vp9" || s.Codec == "av1"
				}
			case "audio":
				t.N = len(out.Audio)
				t.Kbps = kbps(s.BitRate, s.Tags)
				t.Voice = rank.TrackVoice(t.Title)
				out.Audio = append(out.Audio, t)
				if t.N == 0 {
					browserAudio = s.Codec == "aac" || s.Codec == "opus" || s.Codec == "mp3" || s.Codec == "vorbis"
				}
			case "subtitle":
				t.N = len(out.Subs)
				t.Forced = s.Disp["forced"] == 1 || forcedName.MatchString(t.Title)
				out.Subs = append(out.Subs, t)
			}
		}
		f := probe.Format.Name
		out.Browser = browserVideo && browserAudio && (strings.Contains(f, "mp4") || strings.Contains(f, "webm"))
	}
	// subtitle files next to the video
	for _, f := range files {
		if subExt[strings.ToLower(path.Ext(f.Path))] {
			out.Subs = append(out.Subs, Track{N: f.ID, Title: path.Base(strings.ReplaceAll(f.Path, "\\", "/")), File: true,
				Lang: guessLang(f.Path), Codec: strings.TrimPrefix(strings.ToLower(path.Ext(f.Path)), "."),
				Forced: forcedName.MatchString(path.Base(strings.ReplaceAll(f.Path, "\\", "/")))})
		}
	}
	out.Remux = remux
	return out
}

func guessLang(p string) string {
	l := strings.ToLower(p)
	switch {
	case strings.Contains(l, "rus") || strings.Contains(l, "рус"):
		return "rus"
	case strings.Contains(l, "eng") || strings.Contains(l, "англ"):
		return "eng"
	case strings.Contains(l, "ukr") || strings.Contains(l, "укр"):
		return "ukr"
	}
	return ""
}

// hdrOf: the video's HDR kind — Dolby Vision (its configuration record), HDR10+ (dynamic metadata), HDR10 (PQ), HLG
func hdrOf(transfer string, side []struct {
	Type string `json:"side_data_type"`
}) string {
	dv, plus := false, false
	for _, d := range side {
		t := strings.ToLower(d.Type)
		dv = dv || strings.Contains(t, "dovi") || strings.Contains(t, "dolby vision")
		plus = plus || strings.Contains(t, "hdr10+") || strings.Contains(t, "smpte2094-40") || strings.Contains(t, "dynamic metadata")
	}
	switch {
	case dv && transfer == "smpte2084":
		return "DV HDR10"
	case dv:
		return "DV"
	case plus:
		return "HDR10+"
	case transfer == "smpte2084":
		return "HDR10"
	case transfer == "arib-std-b67":
		return "HLG"
	}
	return ""
}

// kbps: a stream's bit rate in kbit/s — ffprobe's bit_rate, else the muxer's BPS tag (MKV)
func kbps(rate string, tags map[string]string) int {
	n, _ := strconv.Atoi(rate)
	if n == 0 {
		for _, k := range []string{"BPS", "BPS-eng"} {
			if v, err := strconv.Atoi(tags[k]); err == nil && v > 0 {
				n = v
				break
			}
		}
	}
	return (n + 500) / 1000
}
