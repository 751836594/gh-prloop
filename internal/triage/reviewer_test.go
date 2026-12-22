package triage

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/review"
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

func TestClassifyGitLabReviewerFollowUp(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	reviewer := &review.Author{Login: "dev"}
	requested := []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED", SubmittedAt: at}}
	undated := []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED"}}
	const waiting = "waiting for @alice to respond to your review"
	for _, tc := range []struct {
		name, commitAuthor, commentAuthor string
		reviews                           []review.Review
		bucket                            Bucket
		reason                            string
	}{
		{"initial review", "", "", nil, BucketActionRequired, "initial review requested by @alice"},
		{"undated change request", "alice", "alice", undated, BucketAwaitingReReview, waiting},
		{"new author commit", "alice", "", requested, BucketActionRequired, "@alice pushed updates after your review"},
		{"unknown commit author", "", "", requested, BucketAwaitingReReview, waiting},
		{"third-party activity", "bob", "bob", requested, BucketAwaitingReReview, waiting},
		{"new author comment", "", "alice", requested, BucketActionRequired, "new comment from @alice after your review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: "alice", CIState: "SUCCESS", Reviews: tc.reviews,
				HeadCommitAuthor: tc.commitAuthor, HeadCommitDate: at.Add(time.Hour),
			}
			if tc.commentAuthor != "" {
				mr.Comments = []review.Comment{{Author: &review.Author{Login: tc.commentAuthor}, CreatedAt: at.Add(time.Hour)}}
			}
			got := ClassifyReviewer(mr, reviewer.Login, nil)
			if got.Bucket != tc.bucket || got.Reason != tc.reason {
				t.Fatalf("got %s (%q), want %s (%q)", got.Bucket, got.Reason, tc.bucket, tc.reason)
			}
		})
	}
}

func TestReviewerCommandOnlyComments(t *testing.T) {
	at := time.Unix(60, 0)
	author := &review.Author{Login: "alice"}
	pr := review.Change{
		Author: author.Login, ReviewDecision: "CHANGES_REQUESTED",
		Reviews: []review.Review{{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED", SubmittedAt: at}},
	}
	for _, platform := range []string{"", review.GitLab} {
		pr.Platform = platform
		pr.Comments = []review.Comment{{Author: author, CreatedAt: at.Add(time.Minute), Body: "/RETEST\n\n /hold"}}
		got := ClassifyReviewer(pr, "dev", nil)
		if got.Bucket != BucketAwaitingReReview || !got.AuthorCommentAt.IsZero() || len(got.UnaddressedFeedback) != 0 {
			t.Errorf("%s: commands triggered a follow-up: %s", platform, got.Reason)
		}
		pr.Comments[0].Body += "\nI am out next week."
		got = ClassifyReviewer(pr, "dev", nil)
		if got.Bucket != BucketActionRequired || got.AuthorCommentAt != pr.Comments[0].CreatedAt || got.Reason != "new comment from @alice after your review" {
			t.Errorf("%s: expected a new comment, got %s (%s)", platform, got.Bucket, got.Reason)
		}
	}
}

func TestClassifyGitLabReviewerOverviewFollowUp(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	for _, state := range []string{"APPROVED", "CHANGES_REQUESTED"} {
		t.Run(state, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: author.Login, ReviewDecision: state, CIState: "SUCCESS",
				Reviews: []review.Review{{Author: reviewer, State: state, SubmittedAt: at}},
				Comments: []review.Comment{
					{DatabaseID: 1, Author: author, CreatedAt: at.Add(time.Hour), Body: "Should I split this MR?"},
				},
				ReviewThreads: []review.Thread{
					{Path: "retry.go", Comments: []review.Comment{
						{Author: reviewer, CreatedAt: at.Add(2 * time.Hour), Body: "Can we reuse this helper?"},
					}},
				},
			}
			got := ClassifyReviewer(mr, reviewer.Login, nil)
			if got.Bucket != BucketActionRequired || got.Reason != "new comment from @alice after your review" {
				t.Errorf("got %s (%q), want action for the author's overview comment", got.Bucket, got.Reason)
			}
			if pending := got.UnaddressedFeedback; len(pending) != 1 || pending[0].ID != 1 {
				t.Errorf("feedback = %+v, want only the overview comment", pending)
			}
		})
	}
}

func TestClassifyGitLabReviewerAckReplies(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	reviewedAt := at.Add(-2 * time.Minute)
	newAt := at.Add(time.Minute)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	for _, tc := range []struct {
		name                string
		overviewAt, replyAt time.Time
		pending             int64
	}{
		{"feedback at cutoff", at, at, 0},
		{"new reply on the overview", newAt, at, 1},
		{"new reply in an existing discussion", at, newAt, 5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: author.Login, ReviewDecision: "REVIEW_REQUIRED",
				Comments: []review.Comment{
					{Author: reviewer, CreatedAt: reviewedAt},
					{DatabaseID: 1, Author: author, CreatedAt: tc.overviewAt},
				},
				ReviewThreads: []review.Thread{
					{Path: "old.go", Comments: []review.Comment{
						{DatabaseID: 2, Author: author, CreatedAt: reviewedAt.Add(-time.Minute)},
						{DatabaseID: 3, Author: author, CreatedAt: at.Add(2 * time.Minute)},
					}},
					{Path: "retry.go", Comments: []review.Comment{
						{DatabaseID: 4, Author: author, CreatedAt: at.Add(-time.Minute)},
						{DatabaseID: 5, Author: author, CreatedAt: tc.replyAt},
					}},
				},
			}
			got := ClassifyReviewerWithAck(mr, reviewer.Login, nil, at)
			assertGitLabAckFeedback(t, got, tc.pending, tc.pending == 0)
		})
	}
}

func TestClassifyGitLabInitialReviewAck(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	newNote := review.Comment{DatabaseID: 1, Author: author, CreatedAt: at.Add(time.Minute)}
	oldNote := review.Comment{DatabaseID: 2, Author: author, CreatedAt: at.Add(-time.Minute)}
	const (
		waiting = "acknowledged locally; waiting for @alice"
		comment = "new comment from @alice after your review"
		replied = "@alice replied after your review"
		pushed  = "@alice pushed updates after your review"
	)
	for _, tc := range []struct {
		name, reason             string
		overview, thread         []review.Comment
		commitAt, inlineReviewAt time.Time
		pending                  int
	}{
		{name: "initial request", reason: waiting, commitAt: at},
		{name: "new overview comment", reason: comment, overview: []review.Comment{newNote}, pending: 1},
		{name: "new inline discussion", reason: replied, thread: []review.Comment{newNote}, pending: 1},
		{name: "untouched old discussion", reason: waiting, thread: []review.Comment{oldNote, newNote}},
		{name: "new author commit", reason: pushed, commitAt: at.Add(time.Minute)},
		{name: "unrelated discussion after inline review", reason: waiting, thread: []review.Comment{newNote}, inlineReviewAt: at.Add(-time.Minute)},
		{name: "new overview before unrelated inline reply", reason: comment, overview: []review.Comment{newNote}, inlineReviewAt: at.Add(2 * time.Minute), pending: 1},
		{name: "new discussion before unrelated inline reply", reason: replied, thread: []review.Comment{newNote}, inlineReviewAt: at.Add(2 * time.Minute), pending: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: author.Login, ReviewDecision: "REVIEW_REQUIRED",
				HeadCommitAuthor: author.Login, HeadCommitDate: tc.commitAt, Comments: tc.overview,
				ReviewThreads: []review.Thread{{Path: "retry.go", Comments: tc.thread}},
			}
			if !tc.inlineReviewAt.IsZero() {
				mr.ReviewThreads = append(mr.ReviewThreads, review.Thread{Path: "other.go", Comments: []review.Comment{
					{Author: &review.Author{Login: "dev"}, CreatedAt: tc.inlineReviewAt},
				}})
			}
			got := ClassifyReviewerWithAck(mr, "dev", nil, at)
			want := BucketActionRequired
			if tc.reason == waiting {
				want = BucketAwaitingReReview
			}
			if got.Bucket != want || got.Reason != tc.reason || got.AckedLocally != (want == BucketAwaitingReReview) ||
				got.EffectiveReview != "REVIEW_REQUIRED" || len(got.UnaddressedFeedback) != tc.pending {
				t.Fatalf("got %s (%q), ack=%v, review=%s, feedback=%+v, want %s (%q) with %d pending",
					got.Bucket, got.Reason, got.AckedLocally, got.EffectiveReview, got.UnaddressedFeedback, want, tc.reason, tc.pending)
			}
		})
	}
}

func TestClassifyGitLabReviewerAckPreservesFormalReview(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		state, name string
		reviewedAt  time.Time
		commitAt    time.Time
		want        Bucket
	}{
		{"APPROVED", "push after approval before ack", at.Add(-2 * time.Minute), at.Add(-time.Minute), BucketActionRequired},
		{"CHANGES_REQUESTED", "push after change request before ack", at.Add(-2 * time.Minute), at.Add(-time.Minute), BucketActionRequired},
		{"APPROVED", "undated approval", time.Time{}, at.Add(time.Minute), BucketApproved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: "alice", ReviewDecision: tc.state, HeadCommitAuthor: "alice", HeadCommitDate: tc.commitAt,
				Reviews: []review.Review{{Author: &review.Author{Login: "dev"}, State: tc.state, SubmittedAt: tc.reviewedAt}},
			}
			got := ClassifyReviewerWithAck(mr, "dev", nil, at)
			if got.Bucket != tc.want || got.EffectiveReview != tc.state || got.AckedLocally {
				t.Fatalf("got %s (%q), review=%s, ack=%v, want %s with review=%s", got.Bucket, got.Reason, got.EffectiveReview, got.AckedLocally, tc.want, tc.state)
			}
		})
	}
}

func TestGitHubPersonalApprovalWithPendingReviews(t *testing.T) {
	now := time.Unix(60, 0)
	reviews := []review.Review{
		{Author: &review.Author{Login: "me"}, State: "APPROVED", SubmittedAt: now},
		{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED", SubmittedAt: now.Add(time.Minute)},
	}
	for _, tc := range []struct {
		decision string
		reviews  []review.Review
		want     string
	}{
		{"CHANGES_REQUESTED", reviews, "changes requested"},
		{"", reviews, "changes requested"},
		{"REVIEW_REQUIRED", reviews[:1], "waiting for remaining approvals"},
	} {
		pr := review.Change{Author: "alice", CIState: "SUCCESS", Mergeable: "MERGEABLE", ReviewDecision: tc.decision, Reviews: tc.reviews}
		got := ClassifyReviewer(pr, "me", nil)
		if got.Bucket != BucketApproved || !strings.Contains(got.Reason, tc.want) || strings.Contains(got.Reason, "ready to merge") {
			t.Errorf("%q: personal approval = %s (%s)", tc.decision, got.Bucket, got.Reason)
		}
	}
}

func TestClassifyReviewerApprovedWithConflicts(t *testing.T) {
	reviewedAt := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	ackAt := reviewedAt.Add(2 * time.Minute)
	author := &review.Author{Login: "alice"}
	dev := &review.Author{Login: "dev"}
	const conflictReason = "merge conflicts against main (author needs to resolve)"
	for _, tc := range []struct {
		name, platform string
		ackAt          time.Time
		bucket         Bucket
		pending        int
		reason         string
	}{
		{"GitLab before ack", review.GitLab, time.Time{}, BucketConflicting, 1, conflictReason},
		{"GitLab after ack", review.GitLab, ackAt, BucketConflicting, 0, conflictReason},
		{"GitHub after ack", "", ackAt, BucketApproved, 0, "approved by you"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := review.Change{
				Platform: tc.platform, Author: author.Login, BaseRef: "main", Mergeable: "CONFLICTING",
				ReviewDecision: "APPROVED", CIState: "SUCCESS",
				Reviews:  []review.Review{{Author: dev, State: "APPROVED", SubmittedAt: reviewedAt}},
				Comments: []review.Comment{{Author: author, CreatedAt: reviewedAt.Add(time.Minute), Body: "Thanks for reviewing."}},
			}
			got := ClassifyReviewerWithAck(pr, dev.Login, nil, tc.ackAt)
			if got.Bucket != tc.bucket || got.Reason != tc.reason {
				t.Errorf("got %s (%q), want %s (%q)", got.Bucket, got.Reason, tc.bucket, tc.reason)
			}
			if got.EffectiveReview != "APPROVED" || got.AckedLocally || len(got.UnaddressedFeedback) != tc.pending {
				t.Errorf("review = %s, acked = %v, pending = %d, want APPROVED, false, %d",
					got.EffectiveReview, got.AckedLocally, len(got.UnaddressedFeedback), tc.pending)
			}
		})
	}
}

func TestGitLabReviewerFollowUpWithoutDecision(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	mr := review.Change{
		Platform: review.GitLab, Author: author.Login,
		ReviewThreads: []review.Thread{{Comments: []review.Comment{
			{Author: reviewer, CreatedAt: at, Body: "Can you handle a timeout?"},
		}}},
	}
	mr.HeadCommitAuthor, mr.HeadCommitDate = author.Login, at.Add(time.Hour)
	if got := ClassifyReviewer(mr, reviewer.Login, nil); got.Bucket != BucketActionRequired {
		t.Fatalf("missed push after inline review: %s", got.Reason)
	}
	mr.HeadCommitDate = at
	mr.Comments = []review.Comment{{Author: author, CreatedAt: at.Add(time.Hour), Body: "How long should we wait?"}}
	mr.ReviewThreads = append(mr.ReviewThreads, review.Thread{Comments: []review.Comment{
		{Author: reviewer, CreatedAt: at.Add(2 * time.Hour), Body: "Please update the docs."},
	}})
	got := ClassifyReviewer(mr, reviewer.Login, nil)
	if got.Bucket != BucketActionRequired || len(got.UnaddressedFeedback) != 1 {
		t.Fatalf("missed overview reply to inline review: %s, feedback %+v", got.Reason, got.UnaddressedFeedback)
	}
}

func TestClassifyGitLabReviewerThreadReplyAfterOverviewComment(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	mr := review.Change{
		Platform: review.GitLab, Author: author.Login,
		Comments: []review.Comment{
			{Author: reviewer, CreatedAt: at.Add(2 * time.Hour), Body: "I'll check CI separately."},
			{Author: reviewer, CreatedAt: at, Body: "What happens if the request times out?"},
		},
		ReviewThreads: []review.Thread{
			{Path: "server.go", Comments: []review.Comment{
				{DatabaseID: 1, Author: author, CreatedAt: at.Add(-time.Hour), Body: "Server setup"},
			}},
			{Path: "retry.go", Comments: []review.Comment{
				{DatabaseID: 2, Author: author, CreatedAt: at.Add(time.Hour), Body: "We retry the request here."},
			}},
			{Path: "log.go", Comments: []review.Comment{
				{Author: reviewer, CreatedAt: at.Add(3 * time.Hour), Body: "Can we log the status code?"},
			}},
		},
	}
	got := ClassifyReviewer(mr, reviewer.Login, nil)
	if got.Bucket != BucketActionRequired || got.Reason != "@alice replied after your review" {
		t.Errorf("got %s (%q), want action for the reply in the new discussion", got.Bucket, got.Reason)
	}
	if pending := got.UnaddressedFeedback; len(pending) != 1 || pending[0].ID != 2 {
		t.Errorf("feedback = %+v, want only the reply in the new discussion", pending)
	}

	thread := &mr.ReviewThreads[1]
	thread.Comments = append(thread.Comments, review.Comment{Author: reviewer, CreatedAt: at.Add(4 * time.Hour), Body: "Thanks."})
	got = ClassifyReviewer(mr, reviewer.Login, nil)
	if got.Bucket != BucketAwaitingReReview || len(got.UnaddressedFeedback) != 0 {
		t.Errorf("after reply in the same discussion got %s (%q), feedback %+v", got.Bucket, got.Reason, got.UnaddressedFeedback)
	}
}

func TestClassifyGitLabReviewerOldDiscussionAfterOverviewComment(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	bob := &review.Author{Login: "bob"}
	for _, tc := range []struct {
		name        string
		reviews     []review.Review
		participate bool
		want        Bucket
	}{
		{name: "untouched discussion", want: BucketAwaitingReReview},
		{name: "participated in the discussion", participate: true, want: BucketActionRequired},
		{name: "dated review", reviews: []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED", SubmittedAt: at}}, want: BucketActionRequired},
		{name: "undated review", reviews: []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED"}}, want: BucketActionRequired},
	} {
		t.Run(tc.name, func(t *testing.T) {
			thread := review.Thread{Path: "retry.go", Comments: []review.Comment{
				{DatabaseID: 2, Author: author, CreatedAt: at.Add(time.Hour), Body: "Updated it, @dev."},
				{DatabaseID: 1, Author: bob, CreatedAt: at.Add(-time.Hour), Body: "Please rename this."},
			}}
			if tc.participate {
				thread.Comments = append(thread.Comments, review.Comment{Author: reviewer, CreatedAt: at, Body: "I agree."})
			}
			mr := review.Change{
				Platform: review.GitLab, Author: author.Login, Reviews: tc.reviews,
				Comments:      []review.Comment{{Author: reviewer, CreatedAt: at, Body: "Please add a test."}},
				ReviewThreads: []review.Thread{thread},
			}
			got, discussion := ClassifyReviewerWithDiscussion(mr, reviewer.Login, nil)
			if got.Bucket != tc.want {
				t.Errorf("got %s (%q), want %s", got.Bucket, got.Reason, tc.want)
			}
			pending := got.UnaddressedFeedback
			if tc.want == BucketAwaitingReReview && len(pending) != 0 ||
				tc.want == BucketActionRequired && (len(pending) != 1 || pending[0].ID != 2) {
				t.Errorf("unexpected pending feedback %+v", pending)
			}
			if len(discussion) < 2 || discussion[0].ID != 1 || discussion[len(discussion)-1].ID != 2 {
				t.Errorf("discussion context = %+v, want the opening comment and author reply", discussion)
			}
		})
	}
}

func TestClassifyGitLabReviewerDiscussions(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	mr := review.Change{
		Platform: review.GitLab, Author: author.Login,
		Reviews:  []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED"}},
		Comments: []review.Comment{{Author: reviewer, CreatedAt: at.Add(30 * time.Minute), Body: "When is the release?"}},
		ReviewThreads: []review.Thread{
			{Path: "one.go", Comments: []review.Comment{
				{DatabaseID: 1, Author: author, CreatedAt: at.Add(time.Minute)},
				{DatabaseID: 2, Author: reviewer, CreatedAt: at.Add(time.Hour)},
			}},
			{Path: "other.go", Comments: []review.Comment{
				{DatabaseID: 3, Author: reviewer, CreatedAt: at},
				{DatabaseID: 4, Author: author, CreatedAt: at.Add(time.Minute)},
			}},
			{IsResolved: true, Comments: []review.Comment{
				{DatabaseID: 5, Author: reviewer, CreatedAt: at},
				{DatabaseID: 6, Author: author, CreatedAt: at.Add(2 * time.Hour)},
			}},
		},
	}
	got := ClassifyReviewer(mr, reviewer.Login, nil)
	if got.Bucket != BucketActionRequired || got.Reason != "@alice replied after your review" {
		t.Fatalf("got %s (%q), want action for the reply in the other discussion", got.Bucket, got.Reason)
	}
	if pending := got.UnaddressedFeedback; len(pending) != 1 || pending[0].ID != 4 {
		t.Fatalf("feedback = %+v, want only the reply in the other discussion", pending)
	}
	if got.LastHumanBy != author.Login || !got.LastSelfActionAt.Equal(at.Add(time.Hour)) {
		t.Fatalf("reviewer's question changed the last participant: %s at %v", got.LastHumanBy, got.LastSelfActionAt)
	}
	mr.ReviewDecision = "APPROVED"
	mr.Reviews = []review.Review{{Author: reviewer, State: "APPROVED", SubmittedAt: at.Add(time.Hour)}}
	got = ClassifyReviewer(mr, reviewer.Login, nil)
	if got.Bucket != BucketApproved || len(got.UnaddressedFeedback) != 0 {
		t.Fatalf("approval after reply gave %s (%q), feedback %+v", got.Bucket, got.Reason, got.UnaddressedFeedback)
	}
}

func TestGitLabHumanApprovals(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	for _, login := range []string{"devin.lee", "claude-martin"} {
		dev := &review.Author{Login: login, TypeName: "User"}
		mr := review.Change{
			Platform: review.GitLab, Author: "alice", ReviewDecision: "APPROVED",
			Reviews: []review.Review{{Author: dev, State: "APPROVED", SubmittedAt: at}},
		}
		if got := Classify(mr, "alice", nil); got.Bucket != BucketApproved {
			t.Errorf("approval by %s: got %s", login, got.Bucket)
		}
		mr.HeadCommitAuthor, mr.HeadCommitDate = mr.Author, at.Add(time.Minute)
		mr.Comments = []review.Comment{{Author: dev, CreatedAt: at.Add(2 * time.Minute), Body: "See also the docs"}}
		if got := ClassifyReviewer(mr, login, nil); got.Bucket != BucketActionRequired {
			t.Errorf("push after %s approved: got %s", login, got.Bucket)
		}
	}
}

func TestGitLabUndatedReviewAfterComment(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	dev := &review.Author{Login: "dev"}
	for _, tc := range []struct {
		state string
		want  Bucket
	}{
		{"APPROVED", BucketApproved},
		{"CHANGES_REQUESTED", BucketAwaitingReReview},
	} {
		t.Run(tc.state, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: "alice", HeadCommitAuthor: "alice", HeadCommitDate: at.Add(time.Hour),
				Comments: []review.Comment{{Author: dev, CreatedAt: at}},
				Reviews:  []review.Review{{Author: dev, State: tc.state}},
			}
			got := ClassifyReviewer(mr, dev.Login, nil)
			if got.Bucket != tc.want || !got.LastSelfActionAt.Equal(at) {
				t.Fatalf("got %s (%q), last action %s, want %s with last action %s", got.Bucket, got.Reason, got.LastSelfActionAt, tc.want, at)
			}
		})
	}
}

func TestClassifyGitLabReviewerApproval(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, decision, ciState string
		draft, newCommit        bool
		bucket                  Bucket
		reason                  string
	}{
		{"draft", "REVIEW_REQUIRED", "SUCCESS", true, false, BucketWaitingReview, "draft MR by @alice"},
		{"remaining approvals", "REVIEW_REQUIRED", "SUCCESS", false, false, BucketApproved, "approved by you, waiting for remaining approvals"},
		{"changes still requested", "CHANGES_REQUESTED", "SUCCESS", false, false, BucketApproved, "approved by you, changes requested on this MR"},
		{"pending pipeline", "APPROVED", "PENDING", false, false, BucketApproved, "approved by you, waiting for pipeline"},
		{"failed pipeline", "APPROVED", "FAILURE", false, false, BucketApprovedCIFail, "approved by you with a failed pipeline"},
		{"ready to merge", "APPROVED", "SUCCESS", false, false, BucketApproved, "approved by you and ready to merge"},
		{"author update after approval", "APPROVED", "SUCCESS", false, true, BucketActionRequired, "@alice pushed updates after your review"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: "alice", IsDraft: tc.draft, Mergeable: "MERGEABLE", CIState: tc.ciState, ReviewDecision: tc.decision,
				Reviews: []review.Review{{Author: &review.Author{Login: "dev"}, State: "APPROVED", SubmittedAt: at}},
			}
			if tc.newCommit {
				mr.HeadCommitAuthor, mr.HeadCommitDate = "alice", at.Add(time.Hour)
			}
			got := ClassifyReviewer(mr, "dev", nil)
			if got.Bucket != tc.bucket || got.Reason != tc.reason || got.EffectiveReview != tc.decision {
				t.Fatalf("got %s (%q), review %s, want %s (%q), review %s", got.Bucket, got.Reason, got.EffectiveReview, tc.bucket, tc.reason, tc.decision)
			}
		})
	}
}

func TestClassifyReviewerDecisionWithLaterActivity(t *testing.T) {
	reviewedAt := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	pushedAt := reviewedAt.Add(time.Hour)
	commentAt := pushedAt.Add(time.Hour)
	author := &review.Author{Login: "alice"}
	dev := &review.Author{Login: "dev"}
	for _, tc := range []struct {
		name, platform, state string
		reviewedAt            time.Time
		resolvedReply         bool
		pending               int
		bucket                Bucket
		reason                string
	}{
		{"GitLab later comment", review.GitLab, "APPROVED", reviewedAt, false, 0, BucketActionRequired, "@alice pushed updates after your review"},
		{"GitLab unrelated resolved discussion", review.GitLab, "APPROVED", reviewedAt, true, 1, BucketActionRequired, "@alice pushed updates after your review"},
		{"GitLab reapproved", review.GitLab, "APPROVED", commentAt, false, 0, BucketApproved, "approved by you and ready to merge"},
		{"GitLab later comment after requesting changes", review.GitLab, "CHANGES_REQUESTED", reviewedAt, false, 0, BucketActionRequired, "@alice pushed updates after your review"},
		{"GitHub later comment", "", "APPROVED", reviewedAt, false, 0, BucketApproved, "approved by you; ready to merge"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := review.Change{
				Platform: tc.platform, Author: author.Login, HeadCommitAuthor: author.Login, HeadCommitDate: pushedAt,
				ReviewDecision: tc.state, Mergeable: "MERGEABLE", CIState: "SUCCESS",
				Reviews:  []review.Review{{Author: dev, State: tc.state, SubmittedAt: tc.reviewedAt}},
				Comments: []review.Comment{{Author: author, CreatedAt: pushedAt.Add(time.Minute), Body: "Pushed the update."}},
			}
			comment := review.Comment{Author: dev, CreatedAt: commentAt, Body: "Thanks."}
			if tc.resolvedReply {
				pr.ReviewThreads = []review.Thread{{IsResolved: true, Comments: []review.Comment{comment}}}
			} else {
				pr.Comments = append(pr.Comments, comment)
			}
			got := ClassifyReviewer(pr, dev.Login, nil)
			if got.Bucket != tc.bucket || got.Reason != tc.reason {
				t.Fatalf("got %s (%q), want %s (%q)", got.Bucket, got.Reason, tc.bucket, tc.reason)
			}
			if !got.LastSelfActionAt.Equal(commentAt) || len(got.UnaddressedFeedback) != tc.pending {
				t.Fatalf("last action = %s, feedback = %+v, want comment at %s and %d pending", got.LastSelfActionAt, got.UnaddressedFeedback, commentAt, tc.pending)
			}
		})
	}
}

func TestClassifyGitLabReviewerApprovalWithBotFilter(t *testing.T) {
	for _, tc := range []struct {
		name, approver, decision string
		filter                   *BotFilter
		bucket                   Bucket
	}{
		{"other approver filtered", "deploy-bot", "REVIEW_REQUIRED", nil, BucketActionRequired},
		{"viewer filtered", "dev", "REVIEW_REQUIRED", NewBotFilter(false, []string{"dev"}), BucketActionRequired},
		{"viewer included", "dev", "APPROVED", NewBotFilter(true, []string{"dev"}), BucketApproved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: "alice", Mergeable: "MERGEABLE", CIState: "SUCCESS", ReviewDecision: "APPROVED",
				Reviews: []review.Review{{Author: &review.Author{Login: tc.approver, TypeName: "User"}, State: "APPROVED"}},
			}
			got := ClassifyReviewer(mr, "dev", tc.filter)
			if got.Bucket != tc.bucket || got.EffectiveReview != tc.decision || got.PR.ReviewDecision != mr.ReviewDecision {
				t.Fatalf("got %s (%q), effective review %s, server decision %s, want %s, %s, %s",
					got.Bucket, got.Reason, got.EffectiveReview, got.PR.ReviewDecision, tc.bucket, tc.decision, mr.ReviewDecision)
			}
		})
	}
}
