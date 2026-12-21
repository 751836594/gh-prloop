package pack

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestTrimDiffHunk(t *testing.T) {
	t.Run("keeps short hunk intact", func(t *testing.T) {
		hunk := "@@ -10,3 +10,4 @@ func parse()\n a()\n+b()\n c()\n"
		got := trimDiffHunk(hunk, 10)
		if got != strings.TrimRight(hunk, "\n") {
			t.Fatalf("unexpected short hunk: %q", got)
		}
	})

	t.Run("preserves header and trailing lines when hunk exceeds limit", func(t *testing.T) {
		lines := []string{
			"@@ -1,20 +1,20 @@ func demo()",
			" line1",
			" line2",
			" line3",
			" line4",
			"+line5",
			"+line6",
		}
		got := trimDiffHunk(strings.Join(lines, "\n"), 4)
		want := strings.Join([]string{
			"@@ -1,20 +1,20 @@ func demo()",
			"...",
			" line4",
			"+line5",
			"+line6",
		}, "\n")
		if got != want {
			t.Fatalf("got:\n%s\nwant:\n%s", got, want)
		}
	})

	t.Run("handles blank hunk and headerless hunk", func(t *testing.T) {
		if got := trimDiffHunk("  \n ", 5); got != "" {
			t.Fatalf("expected empty hunk, got %q", got)
		}
		if got := trimDiffHunk("a\nb\nc\nd", 2); got != "c\nd" {
			t.Fatalf("got %q, want c\\nd", got)
		}
	})
}

func TestFilterAndCapDiff(t *testing.T) {
	sample := strings.Join([]string{
		"diff --git a/go.sum b/go.sum",
		"index 111..222 100644",
		"+example.com/mod v1.0.0 h1:abc=",
		"diff --git a/pkg/auth.go b/pkg/auth.go",
		"--- a/pkg/auth.go",
		"+++ b/pkg/auth.go",
		"@@ -1,2 +1,3 @@",
		" package auth",
		"+var ok = true",
		"diff --git a/web/bundle.min.js b/web/bundle.min.js",
		"+!function(){}()",
		"",
	}, "\n")

	t.Run("skips lockfiles and generated files while keeping code diff", func(t *testing.T) {
		filtered, skipped, truncated := filterAndCapDiff(sample, 0)
		if truncated != 0 {
			t.Fatalf("expected 0 truncated, got %d", truncated)
		}
		if len(skipped) != 2 || skipped[0] != "go.sum" || skipped[1] != "web/bundle.min.js" {
			t.Fatalf("unexpected skipped files: %v", skipped)
		}
		if !strings.Contains(filtered, "pkg/auth.go") || strings.Contains(filtered, "go.sum") || strings.Contains(filtered, "bundle.min.js") {
			t.Fatalf("unexpected filtered diff:\n%s", filtered)
		}
	})

	t.Run("caps remaining diff lines when maxLines is set", func(t *testing.T) {
		filtered, _, truncated := filterAndCapDiff(sample, 3)
		if truncated != 3 {
			t.Fatalf("expected 3 truncated lines, got %d (filtered=%q)", truncated, filtered)
		}
		if len(strings.Split(filtered, "\n")) != 3 {
			t.Fatalf("expected 3 lines, got %q", filtered)
		}
	})
}

func TestRenderMarkdownDiffHunkAndFilteredDiff(t *testing.T) {
	item := triage.TriagedPR{
		PR: github.PullRequest{
			Repo:   "org/app",
			Number: 12,
			Title:  "fix: parser",
		},
		Bucket: triage.BucketActionRequired,
		Reason: "new feedback from @rev on src/parser.ts",
		UnaddressedFeedback: []triage.HumanEvent{
			{
				Time:     time.Date(2026, 12, 21, 1, 50, 0, 0, time.UTC),
				Author:   "rev",
				Kind:     "thread",
				Path:     "src/parser.ts",
				Line:     42,
				DiffHunk: "@@ -40,2 +40,3 @@\n const x = 1;\n+const y = 2;",
				Body:     "handle empty token",
			},
		},
	}

	diffText := "diff --git a/package-lock.json b/package-lock.json\n+noise\ndiff --git a/src/parser.ts b/src/parser.ts\n+line1\n+line2\n+line3\n"
	out := RenderMarkdown(item, Options{IncludeDiff: true, DiffText: diffText, MaxDiffLines: 2})
	for _, want := range []string{
		"```diff\n@@ -40,2 +40,3 @@\n const x = 1;\n+const y = 2;\n```",
		"Skipped lockfile/generated diff(s)*: `package-lock.json`",
		"diff truncated (2 more lines omitted; pass `--max-diff-lines=0` for full diff)",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("markdown missing %q:\n%s", want, out)
		}
	}

	onlyLockfile := RenderMarkdown(item, Options{
		IncludeDiff:  true,
		DiffText:     "diff --git a/go.sum b/go.sum\n+mod v1\n",
		MaxDiffLines: 400,
	})
	if !strings.Contains(onlyLockfile, "No non-generated diff lines remaining") {
		t.Fatalf("expected empty remaining diff notice:\n%s", onlyLockfile)
	}
}
