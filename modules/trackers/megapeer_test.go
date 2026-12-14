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
