package triage

import (
	"slices"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/review"
)

// NextAction uses discussion-based buckets only when their inputs were fetched.
func (t *TriagedPR) NextAction(timeline bool) string {
	switch {
	case t.PR.TerminalState() != "":
		return "none"
	case t.PR.Mergeable == "CONFLICTING":
		return "resolve_conflicts"
	case isCIFailed(t.PR, t.FailingChecks):
		return "inspect_ci"
	case timeline && t.Bucket == BucketAwaitingReReview:
		return "wait_for_review"
	case t.HasChangeRequest() || (timeline && t.Bucket == BucketActionRequired):
		return "inspect_feedback"
	case !timeline:
		return ""
	case t.Bucket == BucketApproved || t.PR.IsDraft:
		return "none"
	default:
		return "wait_for_review"
	}
}

// ProgressEvent is a dated observation, never an inference that feedback was resolved.
type ProgressEvent struct {
	Kind      string    `json:"kind"`
	At        time.Time `json:"at"`
	Author    string    `json:"author,omitempty"`
	State     string    `json:"state,omitempty"`
	SHA       string    `json:"sha,omitempty"`
	URL       string    `json:"url,omitempty"`
	Path      string    `json:"path,omitempty"`
	Excerpt   string    `json:"excerpt,omitempty"`
	Truncated bool      `json:"truncated,omitempty"`
}

const (
	maxProgressEvents = 8
	maxExcerptRunes   = 240
)

// FeedbackTimeline includes the author's own comments and resolved conversations,
// which are intentionally absent from the actionable feedback list.
func FeedbackTimeline(pr *review.Change, filter *BotFilter) ([]ProgressEvent, bool) {
	events := make([]ProgressEvent, 0, maxProgressEvents+1)
	incomplete := pr.HistoryTruncated
	add := func(e ProgressEvent) {
		if e.At.IsZero() {
			incomplete = true
			return
		}
		events = insertEvent(events, e)
		if len(events) > maxProgressEvents {
			events = trimEvents(events)
			incomplete = true
		}
	}
	feedback := func(by *review.Author, e ProgressEvent) {
		if filter.isBot(by, pr.Platform != review.GitLab) {
			return
		}
		e.Author = by.Login
		if e.Kind != "review" {
			e.Excerpt = strings.TrimSpace(e.Excerpt)
			if e.Excerpt == "" || isBotCommandComment(e.Excerpt) {
				return
			}
			if isSameUser(by, pr.Author) {
				e.Kind = "author_comment"
			}
		}
		add(e)
	}
	for _, r := range pr.Reviews {
		e := ProgressEvent{Kind: "review", At: r.SubmittedAt, State: r.State, URL: r.URL, Excerpt: r.Body}
		if r.State == "COMMENTED" {
			e.Kind, e.State = "comment", ""
		}
		feedback(r.Author, e)
	}
	for _, c := range pr.Comments {
		feedback(c.Author, ProgressEvent{Kind: "comment", At: c.CreatedAt, URL: c.URL, Excerpt: c.Body})
	}
	for _, th := range pr.ReviewThreads {
		for _, c := range th.Comments {
			feedback(c.Author, ProgressEvent{Kind: "thread", At: c.CreatedAt, URL: c.URL, Path: th.Path, Excerpt: c.Body})
		}
	}
	for _, c := range pr.RecentCommits {
		add(ProgressEvent{Kind: "commit", At: c.CommittedDate, Author: c.AuthorLogin,
			SHA: c.SHA[:min(8, len(c.SHA))], URL: c.URL})
	}
	for i := range events {
		events[i].trimExcerpt()
	}
	return events, incomplete
}

// Keep the working set bounded even on MRs with many pages of notes.
func insertEvent(events []ProgressEvent, e ProgressEvent) []ProgressEvent {
	i := len(events)
	for i > 0 && events[i-1].At.After(e.At) {
		i--
	}
	return slices.Insert(events, i, e)
}

func trimEvents(events []ProgressEvent) []ProgressEvent {
	// Always keep the newest event. Prefer decisions and author comments to older activity.
	for i, e := range events[:maxProgressEvents] {
		if e.Kind != "review" && e.Kind != "author_comment" {
			return slices.Delete(events, i, i+1)
		}
	}
	return slices.Delete(events, 0, 1)
}

func (e *ProgressEvent) trimExcerpt() {
	n := 0
	for offset := range e.Excerpt {
		if n == maxExcerptRunes {
			e.Excerpt, e.Truncated = e.Excerpt[:offset], true
			return
		}
		n++
	}
}
