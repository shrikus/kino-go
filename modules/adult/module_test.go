package adult

import (
	"encoding/json"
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

func TestCastOf(t *testing.T) {
	for _, c := range []struct{ name, js, id, photo string }{
		{"a site's performer: the parent's page", `{"id":"s","is_parent":false,"parent":{"id":"p","face":"pf"}}`, "p", "pf"},
		{"their own photo first", `{"id":"s","thumbnail":"t","image":"i","is_parent":false,"parent":{"id":"p","face":"pf"}}`, "p", "t"},
		{"a site's performer with no parent: their name", `{"id":"s","name":"Ann Lee","face":"f","is_parent":false,"parent":null}`, "~Ann Lee", "f"},
		{"the whole performer", `{"id":"p","is_parent":true}`, "p", ""},
		{"not said", `{"id":"p"}`, "p", ""},
	} {
		var p tpdbPerson
		if err := json.Unmarshal([]byte(c.js), &p); err != nil {
			t.Fatal(err)
		}
		if id, photo := castOf(p); id != c.id || photo != c.photo {
			t.Errorf("%s: %q, %q", c.name, id, photo)
		}
	}
}

func TestWith(t *testing.T) {
	x := tpdbItem{Performers: []tpdbPerson{{Name: "Goddess Lust"}, {Name: "Ann"}}}
	if !x.with("goddess lust ") || x.with("Lust") || x.with("Goddess") || (tpdbItem{}).with("Ann") {
		t.Error("only a performer of the whole name counts")
	}
}
