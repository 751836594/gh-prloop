package triage

import (
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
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
