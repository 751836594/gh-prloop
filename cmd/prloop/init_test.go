package prloop

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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
	if cfg.DefaultPlatform != "" || cfg.GitLabHost != "" || len(cfg.GitLabRemoteHosts) != 0 {
		t.Fatalf("unrequested platform settings in generated config: %+v", cfg)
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

func TestInitPlatformNonInteractive(t *testing.T) {
	for _, platform := range []string{"github", "gitlab", "auto"} {
		t.Run(platform, func(t *testing.T) {
			t.Setenv("PATH", t.TempDir())
			t.Setenv("GITLAB_TOKEN", "synthetic-init-token")
			dir := t.TempDir()
			h := newTestHarness(nil, nil)
			h.app.configDir = func() (string, error) { return dir, nil }
			h.app.stdinIsTTY = func() bool { t.Fatal("--yes should skip prompts"); return false }
			h.app.gitlabDoctor = func(context.Context, string) (gitlabDoctorReader, error) {
				t.Fatal("init should not construct a GitLab client")
				return nil, nil
			}
			args := []string{"init", "--yes", "--lang", "en", "--platform", platform}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("init exit %d: %s", code, h.stderr)
			}
			cfg, err := config.LoadConfig(dir)
			if err != nil || cfg.DefaultPlatform != platform || cfg.GitLabHost != "" || len(cfg.GitLabRemoteHosts) != 0 {
				t.Fatalf("init saved %+v, error %v", cfg, err)
			}
			data, err := os.ReadFile(filepath.Join(dir, "config.json"))
			if err != nil || strings.Contains(string(data), "synthetic-init-token") || strings.Contains(string(data), "gitlabHost") {
				t.Fatalf("unexpected config content or read error: %v", err)
			}
		})
	}
}

func TestInitInteractiveGitLabConfig(t *testing.T) {
	dir := t.TempDir()
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.stdinIsTTY = func() bool { return true }
	h.app.stdin = strings.NewReader(strings.Repeat("\n", 6) + "GitLab\nhttps://GitLab.Example.Test:08443/\n" +
		" https://Mirror.Example.Test:9443/, mirror.example.test:09443, https://[2001:DB8::1]:8443/\n")

	if code := h.app.run(context.Background(), []string{"init", "--lang", "en", "--no-color"}); code != 0 {
		t.Fatalf("init exit %d: %s", code, h.stderr)
	}
	cfg, err := config.LoadConfig(dir)
	wantAliases := []string{"mirror.example.test:9443", "[2001:db8::1]:8443"}
	if err != nil || cfg.DefaultPlatform != "gitlab" || cfg.GitLabHost != "gitlab.example.test:8443" || !slices.Equal(cfg.GitLabRemoteHosts, wantAliases) {
		t.Fatalf("init saved %+v, error %v", cfg, err)
	}
	for _, label := range []string{"Default platform", "GitLab instance", "GitLab remote host aliases"} {
		if !strings.Contains(h.stdout.String(), label) {
			t.Errorf("missing prompt %q", label)
		}
	}
}

func TestInitRejectsInvalidGitLabAddressWithoutDisclosingIt(t *testing.T) {
	const secret = "synthetic-secret"
	for _, tc := range []struct {
		name, host, aliases string
	}{
		{name: "userinfo", host: "https://user:" + secret + "@gitlab.example.test/"},
		{name: "query", host: "https://gitlab.example.test/?private_token=" + secret},
		{name: "path", host: "https://gitlab.example.test/" + secret},
		{name: "insecure URL", host: "http://gitlab.example.test/"},
		{name: "invalid port", host: "gitlab.example.test:65536"},
		{name: "invalid alias", host: "gitlab.example.test:8443", aliases: "mirror.example.test, https://mirror.example.test/#" + secret},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h := newTestHarness(nil, nil)
			h.app.configDir = func() (string, error) { return dir, nil }
			h.app.stdinIsTTY = func() bool { return true }
			h.app.stdin = strings.NewReader(strings.Repeat("\n", 6) + tc.host + "\n" + tc.aliases + "\n")
			if code := h.app.run(context.Background(), []string{"init", "--platform", "auto", "--lang", "en"}); code != 2 {
				t.Fatalf("init exit %d, want 2", code)
			}
			if strings.Contains(h.stdout.String()+h.stderr.String(), secret) {
				t.Fatal("init disclosed address input")
			}
			if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
				t.Fatalf("init wrote config for invalid address, stat error = %v", err)
			}
		})
	}
}

func TestInitInvalidPlatformDoesNotWriteConfig(t *testing.T) {
	dir := t.TempDir()
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	for _, value := range []string{"", "unsupported"} {
		if got := h.app.run(context.Background(), []string{"init", "--yes", "--platform=" + value}); got != 2 {
			t.Fatalf("init exit %d for platform %q, want 2", got, value)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("init wrote config for invalid platform, stat error = %v", err)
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
