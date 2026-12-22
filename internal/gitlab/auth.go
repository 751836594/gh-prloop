package gitlab

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

const glabTimeout = 5 * time.Second

func resolveToken(ctx context.Context, host string) (string, error) {
	if token := strings.TrimSpace(os.Getenv("GITLAB_TOKEN")); token != "" {
		return token, nil
	}

	ctx, cancel := context.WithTimeout(ctx, glabTimeout)
	defer cancel()
	token, err := glabConfigToken(ctx, host)
	if err == nil && token != "" {
		// Some glab versions fall back to a local or global token even with --host.
		// Reject a token when it cannot be distinguished from that unscoped value.
		var unscoped string
		unscoped, err = glabConfigToken(ctx, "")
		if token == unscoped {
			token = ""
		}
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", fmt.Errorf("read GitLab credentials via glab (or set GITLAB_TOKEN): %w", ctxErr)
	}
	if err != nil || token == "" || strings.IndexFunc(token, unicode.IsSpace) >= 0 {
		return "", fmt.Errorf("unable to read host-specific GitLab credentials for %s via glab (set GITLAB_TOKEN)", host)
	}
	return token, nil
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
	return strings.TrimSpace(string(output)), err
}
