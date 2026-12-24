package iptv

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// a thumbnail's sample: the lowest variant, the newest segment, its init section and AES-128 key — all fetched by
// the server's own client; a user's playlist on a home address is not fetched at all
func TestSample(t *testing.T) {
	key := []byte("0123456789abcdef")
	plain := bytes.Repeat([]byte("TS"), 100) // 200 bytes
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	padded := append(append([]byte{}, plain...), bytes.Repeat([]byte{byte(pad)}, pad)...)
	iv := make([]byte, 16)
	binary.BigEndian.PutUint64(iv[8:], 41) // sequence 40, the second segment
	block, _ := aes.NewCipher(key)
	enc := make([]byte, len(padded))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(enc, padded)
	mux := http.NewServeMux()
	mux.HandleFunc("/master.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=5000000\nhi/index.m3u8\n#EXT-X-STREAM-INF:BANDWIDTH=800000,CODECS=\"avc1.4d401e,mp4a.40.2\"\nlo/index.m3u8\n"))
	})
	mux.HandleFunc("/lo/index.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		w.Write([]byte("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:40\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXT-X-KEY:METHOD=AES-128,URI=\"/key\"\n#EXTINF:4,\nseg40.m4s\n#EXTINF:4,\nseg41.m4s\n"))
	})
	mux.HandleFunc("/lo/init.mp4", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("INIT")) })
	mux.HandleFunc("/lo/seg41.m4s", func(w http.ResponseWriter, r *http.Request) { w.Write(enc) })
	mux.HandleFunc("/key", func(w http.ResponseWriter, r *http.Request) { w.Write(key) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	m := testModule(t)
	got, err := m.sample(context.Background(), srv.URL+"/master.m3u8", true)
	if err != nil || !bytes.Equal(got, append([]byte("INIT"), plain...)) {
		t.Fatalf("sample: %v %q", err, got)
	}
	// a user's playlist: the server's own address is not fetched
	if _, err := m.sample(context.Background(), srv.URL+"/master.m3u8", false); err == nil {
		t.Fatal("a user's stream on a home address was fetched")
	}
}

func TestAttr(t *testing.T) {
	line := `#EXT-X-KEY:METHOD=AES-128,URI="https://k.example/key?a=1,b=2",IV=0x00000000000000000000000000000001`
	if attr(line, "URI") != "https://k.example/key?a=1,b=2" || attr(line, "METHOD") != "AES-128" || attr(line, "IV") != "0x00000000000000000000000000000001" {
		t.Fatalf("%q %q %q", attr(line, "URI"), attr(line, "METHOD"), attr(line, "IV"))
	}
}

// the whole way: an HLS stream's newest segment becomes a JPEG (needs ffmpeg)
func TestTakeFrame(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	seg, err := exec.Command(ffmpeg, "-hide_banner", "-loglevel", "error", "-f", "lavfi", "-i", "testsrc=size=640x360:rate=25",
		"-t", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-f", "mpegts", "pipe:1").Output()
	if err != nil || len(seg) == 0 {
		t.Skip("ffmpeg cannot make a test segment")
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/live.m3u8", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("#EXTM3U\n#EXT-X-MEDIA-SEQUENCE:1\n#EXTINF:1,\ns1.ts\n"))
	})
	mux.HandleFunc("/s1.ts", func(w http.ResponseWriter, r *http.Request) { w.Write(seg) })
	srv := httptest.NewServer(mux)
	defer srv.Close()
	m := testModule(t)
	m.thumbs.sem = make(chan struct{}, 1)
	m.thumbs.running = map[int]context.CancelFunc{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	jpg, tried := m.takeFrame(ctx, srv.URL+"/live.m3u8", true)
	if !tried || len(jpg) < 1000 || !bytes.HasPrefix(jpg, []byte{0xFF, 0xD8}) {
		t.Fatalf("no frame: tried %v, %d bytes", tried, len(jpg))
	}
}

// a guide from a user's playlist costs what its caps allow: programmes per channel, a description's length, a
// text node of any size
func TestGuideCaps(t *testing.T) {
	now := time.Now().UTC()
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0"?><tv>`)
	for i := 0; i < progPerChan+50; i++ {
		start := now.Add(time.Duration(i) * time.Minute).Format("20060102150405 -0700")
		stop := now.Add(time.Duration(i+1) * time.Minute).Format("20060102150405 -0700")
		b.WriteString(`<programme channel="one" start="` + start + `" stop="` + stop + `"><title>Т` + "&amp;" + `</title><desc>`)
		if i == 0 {
			b.WriteString(strings.Repeat("Ж", 200<<10)) // 400 KB of text in one node
		} else {
			b.WriteString("d")
		}
		b.WriteString(`</desc></programme>`)
	}
	b.WriteString(`<programme channel="two" start="` + now.Format("20060102150405 -0700") + `" stop="` + now.Add(time.Hour).Format("20060102150405 -0700") + `"><title>Two</title></programme></tv>`)
	out, err := parseXMLTV(&b, map[string]bool{"one": true, "two": true}, now.Add(-time.Hour).Unix(), now.Add(48*time.Hour).Unix(), guideKept)
	if err != nil {
		t.Fatal(err)
	}
	if len(out["one"]) != progPerChan || len(out["two"]) != 1 {
		t.Fatalf("kept %d and %d", len(out["one"]), len(out["two"]))
	}
	first := out["one"][0]
	if first.Title != "Т&" || len(first.Desc) > descMax || !utf8.ValidString(first.Desc) || !strings.HasPrefix(first.Desc, "ЖЖ") {
		t.Fatalf("first: %q, %d bytes", first.Title, len(first.Desc))
	}
	// a tag without end
	if _, err := parseXMLTV(strings.NewReader(`<tv><programme channel="`+strings.Repeat("x", tagMax+10)), map[string]bool{"x": true}, 0, 1<<62, guideKept); err == nil {
		t.Fatal("an endless tag read")
	}
}
