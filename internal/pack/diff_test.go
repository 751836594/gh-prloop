package pack

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/gitlab"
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

func TestParseDiffFileStatsAndFileFilters(t *testing.T) {
	multiDiff := strings.Join([]string{
		"diff --git a/go.sum b/go.sum",
		"--- a/go.sum",
		"+++ b/go.sum",
		"+mod v1.0.0 h1:abc=",
		"diff --git a/internal/mcppool/http_server.go b/internal/mcppool/http_server.go",
		"--- a/internal/mcppool/http_server.go",
		"+++ b/internal/mcppool/http_server.go",
		"@@ -1,2 +1,3 @@",
		"-oldLine()",
		"+newLine1()",
		"+newLine2()",
		"diff --git a/internal/mcppool/http_server_test.go b/internal/mcppool/http_server_test.go",
		"--- a/internal/mcppool/http_server_test.go",
		"+++ b/internal/mcppool/http_server_test.go",
		"+func TestNew(t *testing.T) {}",
		"",
	}, "\n")

	sections := splitDiffSections(multiDiff)
	stats := buildFileStatsMap(nil, sections)
	if got := stats["internal/mcppool/http_server.go"]; got.additions != 2 || got.deletions != 1 {
		t.Fatalf("unexpected http_server.go stats: %+v", got)
	}

	// Basename filter matches targeted file and excludes sibling files.
	byBase := filterDiff(sections, 0, []string{"http_server.go"}, nil)
	if !strings.Contains(byBase.content, "newLine1()") || strings.Contains(byBase.content, "http_server_test.go") {
		t.Fatalf("unexpected basename filtered diff:\n%s", byBase.content)
	}

	// Explicit --file filter allows inspecting a lockfile when requested directly.
	explicitLock := filterDiff(sections, 0, []string{"./go.sum"}, nil)
	if !strings.Contains(explicitLock.content, "mod v1.0.0") || len(explicitLock.skippedNoisy) != 0 {
		t.Fatalf("expected explicit go.sum filter to include go.sum:\n%+v", explicitLock)
	}

	// Unmatched filter flags unmatchedFilter and renders clear message.
	item := triage.TriagedPR{
		PR: github.PullRequest{
			Repo:         "org/app",
			Number:       99,
			Title:        "big PR",
			ChangedFiles: []string{"internal/mcppool/http_server.go", "internal/mcppool/http_server_test.go"},
		},
		Bucket: triage.BucketActionRequired,
	}
	unmatched := RenderMarkdown(item, Options{IncludeDiff: true, DiffText: multiDiff, FileFilters: []string{"nope.go"}})
	if !strings.Contains(unmatched, "No diff sections matched `--file` filter") {
		t.Fatalf("expected unmatched filter notice:\n%s", unmatched)
	}

	// Truncating multi-file diff annotates Changed Files with (+add/-del) and lists omitted files.
	capped := RenderMarkdown(item, Options{IncludeDiff: true, DiffText: multiDiff, MaxDiffLines: 5})
	for _, want := range []string{
		"- `internal/mcppool/http_server.go` (+2/-1)",
		"- `internal/mcppool/http_server_test.go` (+1/-0)",
		"Omitted file(s) after line cap*: `internal/mcppool/http_server_test.go`",
	} {
		if !strings.Contains(capped, want) {
			t.Errorf("capped markdown missing %q:\n%s", want, capped)
		}
	}
}

func TestGitLabUnifiedDiffUsesPackFiltersAndStats(t *testing.T) {
	const (
		filePath = "src b/new name.go"
		binary   = "src/icon.png"
		lockfile = "web/package-lock.json"
	)
	diff, warnings := gitlab.UnifiedDiff([]gitlab.Diff{
		{NewPath: lockfile, Patch: "@@ -0,0 +1 @@\n+lockfile\n"},
		{OldPath: "src b/old name.go", NewPath: filePath, RenamedFile: true, Patch: "@@ -1 +1 @@\n--- old\n+++ new\n"},
		{NewPath: binary, Patch: "Binary files a/src/icon.png and b/src/icon.png differ\n"},
	})
	if len(warnings) != 0 {
		t.Fatalf("unexpected diff warnings: %v", warnings)
	}
	sections := splitDiffSections(diff)
	stats := buildFileStatsMap(nil, sections)
	if len(stats) != 3 || stats[filePath] != (diffFileStats{additions: 1, deletions: 1}) || stats[binary] != (diffFileStats{}) {
		t.Fatalf("unexpected GitLab diff stats: %+v", stats)
	}
	for _, filter := range []string{filePath, "new name.go"} {
		result := filterDiff(sections, 0, []string{filter}, nil)
		if result.unmatchedFilter || len(splitDiffSections(result.content)) != 1 || extractDiffFilePath(result.content) != filePath {
			t.Errorf("filter %q did not select %q: %+v", filter, filePath, result)
		}
	}
	capped := filterDiff(sections, 6, nil, nil)
	if capped.truncatedLines != 2 || len(capped.omittedFiles) != 1 || capped.omittedFiles[0] != binary ||
		len(capped.skippedNoisy) != 1 || capped.skippedNoisy[0] != lockfile {
		t.Errorf("unexpected capped GitLab diff: %+v", capped)
	}
}

func TestExtractDiffFilePathMixedQuoting(t *testing.T) {
	tests := []struct{ header, path string }{
		{`diff --git "a/old b/name.go" b/new name.go`, "new name.go"},
		{`diff --git a/old name.go "b/new b/name.go"`, "new b/name.go"},
		{`diff --git a/old.go "b/pr\303\251nom.go"`, "prénom.go"},
	}
	for _, tt := range tests {
		if got := extractDiffFilePath(tt.header); got != tt.path {
			t.Errorf("extractDiffFilePath(%q) = %q, want %q", tt.header, got, tt.path)
		}
	}
}
