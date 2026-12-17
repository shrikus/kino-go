package api

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

// the master's key never follows a redirect to another host or scheme
func TestKeyStaysHome(t *testing.T) {
	var got string
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { got = r.Header.Get("X-API-Key") }))
	defer other.Close()
	master := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/same" {
			http.Redirect(w, r, "/ok", http.StatusFound)
			return
		}
		if r.URL.Path == "/ok" {
			w.WriteHeader(204)
			return
		}
		http.Redirect(w, r, other.URL+"/steal", http.StatusFound)
	}))
	defer master.Close()
	req, _ := http.NewRequest("GET", master.URL+"/away", nil)
	req.Header.Set("X-API-Key", "secret")
	if resp, err := hc.Do(req); err == nil {
		resp.Body.Close()
		t.Fatal("followed a redirect to another host")
	}
	if got != "" {
		t.Fatalf("the key reached another host: %q", got)
	}
	req, _ = http.NewRequest("GET", master.URL+"/same", nil)
	resp, err := hc.Do(req)
	if err != nil || resp.StatusCode != 204 {
		t.Fatalf("same host: %v", err)
	}
	resp.Body.Close()
}
