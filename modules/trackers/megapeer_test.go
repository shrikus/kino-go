package trackers

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

// a release with comments has their count in a right-aligned cell before the size's
func TestMegapeerSizeAfterComments(t *testing.T) {
	const html = `<table>
<tr class="table_fon"><td>14 Дек 26</td><td><a class="url" href="/torrent/218750/x">Как ограбить банк (2026) WEB-DL 1080p</a></td>
<td align="right" width="1px">1 <img src="/pic/com.gif" alt="C"></td>
<td align="right">14.62 GB</td><td align="center"><font color="#008000">25</font> <font color="#8b0000">18</font></td></tr>
<tr class="table_fon"><td>14 Дек 26</td><td><a class="url" href="/torrent/218751/y">Клэйфейс (2026) WEB-DL 720p</a></td>
<td align="right">743.77 MB</td><td align="center"><font color="#008000">3</font> <font color="#8b0000">1</font></td></tr>
</table>`
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(html))
	if err != nil {
		t.Fatal(err)
	}
	s := testSession(t, megapeer{}, func(*http.Request) []byte { return nil })
	rels := megapeerRows(s, &Page{Doc: doc}, "")
	if len(rels) != 2 {
		t.Fatalf("%d releases", len(rels))
	}
	if got := rels[0].Size; got < 14<<30 || got > 15<<30 {
		t.Errorf("with comments: size %d", got)
	}
	if got := rels[1].Size; got < 743<<20 || got > 744<<20 {
		t.Errorf("without: size %d", got)
	}
}

// nothing found for a title with a letter cp1251 has not: the page shows the rest of it, and it is no failure
func TestSessionShows(t *testing.T) {
	s := testSession(t, megapeer{}, func(*http.Request) []byte { return nil })
	if s.enc == nil {
		t.Fatal("no charset")
	}
	for _, c := range []struct {
		body, text string
		want       bool
	}{
		{"поиск: E?ref Tek", "Eşref Tek", true},
		{"поиск: Матрица 2", "Матрица 2", true},
		{"404 Not Found", "Eşref Tek", false},
		{"404 Not Found", "şş", false},
		{"поиск: ?ahin", "Şahin", true},
		{"404 Not Found", "Şahin", false},
	} {
		if got := s.shows(c.body, c.text); got != c.want {
			t.Errorf("%q on %q: %v", c.text, c.body, got)
		}
	}
}

// a title none of whose letters the site's charset has is not asked of it
func TestSessionKnown(t *testing.T) {
	s := testSession(t, megapeer{}, func(*http.Request) []byte { return nil })
	for text, n := range map[string]int{"ホタルの嫁入り": 0, "ホタル 2026": 1, "Свадьба светлячков": 2, "Şahin": 1, "…": 0} {
		if got := s.known(text); len(got) != n {
			t.Errorf("%q: %q", text, got)
		}
	}
}
