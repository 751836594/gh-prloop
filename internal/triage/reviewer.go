package triage

import (
	"cmp"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/review"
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
func TriageAllForRole(role Role, prs []review.Change, viewerLogin string, filter *BotFilter, acks map[string]time.Time) []TriagedPR {
	return TriageAllForRoleWithAckInfo(role, prs, viewerLogin, filter, ackTimesToInfo(acks))
}

// TriageAllForRoleWithAckInfo classifies and sorts PRs using author or reviewer semantics with full AckInfo.
func TriageAllForRoleWithAckInfo(role Role, prs []review.Change, viewerLogin string, filter *BotFilter, acks map[string]AckInfo) []TriagedPR {
	if role != RoleReviewer {
		return TriageAllWithAckInfo(prs, viewerLogin, filter, acks)
	}
	out := make([]TriagedPR, 0, len(prs))
	for _, pr := range prs {
		out = append(out, ClassifyReviewerWithAckInfo(pr, viewerLogin, filter, lookupAckInfo(acks, pr)))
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
func ClassifyReviewer(pr review.Change, reviewerLogin string, filter *BotFilter) TriagedPR {
	return ClassifyReviewerWithAckInfo(pr, reviewerLogin, filter, AckInfo{})
}

// ClassifyReviewerWithAck classifies a review-requested PR while honoring an optional local ack timestamp.
func ClassifyReviewerWithAck(pr review.Change, reviewerLogin string, filter *BotFilter, ackAt time.Time) TriagedPR {
	return ClassifyReviewerWithAckInfo(pr, reviewerLogin, filter, AckInfo{At: ackAt})
}

// ClassifyReviewerWithAckInfo classifies a review-requested PR while honoring timestamp and CI flake acks.
func ClassifyReviewerWithAckInfo(pr review.Change, reviewerLogin string, filter *BotFilter, ack AckInfo) TriagedPR {
	tl := collectTimeline(pr, reviewerLogin, filter, RoleReviewer, ack.At)
	return tl.classifyReviewer(pr, reviewerLogin, ack)
}

// ClassifyReviewerWithDiscussion keeps existing comments and open threads separate
// from the author's replies that require the reviewer's attention.
func ClassifyReviewerWithDiscussion(pr review.Change, reviewerLogin string, filter *BotFilter) (TriagedPR, []HumanEvent) {
	tl := collectTimeline(pr, reviewerLogin, filter, RoleReviewer, time.Time{})
	item := tl.classifyReviewer(pr, reviewerLogin, AckInfo{})
	comments := slices.DeleteFunc(tl.allHumans, func(ev HumanEvent) bool {
		return ev.Kind != "comment" && ev.Kind != "thread"
	})
	return item, comments
}

func (tl prTimeline) classifyReviewer(pr review.Change, reviewerLogin string, ack AckInfo) TriagedPR {
	selfReview := tl.decisionFor(reviewerLogin)
	selfApproved := selfReview.state == "APPROVED"
	hasReviewed := !tl.lastSelf.IsZero() || (pr.Platform == review.GitLab && selfReview.state != "")
	reviewStatus := effectiveReviewStatus(pr.ReviewDecision, selfApproved)
	if pr.Platform == review.GitLab && pr.ReviewDecision == "APPROVED" {
		reviewStatus, _ = tl.effectiveReview(&pr)
	}
	ackedLocally := !ack.At.IsZero() && ack.At.After(tl.lastSelf)
	if !ack.At.IsZero() {
		tl.bumpSelf(ack.At)
	}

	feedbackCutoff, commitCutoff := tl.lastSelf, tl.lastSelf
	if pr.Platform == review.GitLab {
		// An inline review can start an exchange on the MR, but cannot clear it.
		feedbackCutoff = cmp.Or(tl.lastSelfOverview, tl.firstSelf)
		if selfReview.state != "" {
			// Comments and local acks cannot date or renew a formal review.
			commitCutoff = selfReview.at
		}
	}
	unaddressed := tl.unaddressed(&pr, RoleReviewer, feedbackCutoff, ack.At)
	authorUpdated := hasAuthorCommitAfter(pr, reviewerLogin, commitCutoff)
	failing := FailingCheckNames(pr.Checks)
	ciFailed := isCIFailed(pr, failing)
	ciAcked := ciFailed && ack.MatchesCI(pr.HeadSHA, failing)

	res := TriagedPR{
		PR:                  pr,
		Platform:            pr.Platform,
		EffectiveReview:     reviewStatus,
		UnaddressedFeedback: unaddressed,
		FailingChecks:       failing,
		LastSelfActionAt:    tl.lastSelf,
	}
	res.setLastHuman(tl.allHumans, reviewerLogin)

	// GitLab can retain an approval after a push.
	if pr.Platform == review.GitLab && (authorUpdated || len(unaddressed) > 0) {
		selfApproved = false
	}
	res.Bucket, res.Reason = decideReviewerBucket(pr, selfApproved, hasReviewed, ackedLocally, authorUpdated, ciFailed, ciAcked, unaddressed, failing)
	res.CIAckedLocally = ciAcked && (res.Bucket == BucketApproved || res.Bucket == BucketAwaitingReReview)
	res.AckedLocally = (ackedLocally && res.Bucket == BucketAwaitingReReview) || res.CIAckedLocally
	return res
}

func hasAuthorCommitAfter(pr review.Change, reviewerLogin string, cutoff time.Time) bool {
	if cutoff.IsZero() {
		return false
	}
	if pr.Platform == review.GitLab {
		return lastSelfCommitDate(pr, pr.Author).After(cutoff)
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
	pr review.Change,
	selfApproved, hasReviewed, ackedLocally, authorUpdated, ciFailed, ciAcked bool,
	unaddressed []HumanEvent,
	failing []string,
) (bucket Bucket, reason string) {
	effectiveCIFailed := ciFailed && !ciAcked
	author := cmp.Or(pr.Author, "author")

	switch {
	case pr.IsDraft:
		if pr.Platform == review.GitLab {
			return BucketWaitingReview, fmt.Sprintf("draft MR by @%s", author)
		}
		return BucketWaitingReview, fmt.Sprintf("draft PR by @%s", author)
	case pr.Platform == review.GitLab && pr.Mergeable == "CONFLICTING":
		return BucketConflicting, fmt.Sprintf("merge conflicts against %s (author needs to resolve)", pr.BaseRef)
	case selfApproved:
		if effectiveCIFailed {
			return failedCIBucket(pr.Platform, true, RoleReviewer, failing)
		}
		if ciAcked {
			return BucketApproved, "approved by you; known CI flake acknowledged locally"
		}
		return BucketApproved, approvalReason(&pr, RoleReviewer)
	case pr.Mergeable == "CONFLICTING":
		return BucketConflicting, fmt.Sprintf("merge conflicts against %s (author needs to rebase)", pr.BaseRef)
	case effectiveCIFailed:
		return failedCIBucket(pr.Platform, false, RoleReviewer, failing)
	case !hasReviewed && !ackedLocally:
		return BucketActionRequired, fmt.Sprintf("initial review requested by @%s", author)
	case authorUpdated:
		return BucketActionRequired, fmt.Sprintf("@%s pushed updates after your review", author)
	case len(unaddressed) > 0:
		latest := unaddressed[len(unaddressed)-1]
		if pr.Platform == review.GitLab {
			return BucketActionRequired, fmt.Sprintf("@%s replied after your review", latest.Author)
		}
		return BucketActionRequired, fmt.Sprintf("new %s from @%s after your review", latest.Kind, latest.Author)
	case ciAcked:
		return BucketAwaitingReReview, fmt.Sprintf("known CI flake acknowledged locally; waiting for @%s", author)
	case ackedLocally:
		return BucketAwaitingReReview, fmt.Sprintf("acknowledged locally; waiting for @%s", author)
	default:
		return BucketAwaitingReReview, fmt.Sprintf("waiting for @%s to respond to your review", author)
	}
}
