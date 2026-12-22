package triage

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/review"
)

// DeltaKind categorizes a single PR change detected between two inbox snapshots.
type DeltaKind string

const (
	DeltaNewFeedback   DeltaKind = "NEW_FEEDBACK"
	DeltaBucketChanged DeltaKind = "BUCKET_CHANGED"
	DeltaMerged        DeltaKind = "MERGED"
	DeltaCIChanged     DeltaKind = "CI_CHANGED"
	DeltaNewPR         DeltaKind = "NEW_PR"
	DeltaClosed        DeltaKind = "CLOSED"
	DeltaRemoved       DeltaKind = "REMOVED"
)

// PRSnapshot stores the compact triage fingerprint of a single open PR for delta comparison.
type PRSnapshot struct {
	Repo            string     `json:"repo"`
	Number          int        `json:"number"`
	Title           string     `json:"title"`
	URL             string     `json:"url"`
	Bucket          Bucket     `json:"bucket"`
	EffectiveReview string     `json:"effectiveReview,omitempty"`
	CIState         string     `json:"ciState,omitempty"`
	Mergeable       string     `json:"mergeable,omitempty"`
	LastHumanAt     *time.Time `json:"lastHumanAt,omitempty"`
	LastHumanBy     string     `json:"lastHumanBy,omitempty"`
	FeedbackCount   int        `json:"feedbackCount,omitempty"`
	FailingChecks   []string   `json:"failingChecks,omitempty"`
}

// PRDelta represents a single user-visible change detected since the previous snapshot.
type PRDelta struct {
	Key        string    `json:"key"`
	Repo       string    `json:"repo"`
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	URL        string    `json:"url"`
	Kind       DeltaKind `json:"kind"`
	PrevBucket Bucket    `json:"prevBucket,omitempty"`
	CurrBucket Bucket    `json:"currBucket,omitempty"`
	Summary    string    `json:"summary"`
}

// InboxDelta summarizes all changes detected between a previous snapshot and current inbox state.
type InboxDelta struct {
	Platform     string    `json:"platform,omitempty"`
	Baseline     bool      `json:"baseline,omitempty"`
	PreviousAt   time.Time `json:"previousAt,omitempty"`
	CurrentAt    time.Time `json:"currentAt"`
	PreviousOpen int       `json:"previousOpen"`
	CurrentOpen  int       `json:"currentOpen"`
	Changes      []PRDelta `json:"changes"`
}

// BuildSnapshotMap builds a snapshot fingerprint map from triaged open PRs.
func BuildSnapshotMap(triaged []TriagedPR) map[string]PRSnapshot {
	out := make(map[string]PRSnapshot, len(triaged))
	for _, item := range triaged {
		pr := item.PR
		key := pr.Key()
		var lastHuman *time.Time
		if item.LastHumanAt != nil {
			t := item.LastHumanAt.UTC()
			lastHuman = &t
		}
		failing := append([]string(nil), item.FailingChecks...)
		sort.Strings(failing)
		out[key] = PRSnapshot{
			Repo:            pr.Repo,
			Number:          pr.Number,
			Title:           pr.Title,
			URL:             pr.URL,
			Bucket:          item.Bucket,
			EffectiveReview: item.EffectiveReview,
			CIState:         pr.CIState,
			Mergeable:       pr.Mergeable,
			LastHumanAt:     lastHuman,
			LastHumanBy:     item.LastHumanBy,
			FeedbackCount:   len(item.UnaddressedFeedback),
			FailingChecks:   failing,
		}
	}
	return out
}

// DisappearedKeys lists missing items in stable order for bounded state lookups.
func DisappearedKeys(prev, curr map[string]PRSnapshot) []string {
	var keys []string
	for k := range prev {
		if _, ok := curr[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

// ComputeDelta compares a previous open-PR snapshot against current triaged open PRs
// and optional resolved states ("MERGED" / "CLOSED") for disappeared PRs.
func ComputeDelta(
	prev map[string]PRSnapshot,
	curr []TriagedPR,
	disappearedStates map[string]string,
	prevAt, now time.Time,
) InboxDelta {
	delta := InboxDelta{
		PreviousAt:   prevAt.UTC(),
		CurrentAt:    now.UTC(),
		PreviousOpen: len(prev),
		CurrentOpen:  len(curr),
	}

	present := make(map[string]struct{}, len(curr))
	for _, item := range curr {
		key := item.PR.Key()
		present[key] = struct{}{}
		old, existed := prev[key]
		if !existed {
			label := "PR"
			if item.PR.Platform == review.GitLab {
				label = "MR"
			}
			delta.Changes = append(delta.Changes, PRDelta{
				Key:        key,
				Repo:       item.PR.Repo,
				Number:     item.PR.Number,
				Title:      item.PR.Title,
				URL:        item.PR.URL,
				Kind:       DeltaNewPR,
				CurrBucket: item.Bucket,
				Summary:    fmt.Sprintf("new open %s (%s)", label, item.Bucket),
			})
			continue
		}
		if ch, ok := diffExistingPR(key, old, item); ok {
			delta.Changes = append(delta.Changes, ch)
		}
	}

	for key, old := range prev {
		if _, ok := present[key]; ok {
			continue
		}
		delta.Changes = append(delta.Changes, diffDisappearedPR(key, old, disappearedStates[key]))
	}

	sort.Slice(delta.Changes, func(i, j int) bool {
		pi, pj := deltaPriority(delta.Changes[i]), deltaPriority(delta.Changes[j])
		if pi != pj {
			return pi < pj
		}
		return delta.Changes[i].Key < delta.Changes[j].Key
	})
	return delta
}

func diffExistingPR(key string, prev PRSnapshot, item TriagedPR) (PRDelta, bool) {
	base := PRDelta{
		Key:        key,
		Repo:       item.PR.Repo,
		Number:     item.PR.Number,
		Title:      item.PR.Title,
		URL:        item.PR.URL,
		PrevBucket: prev.Bucket,
		CurrBucket: item.Bucket,
	}

	if hasNewerFeedback(prev, item) {
		base.Kind = DeltaNewFeedback
		switch {
		case prev.Bucket != item.Bucket:
			base.Summary = fmt.Sprintf("%s -> %s (%s)", prev.Bucket, item.Bucket, item.Reason)
		case item.Bucket != BucketActionRequired:
			events := item.UnaddressedFeedback
			base.Summary = feedbackReason(item.PR.Platform, events[len(events)-1])
		default:
			base.Summary = item.Reason
		}
		return base, true
	}

	if prev.Bucket != item.Bucket {
		base.Kind = DeltaBucketChanged
		base.Summary = fmt.Sprintf("%s -> %s (%s)", prev.Bucket, item.Bucket, item.Reason)
		return base, true
	}

	currFailing := append([]string(nil), item.FailingChecks...)
	sort.Strings(currFailing)
	prevFailing := append([]string(nil), prev.FailingChecks...)
	sort.Strings(prevFailing)
	if prev.CIState != item.PR.CIState || !stringSlicesEqual(prevFailing, currFailing) {
		base.Kind = DeltaCIChanged
		base.Summary = describeCIChange(prev.CIState, item.PR.CIState, currFailing)
		return base, true
	}

	return PRDelta{}, false
}

func hasNewerFeedback(prev PRSnapshot, item TriagedPR) bool {
	if item.PR.Platform == review.GitLab {
		sameActionableBucket := item.Bucket == prev.Bucket && item.IsActionable()
		if item.Bucket != BucketActionRequired && !sameActionableBucket {
			return false
		}
		// Undoing or expiring an ACK can expose old feedback again.
		events := item.UnaddressedFeedback
		return len(events) > 0 && (prev.LastHumanAt == nil || events[len(events)-1].Time.After(*prev.LastHumanAt))
	}
	if item.Bucket != BucketActionRequired {
		return false
	}
	if prev.Bucket != BucketActionRequired {
		return true
	}
	if len(item.UnaddressedFeedback) > prev.FeedbackCount {
		return true
	}
	if item.LastHumanAt != nil && (prev.LastHumanAt == nil || item.LastHumanAt.After(*prev.LastHumanAt)) {
		return true
	}
	return false
}

func describeCIChange(prevState, currState string, currFailing []string) string {
	if len(currFailing) > 0 {
		return fmt.Sprintf("CI %s -> %s (failing%s)", prevState, currState, formatFailingChecks(currFailing))
	}
	return fmt.Sprintf("CI %s -> %s", prevState, currState)
}

func diffDisappearedPR(key string, prev PRSnapshot, finalState string) PRDelta {
	base := PRDelta{
		Key:        key,
		Repo:       prev.Repo,
		Number:     prev.Number,
		Title:      prev.Title,
		URL:        prev.URL,
		PrevBucket: prev.Bucket,
	}
	switch strings.ToUpper(strings.TrimSpace(finalState)) {
	case "MERGED":
		base.Kind = DeltaMerged
		base.Summary = fmt.Sprintf("merged (was %s)", prev.Bucket)
	case "CLOSED":
		base.Kind = DeltaClosed
		base.Summary = fmt.Sprintf("closed without merge (was %s)", prev.Bucket)
	default:
		base.Kind = DeltaRemoved
		base.Summary = fmt.Sprintf("no longer in open queue (was %s)", prev.Bucket)
	}
	return base
}

func deltaPriority(d PRDelta) int {
	switch d.Kind {
	case DeltaNewFeedback:
		return 1
	case DeltaBucketChanged:
		if d.CurrBucket == BucketConflicting || d.CurrBucket == BucketCIFailed || d.CurrBucket == BucketApprovedCIFail {
			return 2
		}
		if d.CurrBucket == BucketApproved {
			return 4
		}
		return 5
	case DeltaMerged:
		return 3
	case DeltaCIChanged:
		return 6
	case DeltaNewPR:
		return 7
	case DeltaClosed:
		return 8
	default:
		return 9
	}
}

func stringSlicesEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
