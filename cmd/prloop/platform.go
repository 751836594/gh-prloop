package prloop

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
)

const (
	platformGitHub = "github"
	platformAuto   = "auto"
)

func resolvePlatform(ctx context.Context, explicit string, cfg config.Config) (string, error) {
	value, source := strings.TrimSpace(explicit), "--platform"
	if value == "" {
		value, source = strings.TrimSpace(cfg.DefaultPlatform), "defaultPlatform"
	}
	switch platform := strings.ToLower(value); platform {
	case "":
		return platformGitHub, nil
	case platformGitHub, review.GitLab:
		return platform, nil
	case platformAuto:
		cmd := exec.CommandContext(ctx, "git", "remote", "-v")
		cmd.Env = append(cmd.Environ(), "LC_ALL=C")
		out, err := cmd.Output()
		if err != nil {
			if ctxErr := ctx.Err(); ctxErr != nil {
				return "", fmt.Errorf("read git fetch remotes: %w", ctxErr)
			}
			return "", errors.New("could not read git fetch remotes (pass --platform github or --platform gitlab)")
		}
		return platformFromFetchRemotes(string(out), cfg)
	default:
		return "", fmt.Errorf("invalid %s (expected github, gitlab, or auto)", source)
	}
}

func platformFromFetchRemotes(output string, cfg config.Config) (string, error) {
	gitLabHost := cmp.Or(cfg.GitLabHost, gitlab.DefaultHost)
	// SSH and the HTTPS API may use different ports on the same hostname.
	gitLabHosts := map[string]struct{}{configuredRemoteHostname(gitLabHost): {}}
	for _, alias := range cfg.GitLabRemoteHosts {
		gitLabHosts[configuredRemoteHostname(alias)] = struct{}{}
	}
	delete(gitLabHosts, "")

	var hasGitHub, hasGitLab bool
	for _, line := range strings.Split(output, "\n") {
		_, entry, _ := strings.Cut(line, "\t")
		remote, fetch := strings.CutSuffix(strings.TrimSuffix(entry, "\r"), " (fetch)")
		if !fetch {
			continue
		}
		host := gitRemoteHostname(remote)
		_, gitLabMatch := gitLabHosts[host]
		hasGitHub = hasGitHub || host == "github.com"
		hasGitLab = hasGitLab || gitLabMatch
	}
	switch {
	case hasGitHub && hasGitLab:
		return "", errors.New("git fetch remotes match both GitHub and GitLab (pass --platform github or --platform gitlab)")
	case hasGitHub:
		return platformGitHub, nil
	case hasGitLab:
		return review.GitLab, nil
	default:
		return "", errors.New("no recognized git fetch remote (pass --platform github or --platform gitlab)")
	}
}

func configuredRemoteHostname(authority string) string {
	authority = strings.TrimSpace(authority)
	u, err := url.Parse("https://" + authority)
	if err != nil || u.Host != authority {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func gitRemoteHostname(remote string) string {
	if !strings.Contains(remote, "://") {
		// SCP-style Git remotes use [user@]host:path, with brackets around IPv6.
		authority, path, _ := strings.Cut(remote, ":")
		if strings.Contains(authority, "[") {
			authority, path, _ = strings.Cut(remote, "]:")
			authority += "]"
		}
		if path == "" || strings.ContainsAny(authority, `/\?#`) {
			return ""
		}
		remote = "ssh://" + authority
	}
	u, err := url.Parse(remote)
	if err != nil {
		return ""
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
		return strings.ToLower(u.Hostname())
	default:
		return ""
	}
}
