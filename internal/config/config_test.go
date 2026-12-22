package config

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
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
	t.Run("loads ignoreBots, excludeDrafts, cacheTTL, lang, and explicit zero maxDiffLines", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{
			"ignoreBots": ["  custom-bot ", "CUSTOM-BOT", "", "ci-helper"],
			"excludeDrafts": true,
			"maxDiffLines": 0,
			"cacheTTL": "90s",
			"lang": "zh-CN"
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
		if !cfg.ExcludeDrafts || cfg.MaxDiffLines == nil || *cfg.MaxDiffLines != 0 || cfg.CacheTTLDuration != 90*time.Second || cfg.Lang != "zh" {
			t.Fatalf("unexpected config values: %+v", cfg)
		}
	})

	t.Run("rejects malformed JSON, negative maxDiffLines, invalid cacheTTL, and invalid lang", func(t *testing.T) {
		dir := t.TempDir()
		for _, raw := range []string{`{bad`, `{"maxDiffLines": -5}`, `{"cacheTTL": "not-a-duration"}`, `{"cacheTTL": "-10s"}`, `{"lang": "xx"}`} {
			if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(raw), 0o600); err != nil {
				t.Fatalf("write config %q: %v", raw, err)
			}
			if _, err := LoadConfig(dir); err == nil {
				t.Errorf("expected error for config %s", raw)
			}
		}
	})
}

func TestSaveConfig(t *testing.T) {
	dir := t.TempDir()
	maxDiff := 250
	in := Config{
		Lang:              "zh-CN",
		CacheTTL:          "45s",
		ExcludeDrafts:     true,
		MaxDiffLines:      &maxDiff,
		IgnoreBots:        []string{" my-bot ", "MY-BOT", "ci-bot"},
		IgnoreRepos:       []string{" org/noisy ", "other/*"},
		DefaultPlatform:   " auto ",
		GitLabHost:        " gitlab.example.test:8443 ",
		GitLabRemoteHosts: []string{" mirror.example.test ", "MIRROR.EXAMPLE.TEST", "", " backup.example.test "},
	}
	if err := SaveConfig(dir, in); err != nil {
		t.Fatalf("SaveConfig error: %v", err)
	}
	got, err := LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig after SaveConfig: %v", err)
	}
	if got.Lang != "zh" || got.CacheTTL != "45s" || got.CacheTTLDuration != 45*time.Second || !got.ExcludeDrafts {
		t.Fatalf("unexpected loaded config: %+v", got)
	}
	if got.MaxDiffLines == nil || *got.MaxDiffLines != 250 {
		t.Fatalf("unexpected maxDiffLines: %+v", got.MaxDiffLines)
	}
	if len(got.IgnoreBots) != 2 || len(got.IgnoreRepos) != 2 {
		t.Fatalf("unexpected lists: bots=%v repos=%v", got.IgnoreBots, got.IgnoreRepos)
	}
	if got.DefaultPlatform != "auto" || got.GitLabHost != "gitlab.example.test:8443" ||
		!slices.Equal(got.GitLabRemoteHosts, []string{"mirror.example.test", "backup.example.test"}) {
		t.Fatalf("unexpected platform settings: %+v", got)
	}

	if err := SaveConfig("", Config{}); err == nil {
		t.Fatal("expected error for empty dir")
	}
	if err := SaveConfig(dir, Config{Lang: "xx"}); err == nil {
		t.Fatal("expected error for invalid lang")
	}
	if err := SaveConfig(dir, Config{CacheTTL: "-5s"}); err == nil {
		t.Fatal("expected error for negative cacheTTL")
	}
}

func TestOptionalPlatformConfig(t *testing.T) {
	t.Run("omits unset platform settings", func(t *testing.T) {
		dir := t.TempDir()
		cfg := Config{Lang: "en", DefaultPlatform: " ", GitLabHost: " ", GitLabRemoteHosts: []string{" "}}
		if err := SaveConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, configFileName))
		if err != nil {
			t.Fatal(err)
		}
		const want = "{\n  \"lang\": \"en\"\n}\n"
		if string(got) != want {
			t.Fatalf("saved config = %q, want %q", got, want)
		}
	})

	t.Run("leaves platform and host validation to callers", func(t *testing.T) {
		dir := t.TempDir()
		raw := `{"lang":"zh","defaultPlatform":"unknown","gitlabHost":"https://gitlab.example.test"}`
		if err := os.WriteFile(filepath.Join(dir, configFileName), []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := LoadConfig(dir)
		if err != nil || got.Lang != "zh" || got.DefaultPlatform != "unknown" || got.GitLabHost != "https://gitlab.example.test" {
			t.Fatalf("LoadConfig = (%+v, %v)", got, err)
		}
	})
}
