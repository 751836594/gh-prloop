package gitlab

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

const glabTimeout = 5 * time.Second

func resolveToken(ctx context.Context, host string) (token, source string, err error) {
	token, err = normalizeToken(os.Getenv("GITLAB_TOKEN"))
	if err != nil {
		return "", "", fmt.Errorf("invalid GITLAB_TOKEN: %w", err)
	}
	if token != "" {
		return token, "GITLAB_TOKEN", nil
	}

	ctx, cancel := context.WithTimeout(ctx, glabTimeout)
	defer cancel()
	hostToken, hostErr := glabConfigToken(ctx, host)
	if hostErr != nil {
		return "", "", fmt.Errorf("read host-specific GitLab credentials from glab (set GITLAB_TOKEN): %w", hostErr)
	}
	if hostToken == "" {
		return "", "", errors.New("no host-specific GitLab credentials from glab (set GITLAB_TOKEN)")
	}

	// A scoped glab lookup can fall back to the local or global token.
	unscopedToken, unscopedErr := glabConfigToken(ctx, "")
	if unscopedErr != nil {
		return "", "", fmt.Errorf("check unscoped GitLab credentials from glab (set GITLAB_TOKEN): %w", unscopedErr)
	}
	if hostToken == unscopedToken {
		return "", "", errors.New("glab returned the same token for host-specific and unscoped lookups (set GITLAB_TOKEN)")
	}
	return hostToken, "glab", nil
}

func glabConfigToken(ctx context.Context, host string) (string, error) {
	cmd := exec.CommandContext(ctx, "glab", "config", "get", "token", "--host="+host)
	// Keep glab's environment fallback from overriding the host-specific lookup.
	cmd.Env = append(cmd.Environ(),
		"GITLAB_TOKEN=", "GITLAB_ACCESS_TOKEN=", "OAUTH_TOKEN=",
		"GLAB_NO_PROMPT=true", "GLAB_CHECK_UPDATE=false", "GLAB_SEND_TELEMETRY=false", "GLAB_SHOW_WHATS_NEW=false",
	)
	cmd.WaitDelay = time.Second
	output, err := cmd.Output()
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", ctxErr
	}
	if err != nil {
		// Keep subprocess output and local paths out of credential errors.
		return "", errors.New("config get token command failed")
	}
	return normalizeToken(string(output))
}

func normalizeToken(raw string) (string, error) {
	token := strings.TrimSpace(raw)
	if strings.ContainsFunc(token, unicode.IsSpace) {
		return "", errors.New("token contains embedded whitespace")
	}
	return token, nil
}
