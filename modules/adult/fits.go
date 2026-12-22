package adult

import (
	"regexp"
	"slices"
	"strings"
)

// Which releases are the item's. PornoLab's own search drops the common words of a title and then finds everything
// with what is left («One Big Gift For Two» — any release with the performer's surname), so each one found is checked
// by its title.

var (
	fitWord  = regexp.MustCompile(`[\p{L}\p{N}]+`)
	fitCode  = regexp.MustCompile(`(?i)^([a-z]{2,8})-0*(\d{1,6})([a-z]{0,2})$`)
	fitClean = strings.NewReplacer("ё", "е", "'", "", "’", "", "‘", "", "`", "")
	// fitDrop: words written or not as one likes («Vol. 2» — «2», «&» — «and»)
	fitDrop = map[string]bool{"vol": true, "volume": true, "part": true, "the": true, "a": true, "an": true, "and": true}

	// fitGenres: the genres' list («[2018 г., Anal, Big Tits, 1080p]»): its words are no title's
	fitGenres = regexp.MustCompile(`\[[^\[\]]*(?:,[^\[\]]*){3,}\]`)
)

// fitText: lower case, no apostrophes («Amy’s» — «Amys»)
func fitText(s string) string { return fitClean.Replace(strings.ToLower(s)) }

func fitWords(s string) []string {
	all := fitWord.FindAllString(fitText(s), -1)
	for i, w := range all {
		if number(w) && len(w) > 1 {
			all[i] = strings.TrimLeft(w[:len(w)-1], "0") + w[len(w)-1:] // «03» — «3»
		}
	}
	kept := slices.DeleteFunc(slices.Clone(all), func(w string) bool { return fitDrop[w] })
	if len(kept) == 0 {
		return all
	}
	return kept
}

// Fitter checks releases against one item: its title (or a JAV code), and who is in it — performers, the studio.
type Fitter struct {
	code   *regexp.Regexp // a JAV title: its code, nothing else counts
	title  []string
	phrase string         // the title's words in a row, a space around each
	next   *regexp.Regexp // the title and a number after it: another part («Stacked» — «Stacked 2»)
	who    [][]string
	glued  []string // the same names in one word, as a site's address has them («SisLovesMe.com»)
}

// NewFitter: title as on the item's card; who may be empty
func NewFitter(title string, who []string) *Fitter {
	f := &Fitter{}
	title = strings.TrimSpace(title)
	if m := fitCode.FindStringSubmatch(title); m != nil {
		f.code = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])` + m[1] + `[-_ ]?0*` + m[2] + m[3] + `(?:[^a-z0-9]|$)`)
		return f
	}
	f.title = fitWords(title)
	f.phrase = " " + strings.Join(f.title, " ") + " "
	if raw := fitWord.FindAllString(fitText(title), -1); len(raw) > 0 && !number(raw[len(raw)-1]) {
		f.next = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])` + strings.Join(raw, `[^\p{L}\p{N}]+`) + `\s+(?:#|vol\.?\s*|volume\s+|part\s+)?\d{1,2}\s*(?:[/(\[]|$)`)
	}
	for _, n := range who {
		if w := fitWords(n); len(w) > 0 {
			f.who = append(f.who, w)
			if g := strings.Join(w, ""); len(g) >= 6 {
				f.glued = append(f.glued, g)
			}
		}
	}
	return f
}

func set(words []string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

func number(w string) bool { return strings.Trim(w, "0123456789") == "" }

// Fits: the release is the item's; exact — all of the title is there, and somebody of the item too
func (f *Fitter) Fits(release string) (ok, exact bool) {
	if f.code != nil {
		ok = f.code.MatchString(release)
		return ok, ok
	}
	if len(f.title) == 0 {
		return false, false
	}
	text := fitText(release)
	if f.next != nil && f.next.MatchString(text) {
		return false, false
	}
	words := fitWords(release)
	has := set(words)
	named := fitWords(fitGenres.ReplaceAllString(release, " "))
	inName := set(named)
	n := 0
	for _, w := range f.title {
		if inName[w] {
			n++
		} else if number(w) {
			return false, false // another part of a series
		}
	}
	if n*4 < len(f.title)*3 {
		return false, false
	}
	who := slices.ContainsFunc(f.who, func(name []string) bool {
		return !slices.ContainsFunc(name, func(w string) bool { return !has[w] })
	})
	if !who {
		tight := strings.Join(words, "")
		who = slices.ContainsFunc(f.glued, func(g string) bool { return strings.Contains(tight, g) })
	}
	if who {
		return true, n == len(f.title)
	}
	// nobody known in it (a performer goes by another name there): the title itself, in a row, when it is long enough
	// to be nobody else's, or the release's own name
	row := " " + strings.Join(named, " ") + " "
	if len(f.title) >= 3 && strings.Contains(row, f.phrase) {
		return true, false
	}
	head, _, _ := strings.Cut(strings.NewReplacer("(", "/", "[", "/").Replace(text), "/")
	return slices.Equal(fitWords(head), f.title), false
}
