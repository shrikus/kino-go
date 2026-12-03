package core

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestOverlay(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "kino.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &App{db: db, cfg: &Config{DataDir: t.TempDir(), Modules: map[string]json.RawMessage{
		"trackers": json.RawMessage(`{"timeout":"20s","cache":{"fresh":"10m"},"flaresolverr":"k"}`)}}}
	ctx := context.Background()
	st := a.tuneStore()
	st.SetKV(ctx, tuneKV+"trackers.cache.stale", []byte("3h"))
	var got struct {
		Timeout string `json:"timeout"`
		Flare   string `json:"flaresolverr"`
		Cache   struct{ Fresh, Stale string }
	}
	if err := json.Unmarshal(a.overlay(ctx, "trackers", a.cfg.Modules["trackers"]), &got); err != nil {
		t.Fatal(err)
	}
	if got.Timeout != "20s" || got.Flare != "k" || got.Cache.Fresh != "10m" || got.Cache.Stale != "3h" {
		t.Fatalf("overlay: %+v", got)
	}
	if a.configValue("trackers.cache.fresh") != "10m" || a.configValue("trackers.cache.keep") != "" {
		t.Fatal("config values")
	}
	if string(a.overlay(ctx, "watch", nil)) != "" {
		t.Fatal("nothing set: the section as it is")
	}
}
