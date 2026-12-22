package prloop

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/751836594/gh-prloop/internal/config"
)

func TestReferencePlatform(t *testing.T) {
	for _, tt := range []struct{ ref, want string }{
		{"", ""},
		{"123", ""},
		{"group/project/123", ""},
		{"gitlab.example.test/group/project/merge_requests/123#note_1", ""},
		{"https://gitlab.example.test/group/project/merge_requests/123#note_1", ""},
		{"https://example.test/owner/repo/issues/123?next=/-/merge_requests/123#note_1", ""},
		{"https://example.test/owner/repo/issues/123#/pull/123", ""},
		{"  owner/repo#123  ", "github"},
		{"https://github.com/owner/repo/pull/123", "github"},
		{"https://github.example.test/owner/repo/pulls/123/files", "github"},
		{"https://github.com/owner/repo/p%75ll/123", "github"},
		{"group/subgroup/project!123", "gitlab"},
		{"https://gitlab.example.test/group/project/-/merge_requests/123/diffs#note_1", "gitlab"},
		{"https://gitlab.example.test/group/%zz/-/merge_requests/123", "gitlab"},
	} {
		t.Run(tt.ref, func(t *testing.T) {
			if got := referencePlatform(tt.ref); got != tt.want {
				t.Errorf("referencePlatform(%q) = %q, want %q", tt.ref, got, tt.want)
			}
		})
	}
}

func TestResolvePlatformPrecedence(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	tests := []struct {
		name, explicit, configured, want, wantErr string
	}{
		{name: "implicit GitHub", want: "github"},
		{name: "configured GitLab", configured: " GitLab ", want: "gitlab"},
		{name: "explicit GitHub", explicit: "github", configured: "gitlab", want: "github"},
		{name: "explicit GitLab skips auto", explicit: "gitlab", configured: "auto", want: "gitlab"},
		{name: "explicit overrides invalid config", explicit: "github", configured: "unknown", want: "github"},
		{name: "invalid explicit", explicit: "https://user:synthetic-secret@example.test", configured: "gitlab", wantErr: "invalid --platform"},
		{name: "invalid config", configured: "unknown", wantErr: "invalid defaultPlatform"},
		{name: "Git unavailable", explicit: "auto", wantErr: "pass --platform github or --platform gitlab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolvePlatform(context.Background(), tt.explicit, config.Config{DefaultPlatform: tt.configured})
			if got != tt.want {
				t.Errorf("platform = %q, want %q", got, tt.want)
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("expected a safe error containing %q, got %v", tt.wantErr, err)
			}
		})
	}
}

func TestPlatformFromFetchRemotes(t *testing.T) {
	const (
		githubFetch = "origin\thttps://GITHUB.COM:443/org/repo.git (fetch)\n"
		gitlabFetch = "upstream\tgit@gitlab.com:group/subgroup/repo.git (fetch)\r\n"
		customFetch = "origin\tssh://git@GitLab.example.test:2222/group/repo.git (fetch)\n"
		pushOnly    = "origin\tgit@github.com:org/repo.git (push)\n"
		unknown     = "origin\thttps://user:synthetic-secret@not-github.com/org/repo.git (fetch)\n"
		choose      = "pass --platform github or --platform gitlab"
	)
	custom := config.Config{GitLabHost: "gitlab.example.test:8443"}
	withAlias := config.Config{GitLabHost: custom.GitLabHost, GitLabRemoteHosts: []string{"mirror.example.test:9443"}}
	ipv6 := config.Config{GitLabHost: "[2001:db8::1]:8443"}
	tests := []struct {
		name, remotes string
		cfg           config.Config
		want, wantErr string
	}{
		{name: "GitHub HTTPS with port", remotes: githubFetch + unknown, want: "github"},
		{name: "GitHub HTTPS with a different GitLab alias port", remotes: "origin\thttps://github.com:9443/org/repo.git (fetch)\n", cfg: config.Config{GitLabRemoteHosts: []string{"github.com"}}, want: "github"},
		{name: "public GitLab SCP", remotes: gitlabFetch + pushOnly, want: "gitlab"},
		{name: "self-managed GitLab SSH with distinct port", remotes: customFetch, cfg: custom, want: "gitlab"},
		{name: "GitLab HTTPS with configured port", remotes: "origin\thttps://GitLab.example.test:8443/group/repo.git (fetch)\n", cfg: custom, want: "gitlab"},
		{name: "GitLab HTTPS with another host's port", remotes: "origin\thttps://gitlab.example.test:9443/group/repo.git (fetch)\n", cfg: withAlias, wantErr: choose},
		{name: "GitLab HTTPS missing configured port", remotes: "origin\thttps://gitlab.example.test/group/repo.git (fetch)\n", cfg: custom, wantErr: choose},
		{name: "GitLab HTTPS with explicit default port", remotes: "origin\thttps://gitlab.com:443/group/repo.git (fetch)\n", want: "gitlab"},
		{name: "GitLab HTTPS with implicit default port", remotes: "origin\thttps://gitlab.com/group/repo.git (fetch)\n", cfg: config.Config{GitLabHost: "gitlab.com:443"}, want: "gitlab"},
		{name: "GitLab HTTPS with zero-padded port", remotes: "origin\thttps://gitlab.com:0443/group/repo.git (fetch)\n", want: "gitlab"},
		{name: "GitLab HTTPS with alias port", remotes: "origin\thttps://mirror.example.test:9443/group/repo.git (fetch)\n", cfg: withAlias, want: "gitlab"},
		{name: "GitLab HTTPS with different alias port", remotes: "origin\thttps://mirror.example.test:8443/group/repo.git (fetch)\n", cfg: withAlias, wantErr: choose},
		{name: "public GitLab with a custom instance configured", remotes: gitlabFetch, cfg: custom, wantErr: choose},
		{name: "unknown GitLab instance", remotes: customFetch, wantErr: choose},
		{name: "two GitLab projects", remotes: gitlabFetch + "another\tssh://git@gitlab.com:2222/other/repo.git (fetch)\n", want: "gitlab"},
		{name: "two platforms", remotes: githubFetch + gitlabFetch, wantErr: "match both GitHub and GitLab"},
		{name: "overlapping alias", remotes: githubFetch, cfg: config.Config{GitLabRemoteHosts: []string{"GitHub.COM"}}, wantErr: "match both GitHub and GitLab"},
		{name: "IPv6 SCP", remotes: "origin\tgit@[2001:db8::1]:group/repo.git (fetch)\n", cfg: ipv6, want: "gitlab"},
		{name: "IPv6 HTTPS", remotes: "origin\thttps://[2001:DB8::1]:8443/group/repo.git (fetch)\n", cfg: ipv6, want: "gitlab"},
		{name: "unknown host or local path", remotes: unknown + "local\t./github.com:org/repo.git (fetch)\n", wantErr: choose},
		{name: "no fetch remotes", remotes: pushOnly, wantErr: choose},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseFetchRemotes(tt.remotes, tt.cfg).platform()
			if got != tt.want {
				t.Errorf("platform = %q, want %q", got, tt.want)
			}
			if tt.wantErr == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), choose) || strings.Contains(err.Error(), "synthetic-secret") {
				t.Fatalf("expected a safe error containing %q and %q, got %v", tt.wantErr, choose, err)
			}
		})
	}
}

func testFetchRemotes(t *testing.T, remotes ...[]string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is unavailable")
	}
	dir := t.TempDir()
	gitDir := filepath.Join(dir, ".git")
	t.Setenv("GIT_DIR", gitDir)
	t.Setenv("GIT_COMMON_DIR", gitDir)
	t.Setenv("GIT_WORK_TREE", dir)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_COUNT", "0")
	t.Setenv("GIT_CONFIG_PARAMETERS", "")

	ctx := context.Background()
	init := []string{"init", "--quiet", "--template=", "--initial-branch=fix/issue"}
	for _, args := range append([][]string{init}, remotes...) {
		cmd := exec.CommandContext(ctx, "git", args...)
		cmd.Dir = dir
		if err := cmd.Run(); err != nil {
			t.Fatalf("prepare temporary Git repository: %v", err)
		}
	}
	return dir
}

func TestResolvePlatformAutoUsesFetchRemote(t *testing.T) {
	testFetchRemotes(t,
		[]string{"remote", "add", "origin", "ssh://git@mirror.example.test:2222/group/project.git"},
		[]string{"remote", "set-url", "--push", "origin", "git@github.com:org/project.git"},
	)
	ctx := context.Background()
	cfg := config.Config{
		DefaultPlatform:   "github",
		GitLabHost:        "gitlab.example.test:8443",
		GitLabRemoteHosts: []string{"Mirror.example.test"},
	}
	if got, err := resolvePlatform(ctx, "auto", cfg); got != "gitlab" || err != nil {
		t.Fatalf("explicit auto = (%q, %v), want gitlab", got, err)
	}
	cfg.DefaultPlatform = "auto"
	if got, err := resolvePlatform(ctx, "", cfg); got != "gitlab" || err != nil {
		t.Fatalf("configured auto = (%q, %v), want gitlab", got, err)
	}
}

func TestResolvePlatformAutoCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := resolvePlatform(ctx, "auto", config.Config{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("auto with canceled context: %v", err)
	}
}
