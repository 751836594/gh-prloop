package triage

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
)

func TestParseRole(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want Role
	}{
		{"", RoleAuthor},
		{"author", RoleAuthor},
		{"REVIEWER", RoleReviewer},
		{"review", RoleReviewer},
	} {
		got, err := ParseRole(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("ParseRole(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}
	if _, err := ParseRole("admin"); err == nil {
		t.Fatal("expected error for unsupported role")
	}
}

func TestClassifyReviewer(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)

	t.Run("fresh review request lands in ACTION_REQUIRED", func(t *testing.T) {
		pr := github.PullRequest{
			Repo: "org/app", Number: 1, Author: "alice",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
		}
		got := ClassifyReviewer(pr, "reviewer", nil)
		if got.Bucket != BucketActionRequired || !strings.Contains(got.Reason, "@alice") {
			t.Fatalf("got %s (%q), want ACTION_REQUIRED", got.Bucket, got.Reason)
		}
	})

	t.Run("reviewed PR waiting on author lands in AWAITING_RE_REVIEW", func(t *testing.T) {
		pr := github.PullRequest{
			Repo: "org/app", Number: 2, Author: "alice",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			Reviews: []github.Review{
				{Author: &github.Author{Login: "reviewer", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t0.Add(time.Hour), Body: "add tests"},
			},
		}
		got := ClassifyReviewer(pr, "reviewer", nil)
		if got.Bucket != BucketAwaitingReReview {
			t.Fatalf("got %s (%q), want AWAITING_RE_REVIEW", got.Bucket, got.Reason)
		}
	})

	t.Run("author push after review resurfaces PR to ACTION_REQUIRED", func(t *testing.T) {
		pr := github.PullRequest{
			Repo: "org/app", Number: 3, Author: "alice",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0.Add(2 * time.Hour),
			RecentCommits: []github.CommitInfo{{CommittedDate: t0.Add(2 * time.Hour), AuthorLogin: "alice"}},
			Reviews: []github.Review{
				{Author: &github.Author{Login: "reviewer", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t0.Add(time.Hour), Body: "fix"},
			},
		}
		got := ClassifyReviewer(pr, "reviewer", nil)
		if got.Bucket != BucketActionRequired || !strings.Contains(got.Reason, "pushed updates") {
			t.Fatalf("got %s (%q), want ACTION_REQUIRED", got.Bucket, got.Reason)
		}
	})

	t.Run("draft PR lands in WAITING_REVIEW and self-approved PR lands in APPROVED / APPROVED_CI_FAIL", func(t *testing.T) {
		draft := github.PullRequest{Repo: "org/app", Number: 4, Author: "alice", IsDraft: true, CIState: "SUCCESS"}
		if got := ClassifyReviewer(draft, "reviewer", nil); got.Bucket != BucketWaitingReview {
			t.Fatalf("draft bucket = %s, want WAITING_REVIEW", got.Bucket)
		}

		approved := github.PullRequest{
			Repo: "org/app", Number: 5, Author: "alice", Mergeable: "MERGEABLE", CIState: "SUCCESS",
			Reviews: []github.Review{{Author: &github.Author{Login: "reviewer", TypeName: "User"}, State: "APPROVED", SubmittedAt: t0}},
		}
		if got := ClassifyReviewer(approved, "reviewer", nil); got.Bucket != BucketApproved {
			t.Fatalf("approved bucket = %s, want APPROVED", got.Bucket)
		}

		approvedFail := approved
		approvedFail.CIState = "FAILURE"
		approvedFail.Checks = []github.CheckContext{{Name: "unit", Conclusion: "FAILURE"}}
		if got := ClassifyReviewer(approvedFail, "reviewer", nil); got.Bucket != BucketApprovedCIFail {
			t.Fatalf("approved+fail bucket = %s, want APPROVED_CI_FAIL", got.Bucket)
		}
	})

	t.Run("local ack silences fresh review request until newer author reply", func(t *testing.T) {
		pr := github.PullRequest{
			Repo: "org/app", Number: 6, Author: "alice",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
		}
		acked := ClassifyReviewerWithAck(pr, "reviewer", nil, t0.Add(time.Hour))
		if acked.Bucket != BucketAwaitingReReview || !acked.AckedLocally {
			t.Fatalf("acked = %s (acked=%v), want AWAITING_RE_REVIEW", acked.Bucket, acked.AckedLocally)
		}
		pr.Comments = []github.Comment{
			{Author: &github.Author{Login: "alice", TypeName: "User"}, CreatedAt: t0.Add(2 * time.Hour), Body: "ready now"},
		}
		resurfaced := ClassifyReviewerWithAck(pr, "reviewer", nil, t0.Add(time.Hour))
		if resurfaced.Bucket != BucketActionRequired {
			t.Fatalf("resurfaced = %s, want ACTION_REQUIRED", resurfaced.Bucket)
		}
	})

	t.Run("TriageAllForRole sorts reviewer PRs by bucket priority", func(t *testing.T) {
		prs := []github.PullRequest{
			{Repo: "org/app", Number: 10, Author: "bob", IsDraft: true, UpdatedAt: t0.Add(time.Hour)},
			{Repo: "org/app", Number: 11, Author: "alice", Mergeable: "MERGEABLE", CIState: "SUCCESS", UpdatedAt: t0},
		}
		triaged := TriageAllForRole(RoleReviewer, prs, "reviewer", nil, nil)
		if len(triaged) != 2 || triaged[0].PR.Number != 11 || triaged[0].Bucket != BucketActionRequired {
			t.Fatalf("unexpected sorted reviewer triage: %+v", triaged)
		}
	})
}
