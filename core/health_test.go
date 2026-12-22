package core

import (
	"net/http/httptest"
	"strings"
	"testing"
)

// The version is anyone's (the apps look for it); which modules there are — an admin's only.
func TestHealthModules(t *testing.T) {
	a := &App{modules: []moduleState{{Status: "ok"}}}
	for _, c := range []struct {
		who  *Viewer
		mods bool
	}{{nil, false}, {&Viewer{Name: "guest", Guest: true}, false}, {&Viewer{Name: "anna"}, false}, {&Viewer{Name: "boss", Admin: true}, true}} {
		r := httptest.NewRequest("GET", "/api/health", nil)
		if c.who != nil {
			r = r.WithContext(WithViewer(r.Context(), *c.who))
		}
		w := httptest.NewRecorder()
		a.handleHealth(w, r)
		b := w.Body.String()
		if w.Code != 200 || !strings.Contains(b, `"version"`) || strings.Contains(b, `"modules"`) != c.mods {
			t.Errorf("%+v: %d %s", c.who, w.Code, b)
		}
	}
}
