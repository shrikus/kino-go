package adult

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
)

// a picture is fetched once, laid down in the folder and read from there afterwards; a failed one is not asked again
// at once
func TestPicDir(t *testing.T) {
	d := &picDir{dir: t.TempDir()}
	key := "0123456789abcdef01234567"
	var calls atomic.Int32
	fetch := func(context.Context) ([]byte, error) { calls.Add(1); return []byte("\x89PNG\r\n\x1a\nx"), nil }
	if _, ok := d.read(key); ok {
		t.Fatal("an empty folder has the picture")
	}
	if data, err := d.get(context.Background(), key, fetch); err != nil || len(data) == 0 {
		t.Fatalf("get: %v", err)
	}
	if data, ok := d.read(key); !ok || string(data[:4]) != "\x89PNG" {
		t.Fatal("not laid down")
	}
	bad := "fedcba9876543210fedcba98"
	fail := func(context.Context) ([]byte, error) { calls.Add(1); return nil, errors.New("HTTP 404") }
	d.get(context.Background(), bad, fail)
	if _, err := d.get(context.Background(), bad, fail); err == nil {
		t.Fatal("a failed picture served")
	}
	if n := calls.Load(); n != 2 {
		t.Fatalf("fetched %d times, want 2", n)
	}
}
