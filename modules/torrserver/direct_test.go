package torrserver

import (
	"fmt"
	"testing"
)

func TestWithLogin(t *testing.T) {
	if got := withLogin("http://10.0.0.5:8090", "u", "p w"); got != "http://u:p%20w@10.0.0.5:8090" {
		t.Fatalf("withLogin: %s", got)
	}
	if got := withLogin("http://10.0.0.5:8090", "", ""); got != "http://10.0.0.5:8090" {
		t.Fatalf("no login: %s", got)
	}
}

func TestTracksFrom(t *testing.T) {
	probe := []byte(`{"streams":[{"codec_type":"video","codec_name":"hevc","profile":"Main 10","width":3840,"height":2160},
		{"codec_type":"audio","codec_name":"eac3","channels":6,"tags":{"language":"rus"}}],"format":{"format_name":"matroska,webm","duration":"60.5"}}`)
	tr := tracksFrom(probe, []tsFile{{1, "Film/film.mkv", 1}, {2, "Film/Subs/rus.srt", 1}}, false)
	if tr.Duration != 60.5 || len(tr.Audio) != 1 || len(tr.Subs) != 1 || !tr.Subs[0].File || tr.Browser || tr.Remux {
		t.Fatalf("tracks: %+v", tr)
	}
	// forced subtitles: by the flag, by the name
	probe = []byte(`{"streams":[{"codec_type":"subtitle","codec_name":"subrip","tags":{"language":"rus"},"disposition":{"forced":1}},
		{"codec_type":"subtitle","codec_name":"ass","tags":{"language":"rus","title":"Надписи"}},
		{"codec_type":"subtitle","codec_name":"ass","tags":{"language":"rus","title":"Полные (Designs)"}}],"format":{}}`)
	tr = tracksFrom(probe, []tsFile{{2, "Film/Subs/Rus.Forced.srt", 1}, {3, "Film/Subs/Rus.Full.srt", 1}}, false)
	got := []bool{}
	for _, s := range tr.Subs {
		got = append(got, s.Forced)
	}
	if fmt.Sprint(got) != "[true true false true false]" {
		t.Fatalf("forced: %v", got)
	}
}
