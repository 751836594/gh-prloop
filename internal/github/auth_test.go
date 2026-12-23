package github

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestResolveTokenEnvPrecedence(t *testing.T) {
	t.Setenv("PATH", t.TempDir())

	t.Run("prefers GH_TOKEN over GITHUB_TOKEN", func(t *testing.T) {
		t.Setenv("GH_TOKEN", "  gh-tok-123  ")
		t.Setenv("GITHUB_TOKEN", "github-tok-456")

		tok, err := ResolveToken(context.Background())
		if err != nil {
			t.Fatalf("ResolveToken error: %v", err)
		}
		if tok != "gh-tok-123" {
			t.Fatalf("token = %q, want gh-tok-123", tok)
		}
	})

	t.Run("falls back to GITHUB_TOKEN when GH_TOKEN is blank", func(t *testing.T) {
		t.Setenv("GH_TOKEN", "   ")
		t.Setenv("GITHUB_TOKEN", "github-tok-456")

		tok, err := ResolveToken(context.Background())
		if err != nil {
			t.Fatalf("ResolveToken error: %v", err)
		}
		if tok != "github-tok-456" {
			t.Fatalf("token = %q, want github-tok-456", tok)
		}
	})
}

func TestResolveTokenScopesGHToGitHubCom(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell for the fake gh executable")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("GH_CONFIG_DIR", dir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	t.Setenv("GH_HOST", "enterprise.example.invalid")

	const gh = `#!/bin/sh
case "$*" in
  'auth token --hostname github.com') printf '  synthetic-public-token\n' ;;
  'auth token') printf 'synthetic-enterprise-token\n' ;;
  *) exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(gh), 0o700); err != nil {
		t.Fatal(err)
	}
	token, source, err := ResolveTokenWithSource(context.Background())
	if err != nil || token != "synthetic-public-token" || source != "gh auth token" {
		t.Fatalf("expected the github.com token from gh auth token, source=%q err=%v", source, err)
	}
}
