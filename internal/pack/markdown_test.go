package pack

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestRenderMarkdown(t *testing.T) {
	item := triage.TriagedPR{
		PR: github.PullRequest{
			Repo:            "samanhappy/mcphub",
			Number:          1913,
			Title:           "fix(oauth): parse RFC 9728 resource_metadata",
			URL:             "https://github.com/samanhappy/mcphub/pull/1913",
			HeadRepo:        "751836594/mcphub",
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
		if !strings.Contains(noDiag, "## Failing CI Checks\n- `build`") || !strings.Contains(noDiag, " at `README.md`") {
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
	})

	t.Run("renders GraphQL FileStats additions and deletions without --diff", func(t *testing.T) {
		out := RenderMarkdown(triage.TriagedPR{
			PR: github.PullRequest{
				Repo:         "o/r",
				Number:       4,
				Title:        "stats",
				ChangedFiles: []string{"pkg/a.go", "pkg/b.go"},
				FileStats: []github.ChangedFile{
					{Path: "pkg/a.go", Additions: 14, Deletions: 3},
					{Path: "pkg/b.go", Additions: 28, Deletions: 0},
				},
			},
			Bucket: triage.BucketWaitingReview,
		}, Options{})
		if !strings.Contains(out, "- `pkg/a.go` (+14/-3)") || !strings.Contains(out, "- `pkg/b.go` (+28/-0)") {
			t.Fatalf("expected (+add/-del) counts without --diff:\n%s", out)
		}
	})
}
