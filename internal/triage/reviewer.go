package triage

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
)

// Role identifies the perspective used to fetch and triage open PRs.
type Role string

const (
	// RoleAuthor triages open PRs authored by the viewer (default).
	RoleAuthor Role = "author"
	// RoleReviewer triages open PRs where the viewer's review is requested.
	RoleReviewer Role = "reviewer"
)

// ParseRole normalizes and validates a CLI --role value.
func ParseRole(raw string) (Role, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "author":
		return RoleAuthor, nil
	case "reviewer", "review":
		return RoleReviewer, nil
	default:
		return "", fmt.Errorf("unsupported role %q (supported: author, reviewer)", raw)
	}
}

// TriageAllForRole classifies and sorts PRs using either author or reviewer semantics.
func TriageAllForRole(role Role, prs []github.PullRequest, viewerLogin string, filter *BotFilter, acks map[string]time.Time) []TriagedPR {
	if role != RoleReviewer {
		return TriageAllWithAcks(prs, viewerLogin, filter, acks)
	}
	out := make([]TriagedPR, 0, len(prs))
	for _, pr := range prs {
		out = append(out, ClassifyReviewerWithAck(pr, viewerLogin, filter, lookupAck(acks, pr)))
	}
	sort.Slice(out, func(i, j int) bool {
		oi, oj := BucketOrder(out[i].Bucket), BucketOrder(out[j].Bucket)
		if oi != oj {
			return oi < oj
		}
		return out[i].PR.UpdatedAt.After(out[j].PR.UpdatedAt)
	})
	return out
}

// ClassifyReviewer classifies a PR from a requested reviewer's perspective.
func ClassifyReviewer(pr github.PullRequest, reviewerLogin string, filter *BotFilter) TriagedPR {
	return ClassifyReviewerWithAck(pr, reviewerLogin, filter, time.Time{})
}

// ClassifyReviewerWithAck classifies a review-requested PR while honoring an optional local ack timestamp.
func ClassifyReviewerWithAck(pr github.PullRequest, reviewerLogin string, filter *BotFilter, ackAt time.Time) TriagedPR {
	if filter == nil {
		filter = NewBotFilter(false, nil)
	}

	tl, selfApproved := collectReviewerTimeline(pr, reviewerLogin, filter)
	hasReviewed := !tl.lastSelf.IsZero()
	ackedLocally := !ackAt.IsZero() && ackAt.After(tl.lastSelf)
	if !ackAt.IsZero() {
		tl.bumpSelf(ackAt)
	}

	unaddressed := filterUnaddressed(tl, false, time.Time{})
	authorUpdated := hasAuthorCommitAfter(pr, reviewerLogin, tl.lastSelf)
	failing := failingCheckNames(pr.Checks)

	res := TriagedPR{
		PR:                  pr,
		EffectiveReview:     effectiveReviewStatus(pr.ReviewDecision, selfApproved),
		UnaddressedFeedback: unaddressed,
		FailingChecks:       failing,
		LastSelfActionAt:    tl.lastSelf,
	}
	if len(tl.allHumans) > 0 {
		last := tl.allHumans[len(tl.allHumans)-1]
		t := last.Time
		res.LastHumanAt = &t
		res.LastHumanBy = last.Author
	}

	res.Bucket, res.Reason = decideReviewerBucket(pr, selfApproved, hasReviewed, ackedLocally, authorUpdated, unaddressed, failing)
	res.AckedLocally = ackedLocally && res.Bucket == BucketAwaitingReReview
	return res
}

func collectReviewerTimeline(pr github.PullRequest, reviewerLogin string, filter *BotFilter) (tl prTimeline, selfApproved bool) {
	collectCommentEvents(&tl, pr.Comments, reviewerLogin, filter)
	collectReviewEvents(&tl, pr.Reviews, reviewerLogin, filter)
	collectThreadEvents(&tl, pr.ReviewThreads, reviewerLogin, filter)

	var lastSelfReview time.Time
	for _, r := range pr.Reviews {
		if !isSameUser(r.Author, reviewerLogin) {
			continue
		}
		if r.State != "APPROVED" && r.State != "CHANGES_REQUESTED" && r.State != "DISMISSED" {
			continue
		}
		if !r.SubmittedAt.Before(lastSelfReview) {
			lastSelfReview = r.SubmittedAt
			selfApproved = r.State == "APPROVED"
		}
	}

	sort.Slice(tl.allHumans, func(i, j int) bool { return tl.allHumans[i].Time.Before(tl.allHumans[j].Time) })
	sort.Slice(tl.actionable, func(i, j int) bool { return tl.actionable[i].Time.Before(tl.actionable[j].Time) })
	return tl, selfApproved
}

func hasAuthorCommitAfter(pr github.PullRequest, reviewerLogin string, cutoff time.Time) bool {
	if cutoff.IsZero() {
		return false
	}
	if len(pr.RecentCommits) > 0 {
		for _, c := range pr.RecentCommits {
			if c.AuthorLogin != "" && strings.EqualFold(c.AuthorLogin, reviewerLogin) {
				continue
			}
			if c.CommittedDate.After(cutoff) {
				return true
			}
		}
		return false
	}
	return pr.HeadCommitDate.After(cutoff)
}

func decideReviewerBucket(
	pr github.PullRequest,
	selfApproved, hasReviewed, ackedLocally, authorUpdated bool,
	unaddressed []HumanEvent,
	failing []string,
) (bucket Bucket, reason string) {
	ciFailed := pr.CIState == "FAILURE" || pr.CIState == "ERROR" || len(failing) > 0
	author := pr.Author
	if author == "" {
		author = "author"
	}

	switch {
	case pr.IsDraft:
		return BucketWaitingReview, fmt.Sprintf("draft PR by @%s", author)
	case selfApproved && ciFailed:
		return BucketApprovedCIFail, fmt.Sprintf("approved by you, but %d CI check(s) failing%s", max(1, len(failing)), formatFailingChecks(failing))
	case selfApproved:
		return BucketApproved, "approved by you; ready to merge"
	case pr.Mergeable == "CONFLICTING":
		return BucketConflicting, fmt.Sprintf("merge conflicts against %s (author needs to rebase)", pr.BaseRef)
	case ciFailed:
		return BucketCIFailed, fmt.Sprintf("%d CI check(s) failing%s", max(1, len(failing)), formatFailingChecks(failing))
	case !hasReviewed && !ackedLocally:
		return BucketActionRequired, fmt.Sprintf("initial review requested by @%s", author)
	case authorUpdated:
		return BucketActionRequired, fmt.Sprintf("@%s pushed updates after your review", author)
	case len(unaddressed) > 0:
		latest := unaddressed[len(unaddressed)-1]
		return BucketActionRequired, fmt.Sprintf("new %s from @%s after your review", latest.Kind, latest.Author)
	case ackedLocally:
		return BucketAwaitingReReview, fmt.Sprintf("acknowledged locally; waiting for @%s", author)
	default:
		return BucketAwaitingReReview, fmt.Sprintf("waiting for @%s to respond to your review", author)
	}
}
