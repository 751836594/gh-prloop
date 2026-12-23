package prloop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
)

func TestInboxGroupByRepoTextAndMarkdown(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo:           "org/alpha",
				RepoStars:      1200,
				Number:         10,
				Title:          "fix(cli): resolve merge conflict",
				BaseRef:        "main",
				URL:            "https://github.com/org/alpha/pull/10",
				Mergeable:      "CONFLICTING",
				HeadCommitDate: t0,
				UpdatedAt:      t0,
			},
			{
				Repo:           "org/alpha",
				RepoStars:      1200,
				Number:         11,
				Title:          "fix(cli): respond to reviewer",
				URL:            "https://github.com/org/alpha/pull/11",
				Mergeable:      "MERGEABLE",
				HeadCommitDate: t0.Add(-2 * time.Hour),
				UpdatedAt:      t0.Add(-time.Hour),
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maintainer"}, Body: "Could you rename this helper?", CreatedAt: t0.Add(-time.Hour)},
				},
			},
			{
				Repo:           "org/mega",
				RepoStars:      33900,
				Number:         99,
				Title:          "fix(core): approved ready PR",
				URL:            "https://github.com/org/mega/pull/99",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "APPROVED",
				CIState:        "SUCCESS",
				HeadCommitDate: t0.Add(-24 * time.Hour),
				UpdatedAt:      t0.Add(-24 * time.Hour),
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return t.TempDir(), nil }
	h.app.now = func() time.Time { return t0.Add(time.Hour) }

	// Default actionable view grouped by repo: org/alpha shows both #11 and #10 under one repo heading.
	if code := h.app.run(context.Background(), []string{"inbox", "--group-by", "repo", "--no-color"}); code != 0 {
		t.Fatalf("inbox --group-by repo failed (code=%d): %s", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{"● org/alpha (2)", "#11", "#10", "[ACTION_REQUIRED]", "[CONFLICTING]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in repo-grouped output:\n%s", want, out)
		}
	}
	if strings.Contains(out, "● org/mega") {
		t.Fatalf("expected APPROVED repo to stay hidden without --all:\n%s", out)
	}

	// With --all --sort stars, org/mega (★33.9k) ranks ahead of org/alpha (★1.2k).
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--group-by", "repo", "--all", "--sort", "stars", "--no-color"}); code != 0 {
		t.Fatalf("inbox --group-by repo --all --sort stars failed (code=%d): %s", code, h.stderr.String())
	}
	starsOut := h.stdout.String()
	megaIdx := strings.Index(starsOut, "● org/mega (1)")
	alphaIdx := strings.Index(starsOut, "● org/alpha (2)")
	if megaIdx == -1 || alphaIdx == -1 || megaIdx > alphaIdx {
		t.Fatalf("expected org/mega before org/alpha under --sort stars:\n%s", starsOut)
	}
	if !strings.Contains(starsOut, "★33.9k") || !strings.Contains(starsOut, "★1.2k") {
		t.Fatalf("expected compact star badges in repo subtitles:\n%s", starsOut)
	}

	// Markdown format works with --group-by repo --lang zh.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--group-by", "repo", "--all", "--format", "md", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("inbox --group-by repo --format md failed (code=%d): %s", code, h.stderr.String())
	}
	mdOut := h.stdout.String()
	for _, want := range []string{"## org/alpha (2)", "## org/mega (1)", "`ACTION_REQUIRED`", "`CONFLICTING`", "`APPROVED`"} {
		if !strings.Contains(mdOut, want) {
			t.Fatalf("expected %q in repo-grouped markdown:\n%s", want, mdOut)
		}
	}
}

func TestInboxGroupByValidation(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return t.TempDir(), nil }

	if code := h.app.run(context.Background(), []string{"inbox", "--group-by", "owner"}); code != 2 {
		t.Fatalf("expected exit 2 for invalid --group-by, got %d", code)
	}
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--group-by", "repo", "--changes"}); code != 2 {
		t.Fatalf("expected exit 2 for --group-by repo --changes, got %d", code)
	}
	if !strings.Contains(h.stderr.String(), "--changes") {
		t.Fatalf("expected conflict error mentioning --changes, got %q", h.stderr.String())
	}
}
