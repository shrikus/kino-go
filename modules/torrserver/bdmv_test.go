package torrserver

import (
	"encoding/json"
	"strings"
	"testing"
)

// a clip's information as a disc lays it out: the header, ProgramInfo at 40 — one sequence of a video, an audio and a
// PG subtitle stream
func testClpi() []byte {
	b := make([]byte, 40)
	copy(b, "HDMV0200")
	b[15] = 40 // ProgramInfo's start
	pi := []byte{0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0x01, 0x00, 3, 0}
	pi = append(pi, 0x10, 0x11, 5, 0x24, 0x61, 0, 0, 0)       // video (HEVC): no language
	pi = append(pi, 0x11, 0x00, 5, 0x83, 0x61, 'r', 'u', 's') // audio (TrueHD): rus
	pi = append(pi, 0x12, 0x00, 5, 0x90, 'e', 'n', 'g', 0)    // PG subtitles: eng
	return append(b, pi...)
}

func TestClpiLangs(t *testing.T) {
	l := clpiLangs(testClpi())
	if len(l) != 2 || l[0x1100] != "rus" || l[0x1200] != "eng" {
		t.Fatalf("%v", l)
	}
	if clpiLangs([]byte("not a clip")) != nil || clpiLangs(testClpi()[:30]) != nil {
		t.Fatal("not a clip information file")
	}
	// truncated in the middle of its streams: what was read
	if l := clpiLangs(testClpi()[:70]); l[0x1100] != "rus" {
		t.Fatalf("truncated: %v", l)
	}

	probe := json.RawMessage(`{"streams":[{"codec_type":"video","id":"0x1011"},{"codec_type":"audio","id":"0x1100","codec_name":"truehd"},
		{"codec_type":"subtitle","id":"0x1200","tags":{"language":"und"}},{"codec_type":"audio","id":"0x1101","tags":{"language":"ukr"}}]}`)
	got := string(withLangs(probe, map[int]string{0x1100: "rus", 0x1200: "eng", 0x1101: "rus"}))
	if !strings.Contains(got, `"language":"rus"`) || !strings.Contains(got, `"language":"eng"`) || !strings.Contains(got, `"language":"ukr"`) {
		t.Fatalf("%s", got)
	}
	tr := tracksFrom(json.RawMessage(got), nil, false)
	if len(tr.Audio) != 2 || tr.Audio[0].Lang != "rus" || tr.Audio[1].Lang != "ukr" || tr.Subs[0].Lang != "eng" {
		t.Fatalf("tracks: %+v", tr)
	}
}
