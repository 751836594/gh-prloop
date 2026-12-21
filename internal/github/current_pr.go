package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strings"
)

// ErrNoPRForBranch indicates no open pull request matched the queried branch.
var ErrNoPRForBranch = errors.New("no open pull request found for branch")

// BranchPRFinder looks up an open pull request for a given repository and head branch.
type BranchPRFinder interface {
	FindOpenPRByBranch(ctx context.Context, owner, repo, branch, headRepo string) (PRRef, error)
}

type commandRunner func(ctx context.Context, name string, args ...string) (string, error)

type repoSlug struct {
	owner string
	repo  string
}

// ResolveCurrentPR detects the pull request for the current local git branch.
// It tries `gh pr view --json url` first (which natively handles fork defaults),
// then falls back to reading local git branch/remotes and querying GitHub.
func ResolveCurrentPR(ctx context.Context, finder BranchPRFinder) (PRRef, error) {
	return resolveCurrentPR(ctx, finder, runCommandOutput)
}

func resolveCurrentPR(ctx context.Context, finder BranchPRFinder, run commandRunner) (PRRef, error) {
	if ref, ok := detectPRViaGH(ctx, run); ok {
		return ref, nil
	}

	branch, err := currentGitBranch(ctx, run)
	if err != nil {
		return PRRef{}, err
	}

	targets, headRepo := detectGitHubRemotes(ctx, run)
	if len(targets) == 0 {
		return PRRef{}, errors.New("no github.com git remote found; pass owner/repo#number or a PR URL explicitly")
	}
	if finder == nil {
		return PRRef{}, fmt.Errorf("cannot look up pull request for branch %q without GitHub client", branch)
	}

	var lastErr error
	for _, target := range targets {
		ref, err := finder.FindOpenPRByBranch(ctx, target.owner, target.repo, branch, headRepo)
		if err == nil {
			return ref, nil
		}
		if !errors.Is(err, ErrNoPRForBranch) {
			lastErr = err
		}
	}
	if lastErr != nil {
		return PRRef{}, fmt.Errorf("lookup pull request for branch %q: %w", branch, lastErr)
	}
	return PRRef{}, fmt.Errorf("no open pull request found for branch %q (pass owner/repo#number or a PR URL explicitly)", branch)
}

func detectPRViaGH(ctx context.Context, run commandRunner) (PRRef, bool) {
	out, err := run(ctx, "gh", "pr", "view", "--json", "url")
	if err != nil {
		return PRRef{}, false
	}
	var payload struct {
		URL string `json:"url"`
	}
	if err := json.Unmarshal([]byte(out), &payload); err != nil {
		return PRRef{}, false
	}
	ref, err := ParsePRRef(payload.URL)
	if err != nil {
		return PRRef{}, false
	}
	return ref, true
}

func currentGitBranch(ctx context.Context, run commandRunner) (string, error) {
	out, err := run(ctx, "git", "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return "", errors.New("not inside a git repository; pass owner/repo#number or a PR URL explicitly")
	}
	branch := strings.TrimSpace(out)
	if branch == "" || branch == "HEAD" {
		return "", errors.New("cannot detect PR from detached HEAD; pass owner/repo#number or a PR URL explicitly")
	}
	return branch, nil
}

func detectGitHubRemotes(ctx context.Context, run commandRunner) (targets []repoSlug, headRepo string) {
	seen := make(map[string]struct{}, 2)
	for _, remote := range []string{"upstream", "origin"} {
		rawURL, err := run(ctx, "git", "remote", "get-url", remote)
		if err != nil {
			continue
		}
		owner, repo, ok := ParseGitHubRemote(rawURL)
		if !ok {
			continue
		}
		slug := owner + "/" + repo
		if remote == "origin" {
			headRepo = slug
		}
		key := strings.ToLower(slug)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		targets = append(targets, repoSlug{owner: owner, repo: repo})
	}
	return targets, headRepo
}

// ParseGitHubRemote extracts (owner, repo) from common github.com SSH and HTTPS remote URLs.
func ParseGitHubRemote(rawURL string) (owner, repo string, ok bool) {
	s := strings.TrimSpace(rawURL)
	if s == "" {
		return "", "", false
	}

	var pathPart string
	if strings.HasPrefix(s, "git@") {
		hostAndPath := strings.TrimPrefix(s, "git@")
		host, rest, found := strings.Cut(hostAndPath, ":")
		if !found || !strings.EqualFold(host, "github.com") {
			return "", "", false
		}
		pathPart = rest
	} else {
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return "", "", false
		}
		pathPart = u.Path
	}

	pathPart = strings.Trim(pathPart, "/")
	pathPart = strings.TrimSuffix(pathPart, ".git")
	parts := strings.Split(pathPart, "/")
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

func runCommandOutput(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", err
	}
	return out.String(), nil
}
