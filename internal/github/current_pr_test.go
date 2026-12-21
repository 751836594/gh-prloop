package github

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeBranchFinder struct {
	results map[string]PRRef
	errs    map[string]error
	calls   []string
}

func (f *fakeBranchFinder) FindOpenPRByBranch(_ context.Context, owner, repo, branch, headRepo string) (PRRef, error) {
	key := owner + "/" + repo + ":" + branch
	f.calls = append(f.calls, key+"@"+headRepo)
	if err, ok := f.errs[key]; ok {
		return PRRef{}, err
	}
	if ref, ok := f.results[key]; ok {
		return ref, nil
	}
	return PRRef{}, ErrNoPRForBranch
}

func TestParseGitHubRemote(t *testing.T) {
	cases := []struct {
		raw       string
		wantOwner string
		wantRepo  string
		wantOK    bool
	}{
		{raw: "git@github.com:org/repo.git", wantOwner: "org", wantRepo: "repo", wantOK: true},
		{raw: "git@github.com:org/repo", wantOwner: "org", wantRepo: "repo", wantOK: true},
		{raw: "https://github.com/org/repo.git", wantOwner: "org", wantRepo: "repo", wantOK: true},
		{raw: "https://github.com/org/repo/", wantOwner: "org", wantRepo: "repo", wantOK: true},
		{raw: "ssh://git@github.com/org/repo.git", wantOwner: "org", wantRepo: "repo", wantOK: true},
		{raw: "git://github.com/org/repo.git", wantOwner: "org", wantRepo: "repo", wantOK: true},
		{raw: "git@gitlab.com:org/repo.git", wantOK: false},
		{raw: "https://gitlab.com/org/repo.git", wantOK: false},
		{raw: "https://github.com/only-owner", wantOK: false},
		{raw: "", wantOK: false},
	}

	for _, tc := range cases {
		owner, repo, ok := ParseGitHubRemote(tc.raw)
		if ok != tc.wantOK || owner != tc.wantOwner || repo != tc.wantRepo {
			t.Errorf("ParseGitHubRemote(%q) = (%q, %q, %v), want (%q, %q, %v)",
				tc.raw, owner, repo, ok, tc.wantOwner, tc.wantRepo, tc.wantOK)
		}
	}
}

func TestResolveCurrentPRSuccess(t *testing.T) {
	t.Run("prefers gh pr view when available", func(t *testing.T) {
		run := func(_ context.Context, name string, _ ...string) (string, error) {
			if name == "gh" {
				return `{"url":"https://github.com/samanhappy/mcphub/pull/1913"}`, nil
			}
			return "", errors.New("unexpected command")
		}
		ref, err := resolveCurrentPR(context.Background(), nil, run)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ref != (PRRef{Owner: "samanhappy", Repo: "mcphub", Number: 1913}) {
			t.Fatalf("got %+v", ref)
		}
	})

	t.Run("falls back to git upstream then origin for fork workflow", func(t *testing.T) {
		run := func(_ context.Context, name string, args ...string) (string, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "gh pr view --json url":
				return "", errors.New("gh not installed")
			case "git rev-parse --abbrev-ref HEAD":
				return "fix/oauth\n", nil
			case "git remote get-url upstream":
				return "https://github.com/upstream-org/project.git\n", nil
			case "git remote get-url origin":
				return "git@github.com:fork-user/project.git\n", nil
			default:
				return "", errors.New("unknown: " + cmd)
			}
		}
		finder := &fakeBranchFinder{
			results: map[string]PRRef{
				"upstream-org/project:fix/oauth": {Owner: "upstream-org", Repo: "project", Number: 42},
			},
		}
		ref, err := resolveCurrentPR(context.Background(), finder, run)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if ref.String() != "upstream-org/project#42" {
			t.Fatalf("got %s, want upstream-org/project#42", ref)
		}
		if len(finder.calls) != 1 || finder.calls[0] != "upstream-org/project:fix/oauth@fork-user/project" {
			t.Fatalf("unexpected finder calls: %v", finder.calls)
		}
	})
}

func TestResolveCurrentPRErrors(t *testing.T) {
	t.Run("returns clear error on detached HEAD or missing git repo", func(t *testing.T) {
		runDetached := func(_ context.Context, name string, _ ...string) (string, error) {
			if name == "gh" {
				return "not-json", nil
			}
			return "HEAD\n", nil
		}
		if _, err := resolveCurrentPR(context.Background(), &fakeBranchFinder{}, runDetached); err == nil || !strings.Contains(err.Error(), "detached HEAD") {
			t.Fatalf("expected detached HEAD error, got %v", err)
		}

		runNoGit := func(_ context.Context, _ string, _ ...string) (string, error) {
			return "", errors.New("exit 128")
		}
		if _, err := resolveCurrentPR(context.Background(), &fakeBranchFinder{}, runNoGit); err == nil || !strings.Contains(err.Error(), "git repository") {
			t.Fatalf("expected git repository error, got %v", err)
		}
	})

	t.Run("returns clear error when no remote or no open PR matches", func(t *testing.T) {
		runNoRemote := func(_ context.Context, name string, args ...string) (string, error) {
			if name == "git" && len(args) > 0 && args[0] == "rev-parse" {
				return "feat/x\n", nil
			}
			return "", errors.New("no remote")
		}
		if _, err := resolveCurrentPR(context.Background(), &fakeBranchFinder{}, runNoRemote); err == nil || !strings.Contains(err.Error(), "github.com") {
			t.Fatalf("expected missing remote error, got %v", err)
		}

		runOriginOnly := func(_ context.Context, name string, args ...string) (string, error) {
			cmd := name + " " + strings.Join(args, " ")
			switch cmd {
			case "git rev-parse --abbrev-ref HEAD":
				return "feat/x\n", nil
			case "git remote get-url origin":
				return "https://github.com/org/app.git\n", nil
			default:
				return "", errors.New("missing")
			}
		}
		if _, err := resolveCurrentPR(context.Background(), &fakeBranchFinder{}, runOriginOnly); err == nil || !strings.Contains(err.Error(), "no open pull request") {
			t.Fatalf("expected no open PR error, got %v", err)
		}

		apiErr := errors.New("rate limited")
		finderErr := &fakeBranchFinder{errs: map[string]error{"org/app:feat/x": apiErr}}
		if _, err := resolveCurrentPR(context.Background(), finderErr, runOriginOnly); !errors.Is(err, apiErr) {
			t.Fatalf("expected wrapped api error, got %v", err)
		}
	})
}
