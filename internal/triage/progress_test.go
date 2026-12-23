package triage

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

func TestStatusNextAction(t *testing.T) {
	for _, tc := range []struct {
		name        string
		pr          review.Change
		light, full string
	}{
		{"merged with conflicts", review.Change{State: "MERGED", Mergeable: "CONFLICTING"}, "none", "none"},
		{"closed with failed CI", review.Change{State: "CLOSED", CIState: "FAILURE"}, "none", "none"},
		{"conflicts", review.Change{Mergeable: "CONFLICTING"}, "resolve_conflicts", "resolve_conflicts"},
		{"approved with failing CI", review.Change{ReviewDecision: "APPROVED", CIState: "FAILURE"}, "inspect_ci", "inspect_ci"},
		{"requested, no comments", review.Change{ReviewDecision: "CHANGES_REQUESTED"}, "inspect_feedback", "inspect_feedback"},
		{"draft", review.Change{IsDraft: true}, "", "none"},
		{"approved", review.Change{ReviewDecision: "APPROVED"}, "", "none"},
		{"no feedback", review.Change{State: "OPEN"}, "", "wait_for_review"},
	} {
		got := Classify(tc.pr, "author", nil)
		if got.NextAction(false) != tc.light || got.NextAction(true) != tc.full {
			t.Errorf("%s: got %q/%q, want %q/%q", tc.name, got.NextAction(false), got.NextAction(true), tc.light, tc.full)
		}
		if got.StatusAction(RoleAuthor, false) != tc.light || got.StatusAction(RoleAuthor, true) != tc.full {
			t.Errorf("%s author StatusAction: got %q/%q, want %q/%q", tc.name, got.StatusAction(RoleAuthor, false), got.StatusAction(RoleAuthor, true), tc.light, tc.full)
		}
	}
}

func TestStatusActionReviewer(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name        string
		pr          review.Change
		light, full string
	}{
		{"merged", review.Change{State: "MERGED", Author: "alice"}, "none", "none"},
		{"failing CI", review.Change{State: "OPEN", Author: "alice", CIState: "FAILURE"}, "inspect_ci", "inspect_ci"},
		{"needs initial review", review.Change{State: "OPEN", Author: "alice", CIState: "SUCCESS"}, "", "review"},
		{
			"reviewed and waiting on author",
			review.Change{
				State: "OPEN", Author: "alice", CIState: "SUCCESS",
				RecentCommits: []review.Commit{{AuthorLogin: "alice", CommittedDate: base}},
				Reviews:       []review.Review{{Author: &review.Author{Login: "me"}, State: "COMMENTED", SubmittedAt: base.Add(time.Minute)}},
			},
			"", "none",
		},
		{
			"author updated after review",
			review.Change{
				State: "OPEN", Author: "alice", CIState: "SUCCESS",
				RecentCommits: []review.Commit{{AuthorLogin: "alice", CommittedDate: base.Add(2 * time.Minute)}},
				Reviews:       []review.Review{{Author: &review.Author{Login: "me"}, State: "COMMENTED", SubmittedAt: base.Add(time.Minute)}},
			},
			"", "review",
		},
	} {
		got := ClassifyReviewer(tc.pr, "me", nil)
		if got.StatusAction(RoleReviewer, false) != tc.light || got.StatusAction(RoleReviewer, true) != tc.full {
			t.Errorf("%s: got %q/%q, want %q/%q", tc.name, got.StatusAction(RoleReviewer, false), got.StatusAction(RoleReviewer, true), tc.light, tc.full)
		}
	}
}

func TestFeedbackTimeline(t *testing.T) {
	author, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	at := time.Unix(60, 0)
	body := strings.Repeat("意见", 120)
	pr := review.Change{
		Author: "alice",
		Reviews: []review.Review{
			{Author: dev, State: "APPROVED", SubmittedAt: at.Add(5 * time.Minute)},
			{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at, Body: body + "!", URL: "https://example.org/1"},
			{Author: dev, State: "COMMENTED", SubmittedAt: at.Add(time.Second)},
			{Author: dev, State: "DISMISSED"},
		},
		Comments: []review.Comment{
			{Author: author, CreatedAt: at.Add(4 * time.Minute), Body: "I am out next week."},
			{Author: author, CreatedAt: at.Add(time.Minute), Body: "/retest\n/hold"},
			{Author: &review.Author{Login: "ci[bot]"}, CreatedAt: at.Add(time.Minute), Body: "build"},
		},
		ReviewThreads: []review.Thread{{Path: "x.go", IsResolved: true, Comments: []review.Comment{
			{Author: dev, CreatedAt: at.Add(2 * time.Minute), Body: body},
		}}},
		RecentCommits: []review.Commit{{SHA: "1234567890", GitAuthor: "alice", AuthorLogin: "alice", CommittedDate: at.Add(3 * time.Minute)}},
	}
	classified := Classify(pr, pr.Author, nil)
	events, partial := FeedbackTimeline(&classified, nil)
	if !partial || len(events) != 5 {
		t.Fatalf("missing undated warning or unexpected events: %t %+v", partial, events)
	}
	for i, kind := range []string{"review", "thread", "commit", "author_comment", "review"} {
		if events[i].Kind != kind {
			t.Errorf("event %d: %s want %s", i, events[i].Kind, kind)
		}
	}
	if events[0].Excerpt != body || !events[0].Truncated || events[0].URL == "" || events[1].Truncated || events[1].Path != "x.go" {
		t.Error("missing source or wrong Unicode cutoff")
	}
	if events[2].SHA != "12345678" || events[3].Author != "alice" || events[4].State != "APPROVED" {
		t.Errorf("commit, comment or approval lost: %+v", events[2:])
	}
}

func TestTimelineBudget(t *testing.T) {
	at := time.Unix(60, 0)
	dev := &review.Author{Login: "dev"}
	pr := review.Change{Author: "alice", Reviews: []review.Review{{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at}}}
	for i := 1; i <= 12; i++ {
		pr.Comments = append(pr.Comments, review.Comment{Author: dev, CreatedAt: at.Add(time.Duration(i) * time.Minute), Body: strings.Repeat("文", 300)})
	}
	pr.RecentCommits = []review.Commit{{SHA: "abcdef12", CommittedDate: at.Add(13 * time.Minute)}}
	classified := Classify(pr, pr.Author, nil)
	events, partial := FeedbackTimeline(&classified, nil)
	if len(events) != 8 || !partial || events[0].State != "CHANGES_REQUESTED" || events[7].Kind != "commit" {
		t.Fatalf("bad timeline selection: %+v", events)
	}
	for _, e := range events {
		if !utf8.ValidString(e.Excerpt) || utf8.RuneCountInString(e.Excerpt) > 240 {
			t.Fatalf("oversize or invalid Unicode: %q", e.Excerpt)
		}
	}

	pr.Comments = pr.Comments[:6]
	classified = Classify(pr, pr.Author, nil)
	events, partial = FeedbackTimeline(&classified, nil)
	if len(events) != 8 || partial {
		t.Fatalf("exactly eight events: partial=%t, events=%+v", partial, events)
	}
}

func TestTimelineBudgetKeepsNewFeedbackAndCommit(t *testing.T) {
	at := time.Unix(60, 0)
	author, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	pr := review.Change{
		Author:   author.Login,
		Comments: timelineCommentHistory(author, at),
		ReviewThreads: []review.Thread{{Path: "retry.go", Comments: []review.Comment{
			{Author: dev, CreatedAt: at.Add(9 * time.Minute), Body: "Handle this error."},
		}}},
		RecentCommits: []review.Commit{{GitAuthor: "bob", AuthorLogin: "bob", SHA: "abcdef12", CommittedDate: at.Add(10 * time.Minute)}},
	}
	classified := Classify(pr, pr.Author, nil)
	events, partial := FeedbackTimeline(&classified, nil)
	if !partial || len(events) != 8 {
		t.Fatalf("partial=%t, events=%+v", partial, events)
	}
	if events[6].Kind != "thread" || events[6].Path != "retry.go" || events[7].Kind != "commit" || events[7].Author != "bob" {
		t.Fatalf("want feedback followed by Bob's commit, got %+v", events[6:])
	}
}

func TestTimelineBudgetKeepsCurrentDecision(t *testing.T) {
	at := time.Unix(60, 0)
	author, dev, other := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}, &review.Author{Login: "other"}
	for _, state := range []string{"CHANGES_REQUESTED", "APPROVED"} {
		t.Run(state, func(t *testing.T) {
			pr := review.Change{
				Author: author.Login,
				Reviews: []review.Review{
					{Author: dev, State: state, SubmittedAt: at},
					{Author: other, State: state, SubmittedAt: at.Add(time.Second)},
					{Author: other, State: "DISMISSED", SubmittedAt: at.Add(2 * time.Second)},
				},
				Comments: timelineCommentHistory(author, at),
			}
			classified := Classify(pr, pr.Author, nil)
			events, partial := FeedbackTimeline(&classified, nil)
			if !partial || len(events) != 8 {
				t.Fatalf("partial=%t, events=%+v", partial, events)
			}
			if events[0].State != state || events[0].Author != dev.Login {
				t.Fatalf("missing current decision: %+v", events)
			}
			for _, e := range events[1:] {
				if e.Kind != "author_comment" {
					t.Fatalf("superseded review displaced an author comment: %+v", events)
				}
			}
		})
	}
}

func TestTimelineBudgetKeepsUnansweredDiscussion(t *testing.T) {
	at := time.Unix(60, 0)
	author, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	commitAt := at.Add(3 * time.Minute)
	pr := review.Change{
		Platform: review.GitLab,
		Author:   author.Login,
		ReviewThreads: []review.Thread{
			{Path: "pending.go", Comments: []review.Comment{
				{Author: dev, CreatedAt: at, Body: "Check the result."},
			}},
			{Path: "answered.go", Comments: []review.Comment{
				{Author: dev, CreatedAt: at.Add(time.Minute), Body: "Rename this."},
				{Author: author, CreatedAt: at.Add(2 * time.Minute), Body: "Renamed."},
			}},
			{Path: "resolved.go", IsResolved: true, Comments: timelineCommentHistory(dev, commitAt)},
		},
		RecentCommits: []review.Commit{
			{GitAuthor: "bob", AuthorLogin: "bob", SHA: "abcdef12", CommittedDate: commitAt},
			{GitAuthor: "alice", AuthorLogin: "alice", SHA: "abcdef00", CommittedDate: at.Add(30 * time.Second)},
		},
	}
	classified := Classify(pr, pr.Author, nil)
	events, partial := FeedbackTimeline(&classified, nil)
	if !partial || len(events) != 8 {
		t.Fatalf("partial=%t, events=%+v", partial, events)
	}
	if events[0].Path != "pending.go" || events[1].Kind != "author_comment" || events[2].SHA != "abcdef12" {
		t.Fatalf("want unanswered feedback, author reply and commit before newer history, got %+v", events)
	}
	for i := 1; i < len(events); i++ {
		if events[i].At.Before(events[i-1].At) {
			t.Fatalf("events out of chronological order: %+v", events)
		}
	}
}

func timelineCommentHistory(author *review.Author, after time.Time) []review.Comment {
	comments := make([]review.Comment, 8)
	for i := range comments {
		comments[i] = review.Comment{Author: author, CreatedAt: after.Add(time.Duration(i+1) * time.Minute), Body: "Discussed."}
	}
	return comments
}

func TestStatusInferredApproval(t *testing.T) {
	at := time.Unix(60, 0)
	dev := &review.Author{Login: "dev"}
	pr := review.Change{Author: "alice", Reviews: []review.Review{{Author: dev, State: "APPROVED", SubmittedAt: at}}}
	if got := Classify(pr, pr.Author, nil); got.EffectiveReview != "APPROVED" {
		t.Fatalf("missing approval: %s", got.EffectiveReview)
	}
	for _, state := range []string{"DISMISSED", "CHANGES_REQUESTED"} {
		pr.Reviews = append(pr.Reviews[:1], review.Review{Author: dev, State: state, SubmittedAt: at.Add(time.Minute)})
		if got := Classify(pr, pr.Author, nil); got.EffectiveReview == "APPROVED" {
			t.Errorf("stale approval survived %s", state)
		}
	}
}

func TestStatusDoesNotResurfaceDismissedFeedback(t *testing.T) {
	dev := &review.Author{Login: "dev"}
	pr := review.Change{State: "OPEN", Author: "alice", Reviews: []review.Review{
		{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: time.Unix(10, 0)},
		{Author: dev, State: "DISMISSED", SubmittedAt: time.Unix(20, 0)},
	}}
	got := Classify(pr, pr.Author, nil)
	if got.HasChangeRequest() || got.NextAction(false) != "" || got.NextAction(true) != "wait_for_review" || got.Bucket == BucketActionRequired {
		t.Fatalf("resurfaced dismissed review: %s, %q, %q", got.Bucket, got.NextAction(false), got.NextAction(true))
	}
	pr.Comments = []review.Comment{{Author: dev, CreatedAt: time.Unix(30, 0), Body: "One more point."}}
	if got := Classify(pr, pr.Author, nil); got.NextAction(true) != "inspect_feedback" || len(got.UnaddressedFeedback) != 1 {
		t.Fatalf("dismissal hid independent feedback: %+v", got.UnaddressedFeedback)
	}
}

func TestStatusWaitsOnlyAfterAuthorFollowUp(t *testing.T) {
	author, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	at := time.Unix(60, 0)
	request := review.Review{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: at}
	for _, tc := range []struct {
		name, body, committer string
		newRequest            bool
		want                  string
	}{
		{"command", "/retest", "", false, "inspect_feedback"},
		{"commands", "/retest\n/hold", "", false, "inspect_feedback"},
		{"command with text", "/retest\nAdded tests", "", false, "wait_for_review"},
		{"author commit", "", "alice", false, "wait_for_review"},
		{"other commit", "", "bob", false, "inspect_feedback"},
		{"new request", "Fixed", "alice", true, "inspect_feedback"},
	} {
		pr := review.Change{State: "OPEN", Author: author.Login, ReviewDecision: request.State, Reviews: []review.Review{request}}
		if tc.body != "" {
			pr.Comments = []review.Comment{{Author: author, Body: tc.body, CreatedAt: at.Add(time.Minute)}}
		}
		if tc.committer != "" {
			pr.RecentCommits = []review.Commit{{AuthorLogin: tc.committer, CommittedDate: at.Add(time.Minute)}}
		}
		if tc.newRequest {
			pr.Reviews = append(pr.Reviews, review.Review{Author: dev, State: request.State, SubmittedAt: at.Add(2 * time.Minute)})
		}
		got := Classify(pr, pr.Author, nil)
		if got.NextAction(true) != tc.want || got.NextAction(false) != "inspect_feedback" {
			t.Errorf("%s: got %q/%q, want inspect_feedback/%s", tc.name, got.NextAction(false), got.NextAction(true), tc.want)
		}
	}
}

func TestStatusUndatedRequestWithHumanHistory(t *testing.T) {
	pr := review.Change{Author: "alice", State: "OPEN", ReviewDecision: "CHANGES_REQUESTED", Reviews: []review.Review{
		{Author: &review.Author{Login: "dev"}, State: "APPROVED", SubmittedAt: time.Unix(10, 0)},
		{Author: &review.Author{Login: "review[bot]"}, State: "CHANGES_REQUESTED", SubmittedAt: time.Unix(20, 0)},
	}}
	got := Classify(pr, pr.Author, nil)
	if got.NextAction(true) != "inspect_feedback" || !got.ChangesRequestedAt.IsZero() {
		t.Fatalf("inferred follow-up from unrelated approval: %+v", got)
	}
}

func TestInboxLatestFeedback(t *testing.T) {
	at := time.Unix(100, 0)
	dev := &review.Author{Login: "dev"}
	line := 23
	body := strings.Repeat("建议", 120)
	pr := review.Change{
		Author:  "alice",
		Reviews: []review.Review{{State: "COMMENTED", Author: dev, SubmittedAt: at, Body: "earlier"}},
		ReviewThreads: []review.Thread{{Path: "test.go", Line: &line, Comments: []review.Comment{
			{Author: dev, CreatedAt: at.Add(time.Minute), Body: body + "!", URL: "https://example.org/note"},
			{Author: dev, CreatedAt: at.Add(2 * time.Minute), Body: "/retest"},
		}}},
		Comments: []review.Comment{{Author: &review.Author{Login: "ci[bot]"}, CreatedAt: at.Add(3 * time.Minute), Body: "bot"}},
	}
	got := Classify(pr, pr.Author, nil)
	e := got.LatestFeedback()
	if e == nil || e.Kind != "thread" || e.Author != "dev" || e.Excerpt != body || !e.Truncated ||
		e.Line == nil || *e.Line != line || e.Path != "test.go" || e.URL != "https://example.org/note" {
		t.Fatalf("missing latest human comment or wrong Unicode excerpt: %+v", e)
	}
	pr.ReviewThreads[0].IsResolved = true
	got = Classify(pr, pr.Author, nil)
	if e := got.LatestFeedback(); e == nil || e.Kind != "comment" || e.Excerpt != "earlier" || e.Truncated {
		t.Fatalf("expected the review comment: %+v", e)
	}
	pr.Reviews = append(pr.Reviews, review.Review{State: "CHANGES_REQUESTED", Author: dev, SubmittedAt: at.Add(time.Hour), Body: "fix this"})
	got = Classify(pr, pr.Author, nil)
	if e := got.LatestFeedback(); e == nil || e.Kind != "review" || e.State != "CHANGES_REQUESTED" || e.Excerpt != "fix this" {
		t.Fatalf("expected the change request: %+v", e)
	}
}

func TestInboxLatestFeedbackThreadPosition(t *testing.T) {
	for _, tc := range []struct {
		name, platform, side string
		outdated             bool
		fullOutdated         bool
	}{
		{name: "current new side", platform: review.GitLab, side: "new"},
		{name: "current old side", platform: review.GitLab, side: "old"},
		{name: "outdated new side", platform: review.GitLab, side: "new", outdated: true, fullOutdated: true},
		{name: "current without side"},
		{name: "outdated without side", outdated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			line := 23
			pr := review.Change{
				Platform: tc.platform,
				Author:   "alice",
				ReviewThreads: []review.Thread{{
					Path: "test.go", Line: &line, DiffSide: tc.side, IsOutdated: tc.outdated,
					Comments: []review.Comment{{
						Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(100, 0).UTC(), Body: "Check this line.",
					}},
				}},
			}
			got := Classify(pr, pr.Author, nil)
			if pending := got.UnaddressedFeedback; len(pending) != 1 || pending[0].DiffSide != tc.side || pending[0].Outdated != tc.fullOutdated {
				t.Fatalf("full feedback changed: %+v", pending)
			}
			events, _ := FeedbackTimeline(&got, nil)
			if len(events) != 1 || events[0].DiffSide != tc.side || events[0].Outdated == nil || *events[0].Outdated != tc.outdated {
				t.Fatalf("timeline feedback changed: %+v", events)
			}
			// The compact projection only needs the already-classified event.
			got.PR.ReviewThreads = nil
			e := got.LatestFeedback()
			if e == nil || e.DiffSide != tc.side || e.Outdated == nil || *e.Outdated != tc.outdated {
				t.Fatalf("wrong compact position: %+v", e)
			}
		})
	}
}

func TestReviewerInboxAction(t *testing.T) {
	for _, tc := range []struct {
		bucket      Bucket
		state, want string
	}{
		{BucketActionRequired, "OPEN", "review"},
		{BucketActionRequired, "MERGED", "none"},
		{BucketConflicting, "OPEN", "none"},
		{BucketCIFailed, "OPEN", "inspect_ci"},
		{BucketApprovedCIFail, "OPEN", "inspect_ci"},
		{BucketAwaitingReReview, "OPEN", "none"},
	} {
		item := TriagedPR{PR: review.Change{State: tc.state}, Bucket: tc.bucket}
		if got := item.InboxAction(RoleReviewer); got != tc.want {
			t.Errorf("%s %s: got %q, want %q", tc.state, tc.bucket, got, tc.want)
		}
	}
}
