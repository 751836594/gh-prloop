package prloop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func TestFilterMatchingChanges(t *testing.T) {
	prs := []review.Change{
		{
			Repo: "org/cli", Number: 12, Title: "Fix [Parser] warnings",
			HeadRef: "feature/Shared", Body: "private details", BaseRef: "target-only",
		},
		{
			Platform: review.GitLab, Repo: "org/team/project", Number: 3,
			Title: "Update docs", HeadRef: "feature/shared-docs",
		},
	}
	for _, tc := range []struct {
		name, query string
		want        []string
	}{
		{"pull request reference", "ORG/CLI#12", []string{"org/cli#12"}},
		{"merge request reference", "TEAM/PROJECT!3", []string{"org/team/project!3"}},
		{"project path", "ORG/TEAM", []string{"org/team/project!3"}},
		{"title", "[pARSer]", []string{"org/cli#12"}},
		{"source branches in input order", "FEATURE/SHARED", []string{"org/cli#12", "org/team/project!3"}},
		{"literal substring", "fix .*", nil},
		{"body excluded", "private details", nil},
		{"target branch excluded", "target-only", nil},
		{"empty query", "", []string{"org/cli#12", "org/team/project!3"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := slices.Clone(prs)
			var refs []string
			for _, pr := range filterMatchingChanges(input, tc.query) {
				refs = append(refs, pr.Ref())
			}
			if !slices.Equal(refs, tc.want) {
				t.Errorf("filterMatchingChanges with %q returned %v, want %v", tc.query, refs, tc.want)
			}
			if !reflect.DeepEqual(input, prs) {
				t.Error("filterMatchingChanges modified its input")
			}
		})
	}
}

func TestInboxMatchReusesUnfilteredCache(t *testing.T) {
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{Repo: "org/cli", Number: 1, Title: "Improve parser"},
			{Repo: "org/web", Number: 2, HeadRef: "feature/asset-cleanup"},
		},
	}
	h := newTestHarness(svc, nil)
	dir := t.TempDir()
	h.app.configDir = func() (string, error) { return dir, nil }

	// Populate the cache through a filtered request, then read it with and without filters.
	for _, tc := range []struct {
		query string
		want  []int
	}{
		{"ASSET", []int{2}},
		{"", []int{1, 2}},
		{"PARSER", []int{1}},
		{"missing", nil},
	} {
		args := []string{"inbox", "--platform=github", "--cache=1m", "--json"}
		if tc.query != "" {
			args = append(args, "--match", tc.query)
		}
		var triaged []triage.TriagedPR
		if err := json.Unmarshal([]byte(h.followUp(t, args...)), &triaged); err != nil || triaged == nil {
			t.Fatalf("expected JSON array for query %q: %v", tc.query, err)
		}
		var numbers []int
		for _, item := range triaged {
			numbers = append(numbers, item.PR.Number)
		}
		slices.Sort(numbers)
		if !slices.Equal(numbers, tc.want) {
			t.Errorf("inbox with query %q returned PRs %v, want %v", tc.query, numbers, tc.want)
		}
	}
	if svc.listCalls != 1 {
		t.Errorf("inbox made %d service calls across all runs, want 1", svc.listCalls)
	}
}

func TestInboxSortExcludeRepoAndStale(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	prs := []github.PullRequest{
		{
			Repo: "small/lib", RepoStars: 120, Number: 1, Title: "recent small",
			Mergeable: "MERGEABLE", CIState: "SUCCESS",
			UpdatedAt: now.Add(-2 * 24 * time.Hour), HeadCommitDate: now.Add(-2 * 24 * time.Hour),
		},
		{
			Repo: "big/project", RepoStars: 15400, Number: 2, Title: "older big repo",
			Mergeable: "MERGEABLE", CIState: "SUCCESS",
			UpdatedAt: now.Add(-20 * 24 * time.Hour), HeadCommitDate: now.Add(-20 * 24 * time.Hour),
		},
		{
			Repo: "noisy/service", RepoStars: 99999, Number: 3, Title: "ignored by config",
			Mergeable: "MERGEABLE", CIState: "SUCCESS",
			UpdatedAt: now.Add(-30 * 24 * time.Hour), HeadCommitDate: now.Add(-30 * 24 * time.Hour),
		},
		{
			Repo: "vendor/tool", RepoStars: 500, Number: 4, Title: "excluded by wildcard",
			Mergeable: "MERGEABLE", CIState: "SUCCESS",
			UpdatedAt: now.Add(-40 * 24 * time.Hour), HeadCommitDate: now.Add(-40 * 24 * time.Hour),
		},
	}

	cfgDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfgDir, "config.json"), []byte(`{"ignoreRepos":["noisy/service"]}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}

	svc := &fakeService{viewer: "me", openPRs: prs}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return cfgDir, nil }
	h.app.now = func() time.Time { return now }

	// 1. --sort stars + --exclude-repo wildcard + config ignoreRepos.
	if code := h.app.run(context.Background(), []string{
		"inbox", "--all", "--sort", "stars", "--exclude-repo", "vendor/*", "--json",
	}); code != 0 {
		t.Fatalf("inbox --sort stars failed (code=%d): %s", code, h.stderr.String())
	}
	var sorted []triage.TriagedPR
	if err := json.Unmarshal(h.stdout.Bytes(), &sorted); err != nil {
		t.Fatalf("unmarshal json: %v", err)
	}
	if len(sorted) != 2 || sorted[0].PR.Repo != "big/project" || sorted[1].PR.Repo != "small/lib" {
		t.Fatalf("expected [big/project, small/lib], got %+v", sorted)
	}

	// 2. --sort stars text & md output include compact star badge.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--all", "--sort", "stars", "--no-color"}); code != 0 {
		t.Fatalf("inbox text --sort stars failed: %d", code)
	}
	if !strings.Contains(h.stdout.String(), "★15.4k") {
		t.Fatalf("expected star badge in text output:\n%s", h.stdout.String())
	}

	// 3. --stale 14d automatically shows waiting buckets sorted oldest-first and filters out recent PRs.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{
		"inbox", "--stale", "14d", "--exclude-repo", "vendor/*", "--no-color",
	}); code != 0 {
		t.Fatalf("inbox --stale failed (code=%d): %s", code, h.stderr.String())
	}
	staleOut := h.stdout.String()
	if !strings.Contains(staleOut, "big/project#2") || strings.Contains(staleOut, "small/lib#1") {
		t.Fatalf("unexpected --stale 14d output:\n%s", staleOut)
	}

	// 4. Filtering all open PRs out via --stale reports active-filter mismatch instead of "no open PRs".
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{
		"inbox", "--stale", "90d", "--no-color",
	}); code != 0 {
		t.Fatalf("inbox --stale 90d failed (code=%d): %s", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "No PRs matched the active filters.") {
		t.Fatalf("expected active-filter empty state, got:\n%s", h.stdout.String())
	}
}

func TestInboxSortAndStaleValidation(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	for _, args := range [][]string{
		{"inbox", "--sort", "bogus"},
		{"inbox", "--stale", "not-a-duration"},
		{"inbox", "--stale", "14d", "--changes"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), args); code != 2 {
			t.Fatalf("args %v expected exit 2, got %d (stderr=%q)", args, code, h.stderr.String())
		}
	}
}
