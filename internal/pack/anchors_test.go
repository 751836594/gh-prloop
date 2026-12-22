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

	t.Run("keeps GitHub Markdown link and label anchors", func(t *testing.T) {
		ev := triage.HumanEvent{Body: "[pkg/auth/token.go:8](https://github.com/org/repo/blob/deadbeef/pkg/auth/token.go#L12)"}
		want := []CodeAnchor{
			{Path: "pkg/auth/token.go", StartLine: 12, EndLine: 12, matchExactPath: true},
			{Path: "pkg/auth/token.go", StartLine: 8, EndLine: 8, matchExactPath: true},
		}
		if got := ExtractEventAnchors(ev, pr); !slices.Equal(got, want) {
			t.Fatalf("anchors = %+v, want %+v", got, want)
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
				Body: "See new.go:11-13 and https://gitlab.example.test/group/repo/-/blob/topic/pkg/new.go#L12",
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
			pr := &review.Change{
				Platform: review.GitLab, URL: "https://gitlab.example.test/group/repo/-/merge_requests/12",
				Repo: "group/repo", HeadRepo: "group/repo", HeadRef: "topic", BaseRef: "main", ChangedFiles: []string{"pkg/new.go"},
			}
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
	const (
		origin     = "https://gitlab.example.test:8443"
		target     = "group/subgroup/repo"
		source     = "dev/forks/repo"
		head       = "0123456789abcdef0123456789abcdef01234567"
		targetBlob = origin + "/" + target + "/-/blob/"
		sourceBlob = origin + "/" + source + "/-/blob/"
	)
	mr := review.Change{
		Platform: review.GitLab, URL: origin + "/" + target + "/-/merge_requests/12",
		Repo: target, HeadRepo: source, HeadRef: "feature/pack", BaseRef: "main", HeadSHA: head,
		ChangedFiles: []string{"pkg/new.go", "pkg/space here.go"},
	}
	sameProject, sameBranch, noOrigin := mr, mr, mr
	sameProject.HeadRepo = target
	sameBranch.BaseRef = mr.HeadRef
	noOrigin.URL = ""
	for _, tt := range []struct {
		name, url, wantPath string
		pr                  *review.Change
	}{
		{name: "same project branch", url: targetBlob + "feature/pack/pkg/new.go", wantPath: "pkg/new.go", pr: &sameProject},
		{name: "matching branch names across fork", url: sourceBlob + "feature/pack/pkg/new.go", wantPath: "pkg/new.go", pr: &sameBranch},
		{name: "encoded ref and file", url: origin + "/dev/forks/%72epo/-/blob/feature%2fpack/pkg/space%20here.go?ref_type=heads", wantPath: "pkg/space here.go"},
		{name: "exact head commit on target project", url: targetBlob + head + "/pkg/new.go", wantPath: "pkg/new.go"},
		{name: "target branch", url: targetBlob + "main/pkg/new.go", pr: &sameProject},
		{name: "head branch on wrong side of fork", url: targetBlob + "feature/pack/pkg/new.go"},
		{name: "other project with inline-looking query", url: origin + "/other/subgroup/repo/-/blob/feature/pack/pkg/new.go?path=pkg/new.go"},
		{name: "other instance", url: "https://other.example.test:8443/" + source + "/-/blob/" + head + "/pkg/new.go"},
		{name: "GitHub link on GitLab", url: "https://github.com/group/repo/blob/topic/pkg/new.go"},
		{name: "other port", url: "https://gitlab.example.test:9443/" + source + "/-/blob/feature/pack/pkg/new.go"},
		{name: "unknown instance", url: sourceBlob + "feature/pack/pkg/new.go", pr: &noOrigin},
		{name: "historical commit", url: sourceBlob + "deadbeef/pkg/new.go"},
		{name: "tag with head branch name", url: sourceBlob + "feature/pack/pkg/new.go?ref_type=tags"},
		{name: "encoded slash within ref", url: sourceBlob + "feature%2Fpack%2Fpkg/new.go"},
		{name: "basename alone does not match", url: sourceBlob + "feature/pack/new.go"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pr := tt.pr
			if pr == nil {
				pr = &mr
			}
			ev := triage.HumanEvent{Body: "See " + tt.url + "#L10-L12"}
			var want []CodeAnchor
			if tt.wantPath != "" {
				want = []CodeAnchor{{Path: tt.wantPath, StartLine: 10, EndLine: 12, diffSide: newDiffSide, matchExactPath: true}}
			}
			if got := ExtractEventAnchors(ev, pr); !slices.Equal(got, want) {
				t.Fatalf("anchors = %+v, want %+v", got, want)
			}
			if got := HasCommentAnchors([]triage.HumanEvent{ev}, pr); got != (len(want) > 0) {
				t.Fatalf("HasCommentAnchors = %t", got)
			}
		})
	}
}

func TestGitLabBlobOrigin(t *testing.T) {
	const origin = "https://gitlab.example.test"
	const httpOrigin = "http://gitlab.example.test"
	for _, tt := range []struct {
		page, blob string
		want       bool
	}{
		{origin, origin + ":443", true},
		{origin + ":443", origin, true},
		{origin, origin + ":8443", false},
		{origin, httpOrigin, false},
		{httpOrigin, httpOrigin, true},
		{httpOrigin, httpOrigin + ":443", false},
	} {
		mr := &review.Change{
			Platform: review.GitLab, URL: tt.page + "/group/project/-/merge_requests/12",
			HeadRepo: "group/project", HeadRef: "topic", ChangedFiles: []string{"pkg/foo.go"},
		}
		ev := triage.HumanEvent{Body: tt.blob + "/group/project/-/blob/topic/pkg/foo.go#L8"}
		if got := HasCommentAnchors([]triage.HumanEvent{ev}, mr); got != tt.want {
			t.Errorf("page %s, blob %s: HasCommentAnchors = %t, want %t", tt.page, tt.blob, got, tt.want)
		}
	}
}

func TestExtractGitLabMarkdownBlobAnchors(t *testing.T) {
	const (
		origin       = "https://gitlab.example.test"
		projectPath  = "/group/project"
		blob         = origin + projectPath + "/-/blob/"
		label        = "pkg/foo.go:8"
		rejectedPath = "/other/project/-/blob/main/pkg/foo.go#L8"
		rejectedURL  = origin + rejectedPath
		rejectedLink = "[" + label + "](" + rejectedURL + ")"
		reference    = "[" + label + "][src]"
		validPath    = projectPath + "/-/blob/topic/pkg/bar.go#L15-L17"
		validURL     = origin + validPath
	)
	mr := &review.Change{
		Platform: review.GitLab, URL: origin + projectPath + "/-/merge_requests/12",
		Repo: "group/project", HeadRepo: "group/project", HeadRef: "topic", BaseRef: "main",
		HeadSHA: "0123456789abcdef0123456789abcdef01234567", ChangedFiles: []string{"pkg/foo.go", "pkg/bar.go"},
	}
	fromLink := CodeAnchor{Path: "pkg/bar.go", StartLine: 15, EndLine: 17, diffSide: newDiffSide, matchExactPath: true}
	fromProse := CodeAnchor{Path: "pkg/foo.go", StartLine: 8, EndLine: 8, matchExactPath: true}
	for _, tt := range []struct {
		name, body string
		want       []CodeAnchor
	}{
		{name: "other project", body: rejectedLink},
		{name: "link with title", body: "[" + label + "](" + rejectedURL + ` "old implementation")`},
		{name: "GitHub link on GitLab", body: "[" + label + "](https://github.com/org/repo/blob/main/pkg/foo.go#L8)"},
		{name: "historical commit", body: "[" + label + "](" + blob + "deadbeef/pkg/foo.go#L8)"},
		{name: "target branch", body: "[" + label + "](" + blob + "main/pkg/foo.go#L8)"},
		{name: "file link without line", body: "[" + label + "](" + blob + "topic/pkg/foo.go)"},
		{name: "label also appears in prose", body: rejectedLink + " and `" + label + "`", want: []CodeAnchor{fromProse}},
		{name: "destination supplies path and lines", body: "[" + label + "](" + validURL + ")", want: []CodeAnchor{fromLink}},
		{name: "target title is not an anchor", body: "[" + label + "](<" + validURL + `> "see pkg/foo.go:8")`, want: []CodeAnchor{fromLink}},
		{name: "URL in label", body: "[" + validURL + "](" + rejectedURL + ")"},
		{name: "relative link to another project", body: "[" + label + "](" + rejectedPath + ")"},
		{name: "relative link to the head branch", body: "[" + label + "](" + validPath + ") and `" + label + "`", want: []CodeAnchor{fromLink, fromProse}},
		{name: "path relative to the MR page", body: "[" + label + "](../blob/topic/pkg/bar.go#L15-L17)", want: []CodeAnchor{fromLink}},
		{name: "relative target without a blob path", body: "[" + label + "](pkg/foo.go#L8)"},
		{name: "unreadable link beside prose", body: "[pkg/foo.go:9](" + validPath + " invalid title) and " + label, want: []CodeAnchor{fromProse}},
		{name: "reference link to another project", body: reference + "\n\n[src]: " + rejectedURL},
		{name: "reference link with relative target", body: reference + "\n\n[SRC]: <" + validPath + `> "current code"`, want: []CodeAnchor{fromLink}},
		{name: "reference target on the following line", body: reference + "\n\n[src]:\n  " + validPath, want: []CodeAnchor{fromLink}},
		{name: "collapsed reference link", body: "[" + label + "][]\n\n[" + label + "]: " + validURL, want: []CodeAnchor{fromLink}},
		{name: "shortcut reference link", body: "[" + label + "]\n\n[" + label + "]: " + validURL, want: []CodeAnchor{fromLink}},
		{name: "missing reference definition", body: reference},
		{name: "unused reference definition", body: "[src]: " + validURL},
		{name: "bracketed prefix in prose", body: "[review]: see " + label, want: []CodeAnchor{fromProse}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ev := triage.HumanEvent{Body: tt.body}
			if got := ExtractEventAnchors(ev, mr); !slices.Equal(got, tt.want) {
				t.Fatalf("anchors = %+v, want %+v", got, tt.want)
			}
			if got := HasCommentAnchors([]triage.HumanEvent{ev}, mr); got != (len(tt.want) > 0) {
				t.Fatalf("HasCommentAnchors = %t", got)
			}
		})
	}
}

func TestExtractGitLabMarkdownAnchorsWithComplexLabels(t *testing.T) {
	const (
		foreign   = "https://gitlab.example.test/other/project/-/blob/main/pkg/foo.go#L8"
		current   = "/group/project/-/blob/topic/pkg/foo.go#L12-L13"
		multiline = "[old example at\npkg/foo.go:8]"
		escaped   = `[pkg/foo.go:8 \] code]`
		nested    = "[old [pkg/foo.go:8] example]"
	)
	mr := &review.Change{
		Platform: review.GitLab, URL: "https://gitlab.example.test/group/project/-/merge_requests/12",
		Repo: "group/project", HeadRepo: "group/project", HeadRef: "topic", ChangedFiles: []string{"pkg/foo.go"},
	}
	fromLink := CodeAnchor{Path: "pkg/foo.go", StartLine: 12, EndLine: 13, diffSide: newDiffSide, matchExactPath: true}
	fromProse := CodeAnchor{Path: "pkg/foo.go", StartLine: 9, EndLine: 9, matchExactPath: true}
	for _, tt := range []struct {
		name, body string
		want       []CodeAnchor
	}{
		{name: "multiline label on a foreign link", body: multiline + "(" + foreign + ")"},
		{name: "escaped bracket in a foreign link label", body: escaped + "(" + foreign + ")"},
		{name: "nested label on a foreign link", body: nested + "(" + foreign + ")"},
		{name: "escaped label beside prose", body: escaped + "(" + current + ") and pkg/foo.go:9", want: []CodeAnchor{fromLink, fromProse}},
		{name: "multiline label with a reference", body: multiline + "[src]\n\n[SRC]: " + current, want: []CodeAnchor{fromLink}},
		{name: "paragraph break leaves plain anchors visible", body: "[old example\n \npkg/foo.go:9](" + foreign + ")", want: []CodeAnchor{fromProse}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ev := triage.HumanEvent{Body: tt.body}
			if got := ExtractEventAnchors(ev, mr); !slices.Equal(got, tt.want) {
				t.Fatalf("anchors = %+v, want %+v", got, tt.want)
			}
			if got := HasCommentAnchors([]triage.HumanEvent{ev}, mr); got != (len(tt.want) > 0) {
				t.Fatalf("HasCommentAnchors = %t", got)
			}
		})
	}
}

func TestRenderMarkdownKeepsRejectedGitLabLinks(t *testing.T) {
	const body = "[pkg/foo.go:8](/other/project/-/blob/main/pkg/foo.go#L8)\n\n" +
		"[old example at\npkg/foo.go:8](https://gitlab.example.test/other/project/-/blob/main/pkg/foo.go#L8)\n\n" +
		`[pkg/foo.go:8 \] code](https://gitlab.example.test/other/project/-/blob/main/pkg/foo.go#L8)` + "\n\n" +
		"[pkg/foo.go:8][src]\n\n[src]: https://gitlab.example.test/other/project/-/blob/main/pkg/foo.go#L8"
	const diff = "diff --git a/pkg/foo.go b/pkg/foo.go\n--- a/pkg/foo.go\n+++ b/pkg/foo.go\n@@ -8 +8 @@\n-old\n+current\n"
	item := triage.TriagedPR{
		PR: review.Change{
			Platform: review.GitLab, URL: "https://gitlab.example.test/group/project/-/merge_requests/12",
			Repo: "group/project", ChangedFiles: []string{"pkg/foo.go"},
		},
		UnaddressedFeedback: []triage.HumanEvent{{Body: body}},
	}
	if got := RenderMarkdown(item, Options{DiffText: diff}); !strings.Contains(got, body) || strings.Contains(got, "Referenced diff context") {
		t.Fatalf("expected original links without diff context:\n%s", got)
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
