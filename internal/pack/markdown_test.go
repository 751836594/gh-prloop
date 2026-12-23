package pack

import (
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func TestRenderMarkdown(t *testing.T) {
	item := triage.TriagedPR{
		PR: github.PullRequest{
			Repo:            "samanhappy/mcphub",
			Number:          1913,
			Title:           "fix(oauth): parse RFC 9728 resource_metadata",
			URL:             "https://github.com/samanhappy/mcphub/pull/1913",
			HeadRepo:        "junwen-lu/mcphub",
			HeadRef:         "fix/oauth-www-authenticate",
			BaseRef:         "main",
			HeadSHA:         "0c43fad49ceb633d",
			HeadCommitDate:  time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC),
			HeadCommitTitle: "fix(oauth): parse challenge params",
			Mergeable:       "MERGEABLE",
			CIState:         "SUCCESS",
			ChangedFiles:    []string{"src/services/oauthClientRegistration.ts"},
		},
		Bucket: triage.BucketActionRequired,
		Reason: "new feedback from @samanhappy on src/services/oauthClientRegistration.ts",
		UnaddressedFeedback: []triage.HumanEvent{
			{
				ID:     5000322897,
				URL:    "https://github.com/samanhappy/mcphub/pull/1913#discussion_r5000322897",
				Time:   time.Date(2026, 12, 21, 1, 50, 0, 0, time.UTC),
				Author: "samanhappy",
				Kind:   "thread",
				Path:   "src/services/oauthClientRegistration.ts",
				Line:   206,
				Body:   "[P2] A valid token68 can start with /.",
			},
		},
	}

	md := RenderMarkdown(item, Options{})
	for _, want := range []string{
		"# PR Follow-up Context: samanhappy/mcphub#1913",
		"src/services/oauthClientRegistration.ts:206",
		"id=`5000322897`, 2026-12-21 01:50 UTC",
		"- URL: https://github.com/samanhappy/mcphub/pull/1913#discussion_r5000322897",
		"@samanhappy",
		"[P2] A valid token68 can start with /.",
		"Recommended Next Steps",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("expected markdown to contain %q, got:\n%s", want, md)
		}
	}

	// Cover CI diagnosis, diff inclusion, and other bucket recommendations.
	for _, b := range []triage.Bucket{
		triage.BucketConflicting,
		triage.BucketApprovedCIFail,
		triage.BucketCIFailed,
		triage.BucketWaitingReview,
	} {
		item.Bucket = b
		item.FailingChecks = []string{"Lint"}
		out := RenderMarkdown(item, Options{
			IncludeDiff: true,
			DiffText:    "diff --git a/a.go b/a.go\n+line\n",
			Diagnoses: []triage.JobDiagnosis{
				{
					CheckName:      "Lint",
					DetailsURL:     "https://example/job/1",
					Classification: triage.CILikelyPRRegression,
					Reason:         "lint failed",
					ErrorLines:     []string{"a.go:1: error"},
				},
			},
		})
		if !strings.Contains(out, "## Failing CI Diagnosis") || !strings.Contains(out, "## Current PR Diff") {
			t.Fatalf("bucket %s missing expected sections:\n%s", b, out)
		}
	}

	t.Run("renders fallback failing checks list, path without line, and blank line after empty errorLines", func(t *testing.T) {
		noDiag := RenderMarkdown(triage.TriagedPR{
			PR:            github.PullRequest{Repo: "o/r", Number: 1, Title: "t"},
			Bucket:        triage.BucketCIFailed,
			Reason:        "ci failing",
			FailingChecks: []string{"build"},
			UnaddressedFeedback: []triage.HumanEvent{
				{Author: "alice", Kind: "thread", Path: "README.md", Body: "typo"},
			},
		}, Options{})
		if !strings.Contains(noDiag, "## Failing CI Checks\n\n- `build`") || !strings.Contains(noDiag, " at `README.md`") {
			t.Fatalf("unexpected fallback markdown:\n%s", noDiag)
		}
		if !strings.Contains(noDiag, "Run `gh prloop ci o/r#1` to diagnose the failing check(s) above.") {
			t.Fatalf("expected ci command next-step when diagnoses omitted:\n%s", noDiag)
		}

		emptyErrs := RenderMarkdown(triage.TriagedPR{
			PR:     github.PullRequest{Repo: "o/r", Number: 2, Title: "t"},
			Bucket: triage.BucketCIFailed,
		}, Options{
			Diagnoses: []triage.JobDiagnosis{
				{CheckName: "ext", Classification: triage.CIUnknown, Reason: "external"},
			},
		})
		if !strings.Contains(emptyErrs, "\n\n## Recommended Next Steps") {
			t.Fatalf("missing blank line before next steps:\n%s", emptyErrs)
		}
	})

	t.Run("prefers EffectiveReview over raw empty ReviewDecision in header", func(t *testing.T) {
		out := RenderMarkdown(triage.TriagedPR{
			PR:              github.PullRequest{Repo: "o/r", Number: 3, Title: "unprotected", Mergeable: "MERGEABLE", ReviewDecision: "", CIState: "FAILURE"},
			Bucket:          triage.BucketApprovedCIFail,
			EffectiveReview: "APPROVED",
		}, Options{})
		if !strings.Contains(out, "review=`APPROVED`") {
			t.Fatalf("expected effective APPROVED review in pack header:\n%s", out)
		}
		if !strings.Contains(out, "this PR is ALREADY APPROVED") || !strings.Contains(out, "it may dismiss existing approvals") {
			t.Fatalf("expected guidance to preserve existing PR approvals:\n%s", out)
		}
	})
}

func TestMarkdownRemoteActionsRequirePermission(t *testing.T) {
	for bucket, want := range map[triage.Bucket]string{
		triage.BucketConflicting: "Ask before closing, force-pushing or posting a comment",
		triage.BucketCIFailed:    "Ask before rerunning CI",
	} {
		out := RenderMarkdown(triage.TriagedPR{Bucket: bucket}, Options{})
		if !strings.Contains(out, want) {
			t.Errorf("%s missing permission guidance: %s", bucket, out)
		}
	}
}

func TestRenderMarkdownChangeRequest(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	base := review.Change{
		Repo: "o/r", Number: 42, State: "OPEN", Author: "alice",
		Reviews:  []review.Review{{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED", SubmittedAt: at}},
		Comments: []review.Comment{{Author: &review.Author{Login: "alice"}, Body: "I'll be offline tomorrow.", CreatedAt: at.Add(time.Hour)}},
	}
	for _, tc := range []struct {
		name, ci, decision, effectiveReview, guidance string
	}{
		{"platform change request", "SUCCESS", "CHANGES_REQUESTED", "CHANGES_REQUESTED", "Changes are still requested."},
		{"platform change request with failed CI", "FAILURE", "CHANGES_REQUESTED", "CHANGES_REQUESTED", "Run `gh prloop ci o/r#42`"},
		{"individual request without a platform decision", "SUCCESS", "", "NONE", "Check the recorded change request and verify the merge requirements."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := base
			pr.CIState, pr.ReviewDecision = tc.ci, tc.decision
			out := RenderMarkdown(triage.Classify(pr, "alice", nil), Options{})
			for _, want := range []string{
				"review=`" + tc.effectiveReview + "`, ci=`" + tc.ci + "`",
				"**Changes requested**: 2026-12-20 10:00 UTC",
				"**Author comment after request**: 2026-12-20 11:00 UTC",
				tc.guidance,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("missing %q in:\n%s", want, out)
				}
			}
			unwanted := []string{"Author reply", "replied/pushed", "(changes still requested)", "No immediate blocking action"}
			if tc.decision == "" {
				unwanted = append(unwanted, "Changes are still requested")
			}
			for _, s := range unwanted {
				if strings.Contains(out, s) {
					t.Errorf("unexpected %q in:\n%s", s, out)
				}
			}
		})
	}
}

func TestRenderMarkdownOpenStatusComment(t *testing.T) {
	const statusUpdate = "Looks good. Waiting for the merge window."
	item := triage.TriagedPR{
		PR:     review.Change{Platform: review.GitLab, Repo: "o/r", Number: 3, State: "OPEN"},
		Bucket: triage.BucketActionRequired,
		Reason: "new comment from @alice",
		UnaddressedFeedback: []triage.HumanEvent{
			{Author: "alice", Kind: "comment", Body: statusUpdate},
		},
	}
	out := RenderMarkdown(item, Options{})
	for _, want := range []string{
		"## Unaddressed Human Feedback (Bot Noise Filtered)",
		statusUpdate,
		"decide whether it calls for a code change, a reply, or no action",
		"If changes are needed, make focused edits",
		"Confirm with the user before pushing commits or posting a reply",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("open MR pack missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Address every unaddressed") || strings.Contains(out, "Push the commit(s)") {
		t.Errorf("a status update should not trigger unconditional edits or pushes:\n%s", out)
	}
}

func TestRenderMarkdownGitLabApprovedCIFail(t *testing.T) {
	item := triage.TriagedPR{
		PR:     review.Change{Platform: review.GitLab, Repo: "o/r", Number: 4, State: "OPEN", CIState: "FAILURE"},
		Bucket: triage.BucketApprovedCIFail,
	}
	out := RenderMarkdown(item, Options{})
	if !strings.Contains(out, "Inspect the failed jobs in the GitLab pipeline for the current commit.") ||
		!strings.Contains(out, "This MR is already approved. Check whether the failure is transient before pushing changes.") {
		t.Fatalf("expected CI guidance to preserve existing MR approvals:\n%s", out)
	}
}

func TestRenderMarkdownWarnings(t *testing.T) {
	const summary = "Additional files with omitted diffs"
	files := []string{"first", "second", "third", "fourth", "fifth", "sixth", "seventh"}
	opts := Options{FileWarnings: files[:5], Warnings: []string{"missing page"}}
	atLimit := RenderMarkdown(triage.TriagedPR{}, opts)
	if !strings.Contains(atLimit, "fifth") || strings.Contains(atLimit, summary) {
		t.Fatalf("expected all five file warnings: %s", atLimit)
	}
	opts.FileWarnings = files
	md := RenderMarkdown(triage.TriagedPR{}, opts)
	if !strings.Contains(md, "fifth") || strings.Contains(md, "sixth") ||
		!strings.Contains(md, summary+": 2") || !strings.Contains(md, "missing page") {
		t.Fatalf("expected only file warnings to be abbreviated: %s", md)
	}
}

func TestRenderMarkdownFileStats(t *testing.T) {
	out := RenderMarkdown(triage.TriagedPR{
		PR: github.PullRequest{
			Repo:         "o/r",
			Number:       4,
			Title:        "stats",
			ChangedFiles: []string{"pkg/a.go", "pkg/b.go", "testdata/sample.bin"},
			FileStats: []github.ChangedFile{
				{Path: "pkg/a.go", Additions: 14, Deletions: 3},
				{Path: "pkg/b.go", Additions: 28, Deletions: 0},
				{Path: "testdata/sample.bin", Additions: 0, Deletions: 0},
			},
		},
		Bucket: triage.BucketWaitingReview,
	}, Options{})
	if !strings.Contains(out, "- `pkg/a.go` (+14/-3)") || !strings.Contains(out, "- `pkg/b.go` (+28/-0)") {
		t.Fatalf("expected (+add/-del) counts without --diff:\n%s", out)
	}
	if strings.Contains(out, "(+0/-0)") || !strings.Contains(out, "- `testdata/sample.bin`\n") {
		t.Fatalf("expected binary/zero-line file to omit (+0/-0):\n%s", out)
	}
}

func TestRenderMarkdownReviewerPerspective(t *testing.T) {
	longBody := "Motivation: fix race.\n\n" + strings.Repeat("a", maxPRBodyRunes+50)
	out := RenderMarkdown(triage.TriagedPR{
		PR: github.PullRequest{
			Repo:         "o/r",
			Number:       9,
			Author:       "alice",
			Title:        "fix: mutex lock",
			Body:         longBody,
			ChangedFiles: []string{"pkg/lock.go", "pkg/util.go"},
			FileStats: []github.ChangedFile{
				{Path: "pkg/lock.go", Additions: 1, Deletions: 0},
				{Path: "pkg/util.go", Additions: 10, Deletions: 2},
			},
		},
		Bucket: triage.BucketActionRequired,
		Reason: "initial review requested by @alice",
		UnaddressedFeedback: []triage.HumanEvent{
			{Author: "alice", Kind: "comment", Body: "Ready for review!"},
		},
	}, Options{Role: triage.RoleReviewer, IncludeDiff: true, DiffText: "diff --git a/pkg/lock.go b/pkg/lock.go\n+mu.Lock()\n"})
	for _, want := range []string{
		"# PR Review Context: o/r#9",
		"- **Author**: @alice",
		"## PR Description",
		"*... description truncated*",
		"*Total diff volume: +11/-2 across 2 file(s)*",
		"## Review Discussion & Human Comments (Bot Noise Filtered)",
		"## Review Checklist (Reviewer Perspective)",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("reviewer bundle missing %q:\n%s", want, out)
		}
	}
}

func TestRenderMarkdownReviewerDemotesHeadings(t *testing.T) {
	body := "## Overview\nDetails\n### Edge Cases\n```bash\n# shell comment\n## not a heading\n```\n"
	out := RenderMarkdown(triage.TriagedPR{
		PR: github.PullRequest{
			Repo: "o/r", Number: 10, Author: "bob", Title: "refactor", Body: body,
			ChangedFiles: []string{"a.go"},
		},
		Bucket: triage.BucketActionRequired,
	}, Options{Role: triage.RoleReviewer, IncludeDiff: false})
	for _, want := range []string{
		"### Overview",
		"#### Edge Cases",
		"# shell comment",
		"## not a heading",
		"omit `--diff=false` to inspect the full diff",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in reviewer bundle:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\n## Overview") {
		t.Fatalf("embedded ## Overview should be demoted:\n%s", out)
	}
}

func TestGitLabDiscussionSnippets(t *testing.T) {
	const projectURL = "https://gitlab.example.test/group/project"
	item := triage.TriagedPR{PR: review.Change{
		Platform: review.GitLab, URL: projectURL + "/-/merge_requests/12",
		HeadRepo: "group/project", HeadRef: "topic", ChangedFiles: []string{"main.go", "pkg/foo.go"},
	}}
	question := triage.HumanEvent{DiscussionID: "a", Path: "main.go", Line: 8, DiffSide: "new", Body: "Why does this differ from pkg/foo.go:8?"}
	reply := question
	reply.Body = "See " + projectURL + "/-/blob/topic/pkg/foo.go#L8"
	another := question
	another.DiscussionID, another.Body = "b", "Would pkg/foo.go:8 also time out?"
	out := RenderMarkdown(item, Options{
		Role:       triage.RoleReviewer,
		Discussion: []triage.HumanEvent{question, another, reply},
		DiffText: "diff --git a/main.go b/main.go\n--- a/main.go\n+++ b/main.go\n@@ -8 +8 @@\n-old\n+call()\n" +
			"diff --git a/pkg/foo.go b/pkg/foo.go\n--- a/pkg/foo.go\n+++ b/pkg/foo.go\n@@ -8 +8 @@\n-old\n+retry()\n",
	})
	for text, want := range map[string]int{
		question.Body: 1, reply.Body: 1, another.Body: 1, "+call()": 2, "+retry()": 2,
	} {
		if got := strings.Count(out, text); got != want {
			t.Errorf("%q appears %d times, want %d", text, got, want)
		}
	}
}

func TestGitLabDiscussionSnippetLookupAndSides(t *testing.T) {
	const projectURL = "https://gitlab.example.test/group/project"
	const blobURL = projectURL + "/-/blob/topic/pkg/foo.go#L"
	const rawDiff = "diff --git a/pkg/foo.go b/pkg/foo.go\n--- a/pkg/foo.go\n+++ b/pkg/foo.go\n@@ -8 +8 @@\n-old\n+current\n"
	item := triage.TriagedPR{PR: review.Change{
		Platform: review.GitLab, URL: projectURL + "/-/merge_requests/12",
		HeadRepo: "group/project", HeadRef: "topic",
	}}
	for _, tt := range []struct {
		name         string
		first        triage.HumanEvent
		reply        string
		firstSnippet bool
		replySnippet bool
	}{
		{
			name:         "same new side with different path matching rules",
			first:        triage.HumanEvent{Path: "pkg/foo.go", Line: 7, DiffSide: "new", Body: "See pkg/foo.go:8"},
			reply:        "Compare " + blobURL + "8",
			firstSnippet: true,
		},
		{
			name:         "old and new sides at the same line",
			first:        triage.HumanEvent{Path: "pkg/foo.go", Line: 8, DiffSide: "old", Body: "Previous code"},
			reply:        "Compare " + blobURL + "8",
			firstSnippet: true,
			replySnippet: true,
		},
		{
			name:         "first reference has no snippet",
			first:        triage.HumanEvent{Body: "See " + blobURL + "7"},
			reply:        "Check the context near pkg/foo.go:7",
			replySnippet: true,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			first := tt.first
			first.DiscussionID = "a"
			reply := triage.HumanEvent{DiscussionID: "a", Body: tt.reply}
			out := RenderMarkdown(item, Options{Discussion: []triage.HumanEvent{first, reply}, DiffText: rawDiff})
			before, after, found := strings.Cut(out, tt.reply)
			if !found || strings.Contains(before, "\n+current\n") != tt.firstSnippet || strings.Contains(after, "\n+current\n") != tt.replySnippet {
				t.Fatalf("expected snippets before reply=%t, after reply=%t:\n%s", tt.firstSnippet, tt.replySnippet, out)
			}
		})
	}
}

func TestGitLabReviewerEmptyDiff(t *testing.T) {
	item := triage.TriagedPR{PR: review.Change{Platform: review.GitLab}}
	out := RenderMarkdown(item, Options{Role: triage.RoleReviewer, IncludeDiff: true})
	if !strings.Contains(out, "GitLab returned no diff") || strings.Contains(out, "--diff=false") {
		t.Fatalf("unexpected advice for an empty diff:\n%s", out)
	}
}

func TestRenderMarkdownGitLabReviewerDiffChecklist(t *testing.T) {
	const rawDiff = "diff --git a/pkg/client.go b/pkg/client.go\n@@ -1 +1 @@\n-old\n+new\n"
	const filteredStep = "Select a changed file with `--file <path>` or inspect the diff in GitLab."
	item := triage.TriagedPR{PR: review.Change{
		Platform: review.GitLab, Repo: "org/repo", Number: 11, ChangedFiles: []string{"pkg/client.go"},
	}}
	generated := map[string]bool{"pkg/client.go": true}
	for _, tc := range []struct {
		name     string
		opts     Options
		wantStep string
		wantDiff bool
	}{
		{
			name:     "all generated",
			opts:     Options{IncludeDiff: true, GeneratedFiles: generated},
			wantStep: filteredStep,
		},
		{
			name:     "unmatched file filter",
			opts:     Options{IncludeDiff: true, FileFilters: []string{"other.go"}},
			wantStep: filteredStep,
		},
		{
			name:     "omitted patch takes priority over filtering",
			opts:     Options{IncludeDiff: true, GeneratedFiles: generated, FileWarnings: []string{"omitted file patch"}},
			wantStep: "inspect missing diffs in GitLab before drawing conclusions",
		},
		{
			name:     "diff disabled",
			wantStep: "omit `--diff=false`",
		},
		{
			name:     "visible diff",
			opts:     Options{IncludeDiff: true, FileFilters: []string{"client.go"}},
			wantStep: "in the diff above",
			wantDiff: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tc.opts
			opts.Role = triage.RoleReviewer
			opts.DiffText = rawDiff
			out := RenderMarkdown(item, opts)
			_, checklist, _ := strings.Cut(out, "## Review Checklist (Reviewer Perspective)\n\n")
			firstStep, _, _ := strings.Cut(checklist, "\n")
			if !strings.Contains(firstStep, tc.wantStep) {
				t.Errorf("first checklist step = %q, want it to contain %q", firstStep, tc.wantStep)
			}
			if got := strings.Contains(out, "\n```diff\n"); got != tc.wantDiff {
				t.Errorf("diff shown = %t, want %t:\n%s", got, tc.wantDiff, out)
			}
		})
	}
}

func TestRenderMarkdownMergedPR(t *testing.T) {
	item := triage.Classify(github.PullRequest{
		Repo: "wader/fq", Number: 1494, State: " merged ", Author: "alice", CIState: "SUCCESS",
		Comments: []review.Comment{{
			Author: &review.Author{Login: "wader"}, CreatedAt: time.Unix(1000, 0),
			Body: "Thanks! for future PRs include repro notes.",
		}},
	}, "alice", nil)
	item.ChangesRequestedAt = time.Unix(800, 0)
	item.AuthorCommentAt = time.Unix(900, 0)
	merged := RenderMarkdown(item, Options{})
	for _, want := range []string{
		"- **Status**: `MERGED` (review=`NONE`, ci=`SUCCESS`)",
		"- **Triage Summary**: " + item.Reason,
		"## Recent Human Comments (Bot Noise Filtered)",
		"Thanks! for future PRs include repro notes.",
		"This PR is already merged. No further commits, pushes, or reviews are needed.",
		"The discussion above is for reference.",
	} {
		if !strings.Contains(merged, want) {
			t.Errorf("merged pack missing %q:\n%s", want, merged)
		}
	}
	for _, unwanted := range []string{
		"ACTION_REQUIRED", "mergeable=", "Unaddressed Human Feedback", "Recommended Next Steps\n\n1.",
		"post-merge", "post-commit", "0001-01-01", "**Changes requested**:", "**Author comment after request**:",
	} {
		if strings.Contains(merged, unwanted) {
			t.Errorf("merged pack should not contain %q:\n%s", unwanted, merged)
		}
	}
}

func TestRenderMarkdownClosedMRDiscussion(t *testing.T) {
	item := triage.ClassifyReviewer(review.Change{
		Platform: review.GitLab, Repo: "o/r", Number: 5, State: "closed", CIState: "FAILURE",
	}, "dev", nil)
	opts := Options{
		Role:       triage.RoleReviewer,
		Discussion: []triage.HumanEvent{{Author: "alice", Kind: "thread", Body: "Superseded by !6."}},
	}
	closed := RenderMarkdown(item, opts)
	for _, want := range []string{
		"# MR Review Context: o/r!5",
		"- **Status**: `CLOSED` (review=`NONE`, ci=`FAILURE`)",
		"- **Triage Summary**: " + item.Reason,
		"## Review Discussion & Human Comments (Bot Noise Filtered)",
		"Superseded by !6.",
		"This MR is closed. Confirm whether a follow-up MR is needed",
		"The discussion above is for reference.",
	} {
		if !strings.Contains(closed, want) {
			t.Errorf("closed MR pack missing %q:\n%s", want, closed)
		}
	}
	for _, unwanted := range []string{"CI_FAILED", "Review Checklist", "Inspect the failed jobs", "0001-01-01"} {
		if strings.Contains(closed, unwanted) {
			t.Errorf("closed MR pack should not contain %q:\n%s", unwanted, closed)
		}
	}

	opts.Discussion = nil
	if out := RenderMarkdown(item, opts); strings.Contains(out, "discussion above") || strings.Contains(out, "Human Comments") {
		t.Errorf("closed MR pack should only refer to discussion when it is shown:\n%s", out)
	}
}
