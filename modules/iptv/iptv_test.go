package iptv

import (
	"context"
	"strings"
	"testing"
	"time"

	"kino-go/core"
)

const m3u = `#EXTM3U catchup="append" url-tvg="https://epg.example/guide.xml.gz"
#EXTINF:-1 catchup-days="7" tvg-id="one" tvg-logo="https://img.example/1.png" group-title="Новости",Первый HD
http://tv.example/live/TOKEN/oneHD/video.m3u8
#EXTINF:-1 tvg-id="kid" group-title="Детские",Детский
http://tv.example/live/TOKEN/kid/video.m3u8
#EXTINF:-1 type="movie" tvg-id="m" group-title="Кино по запросу",Фильм
http://tv.example/live/TOKEN/vod-1/video.m3u8
`

func TestParseM3U(t *testing.T) {
	chs, groups, epg, err := parseM3U(strings.NewReader(m3u))
	if err != nil || len(chs) != 2 || epg != "https://epg.example/guide.xml.gz" || strings.Join(groups, ",") != "Новости,Детские" {
		t.Fatalf("%v %+v %v %q", err, chs, groups, epg)
	}
	c := chs[0]
	if c.ID != "oneHD" || c.Name != "Первый HD" || c.Archive != 7 || c.tvg != "one" || c.Logo == "" {
		t.Fatalf("channel: %+v", c)
	}
}

const guide = `<?xml version="1.0" encoding="UTF-8"?><tv>
<channel id="one"><display-name>Первый</display-name></channel>
<programme start="20261127180000 +0000" stop="20261127190000 +0000" channel="one"><title lang="ru">Новости</title><desc>Вечерние</desc></programme>
<programme start="20261127190000 +0000" stop="20261127200000 +0000" channel="other"><title>Кино &amp;quot;Чужое&amp;quot;</title></programme>
<programme start="20261101000000 +0000" stop="20261101010000 +0000" channel="one"><title>Давно</title></programme>
</tv>`

func TestParseXMLTV(t *testing.T) {
	from, to := xmltvTime("20261127000000 +0000"), xmltvTime("20261128000000 +0000")
	g, err := parseXMLTV(strings.NewReader(guide), map[string]bool{"one": true, "other": true}, from, to, guideKept)
	if len(g["other"]) != 1 || g["other"][0].Title != `Кино "Чужое"` {
		t.Fatalf("escaped title: %+v", g["other"])
	}
	if err != nil || len(g) != 2 || len(g["one"]) != 1 || g["one"][0].Title != "Новости" || g["one"][0].Desc != "Вечерние" {
		t.Fatalf("%v %+v", err, g)
	}
}

// TestSources: a device sees the channels of the playlists it hands over; a child the children's ones, a guest no 18+
func TestSources(t *testing.T) {
	m := &Module{sources: map[string]*source{
		"a": {pl: Playlist{ID: "a"}, st: &loaded{channels: []Channel{{ID: "a.news", Group: "Новости"}, {ID: "a.kid", Group: "Детские"}, {ID: "a.x", Group: "18+"}},
			groups: []string{"Новости", "Детские", "18+"}}},
		"b": {pl: Playlist{ID: "b"}, st: &loaded{channels: []Channel{{ID: "b.two", Group: "Новости"}}, groups: []string{"Новости"}}},
	}}
	as := func(v core.Viewer) context.Context { return core.WithViewer(context.Background(), v) }
	if chs, groups := m.visible(as(core.Viewer{Name: "anna"}), []string{"a"}); len(chs) != 3 || len(groups) != 3 {
		t.Fatalf("anna: %+v %v", chs, groups)
	}
	if chs, _ := m.visible(as(core.Viewer{Name: "kid", Kids: true}), []string{"a", "b"}); len(chs) != 1 || chs[0].ID != "a.kid" {
		t.Fatalf("a child: %+v", chs)
	}
	if chs, _ := m.visible(as(core.Viewer{Name: "guest", Guest: true}), []string{"a"}); len(chs) != 2 {
		t.Fatalf("a guest: %+v", chs)
	}
	if c := m.channel(as(core.Viewer{Name: "anna"}), "b.two"); c == nil || m.channel(as(core.Viewer{Name: "anna"}), "c.none") != nil {
		t.Fatalf("by id: %+v", c)
	}
	if keyOf(" https://x.example/list.m3u ", "") != keyOf("https://x.example/list.m3u", " ") || len(keyOf("u", "")) != 10 ||
		keyOf("https://x.example/list.m3u", "https://epg.example/a.xml") == keyOf("https://x.example/list.m3u", "https://epg.example/b.xml") {
		t.Fatal("keyOf")
	}
	// a playlist without a guide of its own keeps the key it always had (sha1 of the address)
	if keyOf("https://x.example/list.m3u", "") != "08e8b07e16" {
		t.Fatalf("keyOf changed: %s", keyOf("https://x.example/list.m3u", ""))
	}
}

// TestSnapshot: a loaded playlist written down comes back whole (the stream addresses and guide ids too)
func TestSnapshot(t *testing.T) {
	m := &Module{store: &core.Store{Dir: t.TempDir()}}
	st := &loaded{groups: []string{"Новости"}, epg: "https://epg.example/g.xml.gz", at: time.Now(),
		channels: []Channel{{ID: "k.one", Name: "Первый", Group: "Новости", tvg: "one", url: "http://tv.example/one/video.m3u8"}},
		guide:    map[string][]Prog{"one": {{Start: 1, Stop: 2, Title: "Новости"}}}}
	m.saveSnap("k", st)
	got, ok := m.loadSnap("k")
	if !ok || len(got.channels) != 1 || got.channels[0].url != st.channels[0].url || got.channels[0].tvg != "one" ||
		len(got.guide["one"]) != 1 || got.epg != st.epg {
		t.Fatalf("snapshot: %+v", got)
	}
	if _, ok := m.loadSnap("none"); ok {
		t.Fatal("a missing snapshot")
	}
}
