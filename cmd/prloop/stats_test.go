package prloop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/751836594/gh-prloop/internal/review"
)

func TestStatsPlatformJSON(t *testing.T) {
	const (
		host        = "gitlab.example.test:8443"
		statsFields = `"login":"dev","name":"Example Dev","totalPRs":12,"openPRs":3,"mergedPRs":6,"closedPRs":3,` +
			`"recentRepos":[{"repo":"group/sub/project","count":2,"stars":7}]`
	)
	stats := review.UserStats{
		Login: "dev", Name: "Example Dev", TotalPRs: 12, OpenPRs: 3, MergedPRs: 6, ClosedPRs: 3,
		RecentRepos: []review.RepoStatCount{{Repo: "group/sub/project", Count: 2, Stars: 7}},
	}
	for _, tc := range []struct{ name, platform, cfg, wantHost string }{
		{name: "default GitHub"},
		{name: "configured GitLab", cfg: `{"defaultPlatform":"gitlab","gitlabHost":"` + host + `"}`, wantHost: host},
		{name: "explicit GitLab", platform: "gitlab", cfg: `{"defaultPlatform":"github","gitlabHost":"` + host + `"}`, wantHost: host},
		{name: "explicit GitHub", platform: "github", cfg: `{"defaultPlatform":"gitlab"}`},
		{name: "auto", platform: "auto", cfg: `{"gitlabHost":"` + host + `","gitlabRemoteHosts":["mirror.example.test"]}`, wantHost: host},
		{name: "explicit GitHub with malformed config", platform: " GitHub ", cfg: "{"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.platform == "auto" {
				testFetchRemotes(t, []string{"remote", "add", "origin", "git@mirror.example.test:group/sub/project.git"})
			}
			h := newTestHarness(nil, nil)
			setStatsConfig(t, h.app, tc.cfg)
			gitHubCalls, gitLabCalls := 0, 0
			h.app.service = func(context.Context) (githubService, error) {
				gitHubCalls++
				return &fakeService{stats: stats}, nil
			}
			h.app.gitlabStats = func(_ context.Context, host string) (review.UserStats, error) {
				gitLabCalls++
				if host != tc.wantHost {
					t.Errorf("GitLab host = %q, want %q", host, tc.wantHost)
				}
				return stats, nil
			}
			args := []string{"stats", "--json", "--lang", "en"}
			if tc.platform != "" {
				args = append(args, "--platform", tc.platform)
			}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("stats exit %d: %s", code, h.stderr)
			}
			if gitHubCalls+gitLabCalls != 1 || (gitLabCalls == 1) != (tc.wantHost != "") {
				t.Fatalf("unexpected stats calls: GitHub %d, GitLab %d", gitHubCalls, gitLabCalls)
			}
			want := "{" + statsFields + "}"
			if tc.wantHost != "" {
				want = "{" + statsFields + `,"platform":"gitlab"}`
			}
			var compact bytes.Buffer
			if err := json.Compact(&compact, h.stdout.Bytes()); err != nil || compact.String() != want {
				t.Fatalf("stats JSON = %s, want %s (err: %v)", h.stdout, want, err)
			}
		})
	}
}

func TestStatsRejectsInvalidPlatformOrUnreadableConfig(t *testing.T) {
	for _, tc := range []struct {
		name, cfg, wantErr string
		args               []string
		wantCode           int
	}{
		{name: "bad flag", args: []string{"--platform=elsewhere"}, wantCode: 2, wantErr: "invalid --platform"},
		{name: "empty flag", args: []string{"--platform= "}, wantCode: 2, wantErr: "invalid --platform"},
		{name: "bad default", cfg: `{"defaultPlatform":"elsewhere"}`, wantCode: 2, wantErr: "invalid defaultPlatform"},
		{name: "broken default", cfg: "{", wantCode: 1, wantErr: "readable config"},
		{name: "broken GitLab", cfg: "{", args: []string{"--platform=gitlab"}, wantCode: 1, wantErr: "readable config"},
		{name: "broken auto", cfg: "{", args: []string{"--platform=auto"}, wantCode: 1, wantErr: "readable config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
			setStatsConfig(t, h.app, tc.cfg)
			h.app.gitlabStats = func(context.Context, string) (review.UserStats, error) {
				return review.UserStats{}, errors.New("unexpected GitLab authentication")
			}
			args := append([]string{"stats", "--json"}, tc.args...)
			if code := h.app.run(context.Background(), args); code != tc.wantCode || h.stdout.Len() != 0 ||
				!strings.Contains(h.stderr.String(), tc.wantErr) || strings.Contains(h.stderr.String(), "unexpected Git") {
				t.Fatalf("stats exit %d, stdout %q, stderr %q", code, h.stdout, h.stderr)
			}
		})
	}
}

func TestGitLabStatsText(t *testing.T) {
	for _, tc := range []struct{ lang, rate string }{
		{lang: "en", rate: "66.7% merge rate"},
		{lang: "zh", rate: "66.7% 合并率"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
			h.app.gitlabStats = func(context.Context, string) (review.UserStats, error) {
				return review.UserStats{
					Login: "dev", TotalPRs: 12, OpenPRs: 3, MergedPRs: 6, ClosedPRs: 3,
					RecentRepos: []review.RepoStatCount{{Repo: "group/sub/project", Count: 2, Stars: 7}},
				}, nil
			}
			args := []string{"stats", "--platform", "gitlab", "--lang", tc.lang, "--no-color"}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("stats exit %d: %s", code, h.stderr)
			}
			assertContainsAll(t, h.stdout.String(), "dev", "MR", tc.rate, "group/sub/project", "7 ★")
			if strings.Contains(h.stdout.String(), "Pull Shark") {
				t.Fatalf("GitLab stats contain a GitHub achievement: %s", h.stdout)
			}
		})
	}
}

func setStatsConfig(t *testing.T, a *app, data string) {
	t.Helper()
	dir := t.TempDir()
	if data != "" {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a.configDir = func() (string, error) { return dir, nil }
}
