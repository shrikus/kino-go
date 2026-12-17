package kinoapi

import (
	"net/http"
	"testing"
)

func TestHLSProxyLimits(t *testing.T) {
	via := []*http.Request{{}}
	for u, ok := range map[string]bool{
		"https://strm.yandex.ru/x.m3u8": true, "https://a.strm.yandex.net/seg.ts": true,
		"http://strm.yandex.ru/x": false, "https://127.0.0.1/x": false, "https://evil.example/x": false,
	} {
		req, _ := http.NewRequest("GET", u, nil)
		if err := hlsClient.CheckRedirect(req, via); (err == nil) != ok {
			t.Errorf("redirect to %s: %v", u, err)
		}
	}
	for in, want := range map[string]string{
		"application/vnd.apple.mpegurl": "application/vnd.apple.mpegurl", "video/MP2T": "video/mp2t",
		"text/html": "application/octet-stream", "image/svg+xml": "application/octet-stream", "": "application/octet-stream",
	} {
		if got := hlsType(in); got != want {
			t.Errorf("hlsType(%q) = %q", in, got)
		}
	}
}
