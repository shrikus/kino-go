package torrserver

// A Blu-ray's tracks: its .m2ts streams carry no language (ffprobe sees none: a «?» for every track); the disc keeps
// them in the clip's information file, BDMV/CLIPINF/<clip>.clpi — its ProgramInfo lists each stream's PID with a
// three-letter language for audio and the PG/IG/text subtitles. The client reads that small file next to the probed
// .m2ts (through TorrServer) and hands it over; the languages go into ffprobe's answer by PID (its streams' "id",
// "0x1100") before the tracks are read from it, and so into what is kept and synced.

import (
	"encoding/binary"
	"encoding/json"
	"strconv"
	"strings"
)

// clpiLangs: a .clpi's stream languages by PID (nil: not a clip information file)
func clpiLangs(b []byte) map[int]string {
	if len(b) < 24 || string(b[:4]) != "HDMV" {
		return nil
	}
	pi := int(binary.BigEndian.Uint32(b[12:16])) // ProgramInfo's start
	if pi <= 0 || pi+6 > len(b) {
		return nil
	}
	out := map[int]string{}
	p := pi + 4 + 1 // its length, a reserved byte
	seqs := int(b[p])
	p++
	for s := 0; s < seqs; s++ {
		if p+8 > len(b) {
			break
		}
		p += 4 + 2 // the sequence's first source packet, its program map PID
		streams := int(b[p])
		p += 2 // the number of streams, the number of groups
		for i := 0; i < streams; i++ {
			if p+3 > len(b) {
				return out
			}
			pid := int(binary.BigEndian.Uint16(b[p:]))
			n := int(b[p+2]) // StreamCodingInfo's length
			ci := b[min(p+3, len(b)):min(p+3+n, len(b))]
			p += 3 + n
			if len(ci) == 0 {
				continue
			}
			var lang []byte
			switch t := ci[0]; {
			case t == 0x03 || t == 0x04 || (t >= 0x80 && t <= 0x86) || t == 0xA1 || t == 0xA2: // audio: format and rate, then the language
				if len(ci) >= 5 {
					lang = ci[2:5]
				}
			case t == 0x90 || t == 0x91: // presentation and interactive graphics (subtitles, menus)
				if len(ci) >= 4 {
					lang = ci[1:4]
				}
			case t == 0x92: // text subtitles: their character code first
				if len(ci) >= 5 {
					lang = ci[2:5]
				}
			}
			if l := strings.ToLower(string(lang)); len(l) == 3 && l[0] >= 'a' && l[0] <= 'z' && l[1] >= 'a' && l[1] <= 'z' && l[2] >= 'a' && l[2] <= 'z' {
				out[pid] = l
			}
		}
	}
	return out
}

// withLangs: ffprobe's answer with the languages of the streams it names none of, by their PID
func withLangs(probe json.RawMessage, langs map[int]string) json.RawMessage {
	if len(langs) == 0 {
		return probe
	}
	var doc map[string]any
	if json.Unmarshal(probe, &doc) != nil {
		return probe
	}
	streams, _ := doc["streams"].([]any)
	changed := false
	for _, x := range streams {
		s, _ := x.(map[string]any)
		id, _ := s["id"].(string)
		pid, err := strconv.ParseInt(strings.TrimPrefix(strings.ToLower(id), "0x"), 16, 32)
		if s == nil || err != nil || langs[int(pid)] == "" {
			continue
		}
		tags, _ := s["tags"].(map[string]any)
		if tags == nil {
			tags = map[string]any{}
		}
		if l, _ := tags["language"].(string); l != "" && l != "und" {
			continue
		}
		tags["language"] = langs[int(pid)]
		s["tags"] = tags
		changed = true
	}
	if !changed {
		return probe
	}
	b, err := json.Marshal(doc)
	if err != nil {
		return probe
	}
	return b
}
