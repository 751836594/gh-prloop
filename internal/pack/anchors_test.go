package pack

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestExtractEventAnchors(t *testing.T) {
	pr := &review.Change{ChangedFiles: []string{"internal/mcppool/http_server.go", "pkg/auth/token.go"}}

	t.Run("extracts inline paths, basenames, #L ranges, and GitHub blob permalinks", func(t *testing.T) {
		ev := triage.HumanEvent{
			Author: "maint",
			Kind:   "comment",
			Body: "Please guard state in `http_server.go:540-546` and check https://github.com/org/repo/blob/deadbeef/pkg/auth/token.go#L12-L18.\n" +
				"Ignore http://localhost:8080 and example.com:443 in prose.",
		}
		anchors := ExtractEventAnchors(ev, pr)
		if len(anchors) != 2 {
			t.Fatalf("expected 2 anchors, got %+v", anchors)
		}
		if anchors[0].Path != "pkg/auth/token.go" || anchors[0].StartLine != 12 || anchors[0].EndLine != 18 {
			t.Fatalf("unexpected blob anchor: %+v", anchors[0])
		}
		if anchors[1].Path != "internal/mcppool/http_server.go" || anchors[1].StartLine != 540 || anchors[1].EndLine != 546 {
			t.Fatalf("unexpected resolved basename anchor: %+v", anchors[1])
		}
		if !HasCommentAnchors([]triage.HumanEvent{ev}, pr) {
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
		if anchors := ExtractEventAnchors(ev, pr); len(anchors) != 0 {
			t.Fatalf("expected duplicate thread anchor skipped, got %+v", anchors)
		}
	})

	t.Run("returns false for HasCommentAnchors when referenced file is not in changedFiles", func(t *testing.T) {
		ev := triage.HumanEvent{Body: "See docs/guide.md:10 for background"}
		if HasCommentAnchors([]triage.HumanEvent{ev}, pr) {
			t.Fatal("expected HasCommentAnchors=false for unmodified file")
		}
	})
}

func TestExtractGitLabPositionAnchors(t *testing.T) {
	for _, tt := range []struct {
		name string
		ev   triage.HumanEvent
		want []CodeAnchor
	}{
		{
			name: "old path absent from changed files after rename",
			ev:   triage.HumanEvent{Path: "pkg/old name.go", Line: 62, DiffSide: "old"},
			want: []CodeAnchor{{Path: "pkg/old name.go", StartLine: 62, EndLine: 62, diffSide: "old", matchExactPath: true}},
		},
		{
			name: "added line referenced again in the comment",
			ev: triage.HumanEvent{
				Path: "pkg/new.go", Line: 12, DiffSide: "new",
				Body: "See new.go:11-13 and https://gitlab.com/group/repo/-/blob/main/pkg/new.go#L12",
			},
			want: []CodeAnchor{{Path: "pkg/new.go", StartLine: 12, EndLine: 12, diffSide: "new", matchExactPath: true}},
		},
		{
			name: "old comment basename also matches the renamed file",
			ev:   triage.HumanEvent{Path: "legacy/new.go", Line: 12, DiffSide: "old", Body: "See new.go:12"},
			want: []CodeAnchor{{Path: "legacy/new.go", StartLine: 12, EndLine: 12, diffSide: "old", matchExactPath: true}},
		},
		{
			name: "outdated position with body reference",
			ev:   triage.HumanEvent{Path: "pkg/new.go", Line: 12, DiffSide: "new", Outdated: true, Body: "See pkg/new.go:12"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pr := &review.Change{Platform: review.GitLab, ChangedFiles: []string{"pkg/new.go"}}
			if got := ExtractEventAnchors(tt.ev, pr); !slices.Equal(got, tt.want) {
				t.Fatalf("anchors = %+v, want %+v", got, tt.want)
			}
			if got := HasCommentAnchors([]triage.HumanEvent{tt.ev}, pr); got != (len(tt.want) > 0) {
				t.Fatalf("HasCommentAnchors = %t", got)
			}
		})
	}
}

func TestExtractGitLabBlobAnchors(t *testing.T) {
	pr := &review.Change{Platform: review.GitLab, HeadRef: "feature/pack", ChangedFiles: []string{"pkg/new.go", "pkg/space here.go", "other/new.go"}}
	ev := triage.HumanEvent{Body: strings.Join([]string{
		"https://gitlab.example.test:8443/group/subgroup/repo/-/blob/main/pkg/space%20here.go?ref_type=heads#L5-8",
		"https://gitlab.com/group/repo/-/blob/deadbeef/pkg/new.go#L10-L12",
		"pkg/new.go:10-12 repeats the second link",
		"https://gitlab.com/group/repo/-/blob/feature/pack/pkg/new.go#L13",
		"https://gitlab.com/group/repo/-/blob/feature%2Fpack/pkg/new.go#L13",
		"https://gitlab.com/group/repo/-/blob/main/new.go#L21 points to a different path",
	}, "\n")}
	want := []CodeAnchor{
		{Path: "pkg/space here.go", StartLine: 5, EndLine: 8, diffSide: "new", matchExactPath: true},
		{Path: "pkg/new.go", StartLine: 10, EndLine: 12, diffSide: "new", matchExactPath: true},
		{Path: "pkg/new.go", StartLine: 13, EndLine: 13, diffSide: "new", matchExactPath: true},
	}
	if got := ExtractEventAnchors(ev, pr); !slices.Equal(got, want) {
		t.Fatalf("anchors = %+v, want %+v", got, want)
	}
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

func TestExtractGitLabAnchorDiffSnippet(t *testing.T) {
	const rawDiff = `diff --git a/another/old name.go b/another/old name.go
--- a/another/old name.go
+++ b/another/old name.go
@@ -62 +62 @@
-unrelated old line
+unrelated new line
diff --git "a/pkg b/old name.go" "b/pkg b/new name.go"
--- "a/pkg b/old name.go"
+++ "b/pkg b/new name.go"
@@ -60,3 +10,2 @@
 unchanged before
-old 61
-old 62
+new 11
diff --git a/pkg/deleted.go b/pkg/deleted.go
--- a/pkg/deleted.go
+++ /dev/null
@@ -7 +0,0 @@
-deleted 7
`
	for _, tt := range []struct {
		name, path, side, want string
		line                   int
	}{
		{name: "old rename side", path: "pkg b/old name.go", side: "old", line: 62, want: "-old 62"},
		{name: "new rename side", path: "pkg b/new name.go", side: "new", line: 11, want: "+new 11"},
		{name: "deleted file", path: "pkg/deleted.go", side: "old", line: 7, want: "-deleted 7"},
		{name: "no new side for deleted file", path: "pkg/deleted.go", side: "new", line: 7},
		{name: "no suffix fallback for position", path: "old name.go", side: "old", line: 62},
		{name: "no case fallback for position", path: "PKG b/old name.go", side: "old", line: 62},
		{name: "no new line at the old coordinate", path: "pkg b/new name.go", side: "new", line: 62},
		{name: "no line just outside the hunk", path: "pkg b/new name.go", side: "new", line: 12},
	} {
		t.Run(tt.name, func(t *testing.T) {
			anchor := CodeAnchor{Path: tt.path, StartLine: tt.line, EndLine: tt.line, diffSide: tt.side}
			snippet := ExtractAnchorDiffSnippet(rawDiff, anchor)
			if tt.want == "" && snippet != "" || tt.want != "" && !strings.Contains(snippet, tt.want) {
				t.Fatalf("snippet = %q, want %q", snippet, tt.want)
			}
		})
	}
}

func TestGitLabAnchorSnippetKeepsReferencedLine(t *testing.T) {
	rawDiff := "diff --git a/file.go b/file.go\n--- a/file.go\n+++ b/file.go\n@@ -100,40 +100 @@\n" +
		strings.Repeat("-removed\n", 40) + "+referenced\n"
	anchor := CodeAnchor{Path: "file.go", StartLine: 100, EndLine: 100, diffSide: "new"}
	if got := ExtractAnchorDiffSnippet(rawDiff, anchor); !strings.Contains(got, "+referenced") {
		t.Fatalf("snippet lost the referenced line: %q", got)
	}
}

func TestAmbiguousProseAnchor(t *testing.T) {
	ev := triage.HumanEvent{Body: "See shared.go:10"}
	pr := &review.Change{ChangedFiles: []string{"first/shared.go", "second/shared.go"}}
	if got := ExtractEventAnchors(ev, pr); len(got) != 0 {
		t.Fatalf("ambiguous anchors = %+v", got)
	}
	const first = "diff --git a/first/shared.go b/first/shared.go\n@@ -10 +10 @@\n-first old\n+first new\n"
	const second = "diff --git a/second/shared.go b/second/shared.go\n@@ -10 +10 @@\n-second old\n+second new\n"
	anchor := CodeAnchor{Path: "shared.go", StartLine: 10, EndLine: 10}
	if got := ExtractAnchorDiffSnippet(first+second, anchor); got != "" {
		t.Fatalf("ambiguous snippet = %q", got)
	}
	const exact = "diff --git a/shared.go b/shared.go\n@@ -10 +10 @@\n-exact old\n+exact new\n"
	if got := ExtractAnchorDiffSnippet(first+second+exact, anchor); !strings.Contains(got, "+exact new") {
		t.Fatalf("expected exact match, got %q", got)
	}
	anchors := ExtractEventAnchors(ev, &review.Change{ChangedFiles: []string{"shared.go", "first/shared.go"}})
	if len(anchors) != 1 {
		t.Fatalf("expected one exact anchor, got %+v", anchors)
	}
	if got := ExtractAnchorDiffSnippet(first, anchors[0]); got != "" {
		t.Fatalf("picked a suffix match for an omitted file: %q", got)
	}
}
