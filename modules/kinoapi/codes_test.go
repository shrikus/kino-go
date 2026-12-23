package kinoapi

import (
	"errors"
	"fmt"
	"testing"

	"kino-go/modules/kinoapi/api"
	"kino-go/modules/trackers"
)

// an older master without the call is told from one that is down
func TestNoCall(t *testing.T) {
	if err := noCall(fmt.Errorf("rpc: %w", api.ErrNotFound)); !errors.Is(err, trackers.ErrNoCall) {
		t.Fatal(err)
	}
	if err := noCall(api.Error{Status: 502}); err == nil || errors.Is(err, trackers.ErrNoCall) {
		t.Fatal(err)
	}
	if noCall(nil) != nil {
		t.Fatal("an answer is no error")
	}
}
