package triage

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/751836594/gh-prloop/internal/review"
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
		RecentCommits: []review.Commit{{SHA: "1234567890", AuthorLogin: "alice", CommittedDate: at.Add(3 * time.Minute)}},
	}
	events, partial := FeedbackTimeline(&pr, nil)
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
	events, partial := FeedbackTimeline(&pr, nil)
	if len(events) != 8 || !partial || events[0].State != "CHANGES_REQUESTED" || events[7].Kind != "commit" {
		t.Fatalf("bad timeline selection: %+v", events)
	}
	for _, e := range events {
		if !utf8.ValidString(e.Excerpt) || utf8.RuneCountInString(e.Excerpt) > 240 {
			t.Fatalf("oversize or invalid Unicode: %q", e.Excerpt)
		}
	}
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

func TestLightStatusDoesNotResurfaceDismissedFeedback(t *testing.T) {
	dev := &review.Author{Login: "dev"}
	pr := review.Change{State: "OPEN", Author: "alice", Reviews: []review.Review{
		{Author: dev, State: "CHANGES_REQUESTED", SubmittedAt: time.Unix(10, 0)},
		{Author: dev, State: "DISMISSED", SubmittedAt: time.Unix(20, 0)},
	}}
	got := Classify(pr, pr.Author, nil)
	if got.HasChangeRequest() || got.NextAction(false) != "" {
		t.Fatalf("inferred a current request from an incomplete discussion: %q", got.NextAction(false))
	}
}
