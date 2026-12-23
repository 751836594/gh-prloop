package triage

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/review"
)

func TestTerminalChangeKeepsBucketWithoutRequestingAction(t *testing.T) {
	for _, state := range []string{" merged ", "CLOSED"} {
		pr := review.Change{State: state, CIState: "FAILURE", Author: "alice"}
		for _, item := range []TriagedPR{Classify(pr, "alice", nil), ClassifyReviewer(pr, "dev", nil)} {
			if item.Bucket != BucketCIFailed || item.IsActionable() || !strings.Contains(item.Reason, strings.ToLower(strings.TrimSpace(state))) {
				t.Errorf("%q: bucket = %s, actionable = %t, reason = %q", state, item.Bucket, item.IsActionable(), item.Reason)
			}
		}
	}
}

func TestChangeRequestEvidence(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	commentAt, ackAt := at.Add(time.Hour), at.Add(2*time.Hour)
	alice, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	request := review.Review{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at}
	comment := review.Comment{Author: alice, CreatedAt: commentAt, Body: "Updated the example."}
	for _, tc := range []struct {
		name        string
		comment     review.Comment
		wantComment time.Time
	}{
		{"author", comment, commentAt},
		{"previous round", review.Comment{Author: alice, CreatedAt: at.Add(-time.Hour), Body: "Done."}, time.Time{}},
		{"third party", review.Comment{Author: &review.Author{Login: "bob"}, CreatedAt: commentAt, Body: "Done."}, time.Time{}},
		{"bot command", review.Comment{Author: alice, CreatedAt: commentAt, Body: "/retest"}, time.Time{}},
		{"multiple commands", review.Comment{Author: alice, CreatedAt: commentAt, Body: "/retest\n\n/hold"}, time.Time{}},
		{"command with text", review.Comment{Author: alice, CreatedAt: commentAt, Body: "/retest\nAdded a test."}, commentAt},
		{"commit, inline reply and ACK only", review.Comment{}, time.Time{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := review.Change{
				Author: alice.Login, ReviewDecision: request.State,
				Reviews:        []review.Review{request, {Author: dev, State: request.State, SubmittedAt: at.Add(-2 * time.Hour)}},
				Comments:       []review.Comment{tc.comment},
				HeadCommitDate: commentAt, HeadCommitAuthor: alice.Login,
				ReviewThreads: []review.Thread{{DiscussionID: "other", Comments: []review.Comment{comment}}},
			}
			for _, platform := range []string{"", review.GitLab} {
				pr.Platform = platform
				for _, got := range []TriagedPR{ClassifyWithAck(pr, alice.Login, nil, ackAt), ClassifyReviewerWithAck(pr, dev.Login, nil, ackAt)} {
					if got.EffectiveReview != request.State || got.ChangesRequestedAt != at || got.LastSelfActionAt != ackAt {
						t.Fatalf("review = %q at %v, last action = %v", got.EffectiveReview, got.ChangesRequestedAt, got.LastSelfActionAt)
					}
					if !got.AuthorCommentAt.Equal(tc.wantComment) {
						t.Errorf("platform %q: author comment = %v, want %v", platform, got.AuthorCommentAt, tc.wantComment)
					}
				}
			}
		})
	}
}

func TestChangeRequestReviewComment(t *testing.T) {
	at := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	commentAt := at.Add(time.Hour)
	pr := review.Change{
		Author: "alice", ReviewDecision: "CHANGES_REQUESTED",
		Reviews: []review.Review{
			{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED", SubmittedAt: at},
			{Author: &review.Author{Login: "alice"}, State: "COMMENTED", Body: "Added a test.", SubmittedAt: commentAt},
		},
	}
	got := Classify(pr, "alice", nil)
	if got.AuthorCommentAt != commentAt || got.Bucket != BucketAwaitingReReview || strings.Contains(got.Reason, "addressed") {
		t.Fatalf("comment at %v, bucket %s, reason %q", got.AuthorCommentAt, got.Bucket, got.Reason)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	wire := strings.ToLower(string(data))
	if strings.Contains(wire, "authorcommentat") || strings.Contains(wire, "changesrequestedat") {
		t.Errorf("internal timestamps leaked into inbox JSON: %s", data)
	}
}

func TestGitHubChangeRequestWithoutAggregate(t *testing.T) {
	at := time.Unix(60, 0)
	alice, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	pr := review.Change{
		Author:   alice.Login,
		Reviews:  []review.Review{{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at}},
		Comments: []review.Comment{{Author: alice, Body: "I am out next week.", CreatedAt: at.Add(time.Minute)}},
	}
	for _, role := range []Role{RoleAuthor, RoleReviewer} {
		got := TriageAllForRole(role, []review.Change{pr}, "dev", nil, nil)[0]
		if got.EffectiveReview != "NONE" || got.ChangesRequestedAt != at || got.AuthorCommentAt != pr.Comments[0].CreatedAt {
			t.Errorf("%s: review %q, request %v, comment %v", role, got.EffectiveReview, got.ChangesRequestedAt, got.AuthorCommentAt)
		}
	}
	for _, state := range []string{"APPROVED", "DISMISSED"} {
		pr.Reviews = append(pr.Reviews[:1], review.Review{Author: dev, State: state, SubmittedAt: at.Add(2 * time.Minute)})
		got := Classify(pr, alice.Login, nil)
		if !got.ChangesRequestedAt.IsZero() || !got.AuthorCommentAt.IsZero() {
			t.Errorf("request survived %s", state)
		}
	}
}

func TestGitHubChangeRequestWithoutDetails(t *testing.T) {
	pr := review.Change{Author: "alice", ReviewDecision: "CHANGES_REQUESTED",
		Reviews: []review.Review{{Author: &review.Author{Login: "review[bot]"}, State: "CHANGES_REQUESTED", SubmittedAt: time.Unix(60, 0)}}}
	got := Classify(pr, "alice", nil)
	if got.Bucket != BucketWaitingReview || got.EffectiveReview != pr.ReviewDecision || !strings.Contains(got.Reason, "changes requested") || !got.ChangesRequestedAt.IsZero() {
		t.Fatalf("filtered request: %s (%s), review %q at %v", got.Bucket, got.Reason, got.EffectiveReview, got.ChangesRequestedAt)
	}
}

func TestGitHubSupersededChangeRequest(t *testing.T) {
	at := time.Unix(60, 0)
	dev := &review.Author{Login: "dev"}
	request := review.Review{DatabaseID: 1, Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at, Body: "Add tests."}
	followUpAt := at.Add(4 * time.Minute)
	for _, state := range []string{"APPROVED", "DISMISSED"} {
		t.Run(state, func(t *testing.T) {
			pr := review.Change{
				Author: "alice", ReviewDecision: "REVIEW_REQUIRED",
				Reviews: []review.Review{request, {Author: dev, State: state, SubmittedAt: followUpAt}},
			}
			got := Classify(pr, pr.Author, nil)
			if got.Bucket != BucketAwaitingReReview || got.EffectiveReview != pr.ReviewDecision || len(got.UnaddressedFeedback) != 0 {
				t.Errorf("bucket = %s, decision = %s, pending = %+v", got.Bucket, got.EffectiveReview, got.UnaddressedFeedback)
			}
			if got.Reason != "waiting for further review" {
				t.Errorf("no author reply or push recorded, got %q", got.Reason)
			}
			events, _ := FeedbackTimeline(&got, nil)
			if len(events) != 2 || events[0].State != request.State || events[0].Excerpt != request.Body || events[1].State != state {
				t.Errorf("review history = %+v", events)
			}
		})
	}

	t.Run("independent feedback", func(t *testing.T) {
		other := review.Review{DatabaseID: 2, Author: &review.Author{Login: "other"}, State: "CHANGES_REQUESTED", SubmittedAt: at.Add(time.Minute)}
		pr := review.Change{
			Author: "alice", ReviewDecision: other.State,
			Reviews:  []review.Review{{Author: dev, State: "APPROVED", SubmittedAt: followUpAt}, request, other},
			Comments: []review.Comment{{DatabaseID: 3, Author: dev, Body: "Document the option.", CreatedAt: at.Add(2 * time.Minute)}},
			ReviewThreads: []review.Thread{{Path: "example.go", Comments: []review.Comment{
				{DatabaseID: 4, Author: dev, Body: "Use the existing helper.", CreatedAt: at.Add(3 * time.Minute)},
			}}},
		}
		got := Classify(pr, pr.Author, nil)
		pending := got.UnaddressedFeedback
		if got.Bucket != BucketActionRequired || !got.ChangesRequestedAt.Equal(other.SubmittedAt) ||
			len(pending) != 3 || pending[0].ID != 2 || pending[1].ID != 3 || pending[2].ID != 4 {
			t.Errorf("bucket = %s, request at %v, pending = %+v", got.Bucket, got.ChangesRequestedAt, pending)
		}
	})
}

func TestClassifyInlineCommandKeepsFormalReview(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	reviewer := &review.Author{Login: "dev"}
	pr := review.Change{
		Author: "alice", ReviewDecision: "CHANGES_REQUESTED",
		Reviews: []review.Review{{Author: reviewer, State: "CHANGES_REQUESTED", Body: "/retest", SubmittedAt: at}},
		ReviewThreads: []review.Thread{{Comments: []review.Comment{
			{Author: reviewer, Body: "/retest", CreatedAt: at.Add(time.Minute)},
		}}},
	}
	got := Classify(pr, pr.Author, nil)
	pending := got.UnaddressedFeedback
	if got.Bucket != BucketActionRequired || got.ChangesRequestedAt != at || len(pending) != 1 || pending[0].Kind != "review:CHANGES_REQUESTED" {
		t.Fatalf("expected only the formal change request, got %s at %v with feedback %+v", got.Bucket, got.ChangesRequestedAt, pending)
	}
	if got.LastHumanAt == nil || *got.LastHumanAt != at {
		t.Errorf("last feedback time = %v, want %v", got.LastHumanAt, at)
	}
}

func TestClassifyOwnInlineCommandKeepsActivity(t *testing.T) {
	at := time.Unix(100, 0).UTC()
	commandAt := at.Add(time.Minute)
	mr := review.Change{
		Platform: review.GitLab, Author: "alice",
		ReviewThreads: []review.Thread{{Comments: []review.Comment{
			{Author: &review.Author{Login: "alice"}, Body: "Updated the example.", CreatedAt: at},
			{Author: &review.Author{Login: "dev"}, Body: "/retest", CreatedAt: commandAt},
		}}},
	}
	got, discussion := ClassifyReviewerWithDiscussion(mr, "dev", nil)
	if got.LastSelfActionAt != commandAt || got.Bucket != BucketAwaitingReReview || len(got.UnaddressedFeedback) != 0 {
		t.Fatalf("own command should advance activity: %s at %v with feedback %+v", got.Bucket, got.LastSelfActionAt, got.UnaddressedFeedback)
	}
	if len(discussion) != 1 || discussion[0].Author != mr.Author {
		t.Errorf("unexpected discussion context: %+v", discussion)
	}
}

func TestClassifyTimelineAndBuckets(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(1 * time.Hour)
	t2 := t0.Add(2 * time.Hour)
	line206 := 206

	t.Run("unaddressed human inline thread triggers ACTION_REQUIRED", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "samanhappy/mcphub",
			Number:         1913,
			Author:         "junwen-lu",
			Mergeable:      "MERGEABLE",
			CIState:        "SUCCESS",
			HeadCommitDate: t0,
			ReviewThreads: []github.ReviewThread{
				{
					Path: "src/services/oauthClientRegistration.ts",
					Line: &line206,
					Comments: []github.Comment{
						{
							Author:    &github.Author{Login: "samanhappy", TypeName: "User"},
							CreatedAt: t1,
							Body:      "[P2] token68 can start with /",
						},
					},
				},
			},
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketActionRequired {
			t.Fatalf("got bucket %s, want %s", got.Bucket, BucketActionRequired)
		}
		if len(got.UnaddressedFeedback) != 1 || got.UnaddressedFeedback[0].Line != 206 {
			t.Fatalf("unexpected feedback: %+v", got.UnaddressedFeedback)
		}
	})

	t.Run("bot comments alone do not trigger ACTION_REQUIRED", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "org/repo",
			Number:         10,
			Author:         "junwen-lu",
			Mergeable:      "MERGEABLE",
			CIState:        "SUCCESS",
			HeadCommitDate: t0,
			Comments: []github.Comment{
				{Author: &github.Author{Login: "coderabbitai", TypeName: "Bot"}, CreatedAt: t1, Body: "summary"},
			},
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketWaitingReview {
			t.Fatalf("got bucket %s, want %s", got.Bucket, BucketWaitingReview)
		}
	})

	t.Run("CHANGES_REQUESTED already followed by newer commit becomes AWAITING_RE_REVIEW", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "kubescape/kubescape",
			Number:         7096,
			Author:         "junwen-lu",
			Mergeable:      "MERGEABLE",
			ReviewDecision: "CHANGES_REQUESTED",
			CIState:        "SUCCESS",
			HeadCommitDate: t2,
			Reviews: []github.Review{
				{Author: &github.Author{Login: "matthyx", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t1, Body: "fix secret leak"},
			},
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketAwaitingReReview {
			t.Fatalf("got bucket %s, want %s", got.Bucket, BucketAwaitingReReview)
		}
	})

	t.Run("APPROVED PR with failing CI lands in APPROVED_CI_FAIL", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "projectdiscovery/katana",
			Number:         2350,
			Author:         "junwen-lu",
			Mergeable:      "MERGEABLE",
			ReviewDecision: "APPROVED",
			CIState:        "FAILURE",
			HeadCommitDate: t0,
			Reviews: []github.Review{
				{Author: &github.Author{Login: "dwisiswant0", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1, Body: "Nothing blocks this."},
			},
			Checks: []github.CheckContext{
				{Name: "Test Builds (windows-latest)", Conclusion: "FAILURE"},
			},
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketApprovedCIFail || !strings.Contains(got.Reason, "Test Builds (windows-latest)") {
			t.Fatalf("got bucket %s (%s), want %s with check name", got.Bucket, got.Reason, BucketApprovedCIFail)
		}
	})

	t.Run("bot command comments like @coderabbitai review are ignored", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "projectdiscovery/katana",
			Number:         2348,
			Author:         "junwen-lu",
			Mergeable:      "MERGEABLE",
			CIState:        "SUCCESS",
			HeadCommitDate: t0,
			Comments: []github.Comment{
				{Author: &github.Author{Login: "Mzack9999", TypeName: "User"}, CreatedAt: t1, Body: "@coderabbitai review"},
			},
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketWaitingReview {
			t.Fatalf("got bucket %s, want %s", got.Bucket, BucketWaitingReview)
		}
	})

	t.Run("CONFLICTING takes priority over CI passing", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "walidboulanouar/freefall",
			Number:         213,
			Author:         "junwen-lu",
			BaseRef:        "main",
			Mergeable:      "CONFLICTING",
			CIState:        "SUCCESS",
			HeadCommitDate: t1,
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketConflicting || !got.IsActionable() {
			t.Fatalf("got bucket %s (actionable=%v), want %s", got.Bucket, got.IsActionable(), BucketConflicting)
		}
	})

	t.Run("inline verification note within approval grace stays APPROVED", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "projectdiscovery/nuclei",
			Number:         9040,
			Author:         "junwen-lu",
			Mergeable:      "MERGEABLE",
			ReviewDecision: "APPROVED",
			CIState:        "SUCCESS",
			HeadCommitDate: t0,
			Reviews: []github.Review{
				{Author: &github.Author{Login: "dogancanbakir", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1, Body: "LGTM"},
			},
			ReviewThreads: []github.ReviewThread{
				{
					Path: "pkg/auth.go",
					Comments: []github.Comment{
						{Author: &github.Author{Login: "dogancanbakir", TypeName: "User"}, CreatedAt: t1.Add(10 * time.Second), Body: "++ reproduced"},
					},
				},
			},
		}
		got := Classify(pr, "junwen-lu", nil)
		if got.Bucket != BucketApproved || got.IsActionable() {
			t.Fatalf("got bucket %s, want %s", got.Bucket, BucketApproved)
		}
	})

	t.Run("TriageAll orders buckets by priority then UpdatedAt", func(t *testing.T) {
		sorted := TriageAll([]github.PullRequest{
			{Repo: "a/wait", Number: 1, Author: "me", Mergeable: "MERGEABLE", CIState: "SUCCESS", UpdatedAt: t2},
			{Repo: "a/fail", Number: 2, Author: "me", Mergeable: "MERGEABLE", CIState: "FAILURE", UpdatedAt: t0},
			{Repo: "a/conf", Number: 3, Author: "me", Mergeable: "CONFLICTING", CIState: "SUCCESS", UpdatedAt: t1},
		}, "me", nil)
		if sorted[0].Bucket != BucketConflicting || sorted[1].Bucket != BucketCIFailed || sorted[2].Bucket != BucketWaitingReview {
			t.Fatalf("unexpected bucket order: %s, %s, %s", sorted[0].Bucket, sorted[1].Bucket, sorted[2].Bucket)
		}
	})
}

func TestClassifyAuthorRepliesAndEdgeHelpers(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(1 * time.Hour)
	t2 := t0.Add(2 * time.Hour)

	t.Run("author reply in comment and thread clears prior human feedback", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "org/app",
			Number:         42,
			Author:         "me",
			Mergeable:      "MERGEABLE",
			CIState:        "SUCCESS",
			HeadCommitDate: t0,
			Comments: []github.Comment{
				{Author: &github.Author{Login: "reviewer", TypeName: "User"}, CreatedAt: t1, Body: "please rename"},
				{Author: &github.Author{Login: "me", TypeName: "User"}, CreatedAt: t2, Body: "done!"},
			},
			Reviews: []github.Review{
				{Author: &github.Author{Login: "me", TypeName: "User"}, State: "COMMENTED", SubmittedAt: t2, Body: "replied"},
				{Author: &github.Author{Login: "coderabbitai", TypeName: "Bot"}, State: "COMMENTED", SubmittedAt: t2, Body: "bot"},
			},
			ReviewThreads: []github.ReviewThread{
				{IsResolved: true, Path: "done.go", Comments: []github.Comment{
					{Author: &github.Author{Login: "reviewer", TypeName: "User"}, CreatedAt: t2.Add(time.Minute), Body: "old resolved"},
				}},
				{IsResolved: false, Path: "a.go", Comments: []github.Comment{
					{Author: &github.Author{Login: "coderabbitai", TypeName: "Bot"}, CreatedAt: t1, Body: "bot nit"},
					{Author: &github.Author{Login: "reviewer", TypeName: "User"}, CreatedAt: t1, Body: "fix this"},
					{Author: &github.Author{Login: "me", TypeName: "User"}, CreatedAt: t2, Body: "fixed"},
				}},
			},
		}
		got := Classify(pr, "", nil)
		if got.Bucket != BucketAwaitingReReview {
			t.Fatalf("got %s (%s), want %s", got.Bucket, got.Reason, BucketAwaitingReReview)
		}
	})

	t.Run("non-empty COMMENTED review triggers ACTION_REQUIRED while multiline slash comment is kept", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:           "org/app",
			Number:         43,
			Author:         "me",
			Mergeable:      "MERGEABLE",
			CIState:        "SUCCESS",
			HeadCommitDate: t0,
			Comments: []github.Comment{
				{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t1, Body: "/retest\nalso please add a test"},
			},
		}
		got := Classify(pr, "me", nil)
		if got.Bucket != BucketActionRequired || len(got.UnaddressedFeedback) != 1 {
			t.Fatalf("got %s feedback=%d", got.Bucket, len(got.UnaddressedFeedback))
		}
	})

	t.Run("BucketOrder and IsFailingConclusion cover edge values", func(t *testing.T) {
		if BucketOrder(Bucket("UNKNOWN")) != 99 {
			t.Fatalf("expected unknown bucket priority 99, got %d", BucketOrder(Bucket("UNKNOWN")))
		}
		if !IsFailingConclusion("timed_out") || !IsFailingConclusion("ACTION_REQUIRED") || IsFailingConclusion("SUCCESS") {
			t.Fatal("unexpected IsFailingConclusion behavior")
		}
	})
}

func TestClassifyEffectiveApprovalWithoutBranchProtection(t *testing.T) {
	t0 := time.Date(2026, 12, 17, 23, 40, 0, 0, time.UTC)
	t1 := t0.Add(16 * time.Minute)
	t2 := t0.Add(40 * time.Minute)
	t3 := t2.Add(30 * time.Second)

	cases := []struct {
		name       string
		pr         github.PullRequest
		wantBucket Bucket
	}{
		{
			name: "human APPROVED review with empty reviewDecision clears pre-approval comments",
			pr: github.PullRequest{
				Repo:           "org/unprotected",
				Number:         6463,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "",
				CIState:        "SUCCESS",
				HeadCommitDate: t0,
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t1, Body: "approved workflow runs"},
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t2, Body: "CI is green"},
				},
				Reviews: []github.Review{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t3},
				},
			},
			wantBucket: BucketApproved,
		},
		{
			name: "human APPROVED review with empty reviewDecision and failing CI triggers APPROVED_CI_FAIL",
			pr: github.PullRequest{
				Repo:           "org/unprotected",
				Number:         6464,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "",
				CIState:        "FAILURE",
				HeadCommitDate: t0,
				Reviews: []github.Review{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1},
				},
				Checks: []github.CheckContext{
					{Name: "unit-tests", Conclusion: "FAILURE"},
				},
			},
			wantBucket: BucketApprovedCIFail,
		},
		{
			name: "bot APPROVED review with empty reviewDecision does not mark PR approved",
			pr: github.PullRequest{
				Repo:           "org/router",
				Number:         3328,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "",
				CIState:        "SUCCESS",
				HeadCommitDate: t0,
				Reviews: []github.Review{
					{Author: &github.Author{Login: "devin-ai-integration", TypeName: "Bot"}, State: "APPROVED", SubmittedAt: t1},
				},
			},
			wantBucket: BucketWaitingReview,
		},
		{
			name: "human APPROVED superseded by CHANGES_REQUESTED is not approved",
			pr: github.PullRequest{
				Repo:           "org/unprotected",
				Number:         6465,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "",
				CIState:        "SUCCESS",
				HeadCommitDate: t3,
				Reviews: []github.Review{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1},
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t2, Body: "please fix"},
				},
			},
			wantBucket: BucketAwaitingReReview,
		},
		{
			name: "human APPROVED followed by DISMISSED is not approved",
			pr: github.PullRequest{
				Repo:           "org/unprotected",
				Number:         6466,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "",
				CIState:        "SUCCESS",
				HeadCommitDate: t0,
				Reviews: []github.Review{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1, Body: "LGTM"},
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "DISMISSED", SubmittedAt: t2, Body: "LGTM"},
				},
			},
			wantBucket: BucketAwaitingReReview,
		},
		{
			name: "REVIEW_REQUIRED from branch protection overrides single human APPROVED",
			pr: github.PullRequest{
				Repo:           "org/protected",
				Number:         6467,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "REVIEW_REQUIRED",
				CIState:        "SUCCESS",
				HeadCommitDate: t0,
				Reviews: []github.Review{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1},
				},
			},
			wantBucket: BucketAwaitingReReview,
		},
		{
			name: "post-approval human comment beyond grace window still triggers ACTION_REQUIRED",
			pr: github.PullRequest{
				Repo:           "org/unprotected",
				Number:         6468,
				Author:         "me",
				Mergeable:      "MERGEABLE",
				ReviewDecision: "",
				CIState:        "SUCCESS",
				HeadCommitDate: t0,
				Reviews: []github.Review{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1},
				},
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t1.Add(10 * time.Minute), Body: "actually please add a regression test"},
				},
			},
			wantBucket: BucketActionRequired,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Classify(tc.pr, "me", nil)
			if got.Bucket != tc.wantBucket {
				t.Fatalf("got bucket %s (%s), want %s", got.Bucket, got.Reason, tc.wantBucket)
			}
		})
	}

	t.Run("EffectiveReviewDecision matches derived unprotected approvals and explicit decisions", func(t *testing.T) {
		unprotectedApproved := github.PullRequest{
			Repo: "org/unprotected", Number: 1, Author: "me", ReviewDecision: "",
			Reviews: []github.Review{{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1}},
		}
		if got := EffectiveReviewDecision(unprotectedApproved, "me", nil); got != "APPROVED" {
			t.Fatalf("unprotected approved = %q, want APPROVED", got)
		}
		botOnly := github.PullRequest{
			Repo: "org/unprotected", Number: 2, Author: "me", ReviewDecision: "",
			Reviews: []github.Review{{Author: &github.Author{Login: "coderabbitai", TypeName: "Bot"}, State: "APPROVED", SubmittedAt: t1}},
		}
		if got := EffectiveReviewDecision(botOnly, "me", nil); got != "NONE" {
			t.Fatalf("bot-only approved = %q, want NONE", got)
		}
		protected := github.PullRequest{
			Repo: "org/protected", Number: 3, Author: "me", ReviewDecision: "REVIEW_REQUIRED",
			Reviews: []github.Review{{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t1}},
		}
		if got := EffectiveReviewDecision(protected, "me", nil); got != "REVIEW_REQUIRED" {
			t.Fatalf("protected = %q, want REVIEW_REQUIRED", got)
		}
	})
}

func TestClassifyCommitOwnership(t *testing.T) {
	t0 := time.Date(2026, 12, 18, 3, 0, 0, 0, time.UTC)
	t1 := t0.Add(2 * time.Hour)
	t2 := t0.Add(4 * time.Hour)
	t3 := t0.Add(6 * time.Hour)

	t.Run("maintainer-pushed head commit does not hide feedback posted after user last commit", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:             "org/deck",
			Number:           3662,
			Author:           "me",
			Mergeable:        "MERGEABLE",
			CIState:          "SUCCESS",
			HeadCommitDate:   t3,
			HeadCommitAuthor: "maint",
			RecentCommits: []github.CommitInfo{
				{CommittedDate: t0, AuthorLogin: "me"},
				{CommittedDate: t3, AuthorLogin: "maint"},
			},
			Comments: []github.Comment{
				{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t2, Body: "please check edge case before I merge"},
			},
		}
		got := Classify(pr, "me", nil)
		if got.Bucket != BucketActionRequired {
			t.Fatalf("got bucket %s (%s), want %s", got.Bucket, got.Reason, BucketActionRequired)
		}
		if !got.LastSelfActionAt.Equal(t0) {
			t.Fatalf("LastSelfActionAt = %v, want %v", got.LastSelfActionAt, t0)
		}
	})

	t.Run("maintainer branch update preserves earlier self commit so addressed review stays cleared", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:             "org/deck",
			Number:           3663,
			Author:           "me",
			Mergeable:        "MERGEABLE",
			CIState:          "SUCCESS",
			HeadCommitDate:   t3,
			HeadCommitAuthor: "maint",
			RecentCommits: []github.CommitInfo{
				{CommittedDate: t2, AuthorLogin: "me"},
				{CommittedDate: t3, AuthorLogin: "maint"},
			},
			Reviews: []github.Review{
				{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t1, Body: "fix lint"},
			},
		}
		got := Classify(pr, "me", nil)
		if got.Bucket != BucketAwaitingReReview {
			t.Fatalf("got bucket %s (%s), want %s", got.Bucket, got.Reason, BucketAwaitingReReview)
		}
		if !got.LastSelfActionAt.Equal(t2) {
			t.Fatalf("LastSelfActionAt = %v, want %v", got.LastSelfActionAt, t2)
		}
	})

	t.Run("maintainer head commit without RecentCommits leaves LastSelfActionAt zero", func(t *testing.T) {
		pr := github.PullRequest{
			Repo:             "org/deck",
			Number:           3664,
			Author:           "me",
			Mergeable:        "MERGEABLE",
			CIState:          "SUCCESS",
			HeadCommitDate:   t3,
			HeadCommitAuthor: "maint",
			Comments: []github.Comment{
				{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t1, Body: "needs follow-up"},
			},
		}
		got := Classify(pr, "me", nil)
		if got.Bucket != BucketActionRequired || !got.LastSelfActionAt.IsZero() {
			t.Fatalf("got bucket=%s lastSelf=%v, want ACTION_REQUIRED with zero lastSelf", got.Bucket, got.LastSelfActionAt)
		}
	})
}

func TestClassifyWithAck(t *testing.T) {
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(1 * time.Hour)
	t2 := t0.Add(2 * time.Hour)
	t3 := t0.Add(3 * time.Hour)

	pr := github.PullRequest{
		Repo:           "asheshgoplani/agent-deck",
		Number:         3662,
		Author:         "me",
		Mergeable:      "MERGEABLE",
		CIState:        "SUCCESS",
		HeadCommitDate: t0,
		Comments: []github.Comment{
			{Author: &github.Author{Login: "asheshgoplani", TypeName: "User"}, CreatedAt: t1, Body: "Nothing needed from you."},
		},
	}

	t.Run("ack moves old maintainer status comment out of ACTION_REQUIRED", func(t *testing.T) {
		acks := map[string]time.Time{"asheshgoplani/agent-deck#3662": t2}
		got := TriageAllWithAcks([]github.PullRequest{pr}, "me", nil, acks)
		if len(got) != 1 || got[0].Bucket != BucketAwaitingReReview || !got[0].AckedLocally {
			t.Fatalf("got %+v, want AWAITING_RE_REVIEW with AckedLocally=true", got)
		}
		if !strings.Contains(got[0].Reason, "acknowledged locally") {
			t.Fatalf("expected acknowledged locally reason, got %q", got[0].Reason)
		}
	})

	t.Run("CI_FAILED reason previews up to two failing check names with overflow count", func(t *testing.T) {
		failing := github.PullRequest{
			Repo: "org/app", Number: 50, Author: "me", Mergeable: "MERGEABLE", CIState: "FAILURE", HeadCommitDate: t0,
			Checks: []github.CheckContext{
				{Name: "lint", Conclusion: "FAILURE"},
				{Name: "unit-tests", Conclusion: "FAILURE"},
				{Name: "e2e", Conclusion: "TIMED_OUT"},
			},
		}
		got := Classify(failing, "me", nil)
		if got.Bucket != BucketCIFailed || !strings.Contains(got.Reason, "lint, unit-tests (+1 more)") {
			t.Fatalf("got bucket=%s reason=%q", got.Bucket, got.Reason)
		}
	})

	t.Run("new comment posted after ack resurfaces PR in ACTION_REQUIRED", func(t *testing.T) {
		withNew := pr
		withNew.Comments = append([]github.Comment{}, pr.Comments...)
		withNew.Comments = append(withNew.Comments, github.Comment{
			Author: &github.Author{Login: "asheshgoplani", TypeName: "User"}, CreatedAt: t3, Body: "actually please rebase",
		})
		got := ClassifyWithAck(withNew, "me", nil, t2)
		if got.Bucket != BucketActionRequired || len(got.UnaddressedFeedback) != 1 {
			t.Fatalf("got bucket=%s feedback=%d, want ACTION_REQUIRED with 1 item", got.Bucket, len(got.UnaddressedFeedback))
		}
	})

	t.Run("ack does not suppress merge conflicts or CI failures", func(t *testing.T) {
		conflicting := pr
		conflicting.Mergeable = "CONFLICTING"
		conflicting.BaseRef = "main"
		got := ClassifyWithAck(conflicting, "me", nil, t2)
		if got.Bucket != BucketConflicting {
			t.Fatalf("got %s, want CONFLICTING", got.Bucket)
		}
	})
}

func TestClassifyCIFlakeAck(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	base := github.PullRequest{
		Repo:           "org/app",
		Number:         99,
		Author:         "me",
		HeadSHA:        "aaa111",
		HeadCommitDate: t0,
		Mergeable:      "MERGEABLE",
		ReviewDecision: "APPROVED",
		CIState:        "FAILURE",
		Checks: []github.CheckContext{
			{Name: "Test (windows)", Conclusion: "FAILURE"},
		},
	}
	ciAck := AckInfo{
		At:              t1,
		CIHeadSHA:       "aaa111",
		CIFailingChecks: []string{"Test (windows)", "Test (macos)"},
	}

	// Matching SHA + subset of acked failing checks moves APPROVED_CI_FAIL -> APPROVED.
	got := ClassifyWithAckInfo(base, "me", nil, ciAck)
	if got.Bucket != BucketApproved || !got.CIAckedLocally || !got.AckedLocally {
		t.Fatalf("expected APPROVED with CIAckedLocally, got bucket=%s ciAck=%v ack=%v (%s)", got.Bucket, got.CIAckedLocally, got.AckedLocally, got.Reason)
	}

	// Unapproved CI_FAILED moves to AWAITING_RE_REVIEW.
	unapproved := base
	unapproved.ReviewDecision = ""
	gotUnapproved := ClassifyWithAckInfo(unapproved, "me", nil, ciAck)
	if gotUnapproved.Bucket != BucketAwaitingReReview || !gotUnapproved.CIAckedLocally {
		t.Fatalf("expected AWAITING_RE_REVIEW with CIAckedLocally, got %s (%s)", gotUnapproved.Bucket, gotUnapproved.Reason)
	}

	// New commit SHA wakes up APPROVED_CI_FAIL immediately.
	newCommit := base
	newCommit.HeadSHA = "bbb222"
	if res := ClassifyWithAckInfo(newCommit, "me", nil, ciAck); res.Bucket != BucketApprovedCIFail || res.CIAckedLocally {
		t.Fatalf("expected new SHA to wake APPROVED_CI_FAIL, got %s ciAck=%v", res.Bucket, res.CIAckedLocally)
	}

	// New failing check wakes up immediately even on same SHA.
	newCheck := base
	newCheck.Checks = append(append([]github.CheckContext{}, base.Checks...), github.CheckContext{Name: "Lint", Conclusion: "FAILURE"})
	if res := ClassifyWithAckInfo(newCheck, "me", nil, ciAck); res.Bucket != BucketApprovedCIFail || res.CIAckedLocally {
		t.Fatalf("expected new failing check to wake APPROVED_CI_FAIL, got %s ciAck=%v", res.Bucket, res.CIAckedLocally)
	}

	// New human comment after ack wakes up as ACTION_REQUIRED.
	newComment := base
	newComment.Comments = []github.Comment{{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t1.Add(time.Minute), Body: "please fix"}}
	res := ClassifyWithAckInfo(newComment, "me", nil, ciAck)
	if res.Bucket != BucketActionRequired || res.CIAckedLocally || res.CISnoozed() || res.InboxAction(RoleAuthor) != "inspect_ci" {
		t.Fatalf("new GitHub feedback should wake the CI failure: %+v", res)
	}

	// Reviewer perspective also honors CI ack when self-approved.
	revPR := unapproved
	revPR.Author = "alice"
	revPR.Reviews = []github.Review{{Author: &github.Author{Login: "me", TypeName: "User"}, State: "APPROVED", SubmittedAt: t0}}
	if res := ClassifyReviewerWithAckInfo(revPR, "me", nil, ciAck); res.Bucket != BucketApproved || !res.CIAckedLocally {
		t.Fatalf("expected reviewer self-approved CI ack -> APPROVED, got %s ciAck=%v", res.Bucket, res.CIAckedLocally)
	}
}

func TestReviewerCIAckDistinguishesSameNamedJobs(t *testing.T) {
	pr := review.Change{
		Repo: "org/app", Number: 9, Author: "dev", HeadSHA: "abc", CIState: "FAILURE",
		Checks: []review.Check{
			{Name: "test", JobID: 11, Conclusion: "FAILURE"},
			{Name: "test", JobID: 12, Conclusion: "FAILURE"},
		},
	}
	ack := AckInfo{At: time.Unix(1, 0), CIHeadSHA: pr.HeadSHA, CIFailingChecks: FailingCheckKeys(pr.Checks)}
	pr.Checks[0].Conclusion = "SUCCESS"
	before := ClassifyReviewerWithAckInfo(pr, "me", nil, ack)
	if !before.CIAckedLocally {
		t.Fatal("the remaining original failure should stay snoozed")
	}
	prev := BuildSnapshotMap([]TriagedPR{before})
	pr.Checks[1].JobID = 13
	after := ClassifyReviewerWithAckInfo(pr, "me", nil, ack)
	if after.Bucket != BucketCIFailed || after.CIAckedLocally {
		t.Fatalf("reviewer missed the failed retry: %+v", after)
	}
	d := ComputeDelta(prev, []TriagedPR{after}, nil, ack.At, ack.At.Add(time.Minute))
	if len(d.Changes) != 1 || d.Changes[0].CurrBucket != BucketCIFailed {
		t.Fatalf("failed retry missing from changes: %+v", d)
	}
}

func TestClassifyGitLabDiscussions(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	mr := review.Change{
		Platform: review.GitLab, Author: author.Login, ReviewDecision: "APPROVED",
		HeadCommitDate: at.Add(time.Hour), HeadCommitAuthor: author.Login,
		Reviews: []review.Review{{Author: reviewer, State: "APPROVED", SubmittedAt: at}},
		ReviewThreads: []review.Thread{
			{Path: "one.go", Comments: []review.Comment{
				{DatabaseID: 1, Author: reviewer, CreatedAt: at},
				{DatabaseID: 2, Author: author, CreatedAt: at.Add(time.Minute)},
			}},
			{Comments: []review.Comment{{DatabaseID: 3, Author: reviewer, CreatedAt: at}}},
			{IsResolved: true, Comments: []review.Comment{
				{DatabaseID: 4, Author: reviewer, CreatedAt: at.Add(2 * time.Hour)},
			}},
		},
	}
	got := Classify(mr, "", nil)
	if got.Bucket != BucketActionRequired || got.Reason != "unanswered discussion from @dev" {
		t.Fatalf("bucket = %s (%q), want action for the other discussion", got.Bucket, got.Reason)
	}
	if pending := got.UnaddressedFeedback; len(pending) != 1 || pending[0].ID != 3 {
		t.Fatalf("feedback = %+v, want only the unanswered discussion", pending)
	}
}

func TestClassifyGitLabAuthorOverviewFeedback(t *testing.T) {
	committedAt := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	feedbackAt := committedAt.Add(time.Hour)
	commentAt := feedbackAt.Add(time.Hour)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	for _, tc := range []struct {
		name          string
		commitAt      time.Time
		resolved      bool
		overviewReply bool
		want          Bucket
		pending       int
	}{
		{name: "inline reply", commitAt: committedAt, want: BucketActionRequired, pending: 1},
		{name: "resolved discussion", commitAt: committedAt, resolved: true, want: BucketActionRequired, pending: 1},
		{name: "overview reply", commitAt: committedAt, overviewReply: true, want: BucketAwaitingReReview},
		{name: "new commit", commitAt: feedbackAt.Add(time.Minute), want: BucketAwaitingReReview},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reply := review.Comment{Author: author, CreatedAt: commentAt, Body: "Renamed it."}
			mr := review.Change{
				Platform: review.GitLab, Author: author.Login, HeadCommitAuthor: author.Login, HeadCommitDate: tc.commitAt,
				Comments: []review.Comment{{DatabaseID: 1, Author: reviewer, CreatedAt: feedbackAt, Body: "Please add a test."}},
				ReviewThreads: []review.Thread{{Path: "retry.go", IsResolved: tc.resolved, Comments: []review.Comment{
					{Author: reviewer, CreatedAt: committedAt, Body: "Please rename this."},
					reply,
				}}},
			}
			if tc.overviewReply {
				mr.Comments = append(mr.Comments, review.Comment{Author: author, CreatedAt: commentAt, Body: "I added a test."})
			}
			got := Classify(mr, author.Login, nil)
			pending := got.UnaddressedFeedback
			if got.Bucket != tc.want || len(pending) != tc.pending || (len(pending) != 0 && pending[0].ID != 1) {
				t.Fatalf("got %s with feedback %+v, want %s with %d overview comments", got.Bucket, pending, tc.want, tc.pending)
			}
			if !tc.resolved && !got.LastSelfActionAt.Equal(commentAt) {
				t.Errorf("last action = %s, want %s", got.LastSelfActionAt, commentAt)
			}
		})
	}
}

func TestClassifyGitLabAuthorAck(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author := &review.Author{Login: "alice"}
	reviewer := &review.Author{Login: "dev"}
	for _, tc := range []struct {
		name                            string
		overviewAt, inlineAt, commentAt time.Time
		pending                         int64
		acked                           bool
	}{
		{"feedback at cutoff", at, at, time.Time{}, 0, true},
		{"new overview feedback", at.Add(time.Minute), at, time.Time{}, 1, false},
		{"new reply in independent discussion", at, at.Add(time.Minute), at.Add(2 * time.Minute), 4, false},
		{"author activity replaces local ack", at, at, at.Add(time.Minute), 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			other := review.Thread{Path: "other.go", Comments: []review.Comment{
				{DatabaseID: 2, Author: reviewer, CreatedAt: at.Add(-time.Minute)},
			}}
			if !tc.commentAt.IsZero() {
				other.Comments = append(other.Comments, review.Comment{Author: author, CreatedAt: tc.commentAt})
			}
			mr := review.Change{
				Platform: review.GitLab, Author: author.Login, ReviewDecision: "REVIEW_REQUIRED",
				Comments: []review.Comment{{DatabaseID: 1, Author: reviewer, CreatedAt: tc.overviewAt}},
				ReviewThreads: []review.Thread{other, {Path: "retry.go", Comments: []review.Comment{
					{DatabaseID: 3, Author: reviewer, CreatedAt: at.Add(-time.Minute)},
					{DatabaseID: 4, Author: reviewer, CreatedAt: tc.inlineAt},
				}}},
			}
			got := ClassifyWithAck(mr, author.Login, nil, at)
			assertGitLabAckFeedback(t, got, tc.pending, tc.acked)
			if !got.LastSelfActionAt.Equal(later(at, tc.commentAt)) || got.EffectiveReview != "REVIEW_REQUIRED" {
				t.Fatalf("last self action = %v, review = %s", got.LastSelfActionAt, got.EffectiveReview)
			}
		})
	}
}

func assertGitLabAckFeedback(t *testing.T, got TriagedPR, pendingID int64, acked bool) {
	t.Helper()
	want := BucketAwaitingReReview
	if pendingID != 0 {
		want = BucketActionRequired
	}
	if got.Bucket != want || got.AckedLocally != acked {
		t.Fatalf("got %s with ack=%v (%q), want %s with ack=%v", got.Bucket, got.AckedLocally, got.Reason, want, acked)
	}
	pending := got.UnaddressedFeedback
	if pendingID == 0 && len(pending) != 0 || pendingID != 0 && (len(pending) != 1 || pending[0].ID != pendingID) {
		t.Fatalf("feedback = %+v, want only ID %d (0 means none)", pending, pendingID)
	}
}

func TestClassifyGitLabAuthorAckPreservesBlockers(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, decision, mergeable, ci string
		want                          Bucket
	}{
		{"changes requested", "CHANGES_REQUESTED", "MERGEABLE", "SUCCESS", BucketActionRequired},
		{"merge conflict", "REVIEW_REQUIRED", "CONFLICTING", "SUCCESS", BucketConflicting},
		{"pipeline failure", "REVIEW_REQUIRED", "MERGEABLE", "FAILURE", BucketCIFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{
				Platform: review.GitLab, Author: "alice", ReviewDecision: tc.decision, Mergeable: tc.mergeable, CIState: tc.ci,
				ReviewThreads: []review.Thread{{Comments: []review.Comment{
					{Author: &review.Author{Login: "dev"}, CreatedAt: at},
				}}},
			}
			got := ClassifyWithAck(mr, mr.Author, nil, at)
			if got.Bucket != tc.want || got.AckedLocally || len(got.UnaddressedFeedback) != 0 {
				t.Fatalf("got %s with ack=%v and feedback %+v, want %s with no pending notes", got.Bucket, got.AckedLocally, got.UnaddressedFeedback, tc.want)
			}
		})
	}
}

func TestLookupAckInfoByPlatform(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, platform, key string
		found               bool
	}{
		{"GitLab normalized MR reference", review.GitLab, "group/team/project!23", true},
		{"GitLab ignores GitHub reference", review.GitLab, "group/team/project#23", false},
		{"GitHub normalized PR reference", "", "group/team/project#23", true},
		{"GitHub original case reference", "", "Group/Team/Project#23", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := review.Change{Platform: tc.platform, Repo: "Group/Team/Project", Number: 23}
			got := lookupAckInfo(map[string]AckInfo{tc.key: {At: at}}, pr)
			if got.At.Equal(at) != tc.found {
				t.Fatalf("lookup %q = %v, want found %v", tc.key, got.At, tc.found)
			}
		})
	}
}

func TestClassifyGitLabCommitOwnership(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	mr := review.Change{
		Platform: review.GitLab, Author: "alice", ReviewDecision: "REVIEW_REQUIRED",
		HeadCommitDate: at.Add(time.Hour),
		Comments:       []review.Comment{{Author: &review.Author{Login: "dev"}, CreatedAt: at, Body: "Please add a test."}},
	}
	if got := Classify(mr, "alice", nil); got.Bucket != BucketActionRequired || !got.LastSelfActionAt.IsZero() {
		t.Fatalf("unknown commit owner gave %s with author activity at %v", got.Bucket, got.LastSelfActionAt)
	}
	mr.HeadCommitAuthor = "alice"
	if got := Classify(mr, "alice", nil); got.Bucket != BucketAwaitingReReview || !got.LastSelfActionAt.Equal(mr.HeadCommitDate) {
		t.Fatalf("author commit gave %s with author activity at %v", got.Bucket, got.LastSelfActionAt)
	}
}

func TestClassifyGitLabUndatedChangeRequest(t *testing.T) {
	mr := review.Change{
		Platform: review.GitLab, Author: "alice", ReviewDecision: "CHANGES_REQUESTED",
		HeadCommitAuthor: "alice", HeadCommitDate: time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC),
	}
	if got := Classify(mr, "alice", nil); got.Bucket != BucketActionRequired || got.Reason != "changes requested on this MR" {
		t.Fatalf("aggregate change request gave %s (%q)", got.Bucket, got.Reason)
	}
	mr.Reviews = []review.Review{{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED"}}
	mr.Comments = []review.Comment{{Author: &review.Author{Login: "alice"}, CreatedAt: mr.HeadCommitDate, Body: "Updated."}}
	got := Classify(mr, "alice", nil)
	if got.Bucket != BucketActionRequired || got.Reason != "changes requested on this MR" {
		t.Fatalf("undated change request gave %s (%q)", got.Bucket, got.Reason)
	}
	if !got.ChangesRequestedAt.IsZero() || !got.AuthorCommentAt.IsZero() {
		t.Errorf("unknown request time must not imply a later comment")
	}
	if len(got.UnaddressedFeedback) != 0 || got.LastHumanAt != nil {
		t.Fatalf("a review state alone should not produce a dated comment: %+v", got)
	}

	mr.Reviews = append(mr.Reviews, review.Review{
		Author: &review.Author{Login: "bob"}, State: "CHANGES_REQUESTED", SubmittedAt: mr.HeadCommitDate.Add(-time.Hour),
	})
	got = Classify(mr, "alice", nil)
	if !got.ChangesRequestedAt.IsZero() || !got.AuthorCommentAt.IsZero() {
		t.Errorf("cannot order an undated request against a known request and comment")
	}
}

func TestClassifyGitLabPipelineAndApproval(t *testing.T) {
	for _, tc := range []struct {
		state, decision string
		bucket          Bucket
		reason          string
	}{
		{"SUCCESS", "REVIEW_REQUIRED", BucketWaitingReview, "clean; waiting for review"},
		{"FAILURE", "REVIEW_REQUIRED", BucketCIFailed, "pipeline failed"},
		{"FAILURE", "APPROVED", BucketApprovedCIFail, "approved with a failed pipeline"},
		{"PENDING", "APPROVED", BucketApproved, "approved, waiting for pipeline"},
		{"MANUAL", "APPROVED", BucketApproved, "approved"},
		{"UNKNOWN", "APPROVED", BucketApproved, "approved"},
		{"SUCCESS", "APPROVED", BucketApproved, "approved and ready to merge"},
	} {
		t.Run(tc.state+"/"+tc.decision, func(t *testing.T) {
			mr := review.Change{Platform: review.GitLab, Mergeable: "MERGEABLE", CIState: tc.state, ReviewDecision: tc.decision}
			got := Classify(mr, "alice", nil)
			if got.Bucket != tc.bucket || got.Reason != tc.reason || got.EffectiveReview != tc.decision {
				t.Fatalf("got %s (%q), review %s, want %s (%q), review %s", got.Bucket, got.Reason, got.EffectiveReview, tc.bucket, tc.reason, tc.decision)
			}
		})
	}
}

func TestClassifyGitLabApprovalWithBotFilter(t *testing.T) {
	bot := review.Review{Author: &review.Author{Login: "deploy-bot", TypeName: "User"}, State: "APPROVED"}
	custom := review.Review{Author: &review.Author{Login: "auto-release", TypeName: "User"}, State: "APPROVED"}
	human := review.Review{Author: &review.Author{Login: "dev", TypeName: "User"}, State: "APPROVED"}
	ignore := []string{custom.Author.Login}
	for _, tc := range []struct {
		name, platform, decision, effective string
		reviews                             []review.Review
		filter                              *BotFilter
		bucket                              Bucket
	}{
		{"bot login", review.GitLab, "APPROVED", "REVIEW_REQUIRED", []review.Review{bot}, nil, BucketWaitingReview},
		{"ignored login", review.GitLab, "APPROVED", "REVIEW_REQUIRED", []review.Review{custom}, NewBotFilter(false, ignore), BucketWaitingReview},
		{"include bots", review.GitLab, "APPROVED", "APPROVED", []review.Review{custom}, NewBotFilter(true, ignore), BucketApproved},
		{"human and bot", review.GitLab, "APPROVED", "APPROVED", []review.Review{bot, human}, nil, BucketApproved},
		{"remaining approvals", review.GitLab, "REVIEW_REQUIRED", "REVIEW_REQUIRED", []review.Review{human}, nil, BucketAwaitingReReview},
		{"changes requested", review.GitLab, "CHANGES_REQUESTED", "CHANGES_REQUESTED", []review.Review{bot}, nil, BucketActionRequired},
		{"GitHub aggregate approval", "", "APPROVED", "APPROVED", []review.Review{bot}, nil, BucketApproved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pr := review.Change{
				Platform: tc.platform, Author: "alice", Mergeable: "MERGEABLE", CIState: "SUCCESS",
				ReviewDecision: tc.decision, Reviews: tc.reviews,
			}
			got := Classify(pr, "alice", tc.filter)
			if got.Bucket != tc.bucket || got.EffectiveReview != tc.effective || got.PR.ReviewDecision != tc.decision {
				t.Fatalf("got %s (%q), effective review %s, server decision %s, want %s, %s, %s",
					got.Bucket, got.Reason, got.EffectiveReview, got.PR.ReviewDecision, tc.bucket, tc.effective, tc.decision)
			}
		})
	}
}

func TestTriagePlatformJSON(t *testing.T) {
	for _, role := range []Role{RoleAuthor, RoleReviewer} {
		for _, platform := range []string{"", review.GitLab} {
			t.Run(string(role)+"/"+platform, func(t *testing.T) {
				triaged := TriageAllForRole(role, []review.Change{{Platform: platform}}, "alice", nil, nil)
				data, err := json.Marshal(triaged[0])
				if err != nil {
					t.Fatal(err)
				}
				var item struct {
					Platform string                     `json:"platform"`
					PR       map[string]json.RawMessage `json:"pr"`
				}
				if err := json.Unmarshal(data, &item); err != nil {
					t.Fatal(err)
				}
				if item.Platform != platform || (platform == "" && strings.Contains(string(data), `"platform":`)) {
					t.Fatalf("unexpected platform in %s", data)
				}
				if _, exists := item.PR["platform"]; exists {
					t.Fatalf("platform must appear only on the triaged item: %s", data)
				}
			})
		}
	}
}
