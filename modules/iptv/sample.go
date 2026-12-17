package iptv

// A thumbnail's sample: the stream's newest piece, fetched by this server's own client (a user's playlist does not
// reach the home network, redirects included) and handed to ffmpeg on its stdin — ffmpeg dials nothing itself.
// An HLS playlist is read here: the lowest variant of a master playlist, the newest segment of a media one (its
// init section prepended, AES-128 decrypted); any other stream gives its first megabytes.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	sampleMax   = 8 << 20 // a segment at most (a thumbnail needs one keyframe)
	playlistMax = 1 << 20
	rawMax      = 3 << 20 // a plain stream: its first bytes
)

var errNoSample = errors.New("no sample")

// sample: bytes of the stream at raw for ffmpeg
func (m *Module) sample(ctx context.Context, raw string, lan bool) ([]byte, error) {
	c := m.client(lan)
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	for depth := 0; depth < 3; depth++ {
		body, final, playlist, err := fetchHead(ctx, c, u, rawMax)
		if err != nil {
			return nil, err
		}
		if !playlist {
			return body, nil
		}
		p := parsePlaylist(body, final)
		switch {
		case p.variant != nil:
			u = p.variant
			continue
		case p.segment == nil:
			return nil, errNoSample
		}
		seg, _, _, err := fetchHead(ctx, c, p.segment, sampleMax)
		if err != nil {
			return nil, err
		}
		if p.key != nil {
			if seg, err = decrypt(ctx, c, p, seg); err != nil {
				return nil, err
			}
		}
		if p.init != nil {
			init, _, _, err := fetchHead(ctx, c, p.init, sampleMax)
			if err != nil {
				return nil, err
			}
			seg = append(init, seg...)
		}
		return seg, nil
	}
	return nil, errNoSample
}

// fetchHead: at most max bytes of u's answer, the address it came from (after redirects), and whether it is an HLS
// playlist
func fetchHead(ctx context.Context, c *http.Client, u *url.URL, max int64) ([]byte, *url.URL, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, false, err
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := c.Do(req)
	if err != nil {
		return nil, nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, false, statusError(resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, max))
	if err != nil && len(b) == 0 {
		return nil, nil, false, err
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	playlist := strings.Contains(ct, "mpegurl") || bytes.HasPrefix(bytes.TrimLeft(b, "\ufeff \r\n\t"), []byte("#EXTM3U"))
	if playlist && len(b) > playlistMax {
		return nil, nil, false, errNoSample
	}
	return b, resp.Request.URL, playlist, nil
}

// playlist: what a thumbnail needs of an HLS playlist
type playlist struct {
	variant *url.URL // a master playlist: its lowest variant
	segment *url.URL // a media playlist: its newest segment
	seq     uint64   // the segment's media sequence number (the AES IV by default)
	init    *url.URL // EXT-X-MAP: the init section before it
	key     *url.URL // EXT-X-KEY METHOD=AES-128
	iv      []byte
}

func parsePlaylist(b []byte, base *url.URL) playlist {
	var p playlist
	var seq uint64
	n := uint64(0) // segments seen
	var key *url.URL
	var iv []byte
	bestBW := -1
	nextVariant := false
	nextBW := 0
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	ref := func(s string) *url.URL {
		u, err := base.Parse(strings.TrimSpace(s))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return nil
		}
		return u
	}
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			nextVariant = true
			nextBW, _ = strconv.Atoi(attr(line, "BANDWIDTH"))
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			seq, _ = strconv.ParseUint(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			p.init = ref(attr(line, "URI"))
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			key, iv = nil, nil
			if attr(line, "METHOD") == "AES-128" {
				key = ref(attr(line, "URI"))
				if v := attr(line, "IV"); len(v) > 2 && (v[:2] == "0x" || v[:2] == "0X") {
					iv, _ = hex.DecodeString(v[2:])
				}
			} else if attr(line, "METHOD") != "NONE" {
				key = &url.URL{} // SAMPLE-AES and the like: not for a thumbnail
			}
		case strings.HasPrefix(line, "#"):
		case nextVariant:
			nextVariant = false
			if u := ref(line); u != nil && (bestBW < 0 || nextBW < bestBW) {
				p.variant, bestBW = u, nextBW
			}
		default:
			if u := ref(line); u != nil {
				p.segment, p.seq, p.key, p.iv = u, seq+n, key, iv
			}
			n++
		}
	}
	return p
}

// attr: an HLS tag's attribute (quotes taken off)
func attr(line, name string) string {
	_, rest, _ := strings.Cut(line, ":")
	for rest != "" {
		var part string
		if i := strings.Index(rest, "="); i >= 0 && i+1 < len(rest) && rest[i+1] == '"' {
			end := strings.Index(rest[i+2:], `"`)
			if end < 0 {
				part, rest = rest, ""
			} else {
				part, rest = rest[:i+2+end+1], strings.TrimPrefix(rest[i+2+end+1:], ",")
			}
		} else {
			part, rest, _ = strings.Cut(rest, ",")
		}
		k, v, _ := strings.Cut(part, "=")
		if strings.TrimSpace(k) == name {
			return strings.Trim(strings.TrimSpace(v), `"`)
		}
	}
	return ""
}

// decrypt: an AES-128 segment (the key fetched as the segment was: a user's playlist reaches no home address)
func decrypt(ctx context.Context, c *http.Client, p playlist, seg []byte) ([]byte, error) {
	if p.key.Host == "" {
		return nil, errNoSample
	}
	k, _, _, err := fetchHead(ctx, c, p.key, 64)
	if err != nil || len(k) != 16 {
		return nil, fmt.Errorf("key: %w", errNoSample)
	}
	iv := p.iv
	if len(iv) != 16 {
		iv = make([]byte, 16)
		binary.BigEndian.PutUint64(iv[8:], p.seq)
	}
	if len(seg) == 0 || len(seg)%aes.BlockSize != 0 {
		return nil, errNoSample
	}
	block, _ := aes.NewCipher(k)
	out := make([]byte, len(seg))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, seg)
	if pad := int(out[len(out)-1]); pad > 0 && pad <= aes.BlockSize {
		out = out[:len(out)-pad]
	}
	return out, nil
}
