package config_test

import (
	"path/filepath"
	"testing"

	"holytranscode/internal/config"
	"holytranscode/internal/store"
)

func TestTranscodePersistsAndKeepsDefaultsForNewFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(st)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Transcode().Video.QP != 22 {
		t.Fatal("fresh install should have default settings")
	}
	c := cfg.Transcode()
	c.Video.QP = 25
	if err := cfg.SetTranscode(c); err != nil {
		t.Fatal(err)
	}
	st.Close()

	// reopen: the saved value survives a restart
	st2, _ := store.Open(path)
	defer st2.Close()
	cfg2, _ := config.Load(st2)
	if cfg2.Transcode().Video.QP != 25 {
		t.Fatal("setting was not persisted")
	}

	// an older save missing newer fields falls back to the defaults for those fields
	if err := st2.SetJSON("transcode", map[string]any{"video": map[string]any{"qp": 30}}); err != nil {
		t.Fatal(err)
	}
	cfg3, _ := config.Load(st2)
	got := cfg3.Transcode()
	if got.Video.QP != 30 || got.Video.Preset != "p5" || got.Stereo.BitrateK != 192 {
		t.Fatalf("partial save did not merge with defaults: %+v", got)
	}
}

func TestDefaultsAreValid(t *testing.T) {
	d := config.DefaultTranscode()
	if err := d.Validate(); err != nil {
		t.Fatalf("defaults must validate: %v", err)
	}
}

func TestReturnedSettingsAreACopy(t *testing.T) {
	st, _ := store.Open(filepath.Join(t.TempDir(), "t.db"))
	defer st.Close()
	cfg, _ := config.Load(st)
	a := cfg.Transcode()
	a.Files.Extensions[0] = "hacked"
	if cfg.Transcode().Files.Extensions[0] == "hacked" {
		t.Fatal("mutating a returned copy changed the service's settings")
	}
}
