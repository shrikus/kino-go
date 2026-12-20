package tmdb

import (
	"regexp"
	"strings"
	"unicode"
)

// A person's Russian biography as TMDB's contributors write many of them now: emoji round the headings
// ("🏆Главные награды🏆: Оскар (1993) [Запах женщины], …", "🎬Главные проекты🎬: …", "⭐Интересный факт⭐: …").
// personBio cleans one for the page: no emoji; a heading the emoji framed made "Заголовок:" on a line of its own (the
// client shows it as a heading); awards a line each with the film in quotes ("Оскар (1993) — «Запах женщины»"),
// projects split by " · "; a paragraph's missing full stop put back.

var (
	bioHeading = regexp.MustCompile(`^([А-ЯЁA-Z][^:.!?\n]{2,40}?)\s*:\s*(.+)$`)
	bioFilm    = regexp.MustCompile(`\s*\[([^\]\n]+)\]`)
	bioSpaces  = regexp.MustCompile(`[ \t]{2,}`)
)

// emoji: a pictograph and what joins or colours one (not №, ©, arrows or other signs a text may carry)
func emoji(r rune) bool {
	switch {
	case r >= 0x1F000 && r <= 0x1FAFF, // pictographs, emoticons, transport, flags' letters, skin tones
		r >= 0x2600 && r <= 0x27BF,                // ☀…➿: misc symbols, dingbats (✓ ✔ ✨ ❤)
		r >= 0x2B00 && r <= 0x2BFF && r != 0x2BC1, // ⬛ ⭐ ⭕
		r == 0x200D, r == 0xFE0F, r == 0xFE0E, r == 0x20E3, // ZWJ, variation selectors, keycap
		r >= 0xE0020 && r <= 0xE007F: // tag characters (flags of regions)
		return true
	}
	return false
}

func noEmoji(s string) string {
	if !strings.ContainsFunc(s, emoji) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if emoji(r) {
			return -1
		}
		return r
	}, s)
}

// splitList: a list's items split at commas outside quotes and brackets
func splitList(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '«', '(', '[', '"', '“':
			if r == '"' && depth > 0 {
				depth--
			} else {
				depth++
			}
		case '»', ')', ']', '”':
			depth = max(0, depth-1)
		case ',', ';':
			if depth == 0 {
				out = append(out, strings.TrimSpace(s[start:i]))
				start = i + 1
			}
		}
	}
	out = append(out, strings.TrimSpace(s[start:]))
	items := out[:0]
	for _, x := range out {
		if x != "" {
			items = append(items, x)
		}
	}
	return items
}

func fullStop(s string) string {
	s = strings.TrimRight(s, " ,;")
	if s == "" {
		return s
	}
	last, _ := lastRune(s)
	if unicode.IsLetter(last) || unicode.IsDigit(last) || last == '»' || last == ')' {
		return s + "."
	}
	return s
}

func lastRune(s string) (rune, int) {
	r := []rune(s)
	if len(r) == 0 {
		return 0, 0
	}
	return r[len(r)-1], len(r)
}

func personBio(bio string) string {
	bio = strings.ReplaceAll(strings.TrimSpace(bio), "\r\n", "\n")
	if bio == "" {
		return ""
	}
	var out []string
	for _, p := range regexp.MustCompile(`\n\s*\n`).Split(bio, -1) {
		// a heading only where the emoji framed it ("🏆Главные награды🏆: …"): a sentence's own colon is no heading
		framed := false
		if i := strings.Index(p, ":"); i > 0 {
			framed = strings.ContainsFunc(p[:i], emoji)
		}
		p = strings.TrimSpace(bioSpaces.ReplaceAllString(noEmoji(p), " "))
		if p == "" {
			continue
		}
		m := bioHeading.FindStringSubmatch(p)
		if !framed || m == nil || strings.Contains(m[2], "\n") {
			out = append(out, fullStop(p))
			continue
		}
		head, text := strings.TrimSpace(m[1]), strings.TrimSpace(m[2])
		low := strings.ToLower(head)
		switch {
		case strings.Contains(low, "наград") || strings.Contains(low, "преми"):
			items := splitList(text)
			for i, x := range items {
				items[i] = bioFilm.ReplaceAllString(x, " — «$1»")
			}
			out = append(out, head+":\n"+strings.Join(items, "\n"))
		case strings.Contains(low, "проект") || strings.Contains(low, "фильм") || strings.Contains(low, "роли"):
			out = append(out, head+":\n"+strings.Join(splitList(bioFilm.ReplaceAllString(text, " — «$1»")), " · "))
		default:
			out = append(out, head+":\n"+fullStop(bioFilm.ReplaceAllString(text, " — «$1»")))
		}
	}
	return strings.Join(out, "\n\n")
}
