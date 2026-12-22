package prloop

import (
	"cmp"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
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

// Scope state to the API instance, never a remote alias. Hashing the authority
// also keeps non-default ports and IPv6 addresses safe on all filesystems.
func stateInstanceDir(root, platform, host string) (string, error) {
	if root == "" {
		return "", errors.New("config directory unavailable")
	}
	u, err := url.Parse("https://" + host)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("invalid %s host", platform)
	}
	authority := net.JoinHostPort(strings.ToLower(u.Hostname()), review.HTTPSPort(u))
	return filepath.Join(root, platform, fmt.Sprintf("%x", sha256.Sum256([]byte(authority)))), nil
}

func gitlabInstanceDir(root, host string) (string, error) {
	return stateInstanceDir(root, review.GitLab, cmp.Or(host, gitlab.DefaultHost))
}

func githubAccountDir(root, host string, id int64) (string, error) {
	instance, err := stateInstanceDir(root, platformGitHub, host)
	if err != nil {
		return "", err
	}
	return accountPath(instance, id)
}

func gitlabAccountDir(ctx context.Context, svc userReader, instance string) (dir, login string, err error) {
	id, login, err := svc.CurrentUser(ctx)
	if err != nil {
		return "", "", err
	}
	dir, err = accountPath(instance, id)
	return dir, login, err
}

// Keep every directory below the user's chosen config root in its own scope.
func accountPath(instance string, id int64) (string, error) {
	if id <= 0 {
		return "", errors.New("missing account ID")
	}
	account := filepath.Join(instance, strconv.FormatInt(id, 10))
	for _, dir := range []string{filepath.Dir(instance), instance, account} {
		if err := checkStateDirectory(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
	}
	return account, nil
}

func checkStateDirectory(dir string) error {
	info, err := os.Lstat(dir)
	if err == nil && !info.IsDir() {
		return errors.New("expected a state directory")
	}
	return err
}

func stateFileSize(dir, name string) (int64, error) {
	if err := checkStateDirectory(dir); err != nil {
		return 0, err
	}
	info, err := os.Lstat(filepath.Join(dir, name))
	if err != nil {
		return 0, err
	}
	// Scope state to the current account and read only files the CLI writes.
	if !info.Mode().IsRegular() {
		return 0, errors.New("expected a regular state file")
	}
	return info.Size(), nil
}

func checkStateFile(dir, name string) error {
	_, err := stateFileSize(dir, name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func parsePlatformFlag(fs *flag.FlagSet, value string) (string, error) {
	if !flagProvided(fs, "platform") {
		return "", nil
	}
	if strings.TrimSpace(value) == "" {
		return "", errors.New("invalid --platform (expected github, gitlab, or auto)")
	}
	return selectPlatform(value, "", "")
}

func referencesPlatform(args []string) (string, error) {
	var inferred string
	for _, arg := range args {
		platform := referencePlatform(arg)
		if platform == "" {
			continue
		}
		if inferred != "" && inferred != platform {
			return "", errors.New("cannot mix GitHub and GitLab references in one command")
		}
		inferred = platform
	}
	return inferred, nil
}

func parseGitLabRefs(args []string, cfg config.Config) ([]gitlab.MRRef, error) {
	seen := make(map[string]bool, len(args))
	refs := make([]gitlab.MRRef, 0, len(args))
	for _, arg := range args {
		ref, err := gitlab.ParseMRRef(arg, cfg.GitLabHost, cfg.GitLabRemoteHosts...)
		if err != nil {
			return nil, err
		}
		key := strings.ToLower(ref.String())
		if !seen[key] {
			refs = append(refs, ref)
			seen[key] = true
		}
	}
	return refs, nil
}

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
	if _, err := github.ParsePRRef(ref); err == nil || errors.Is(err, github.ErrUnsupportedPRHost) {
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

// Resolve a reference-free command once, retaining the projects for branch lookup.
func (a *app) branchPlatform(ctx context.Context, platform string, cfg config.Config) (selected string, projects map[string]string, code int) {
	remotes, err := readFetchRemotes(ctx, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return "", nil, 1
	}
	if platform == platformAuto {
		platform, err = remotes.platform()
		if err != nil {
			a.errf("error: %v\n", err)
			return "", nil, 2
		}
	}
	return platform, remotes.gitlab, 0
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
	remotes := fetchRemotes{gitlab: make(map[string]string)}
	for _, line := range strings.Split(output, "\n") {
		name, entry, _ := strings.Cut(line, "\t")
		remote, fetch := strings.CutSuffix(strings.TrimSuffix(entry, "\r"), " (fetch)")
		if !fetch {
			continue
		}
		u := gitRemoteURL(remote)
		if u == nil {
			continue
		}
		remotes.github = remotes.github || strings.EqualFold(u.Hostname(), "github.com")
		if gitlab.MatchesHost(u, cfg.GitLabHost, cfg.GitLabRemoteHosts) {
			remotes.gitlab[name] = strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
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

func gitRemoteURL(remote string) *url.URL {
	if !strings.Contains(remote, "://") {
		// SCP-style Git remotes use [user@]host:path, with brackets around IPv6.
		authority, path, _ := strings.Cut(remote, ":")
		if strings.Contains(authority, "[") {
			authority, path, _ = strings.Cut(remote, "]:")
			authority += "]"
		}
		if path == "" || strings.ContainsAny(authority, `/\?#`) {
			return nil
		}
		remote = "ssh://" + authority + "/" + path
	}
	u, err := url.Parse(remote)
	if err != nil {
		return nil
	}
	switch u.Scheme {
	case "https", "http", "ssh", "git":
		return u
	default:
		return nil
	}
}
