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
	calls, err := os.ReadFile(logPath)
	if err != nil || string(calls) != "host\nunscoped\n" {
		t.Fatalf("expected one host lookup and one unscoped check: %q, %v", calls, err)
	}
}

func TestGitLabGlabErrors(t *testing.T) {
	t.Setenv("GITLAB_TOKEN", "")
	for _, tt := range []struct{ name, script string }{
		{name: "missing executable"},
		{name: "empty token", script: `printf '  \n'`},
		{name: "keyring failure", script: "printf 'synthetic-secret\\n'; printf 'synthetic-secret\\n' >&2; exit 1"},
		{name: "unscoped fallback", script: `printf 'synthetic-secret\n'`},
		{name: "unexpected token output", script: `printf 'synthetic-secret\nother line\n'`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.script == "" {
				t.Setenv("PATH", t.TempDir())
			} else {
				fakeGlab(t, tt.script)
			}
			client, err := NewClient(context.Background(), "gitlab.example.invalid")
			if client != nil || err == nil || !strings.Contains(err.Error(), "GITLAB_TOKEN") {
				t.Fatalf("NewClient error = %v, want GITLAB_TOKEN hint", err)
			}
			if strings.Contains(err.Error(), "synthetic-secret") {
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
