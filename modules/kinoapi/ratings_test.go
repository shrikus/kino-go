package kinoapi

import (
	"strings"
	"testing"
)

func TestKPTrailers(t *testing.T) {
	got := kpRussianTrailers([]video{
		{URL: "https://widgets.kinopoisk.ru/discovery/trailer/1?onlyPlayer=1", Name: "Тизер (дублированный)", Site: "KINOPOISK_WIDGET"},
		{URL: "https://widgets.kinopoisk.ru/discovery/trailer/2?onlyPlayer=1", Name: "Трейлер (русские субтитры)", Site: "KINOPOISK_WIDGET"},
		{URL: "https://widgets.kinopoisk.ru/discovery/trailer/3?onlyPlayer=1", Name: "Трейлер №2 (дублированный)", Site: "KINOPOISK_WIDGET"},
		{URL: "https://youtube.com/watch?v=x", Name: "Трейлер (дублированный)", Site: "YOUTUBE"},
		{URL: "https://widgets.kinopoisk.ru/discovery/trailer/3?onlyPlayer=1", Name: "Трейлер №2 (дублированный)", Site: "KINOPOISK_WIDGET"},
	})
	if len(got) != 2 || got[0].ID != 3 || got[1].ID != 1 {
		t.Fatalf("%+v", got)
	}
}

func TestKPStream(t *testing.T) {
	u, err := streamOfWidget(`x%22streamUrl%22:%22https%3A%2F%2Fstrm.yandex.ru%2Fvh%2Fmaster.m3u8%22y`)
	if err != nil || u != "https://strm.yandex.ru/vh/master.m3u8" {
		t.Fatalf("%q %v", u, err)
	}
	master := "#EXTM3U\n#EXT-X-STREAM-INF:RESOLUTION=1920x1080\nhi.m3u8\n#EXT-X-STREAM-INF:RESOLUTION=1280x720\nmid.m3u8\n#EXT-X-STREAM-INF:RESOLUTION=640x360\nlo.m3u8\n"
	if v := pickVariant(master); v != "mid.m3u8" {
		t.Fatalf("variant %q", v)
	}
	list := throughUs("#EXTM3U\n#EXTINF:4,\nseg1.ts\n", "https://a.strm.yandex.net/x/mid.m3u8")
	if !strings.Contains(list, "/m/ratings/kp/hls?u=https%3A%2F%2Fa.strm.yandex.net%2Fx%2Fseg1.ts") {
		t.Fatal(list)
	}
	if !yandexStream("https://a.strm.yandex.net/x.ts") || yandexStream("https://evil.example/x.ts") || yandexStream("http://strm.yandex.ru/x") {
		t.Fatal("yandexStream")
	}
}
