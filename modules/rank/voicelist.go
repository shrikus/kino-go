package rank

// The names of dubbing studios, voice-over authors and channels to look for in titles: voices.txt,
// built into the binary (about 1900 names, one per line). Matched as whole words, case-insensitive, the longest
// first ("HDRezka Studio" before "HDRezka"); the title's own structure gives names too (tracks.go).

import (
	_ "embed"
	"html"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

//go:embed voices.txt
var voicesTxt string

func init() {
	var names []string
	for _, l := range strings.Split(voicesTxt, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			names = append(names, l)
		}
	}
	SetKnownVoices(names)
}

var (
	voicesMu sync.RWMutex
	voiceSet []knownName // longest first: "HDRezka Studio" wins over "HDRezka"
)

type knownName struct {
	name  string
	lower string
}

// SetKnownVoices replaces the list of names looked for in titles
func SetKnownVoices(names []string) {
	seen := map[string]bool{}
	var list []knownName
	for _, n := range names {
		n = strings.TrimSpace(html.UnescapeString(n))
		l := strings.ToLower(n)
		if utf8.RuneCountInString(n) < 3 || seen[l] || notAName.MatchString(n) {
			continue // a two-letter name would match half the titles
		}
		seen[l] = true
		list = append(list, knownName{n, l})
	}
	sort.Slice(list, func(i, j int) bool { return len(list[i].lower) > len(list[j].lower) })
	voicesMu.Lock()
	voiceSet = list
	voicesMu.Unlock()
}

// knownIn: the listed names the title holds as whole words, longest first
func knownIn(t string) []string {
	voicesMu.RLock()
	list := voiceSet
	voicesMu.RUnlock()
	if len(list) == 0 {
		return nil
	}
	low := strings.ToLower(t)
	var out []string
	for _, k := range list {
		i := strings.Index(low, k.lower)
		for i >= 0 {
			if wordEdge(low, i, i+len(k.lower)) {
				out = append(out, k.name)
				break
			}
			j := strings.Index(low[i+1:], k.lower)
			if j < 0 {
				break
			}
			i += 1 + j
		}
	}
	return out
}

// wordEdge: low[a:b] is not part of a longer word
func wordEdge(low string, a, b int) bool {
	if a > 0 {
		r, _ := utf8.DecodeLastRuneInString(low[:a])
		if isWordRune(r) {
			return false
		}
	}
	if b < len(low) {
		r, _ := utf8.DecodeRuneInString(low[b:])
		if isWordRune(r) {
			return false
		}
	}
	return true
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }
