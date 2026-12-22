package gitlab

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestGitLabEnvironmentTokenWins(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "  synthetic-from-env  \n")
	t.Setenv("PATH", t.TempDir())
	client, err := NewClient(context.Background(), "gitlab.example.invalid")
	if err != nil || client.token != "synthetic-from-env" {
		t.Fatalf("NewClient did not use GITLAB_TOKEN: %v", err)
	}
	t.Setenv("GITLAB_TOKEN", "")
	if got := client.AuthSource(); got != "GITLAB_TOKEN" {
		t.Fatalf("AuthSource() = %q, want GITLAB_TOKEN", got)
	}
}

func TestGitLabEnvironmentTokenRejectsEmbeddedWhitespace(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", " \tsynthetic-secret\u00a0other\n")
	t.Setenv("PATH", t.TempDir())
	client, err := NewClient(context.Background(), "gitlab.example.invalid")
	if client != nil || err == nil || !strings.Contains(err.Error(), "invalid GITLAB_TOKEN") {
		t.Fatalf("NewClient error = %v, want invalid GITLAB_TOKEN", err)
	}
	if strings.Contains(err.Error(), "synthetic-secret") {
		t.Fatal("credential lookup error included the environment token")
	}
}

func TestGitLabResolvesGlabTokenForConfiguredHost(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", " \n")
	t.Setenv("GITLAB_ACCESS_TOKEN", "synthetic-other-host")
	t.Setenv("OAUTH_TOKEN", "synthetic-oauth")
	t.Setenv("GITLAB_HOST", "other.example.invalid")
	t.Setenv("GH_TOKEN", "synthetic-other-forge")
	logPath := filepath.Join(t.TempDir(), "calls")
	t.Setenv("PRLOOP_TEST_GLAB_CALLS", logPath)
	fakeGlab(t, `
if [ -n "$GITLAB_TOKEN$GITLAB_ACCESS_TOKEN$OAUTH_TOKEN" ]; then
  exit 1
fi
case "$*" in
  'config get token --host=gitlab.example.invalid:8443')
    printf 'host\n' >> "$PRLOOP_TEST_GLAB_CALLS"
    printf '  synthetic-host-token  \n'
    ;;
  'config get token --host=')
    printf 'unscoped\n' >> "$PRLOOP_TEST_GLAB_CALLS"
    printf 'synthetic-unscoped-token\n'
    ;;
  *) exit 1 ;;
esac
`)
	client, err := NewClient(context.Background(), "gitlab.example.invalid:8443")
	if err != nil || client.token != "synthetic-host-token" {
		t.Fatalf("NewClient did not use the configured host's glab token: %v", err)
	}
	t.Setenv("GITLAB_TOKEN", "synthetic-added-after-client-creation")
	if got := client.AuthSource(); got != "glab" {
		t.Fatalf("AuthSource() = %q, want glab", got)
	}
	calls, err := os.ReadFile(logPath)
	if err != nil || string(calls) != "host\nunscoped\n" {
		t.Fatalf("expected one host lookup and one unscoped check: %q, %v", calls, err)
	}
}

func TestGitLabGlabLookups(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "")
	const hostToken = `printf 'synthetic-host-token\n'`
	const failure = `printf 'synthetic-secret\n'; printf 'synthetic-secret\n' >&2; exit 1`
	const multiline = `printf 'synthetic-secret\nother line\n'`
	for _, tt := range []struct{ name, host, unscoped, wantErr string }{
		{"missing executable", "", "", "read host-specific GitLab credentials"},
		{"empty host token", `printf '  \n'`, "exit 1", "no host-specific GitLab credentials"},
		{"keyring failure", failure, "exit 1", "read host-specific GitLab credentials"},
		{"invalid host token", multiline, "exit 1", "token contains embedded whitespace"},
		{"empty global token", hostToken, `printf ' \t\n'`, ""},
		{"unscoped fallback", hostToken, `printf '  synthetic-host-token  \n'`, "same token"},
		{"unscoped failure", hostToken, failure, "check unscoped GitLab credentials"},
		{"invalid global token", hostToken, multiline, "check unscoped GitLab credentials"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.host == "" {
				t.Setenv("PATH", t.TempDir())
			} else {
				fakeGlab(t, `
case "$*" in
  'config get token --host=gitlab.example.invalid') `+tt.host+` ;;
  'config get token --host=') `+tt.unscoped+` ;;
  *) exit 1 ;;
esac
`)
			}
			client, err := NewClient(context.Background(), "gitlab.example.invalid")
			if tt.wantErr == "" {
				if err != nil || client == nil || client.token != "synthetic-host-token" {
					t.Fatalf("NewClient did not use the host token: %v", err)
				}
				return
			}
			if client != nil || err == nil || !strings.Contains(err.Error(), tt.wantErr) || !strings.Contains(err.Error(), "GITLAB_TOKEN") {
				t.Fatalf("NewClient error = %v, want %q and GITLAB_TOKEN hint", err, tt.wantErr)
			}
			if strings.Contains(err.Error(), "synthetic-") {
				t.Fatal("credential lookup error included glab output")
			}
		})
	}
}

func TestGitLabGlabContextCancellation(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "")
	t.Setenv("PATH", t.TempDir())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	client, err := NewClient(ctx, "gitlab.example.invalid")
	if client != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("NewClient error = %v, want context cancellation", err)
	}
}

func fakeGlab(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake glab uses /bin/sh")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "glab"), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
}
