package github

import (
	"context"
	"testing"
)

func TestResolveTokenEnvPrecedence(t *testing.T) {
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
