package trackers

import (
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
)

// TorrentPier's sortable cells: rutracker's data-ts_text, the newer data-sort-value (tapochek), the hidden <u>
func TestTsInt(t *testing.T) {
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(`<table><tr>
<td id="a" data-ts_text="123">1 KB</td>
<td id="b" class="row4 small nowrap" data-sort-value="58641179076"><a class="small tr-dl">54.61 GB</a></td>
<td id="c"><u>777</u> 777 B</td>
<td id="d">—</td>
</tr></table>`))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]int64{"a": 123, "b": 58641179076, "c": 777, "d": 0} {
		if got := tsInt(doc.Find("#" + id)); got != want {
			t.Errorf("%s: %d, want %d", id, got, want)
		}
	}
}
