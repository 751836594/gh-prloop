package prloop

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
)

func TestInitNonInteractiveAndForce(t *testing.T) {
	dir := t.TempDir()
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// 1. Non-interactive --yes --lang zh creates starter config.json.
	if code := h.app.run(context.Background(), []string{"init", "--yes", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("init --yes code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), filepath.Join(dir, "config.json")) {
		t.Fatalf("expected config path in output:\n%s", h.stdout.String())
	}
	cfg, err := config.LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Lang != "zh" || cfg.CacheTTLDuration != 60*time.Second || cfg.MaxDiffLines == nil || *cfg.MaxDiffLines != 400 {
		t.Fatalf("unexpected generated config: %+v", cfg)
	}

	// 2. Running again without --force preserves existing config.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"init", "--yes", "--lang", "en", "--no-color"}); code != 0 {
		t.Fatalf("second init code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "--force") {
		t.Fatalf("expected --force hint on existing config:\n%s", h.stdout.String())
	}
	cfg, _ = config.LoadConfig(dir)
	if cfg.Lang != "zh" {
		t.Fatalf("existing config should remain zh, got %q", cfg.Lang)
	}

	// 3. Running with --force overwrites language to en.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"init", "--yes", "--force", "--lang", "en", "--no-color"}); code != 0 {
		t.Fatalf("init --force code=%d err=%q", code, h.stderr.String())
	}
	cfg, _ = config.LoadConfig(dir)
	if cfg.Lang != "en" {
		t.Fatalf("expected overwritten lang=en, got %q", cfg.Lang)
	}
}

func TestInitInteractiveWizard(t *testing.T) {
	dir := t.TempDir()
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.stdinIsTTY = func() bool { return true }
	h.app.stdin = strings.NewReader("zh\n30s\ny\n250\nmy-bot, ci-helper\norg/noisy, spam/*\n")

	if code := h.app.run(context.Background(), []string{"init", "--no-color"}); code != 0 {
		t.Fatalf("interactive init code=%d err=%q", code, h.stderr.String())
	}
	cfg, err := config.LoadConfig(dir)
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	if cfg.Lang != "zh" || cfg.CacheTTLDuration != 30*time.Second || !cfg.ExcludeDrafts {
		t.Fatalf("unexpected interactive config: %+v", cfg)
	}
	if cfg.MaxDiffLines == nil || *cfg.MaxDiffLines != 250 {
		t.Fatalf("unexpected maxDiffLines: %+v", cfg.MaxDiffLines)
	}
	if len(cfg.IgnoreBots) != 2 || len(cfg.IgnoreRepos) != 2 {
		t.Fatalf("unexpected ignore lists: bots=%v repos=%v", cfg.IgnoreBots, cfg.IgnoreRepos)
	}

	// Interactive overwrite decline leaves config untouched.
	h.stdout.Reset()
	h.app.stdin = strings.NewReader("n\n")
	if code := h.app.run(context.Background(), []string{"init", "--lang", "en", "--no-color"}); code != 0 {
		t.Fatalf("cancel overwrite code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Cancelled") {
		t.Fatalf("expected cancellation message:\n%s", h.stdout.String())
	}

	// Unexpected positional arg exits with code 2.
	if code := h.app.run(context.Background(), []string{"init", "extra"}); code != 2 {
		t.Fatalf("unexpected arg code=%d, want 2", code)
	}
}

func TestInitKeepsPlatformSettings(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{DefaultPlatform: "auto", GitLabHost: "gitlab.example.test", GitLabRemoteHosts: []string{"mirror.example.test"}}
	if err := config.SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	for _, interactive := range []bool{false, true} {
		h.app.stdinIsTTY = func() bool { return interactive }
		h.app.stdin = strings.NewReader(strings.Repeat("\n", 6))
		if code := h.app.run(context.Background(), []string{"init", "--force"}); code != 0 {
			t.Fatalf("init exit %d: %s", code, h.stderr)
		}
		got, err := config.LoadConfig(dir)
		if err != nil || got.DefaultPlatform != cfg.DefaultPlatform || got.GitLabHost != cfg.GitLabHost || strings.Join(got.GitLabRemoteHosts, ",") != "mirror.example.test" {
			t.Fatalf("lost platform settings: %+v, err=%v", got, err)
		}
	}
}
