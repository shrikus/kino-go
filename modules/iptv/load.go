package iptv

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// the provider is not a tracker, but nothing leaves with Go's own User-Agent anyway
const userAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"

const (
	maxPlaylist = 64 << 20 // a playlist read no further (VOD entries included, they are skipped)
	maxChannels = 20000
)

// get: one address through the way for the source (lan: private addresses allowed); errors carry no address
func (m *Module) get(ctx context.Context, u string, lan bool) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, errors.New("bad address")
	}
	req.Header.Set("User-Agent", userAgent)
	resp, err := m.client(lan).Do(req)
	if err != nil {
		if errors.Is(err, errPrivate) {
			return nil, errPrivate
		}
		return nil, errors.New(redact(err.Error()))
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, statusError(resp.StatusCode)
	}
	return resp, nil
}

var (
	attrRe   = regexp.MustCompile(`([\w-]+)="([^"]*)"`)
	streamID = regexp.MustCompile(`/([^/]+)/(?:video|index|mono|playlist)\.m3u8`)
)

// parseM3U: the live channels (entries without type="movie|series|show"), the groups in the playlist's order, and
// the guide's address (url-tvg in the header)
func parseM3U(r io.Reader) (chs []Channel, groups []string, epg string, err error) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	seenGroup := map[string]bool{}
	seenID := map[string]int{}
	var cur map[string]string
	var name string
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		switch {
		case strings.HasPrefix(line, "#EXTM3U"):
			for _, a := range attrRe.FindAllStringSubmatch(line, -1) {
				if g := strings.TrimSpace(strings.Split(a[2], ",")[0]); (a[1] == "url-tvg" || a[1] == "x-tvg-url") && validURL(g) {
					epg = g
				}
			}
		case strings.HasPrefix(line, "#EXTINF"):
			cur = map[string]string{}
			for _, a := range attrRe.FindAllStringSubmatch(line, -1) {
				cur[a[1]] = a[2]
			}
			name = ""
			if i := strings.LastIndex(line, "\","); i >= 0 {
				name = strings.TrimSpace(line[i+2:])
			} else if i := strings.LastIndex(line, ","); i >= 0 {
				name = strings.TrimSpace(line[i+1:])
			}
		case line == "" || strings.HasPrefix(line, "#"):
		default:
			if cur == nil {
				continue
			}
			attrs := cur
			cur = nil
			// on demand (a film, an episode, a show), or not a stream ffmpeg and players may open (file:, rtmp:, …)
			if attrs["type"] != "" || !validURL(line) || len(chs) >= maxChannels {
				continue
			}
			c := Channel{Name: unescape(name), Logo: attrs["tvg-logo"], Group: attrs["group-title"], tvg: attrs["tvg-id"], url: line}
			if c.Group == "" {
				c.Group = "Каналы"
			}
			c.Archive, _ = strconv.Atoi(attrs["catchup-days"])
			// a stable id: the stream's own name (survives a new token in the address)
			if m := streamID.FindStringSubmatch(line); m != nil {
				c.ID = m[1]
			} else {
				h := sha1.Sum([]byte(line))
				c.ID = hex.EncodeToString(h[:6])
			}
			if n := seenID[c.ID]; n > 0 {
				c.ID = fmt.Sprintf("%s-%d", c.ID, n)
			}
			seenID[c.ID]++
			if !seenGroup[c.Group] {
				seenGroup[c.Group] = true
				groups = append(groups, c.Group)
			}
			chs = append(chs, c)
		}
	}
	return chs, groups, epg, sc.Err()
}

// fetchPlaylist downloads and parses a playlist; channel ids get the playlist's id in front
func (m *Module) fetchPlaylist(ctx context.Context, p Playlist, lan bool) ([]Channel, []string, string, error) {
	resp, err := m.get(ctx, p.URL, lan)
	if err != nil {
		return nil, nil, "", err
	}
	defer resp.Body.Close()
	chs, groups, epg, err := parseM3U(io.LimitReader(resp.Body, maxPlaylist))
	if err != nil {
		return nil, nil, "", errors.New(redact(err.Error()))
	}
	if len(chs) == 0 {
		return nil, nil, "", errNoChannels
	}
	for i := range chs {
		chs[i].ID = p.ID + "." + chs[i].ID
	}
	return chs, groups, epg, nil
}

// fetchGuide reads an XMLTV guide as a stream and keeps the programmes of the given channels from 6 hours ago to a
// day and a half ahead (a whole guide is hundreds of MB: nothing else is held).
func (m *Module) fetchGuide(ctx context.Context, src string, chs []Channel, lan bool) (map[string][]Prog, error) {
	want := map[string]bool{}
	for _, c := range chs {
		if c.tvg != "" {
			want[c.tvg] = true
		}
	}
	if len(want) == 0 {
		return nil, nil
	}
	resp, err := m.get(ctx, src, lan)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	br := bufio.NewReaderSize(resp.Body, 1<<16)
	var body io.Reader = br
	// gzipped or not by its first bytes: neither the name nor the content type is to be trusted
	if b, _ := br.Peek(2); len(b) == 2 && b[0] == 0x1f && b[1] == 0x8b {
		gz, err := gzip.NewReader(br)
		if err != nil {
			return nil, err
		}
		defer gz.Close()
		body = gz
	}
	from, to := time.Now().Add(-6*time.Hour).Unix(), time.Now().Add(36*time.Hour).Unix()
	return parseXMLTV(io.LimitReader(body, guideMax), want, from, to)
}

// A guide comes from a user's playlist: what it may cost is capped — the bytes read (after gzip), the programmes
// kept per channel and in all, a title's and a description's length, a text or a tag's length as the XML decoder
// holds it (one text node of a gigabyte would be one token)
const (
	guideMax    = 1 << 30 // bytes of XML, unpacked
	progPerChan = 600     // a programme every 4 minutes for the 42 hours kept
	progAll     = 60000
	titleMax    = 300  // bytes
	descMax     = 1200 // bytes
	textRunMax  = 64 << 10
	tagMax      = 64 << 10
)

var errTagTooLong = errors.New("guide: a tag too long")

// boundedXML cuts every text run between tags to textRunMax bytes (the cut on a character's boundary, never inside
// an entity: the XML stays well-formed) and refuses a tag longer than tagMax
type boundedXML struct {
	r        *bufio.Reader
	inTag    bool
	run      int  // bytes of the current text run or tag
	entity   int  // bytes since an "&" (0: not in an entity)
	dropping bool // the rest of this text run is skipped
}

func (b *boundedXML) Read(p []byte) (int, error) {
	n := 0
	for n < len(p) {
		c, err := b.r.ReadByte()
		if err != nil {
			return n, err
		}
		switch {
		case c == '<':
			b.inTag, b.run, b.entity, b.dropping = true, 0, 0, false
		case b.inTag:
			if c == '>' {
				b.inTag, b.run = false, 0
			} else if b.run++; b.run > tagMax {
				return n, errTagTooLong
			}
		case b.dropping:
			continue
		default:
			b.run++
			switch {
			case c == '&':
				b.entity = 1
			case b.entity > 0 && (c == ';' || b.entity > 12):
				b.entity = 0
			case b.entity > 0:
				b.entity++
			}
			if b.run > textRunMax && b.entity == 0 && c < 0x80 && c != ';' {
				b.dropping = true
				continue
			}
		}
		p[n] = c
		n++
	}
	return n, nil
}

// cut: s at most max bytes, on a character's boundary
func cut(s string, max int) string {
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for len(s) > 0 && !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

func parseXMLTV(r io.Reader, want map[string]bool, from, to int64) (map[string][]Prog, error) {
	dec := xml.NewDecoder(&boundedXML{r: bufio.NewReaderSize(r, 1<<16)})
	dec.Strict = false
	out := map[string][]Prog{}
	all := 0
	for all < progAll {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return out, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "programme" {
			continue
		}
		var ch, start, stop string
		for _, a := range se.Attr {
			switch a.Name.Local {
			case "channel":
				ch = a.Value
			case "start":
				start = a.Value
			case "stop":
				stop = a.Value
			}
		}
		if !want[ch] {
			dec.Skip()
			continue
		}
		p := Prog{Start: xmltvTime(start), Stop: xmltvTime(stop)}
		if p.Stop < from || p.Start > to || len(out[ch]) >= progPerChan {
			dec.Skip()
			continue
		}
		title, desc, err := progText(dec)
		if err != nil {
			return out, err
		}
		p.Title, p.Desc = cut(unescape(title), titleMax), cut(unescape(desc), descMax)
		out[ch] = append(out[ch], p)
		all++
	}
	for k := range out {
		sort.Slice(out[k], func(i, j int) bool { return out[k][i].Start < out[k][j].Start })
	}
	return out, nil
}

// progText: a programme's first title and description, read up to its end (each kept to its cap as it comes)
func progText(dec *xml.Decoder) (title, desc string, err error) {
	var t, d strings.Builder
	field := "" // the element being read: "title", "desc" or another
	seenT, seenD := false, false
	for depth := 1; depth > 0; {
		tok, err := dec.Token()
		if err != nil {
			return "", "", err
		}
		switch x := tok.(type) {
		case xml.StartElement:
			depth++
			if depth == 2 {
				field = x.Name.Local
			}
		case xml.EndElement:
			depth--
			if depth == 1 {
				switch field {
				case "title":
					seenT = true
				case "desc":
					seenD = true
				}
				field = ""
			}
		case xml.CharData:
			switch {
			case depth == 2 && field == "title" && !seenT && t.Len() < titleMax*2:
				t.Write(x)
			case depth == 2 && field == "desc" && !seenD && d.Len() < descMax*2:
				d.Write(x)
			}
		}
	}
	return t.String(), d.String(), nil
}

// unescape: providers often escape twice ("&amp;quot;" in the XML is "&quot;" after parsing): once more, trimmed
func unescape(s string) string { return strings.TrimSpace(html.UnescapeString(s)) }

// xmltvTime: "20261119190000 +0000" as unix seconds
func xmltvTime(s string) int64 {
	if t, err := time.Parse("20060102150405 -0700", strings.TrimSpace(s)); err == nil {
		return t.Unix()
	}
	if t, err := time.Parse("20060102150405", strings.TrimSpace(s)); err == nil {
		return t.Unix()
	}
	return 0
}
