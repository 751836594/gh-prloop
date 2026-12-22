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
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
)

const (
	platformGitHub = "github"
	platformAuto   = "auto"
)

// Leave ambiguous input to the selected platform's parser.
func referencePlatform(ref string) string {
	if ref == "" {
		return ""
	}
	path := ref
	if i := strings.IndexAny(ref, "?#"); i >= 0 {
		path = ref[:i]
	}
	if strings.Contains(path, "/-/merge_requests/") || (!strings.Contains(ref, "://") && strings.Contains(path, "!")) {
		return review.GitLab
	}
	if _, err := github.ParsePRRef(ref); err == nil {
		return platformGitHub
	}
	return ""
}

// An explicit reference beats the configured default, even outside a checkout.
func selectPlatform(explicit, inferred, configured string) (string, error) {
	value, source := strings.TrimSpace(explicit), "--platform"
	if value == "" {
		value, source = cmp.Or(inferred, strings.TrimSpace(configured), platformGitHub), "defaultPlatform"
	}
	switch platform := strings.ToLower(value); platform {
	case platformGitHub, review.GitLab:
		if inferred != "" && platform != inferred {
			return "", errors.New("--platform conflicts with the supplied reference")
		}
		return platform, nil
	case platformAuto:
		return cmp.Or(inferred, platformAuto), nil
	default:
		return "", fmt.Errorf("invalid %s (expected github, gitlab, or auto)", source)
	}
}

func resolvePlatform(ctx context.Context, explicit string, cfg config.Config) (string, error) {
	platform, err := selectPlatform(explicit, "", cfg.DefaultPlatform)
	if err != nil || platform != platformAuto {
		return platform, err
	}
	remotes, err := readFetchRemotes(ctx, cfg)
	if err != nil {
		return "", err
	}
	return remotes.platform()
}

type fetchRemotes struct {
	github bool
	gitlab map[string]string // remote name to full project path
}

func readFetchRemotes(ctx context.Context, cfg config.Config) (fetchRemotes, error) {
	cmd := exec.CommandContext(ctx, "git", "remote", "-v")
	cmd.Env = append(cmd.Environ(), "LC_ALL=C")
	out, err := cmd.Output()
	if err != nil {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return fetchRemotes{}, fmt.Errorf("read git fetch remotes: %w", ctxErr)
		}
		return fetchRemotes{}, errors.New("could not read git fetch remotes (pass --platform github or --platform gitlab)")
	}
	return parseFetchRemotes(string(out), cfg), nil
}

func parseFetchRemotes(output string, cfg config.Config) fetchRemotes {
	gitLabHost := cmp.Or(cfg.GitLabHost, gitlab.DefaultHost)
	// SSH and the HTTPS API may use different ports on the same hostname.
	gitLabHosts := map[string]bool{configuredRemoteHostname(gitLabHost): true}
	for _, alias := range cfg.GitLabRemoteHosts {
		gitLabHosts[configuredRemoteHostname(alias)] = true
	}
	delete(gitLabHosts, "")

	remotes := fetchRemotes{gitlab: make(map[string]string)}
	for _, line := range strings.Split(output, "\n") {
		name, entry, _ := strings.Cut(line, "\t")
		remote, fetch := strings.CutSuffix(strings.TrimSuffix(entry, "\r"), " (fetch)")
		if !fetch {
			continue
		}
		host, project := gitRemoteProject(remote)
		remotes.github = remotes.github || host == "github.com"
		if gitLabHosts[host] {
			remotes.gitlab[name] = project
		}
	}
	return remotes
}

func (r fetchRemotes) platform() (string, error) {
	switch {
	case r.github && len(r.gitlab) > 0:
		return "", errors.New("git fetch remotes match both GitHub and GitLab (pass --platform github or --platform gitlab)")
	case r.github:
		return platformGitHub, nil
	case len(r.gitlab) > 0:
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

func gitRemoteProject(remote string) (host, project string) {
	if !strings.Contains(remote, "://") {
		// SCP-style Git remotes use [user@]host:path, with brackets around IPv6.
		authority, path, _ := strings.Cut(remote, ":")
		if strings.Contains(authority, "[") {
			authority, path, _ = strings.Cut(remote, "]:")
			authority += "]"
		}
		if path == "" || strings.ContainsAny(authority, `/\?#`) {
			return "", ""
		}
		remote = "ssh://" + authority + "/" + path
	}
	u, err := url.Parse(remote)
	if err != nil {
		return "", ""
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
		return strings.ToLower(u.Hostname()), strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
	default:
		return "", ""
	}
}
