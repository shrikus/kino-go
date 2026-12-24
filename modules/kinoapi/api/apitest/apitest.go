// Package apitest: a master for the other modules' tests.
package apitest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
)

// Batch: h as a master that takes its GETs together too (/api/v1/kinogo/batch): each path is asked of h
func Batch(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/kinogo/batch" {
			h(w, r)
			return
		}
		var ask struct {
			Paths []string `json:"paths"`
		}
		if err := json.NewDecoder(r.Body).Decode(&ask); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		for i, path := range ask.Paths {
			one := httptest.NewRequest(http.MethodGet, path, nil)
			one.Header = r.Header.Clone()
			rec := httptest.NewRecorder()
			h(rec, one)
			body := rec.Body.Bytes()
			if !json.Valid(body) { // a page, or nothing: a string
				body, _ = json.Marshal(string(body))
			}
			fmt.Fprintf(w, `{"i":%d,"status":%d,"body":%s}`+"\n", i, rec.Code, body)
		}
	})
}
