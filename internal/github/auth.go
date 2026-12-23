package github

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// ResolveToken finds a GitHub API token from GH_TOKEN, GITHUB_TOKEN, or `gh auth token`.
func ResolveToken(ctx context.Context) (string, error) {
	tok, _, err := ResolveTokenWithSource(ctx)
	return tok, err
}

// ResolveTokenWithSource resolves a GitHub API token along with its human-readable source name
// ("GH_TOKEN", "GITHUB_TOKEN", or "gh auth token"). Callers must never log or print the token.
func ResolveTokenWithSource(ctx context.Context) (token, source string, err error) {
	for _, env := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v, env, nil
		}
	}
	cmd := exec.CommandContext(ctx, "gh", "auth", "token", "--hostname", defaultHost)
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return "", "", fmt.Errorf("resolve GitHub token via gh auth token: %s (%w)", msg, err)
		}
		return "", "", fmt.Errorf("no GH_TOKEN/GITHUB_TOKEN set and `gh auth token` failed: %w", err)
	}
	tok := strings.TrimSpace(out.String())
	if tok == "" {
		return "", "", errors.New("gh auth token returned empty token; run `gh auth login`")
	}
	return tok, "gh auth token", nil
}
