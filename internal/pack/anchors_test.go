package pack

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestExtractEventAnchors(t *testing.T) {
	changed := []string{"internal/mcppool/http_server.go", "pkg/auth/token.go"}

	t.Run("extracts inline paths, basenames, #L ranges, and GitHub blob permalinks", func(t *testing.T) {
		ev := triage.HumanEvent{
			Author: "maint",
			Kind:   "comment",
			Body: strings.Join([]string{
				"Please guard state in `http_server.go:540-546` and check https://github.com/org/repo/blob/deadbeef/pkg/auth/token.go#L12-L18.",
				"Ignore http://localhost:8080 and example.com:443 in prose.",
			}, "\n"),
		}
		anchors := ExtractEventAnchors(ev, changed)
		if len(anchors) != 2 {
			t.Fatalf("expected 2 anchors, got %+v", anchors)
		}
		if anchors[0].Path != "pkg/auth/token.go" || anchors[0].StartLine != 12 || anchors[0].EndLine != 18 {
			t.Fatalf("unexpected blob anchor: %+v", anchors[0])
		}
		if anchors[1].Path != "internal/mcppool/http_server.go" || anchors[1].StartLine != 540 || anchors[1].EndLine != 546 {
			t.Fatalf("unexpected resolved basename anchor: %+v", anchors[1])
		}
		if !HasCommentAnchors([]triage.HumanEvent{ev}, changed) {
			t.Fatal("expected HasCommentAnchors=true")
		}
	})

	t.Run("skips duplicate anchor already covered by inline review DiffHunk", func(t *testing.T) {
		ev := triage.HumanEvent{
			Author:   "rev",
			Kind:     "thread",
			Path:     "pkg/auth/token.go",
			Line:     15,
			DiffHunk: "@@ -10,2 +10,6 @@\n+foo",
			Body:     "Look at pkg/auth/token.go:15 here",
		}
		if anchors := ExtractEventAnchors(ev, changed); len(anchors) != 0 {
			t.Fatalf("expected duplicate thread anchor skipped, got %+v", anchors)
		}
	})

	t.Run("returns false for HasCommentAnchors when referenced file is not in changedFiles", func(t *testing.T) {
		ev := triage.HumanEvent{Body: "See docs/guide.md:10 for background"}
		if HasCommentAnchors([]triage.HumanEvent{ev}, changed) {
			t.Fatal("expected HasCommentAnchors=false for unmodified file")
		}
	})
}

func TestExtractAnchorDiffSnippetAndRender(t *testing.T) {
	rawDiff := strings.Join([]string{
		"diff --git a/pkg/auth/token.go b/pkg/auth/token.go",
		"--- a/pkg/auth/token.go",
		"+++ b/pkg/auth/token.go",
		"@@ -10,4 +10,7 @@ func Parse(raw string) error {",
		" \tif raw == \"\" {",
		" \t\treturn nil",
		" \t}",
		"-\treturn oldParse(raw)",
		"+\tif strings.Contains(raw, \"/\") {",
		"+\t\treturn parseToken68(raw)",
		"+\t}",
		"+\treturn oldParse(raw)",
		" }",
	}, "\n")

	snippet := ExtractAnchorDiffSnippet(rawDiff, CodeAnchor{Path: "pkg/auth/token.go", StartLine: 14, EndLine: 16})
	if !strings.Contains(snippet, "@@ -10,4 +10,7 @@") || !strings.Contains(snippet, "+\t\treturn parseToken68(raw)") {
		t.Fatalf("unexpected snippet:\n%s", snippet)
	}
	if empty := ExtractAnchorDiffSnippet(rawDiff, CodeAnchor{Path: "pkg/auth/token.go", StartLine: 200, EndLine: 205}); empty != "" {
		t.Fatalf("expected empty snippet for non-overlapping lines, got:\n%s", empty)
	}

	// RenderMarkdown attaches referenced diff context inline without dumping full ## Current PR Diff.
	item := triage.TriagedPR{
		PR: github.PullRequest{
			Repo: "org/app", Number: 12, Title: "fix: token68",
			ChangedFiles: []string{"pkg/auth/token.go"},
		},
		Bucket: triage.BucketActionRequired,
		Reason: "new comment from @maint",
		UnaddressedFeedback: []triage.HumanEvent{
			{
				Time:   time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC),
				Author: "maint",
				Kind:   "comment",
				Body:   "Please tighten edge case in token.go:14-16",
			},
		},
	}

	md := RenderMarkdown(item, Options{IncludeDiff: false, DiffText: rawDiff})
	if !strings.Contains(md, "Referenced diff context (`pkg/auth/token.go:14-16`)") || !strings.Contains(md, "parseToken68") {
		t.Fatalf("expected inline anchor snippet in markdown:\n%s", md)
	}
	if strings.Contains(md, "## Current PR Diff") {
		t.Fatalf("did not expect full diff section when IncludeDiff=false:\n%s", md)
	}

	mdDisabled := RenderMarkdown(item, Options{IncludeDiff: false, DiffText: rawDiff, DisableAnchors: true})
	if strings.Contains(mdDisabled, "Referenced diff context") {
		t.Fatalf("expected anchors suppressed when DisableAnchors=true:\n%s", mdDisabled)
	}
}
