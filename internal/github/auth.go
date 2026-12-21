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
	for _, env := range []string{"GH_TOKEN", "GITHUB_TOKEN"} {
		if v := strings.TrimSpace(os.Getenv(env)); v != "" {
			return v, nil
		}
	}
	cmd := exec.CommandContext(ctx, "gh", "auth", "token")
	var out, errBuf bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errBuf
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errBuf.String())
		if msg != "" {
			return "", fmt.Errorf("resolve GitHub token via gh auth token: %s (%w)", msg, err)
		}
		return "", fmt.Errorf("no GH_TOKEN/GITHUB_TOKEN set and `gh auth token` failed: %w", err)
	}
	tok := strings.TrimSpace(out.String())
	if tok == "" {
		return "", errors.New("gh auth token returned empty token; run `gh auth login`")
	}
	return tok, nil
}
