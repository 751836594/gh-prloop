package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	t.Run("returns zero config when missing, empty, or blank dir", func(t *testing.T) {
		dir := t.TempDir()
		if cfg, err := LoadConfig(dir); err != nil || len(cfg.IgnoreBots) != 0 || cfg.ExcludeDrafts || cfg.MaxDiffLines != nil {
			t.Fatalf("missing config = (%+v, %v)", cfg, err)
		}
		if cfg, err := LoadConfig(""); err != nil || cfg.MaxDiffLines != nil {
			t.Fatalf("empty dir config = (%+v, %v)", cfg, err)
		}
		if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(" \n\t "), 0o600); err != nil {
			t.Fatalf("write blank config: %v", err)
		}
		if cfg, err := LoadConfig(dir); err != nil || cfg.MaxDiffLines != nil {
			t.Fatalf("blank config = (%+v, %v)", cfg, err)
		}
	})
}

func TestLoadConfigValuesAndErrors(t *testing.T) {
	t.Run("loads ignoreBots, excludeDrafts, and explicit zero maxDiffLines", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{
			"ignoreBots": ["  custom-bot ", "CUSTOM-BOT", "", "ci-helper"],
			"excludeDrafts": true,
			"maxDiffLines": 0
		}`
		if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(raw), 0o600); err != nil {
			t.Fatalf("write config: %v", err)
		}
		cfg, err := LoadConfig(dir)
		if err != nil {
			t.Fatalf("LoadConfig error: %v", err)
		}
		if len(cfg.IgnoreBots) != 2 || cfg.IgnoreBots[0] != "custom-bot" || cfg.IgnoreBots[1] != "ci-helper" {
			t.Fatalf("unexpected ignoreBots: %v", cfg.IgnoreBots)
		}
		if !cfg.ExcludeDrafts || cfg.MaxDiffLines == nil || *cfg.MaxDiffLines != 0 {
			t.Fatalf("unexpected config values: %+v", cfg)
		}
	})

	t.Run("rejects malformed JSON and negative maxDiffLines", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, configFileName), []byte("{bad"), 0o600); err != nil {
			t.Fatalf("write corrupt config: %v", err)
		}
		if _, err := LoadConfig(dir); err == nil {
			t.Fatal("expected error for malformed JSON")
		}
		if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(`{"maxDiffLines": -5}`), 0o600); err != nil {
			t.Fatalf("write negative maxDiffLines: %v", err)
		}
		if _, err := LoadConfig(dir); err == nil {
			t.Fatal("expected error for negative maxDiffLines")
		}
	})
}
