package triage

import (
	"slices"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

// NextAction uses discussion-based buckets only when their inputs were fetched.
func (t *TriagedPR) NextAction(timeline bool) string {
	switch {
	case t.PR.TerminalState() != "":
		return "none"
	case t.PR.Mergeable == "CONFLICTING":
		return "resolve_conflicts"
	case !t.CISnoozed() && IsCIFailed(t.PR.CIState, t.FailingChecks):
		return "inspect_ci"
	case timeline && t.Bucket == BucketAwaitingReReview && t.followedUpOnRequest():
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

// InboxAction keeps author tasks such as resolving conflicts out of a reviewer's queue.
func (t *TriagedPR) InboxAction(role Role) string {
	if role != RoleReviewer {
		return t.NextAction(true)
	}
	if t.PR.TerminalState() != "" {
		return "none"
	}
	switch t.Bucket {
	case BucketActionRequired:
		return "review"
	case BucketCIFailed, BucketApprovedCIFail:
		return "inspect_ci"
	default:
		return "none"
	}
}

// StatusAction returns the next action for a single change status query.
// Without timeline history, reviewer mode only reports terminal or failing CI states.
func (t *TriagedPR) StatusAction(role Role, timeline bool) string {
	if role != RoleReviewer {
		return t.NextAction(timeline)
	}
	if t.PR.TerminalState() != "" {
		return "none"
	}
	if !t.CISnoozed() && IsCIFailed(t.PR.CIState, t.FailingChecks) {
		return "inspect_ci"
	}
	if !timeline {
		return ""
	}
	return t.InboxAction(RoleReviewer)
}

// Commands and unrelated activity can advance the inbox cutoff. Wait for a
// re-review only when a dated request has a subsequent author reply or push.
func (t *TriagedPR) followedUpOnRequest() bool {
	if t.ChangesRequestedAt.IsZero() || t.PR.Author == "" {
		return false
	}
	if !t.AuthorCommentAt.IsZero() {
		return true
	}
	for _, c := range t.PR.RecentCommits {
		if strings.EqualFold(c.AuthorLogin, t.PR.Author) && c.CommittedDate.After(t.ChangesRequestedAt) {
			return true
		}
	}
	return strings.EqualFold(t.PR.HeadCommitAuthor, t.PR.Author) && t.PR.HeadCommitDate.After(t.ChangesRequestedAt)
}

// ProgressEvent is a dated observation, never an inference that feedback was resolved.
type ProgressEvent struct {
	Kind         string    `json:"kind"`
	At           time.Time `json:"at"`
	Author       string    `json:"author,omitempty"`
	State        string    `json:"state,omitempty"`
	SHA          string    `json:"sha,omitempty"`
	URL          string    `json:"url,omitempty"`
	DiscussionID string    `json:"discussionId,omitempty"`
	Path         string    `json:"path,omitempty"`
	Line         *int      `json:"line,omitempty"`
	DiffSide     string    `json:"diffSide,omitempty"`
	Resolved     *bool     `json:"resolved,omitempty"`
	Outdated     *bool     `json:"outdated,omitempty"`
	Excerpt      string    `json:"excerpt,omitempty"`
	Truncated    bool      `json:"truncated,omitempty"`

	slot progressSlot
}

const (
	maxProgressEvents = 8
	maxExcerptRunes   = 240
)

type progressSlot int

const (
	progressOther progressSlot = iota
	progressDecision
	progressFeedback
	progressCommit
	progressAuthorComment
	progressSlotCount
)

// FeedbackTimeline includes the author's own comments and resolved conversations,
// using the author-side classification to keep current evidence when space is limited.
func FeedbackTimeline(t *TriagedPR, filter *BotFilter) ([]ProgressEvent, bool) {
	events := make([]ProgressEvent, 0, maxProgressEvents+1)
	incomplete := t.PR.HistoryTruncated
	collectProgressEvents(t, filter, func(e ProgressEvent) {
		if e.At.IsZero() {
			incomplete = true
			return
		}
		events = insertEvent(events, e)
		if len(events) > maxProgressEvents {
			events = trimEvents(events)
			incomplete = true
		}
	})
	for i := range events {
		events[i].trimExcerpt()
	}
	return events, incomplete
}

func collectProgressEvents(t *TriagedPR, filter *BotFilter, add func(ProgressEvent)) {
	pr := &t.PR
	latest := latestFeedbackEvent(t.UnaddressedFeedback, false)
	feedback := func(by *review.Author, id int64, e ProgressEvent) {
		if filter.isBot(by, pr.Platform != review.GitLab) {
			return
		}
		e.Author = by.Login
		if e.Kind == "review" {
			add(e)
			return
		}
		e.Excerpt = strings.TrimSpace(e.Excerpt)
		if e.Excerpt == "" || isBotCommandComment(e.Excerpt) {
			return
		}
		if isSameUser(by, pr.Author) {
			e.Kind, e.slot = "author_comment", progressAuthorComment
		} else if latest.ID == id && latest.Time.Equal(e.At) && latest.Author == e.Author && latest.Path == e.Path {
			e.slot = progressFeedback
		}
		add(e)
	}
	for _, r := range pr.Reviews {
		e := reviewEvent(r)
		if t.isCurrentDecision(r) {
			e.slot = progressDecision
		}
		feedback(r.Author, r.DatabaseID, e)
	}
	for _, r := range pr.ReviewHistory {
		feedback(r.Author, r.DatabaseID, reviewEvent(r))
	}
	for _, c := range pr.Comments {
		feedback(c.Author, c.DatabaseID, ProgressEvent{Kind: "comment", At: c.CreatedAt, URL: c.URL, Excerpt: c.Body})
	}
	for i := range pr.ReviewThreads {
		th := &pr.ReviewThreads[i]
		for _, c := range th.Comments {
			feedback(c.Author, c.DatabaseID, ProgressEvent{Kind: "thread", At: c.CreatedAt, URL: c.URL,
				DiscussionID: th.DiscussionID, Path: th.Path, Line: th.Line, DiffSide: th.DiffSide,
				Resolved: &th.IsResolved, Outdated: &th.IsOutdated, Excerpt: c.Body})
		}
	}
	for _, c := range pr.RecentCommits {
		add(ProgressEvent{Kind: "commit", At: c.CommittedDate, Author: c.GitAuthor,
			SHA: c.SHA[:min(8, len(c.SHA))], URL: c.URL, slot: progressCommit})
	}
}

func reviewEvent(r review.Review) ProgressEvent {
	e := ProgressEvent{Kind: "review", At: r.SubmittedAt, State: r.State, URL: r.URL, Excerpt: r.Body}
	if r.State == "COMMENTED" {
		e.Kind, e.State = "comment", ""
	}
	return e
}

func (t *TriagedPR) isCurrentDecision(r review.Review) bool {
	switch r.State {
	case "CHANGES_REQUESTED":
		return r.SubmittedAt.Equal(t.ChangesRequestedAt)
	case "APPROVED":
		return t.EffectiveReview == r.State && r.SubmittedAt.Equal(t.lastApprovalAt)
	default:
		return false
	}
}

// LatestFeedback reuses the role, bot, and ACK cutoffs already applied by triage.
func (t *TriagedPR) LatestFeedback() *ProgressEvent {
	f := latestFeedbackEvent(t.UnaddressedFeedback, true)
	if f.Kind == "" {
		return nil
	}
	e := f.ProgressEvent()
	return &e
}

// ProgressEvent keeps the same evidence in a pack and the inbox's latest excerpt.
func (f HumanEvent) ProgressEvent() ProgressEvent {
	e := ProgressEvent{Kind: f.Kind, At: f.Time, Author: f.Author, URL: f.URL, Path: f.Path, Excerpt: f.Body}
	switch f.Kind {
	case "review:COMMENTED":
		e.Kind = "comment"
	case "review:CHANGES_REQUESTED":
		e.Kind, e.State = "review", "CHANGES_REQUESTED"
	case "thread":
		e.DiscussionID, e.DiffSide, e.Outdated = f.DiscussionID, f.DiffSide, &f.rawOutdated
		if f.Line > 0 {
			e.Line = &f.Line
		}
	}
	e.trimExcerpt()
	return e
}

// The timeline has a separate slot for formal reviews. The inbox has just one excerpt.
func latestFeedbackEvent(feedback []HumanEvent, includeRequests bool) HumanEvent {
	for i := len(feedback) - 1; i >= 0; i-- {
		e := feedback[i]
		switch e.Kind {
		case "comment", "thread", "review:COMMENTED":
		case "review:CHANGES_REQUESTED":
			if !includeRequests {
				continue
			}
		default:
			continue
		}
		if !e.Time.IsZero() && e.Body != "" && !isBotCommandComment(e.Body) {
			return e
		}
	}
	return HumanEvent{}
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
	// Keep the newest entry for each slot. Fill the remaining slots by recency.
	var kept [progressSlotCount]bool
	oldest := 0
	for i := len(events) - 1; i >= 0; i-- {
		slot := events[i].slot
		if slot != progressOther && !kept[slot] {
			kept[slot] = true
			continue
		}
		oldest = i
	}
	return slices.Delete(events, oldest, oldest+1)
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
