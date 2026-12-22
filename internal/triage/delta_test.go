package triage

import (
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/review"
)

func TestComputeDeltaTransitionsAndPriority(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	t2 := t0.Add(2 * time.Hour)

	prevTriaged := []TriagedPR{
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 1, Title: "merged pr", URL: "https://github.com/org/a/pull/1", CIState: "SUCCESS"},
			Bucket: BucketApproved,
		},
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 2, Title: "closed pr", URL: "https://github.com/org/a/pull/2", CIState: "SUCCESS"},
			Bucket: BucketWaitingReview,
		},
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 3, Title: "conflict pr", URL: "https://github.com/org/a/pull/3", CIState: "SUCCESS"},
			Bucket: BucketWaitingReview,
		},
		{
			PR:                  github.PullRequest{Repo: "org/a", Number: 4, Title: "feedback pr", URL: "https://github.com/org/a/pull/4", CIState: "SUCCESS"},
			Bucket:              BucketActionRequired,
			LastHumanAt:         &t0,
			LastHumanBy:         "rev",
			UnaddressedFeedback: []HumanEvent{{Author: "rev", Time: t0, Body: "first"}},
		},
		{
			PR:            github.PullRequest{Repo: "org/a", Number: 5, Title: "ci shift pr", URL: "https://github.com/org/a/pull/5", CIState: "FAILURE"},
			Bucket:        BucketCIFailed,
			FailingChecks: []string{"lint"},
		},
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 6, Title: "unchanged pr", URL: "https://github.com/org/a/pull/6", CIState: "SUCCESS"},
			Bucket: BucketWaitingReview,
		},
	}

	prevMap := BuildSnapshotMap(prevTriaged)

	currTriaged := []TriagedPR{
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 3, Title: "conflict pr", URL: "https://github.com/org/a/pull/3", CIState: "SUCCESS"},
			Bucket: BucketConflicting,
			Reason: "merge conflicts against main",
		},
		{
			PR:          github.PullRequest{Repo: "org/a", Number: 4, Title: "feedback pr", URL: "https://github.com/org/a/pull/4", CIState: "SUCCESS"},
			Bucket:      BucketActionRequired,
			Reason:      "new comment from @rev",
			LastHumanAt: &t1,
			LastHumanBy: "rev",
			UnaddressedFeedback: []HumanEvent{
				{Author: "rev", Time: t0, Body: "first"},
				{Author: "rev", Time: t1, Body: "second"},
			},
		},
		{
			PR:            github.PullRequest{Repo: "org/a", Number: 5, Title: "ci shift pr", URL: "https://github.com/org/a/pull/5", CIState: "FAILURE"},
			Bucket:        BucketCIFailed,
			FailingChecks: []string{"test-win"},
		},
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 6, Title: "unchanged pr", URL: "https://github.com/org/a/pull/6", CIState: "SUCCESS"},
			Bucket: BucketWaitingReview,
		},
		{
			PR:     github.PullRequest{Repo: "org/a", Number: 7, Title: "brand new pr", URL: "https://github.com/org/a/pull/7", CIState: "SUCCESS"},
			Bucket: BucketWaitingReview,
		},
	}

	disappeared := DisappearedKeys(prevMap, BuildSnapshotMap(currTriaged))
	if len(disappeared) != 2 || disappeared[0] != "org/a#1" || disappeared[1] != "org/a#2" {
		t.Fatalf("unexpected disappeared snapshots: %+v", disappeared)
	}

	states := map[string]string{
		"org/a#1": "MERGED",
		"org/a#2": "CLOSED",
	}
	delta := ComputeDelta(prevMap, currTriaged, states, t0, t2)
	if delta.PreviousOpen != 6 || delta.CurrentOpen != 5 {
		t.Fatalf("unexpected open counts: %+v", delta)
	}

	wantOrder := []struct {
		num  int
		kind DeltaKind
	}{
		{4, DeltaNewFeedback},
		{3, DeltaBucketChanged},
		{1, DeltaMerged},
		{5, DeltaCIChanged},
		{7, DeltaNewPR},
		{2, DeltaClosed},
	}
	if len(delta.Changes) != len(wantOrder) {
		t.Fatalf("got %d changes (%+v), want %d", len(delta.Changes), delta.Changes, len(wantOrder))
	}
	for i, w := range wantOrder {
		if delta.Changes[i].Number != w.num || delta.Changes[i].Kind != w.kind {
			t.Errorf("change[%d] = (#%d, %s), want (#%d, %s)",
				i, delta.Changes[i].Number, delta.Changes[i].Kind, w.num, w.kind)
		}
	}
}

func TestComputeDeltaRemovedAndNoChanges(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	items := []TriagedPR{
		{PR: github.PullRequest{Repo: "org/x", Number: 1, CIState: "SUCCESS"}, Bucket: BucketWaitingReview},
	}
	prev := BuildSnapshotMap(items)

	same := ComputeDelta(prev, items, nil, t0, t0.Add(time.Minute))
	if len(same.Changes) != 0 {
		t.Fatalf("expected 0 changes, got %+v", same.Changes)
	}

	removed := ComputeDelta(prev, nil, nil, t0, t0.Add(time.Minute))
	if len(removed.Changes) != 1 || removed.Changes[0].Kind != DeltaRemoved {
		t.Fatalf("expected REMOVED delta when state unknown, got %+v", removed.Changes)
	}
}

func TestComputeDeltaGitLabReviewerReplyWithBlocker(t *testing.T) {
	reviewedAt := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	oldReplyAt := reviewedAt.Add(time.Minute)
	previousAt := reviewedAt.Add(2 * time.Minute)
	expiredAt := reviewedAt.Add(3 * time.Minute)
	currentAt := reviewedAt.Add(4 * time.Minute)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	for _, tc := range []struct {
		bucket             Bucket
		ciState, mergeable string
	}{
		{BucketCIFailed, "FAILURE", "MERGEABLE"},
		{BucketConflicting, "SUCCESS", "CONFLICTING"},
	} {
		t.Run(string(tc.bucket), func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Repo: "org/a", Number: 1, Author: author.Login, BaseRef: "main",
				CIState: tc.ciState, Mergeable: tc.mergeable,
				Reviews:  []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED", SubmittedAt: reviewedAt}},
				Comments: []review.Comment{{Author: author, CreatedAt: oldReplyAt, Body: "First reply"}},
			}
			previous := ClassifyReviewerWithAck(mr, reviewer.Login, nil, previousAt)
			if previous.Bucket != tc.bucket || len(previous.UnaddressedFeedback) != 0 {
				t.Fatalf("expected %s with acknowledged feedback, got %s and %+v", tc.bucket, previous.Bucket, previous.UnaddressedFeedback)
			}
			baseline := BuildSnapshotMap([]TriagedPR{previous})

			mr.Comments = append(mr.Comments, review.Comment{
				Author: &review.Author{Login: "bob"}, CreatedAt: expiredAt, Body: "Following this MR",
			})
			expired := ClassifyReviewer(mr, reviewer.Login, nil)
			if expired.Bucket != tc.bucket || len(expired.UnaddressedFeedback) != 1 {
				t.Fatalf("expected %s with old feedback after ACK expiry, got %s and %+v", tc.bucket, expired.Bucket, expired.UnaddressedFeedback)
			}
			if got := ComputeDelta(baseline, []TriagedPR{expired}, nil, previousAt, expiredAt); len(got.Changes) != 0 {
				t.Fatalf("ACK expiry and third-party comment reported changes: %+v", got.Changes)
			}

			baseline = BuildSnapshotMap([]TriagedPR{expired})
			mr.Comments = append(mr.Comments, review.Comment{Author: author, CreatedAt: currentAt, Body: "Second reply"})
			current := ClassifyReviewer(mr, reviewer.Login, nil)
			got := ComputeDelta(baseline, []TriagedPR{current}, nil, expiredAt, currentAt)
			if len(got.Changes) != 1 {
				t.Fatalf("got %+v, want one NEW_FEEDBACK change", got.Changes)
			}
			change := got.Changes[0]
			if change.Kind != DeltaNewFeedback || change.PrevBucket != tc.bucket || change.CurrBucket != tc.bucket {
				t.Errorf("got %+v, want NEW_FEEDBACK with unchanged %s bucket", change, tc.bucket)
			}
			if change.Summary != "new comment from @alice" {
				t.Errorf("summary = %q, want new comment from @alice", change.Summary)
			}
		})
	}
}

func TestComputeDeltaGitLabReplyAfterApprovalWithFailedCI(t *testing.T) {
	reviewedAt := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	ackAt := reviewedAt.Add(2 * time.Minute)
	mr := review.Change{
		Platform: review.GitLab, Repo: "org/a", Number: 1, Author: "alice",
		ReviewDecision: "APPROVED", CIState: "FAILURE",
		Reviews: []review.Review{{Author: &review.Author{Login: "dev"}, State: "APPROVED", SubmittedAt: reviewedAt}},
	}
	approved := ClassifyReviewer(mr, "dev", nil)
	mr.Comments = []review.Comment{{Author: &review.Author{Login: "alice"}, CreatedAt: reviewedAt.Add(time.Minute), Body: "Please check again"}}
	acked := ClassifyReviewerWithAck(mr, "dev", nil, ackAt)
	now := ackAt.Add(time.Minute)
	mr.Comments = append(mr.Comments, review.Comment{Author: &review.Author{Login: "bob"}, CreatedAt: now, Body: "Following"})
	current := ClassifyReviewer(mr, "dev", nil)

	for _, tc := range []struct {
		name     string
		previous TriagedPR
		at       time.Time
		kind     DeltaKind
		summary  string
	}{
		{"new reply", approved, reviewedAt, DeltaNewFeedback, "new comment from @alice"},
		{"expired ACK", acked, ackAt, DeltaBucketChanged, "APPROVED_CI_FAIL -> CI_FAILED (pipeline failed)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			prev := BuildSnapshotMap([]TriagedPR{tc.previous})
			got := ComputeDelta(prev, []TriagedPR{current}, nil, tc.at, now)
			if len(got.Changes) != 1 {
				t.Fatalf("want one change, got %+v", got.Changes)
			}
			ch := got.Changes[0]
			if ch.Kind != tc.kind || ch.Summary != tc.summary || ch.PrevBucket != BucketApprovedCIFail || ch.CurrBucket != BucketCIFailed {
				t.Errorf("got %+v, want %s with %q from APPROVED_CI_FAIL to CI_FAILED", ch, tc.kind, tc.summary)
			}
		})
	}
}
