package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
)

func TestDoctorHealthyAndJSON(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"lang":"zh","cacheTTL":"60s","ignoreRepos":["org/noisy"]}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	st := config.State{}
	st.SetAckWithMetaEntry("org/app#1", now, config.AckMeta{
		Note:            "flake",
		CIHeadSHA:       "deadbeef",
		CIFailingChecks: []string{"test"},
	})
	if err := config.SaveState(dir, st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	svc := &fakeService{
		viewer: "octocat",
		health: github.APIHealth{
			Viewer:  "octocat",
			GraphQL: github.RateLimitBucket{Limit: 5000, Remaining: 4820, ResetAt: now.Add(42 * time.Minute)},
			REST:    &github.RateLimitBucket{Limit: 5000, Remaining: 4990, ResetAt: now.Add(55 * time.Minute)},
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// ZH text output.
	if code := h.app.run(context.Background(), []string{"doctor", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("doctor zh code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{"gh-prloop doctor", "@octocat", "Token 来源: GH_TOKEN", "GraphQL 配额: 剩余 4,820 / 5,000", "REST 配额: 剩余 4,990 / 5,000", "生效静默 1 项（含 1 项 CI 静默）"} {
		if !strings.Contains(out, want) {
			t.Fatalf("doctor zh missing %q:\n%s", want, out)
		}
	}

	// JSON output never leaks tokens and marks healthy=true.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"doctor", "--json"}); code != 0 {
		t.Fatalf("doctor json code=%d", code)
	}
	var rep doctorReport
	if err := json.Unmarshal(h.stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal doctor JSON: %v\n%s", err, h.stdout.String())
	}
	if !rep.Healthy || rep.Viewer != "octocat" || rep.AuthSource != "GH_TOKEN" || rep.APIHealth == nil || rep.APIHealth.REST == nil {
		t.Fatalf("unexpected doctor report: %+v", rep)
	}
}

func TestDoctorFailuresAndWarnings(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{invalid`), 0o600); err != nil {
		t.Fatalf("write broken config: %v", err)
	}
	st := config.State{}
	st.SetAckWithMeta("org/app#9", now.Add(-2*time.Hour), "old", now.Add(-time.Hour))
	if err := config.SaveState(dir, st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	// Low rate-limit triggers warn, broken config triggers error -> exit code 1.
	svc := &fakeService{
		viewer: "me",
		health: github.APIHealth{
			Viewer:  "me",
			GraphQL: github.RateLimitBucket{Limit: 5000, Remaining: 100, ResetAt: now.Add(10 * time.Minute)},
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }
	if code := h.app.run(context.Background(), []string{"doctor", "--no-color"}); code != 1 {
		t.Fatalf("expected exit 1 on broken config, got %d", code)
	}
	if !strings.Contains(h.stdout.String(), "Configuration error") || !strings.Contains(h.stdout.String(), "1 expired") {
		t.Fatalf("unexpected unhealthy doctor output:\n%s", h.stdout.String())
	}

	// Missing auth returns exit 1 cleanly.
	hAuth := newTestHarness(svc, errors.New("no token"))
	hAuth.app.configDir = func() (string, error) { return t.TempDir(), nil }
	if code := hAuth.app.run(context.Background(), []string{"doctor", "--no-color"}); code != 1 {
		t.Fatalf("expected exit 1 on missing auth, got %d", code)
	}
	if !strings.Contains(hAuth.stdout.String(), "GitHub authentication missing") {
		t.Fatalf("expected missing auth message:\n%s", hAuth.stdout.String())
	}
}
