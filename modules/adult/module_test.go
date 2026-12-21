package adult

import (
	"reflect"
	"testing"
)

func TestSearches(t *testing.T) {
	jav := tpdbItem{Title: "JUR-959 - Madonna's Exclusive Model", ExternalID: "jur-959"}
	if got, code := searches("jav", jav); !reflect.DeepEqual(got, []string{"JUR-959"}) || code != "JUR-959" {
		t.Fatalf("jav: %v %q", got, code)
	}
	noID := tpdbItem{Title: "Sace-052Ai: Pacifier-Using Student"}
	if got, _ := searches("jav", noID); !reflect.DeepEqual(got, []string{"SACE-052AI"}) {
		t.Fatalf("jav by title: %v", got)
	}
	scene := tpdbItem{Title: "Hard Day's Work", Performers: []tpdbPerson{{Name: "Aruba Jasmine"}}}
	if got, _ := searches("scenes", scene); !reflect.DeepEqual(got, []string{"Hard Day's Work", "Aruba Jasmine Hard Day's Work"}) {
		t.Fatalf("scene: %v", got)
	}
}
