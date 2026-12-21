package triage

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
)

// approvalGraceWindow ignores maintainer verification comments posted in the
// same review pass right alongside an APPROVED review.
const approvalGraceWindow = 2 * time.Minute

type Bucket string

const (
	BucketActionRequired   Bucket = "ACTION_REQUIRED"
	BucketConflicting      Bucket = "CONFLICTING"
	BucketCIFailed         Bucket = "CI_FAILED"
	BucketApprovedCIFail   Bucket = "APPROVED_CI_FAIL"
	BucketApproved         Bucket = "APPROVED"
	BucketAwaitingReReview Bucket = "AWAITING_RE_REVIEW"
	BucketWaitingReview    Bucket = "WAITING_REVIEW"
)

var bucketPriority = map[Bucket]int{
	BucketActionRequired:   1,
	BucketConflicting:      2,
	BucketCIFailed:         3,
	BucketApprovedCIFail:   4,
	BucketApproved:         5,
	BucketAwaitingReReview: 6,
	BucketWaitingReview:    7,
}

func BucketOrder(b Bucket) int {
	if p, ok := bucketPriority[b]; ok {
		return p
	}
	return 99
}

type HumanEvent struct {
	Time     time.Time `json:"time"`
	Author   string    `json:"author"`
	Kind     string    `json:"kind"` // comment, review:CHANGES_REQUESTED, review:COMMENTED, review:APPROVED, thread
	Path     string    `json:"path,omitempty"`
	Line     int       `json:"line,omitempty"`
	Body     string    `json:"body"`
	DiffHunk string    `json:"diffHunk,omitempty"`
	Resolved bool      `json:"resolved,omitempty"`
}

type TriagedPR struct {
	PR                  github.PullRequest `json:"pr"`
	Bucket              Bucket             `json:"bucket"`
	Reason              string             `json:"reason"`
	EffectiveReview     string             `json:"effectiveReview,omitempty"`
	UnaddressedFeedback []HumanEvent       `json:"unaddressedFeedback,omitempty"`
	FailingChecks       []string           `json:"failingChecks,omitempty"`
	AckedLocally        bool               `json:"ackedLocally,omitempty"`
	LastHumanAt         *time.Time         `json:"lastHumanAt,omitempty"`
	LastHumanBy         string             `json:"lastHumanBy,omitempty"`
	LastSelfActionAt    time.Time          `json:"lastSelfActionAt"`
}

// IsActionable reports whether the user likely needs to act on this PR right now.
func (t TriagedPR) IsActionable() bool {
	return t.Bucket == BucketActionRequired || t.Bucket == BucketConflicting || t.Bucket == BucketCIFailed
}

type reviewerDecision struct {
	state string
	at    time.Time
}

type prTimeline struct {
	lastSelf          time.Time
	reviewerDecisions map[string]reviewerDecision
	allHumans         []HumanEvent
	actionable        []HumanEvent
}

func (tl *prTimeline) bumpSelf(t time.Time) {
	if t.After(tl.lastSelf) {
		tl.lastSelf = t
	}
}

func (tl *prTimeline) recordDecision(login, state string, at time.Time) {
	key := strings.ToLower(strings.TrimSpace(login))
	if key == "" {
		return
	}
	if tl.reviewerDecisions == nil {
		tl.reviewerDecisions = make(map[string]reviewerDecision)
	}
	if prev, ok := tl.reviewerDecisions[key]; ok && prev.at.After(at) {
		return
	}
	tl.reviewerDecisions[key] = reviewerDecision{state: state, at: at}
}

func (tl prTimeline) effectiveApproval(reviewDecision string) (bool, time.Time) {
	var (
		lastApproval        time.Time
		hasApproved         bool
		hasChangesRequested bool
	)
	for _, dec := range tl.reviewerDecisions {
		switch dec.state {
		case "APPROVED":
			hasApproved = true
			if dec.at.After(lastApproval) {
				lastApproval = dec.at
			}
		case "CHANGES_REQUESTED":
			hasChangesRequested = true
		}
	}
	if reviewDecision == "APPROVED" {
		return true, lastApproval
	}
	if reviewDecision != "" {
		return false, time.Time{}
	}
	return hasApproved && !hasChangesRequested, lastApproval
}

// EffectiveReviewDecision returns the effective review status for a PR, deriving
// "APPROVED" from non-bot human APPROVED reviews when GitHub returns an empty reviewDecision.
func EffectiveReviewDecision(pr github.PullRequest, selfLogin string, filter *BotFilter) string {
	return Classify(pr, selfLogin, filter).EffectiveReview
}

func effectiveReviewStatus(reviewDecision string, approved bool) string {
	if reviewDecision != "" {
		return reviewDecision
	}
	if approved {
		return "APPROVED"
	}
	return "NONE"
}

// Classify analyzes a PR's human interaction timeline, conflicts, review decision, and CI state.
func Classify(pr github.PullRequest, selfLogin string, filter *BotFilter) TriagedPR {
	return ClassifyWithAck(pr, selfLogin, filter, time.Time{})
}

// ClassifyWithAck classifies a PR while optionally applying a local acknowledgment timestamp.
// Human comments/reviews at or before ackAt are treated as acknowledged until newer activity arrives.
func ClassifyWithAck(pr github.PullRequest, selfLogin string, filter *BotFilter, ackAt time.Time) TriagedPR {
	if filter == nil {
		filter = NewBotFilter(false, nil)
	}
	if selfLogin == "" {
		selfLogin = pr.Author
	}

	tl := collectTimeline(pr, selfLogin, filter)
	ackedLocally := !ackAt.IsZero() && ackAt.After(tl.lastSelf)
	if !ackAt.IsZero() {
		tl.bumpSelf(ackAt)
	}
	approved, lastApproval := tl.effectiveApproval(pr.ReviewDecision)
	unaddressed := filterUnaddressed(tl, approved, lastApproval)
	failing := failingCheckNames(pr.Checks)

	res := TriagedPR{
		PR:                  pr,
		EffectiveReview:     effectiveReviewStatus(pr.ReviewDecision, approved),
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

	res.Bucket, res.Reason = decideBucket(pr, approved, ackedLocally, res.LastHumanBy, len(tl.allHumans) > 0, unaddressed, failing)
	res.AckedLocally = ackedLocally && res.Bucket == BucketAwaitingReReview
	return res
}

func collectTimeline(pr github.PullRequest, selfLogin string, filter *BotFilter) prTimeline {
	tl := prTimeline{lastSelf: lastSelfCommitDate(pr, selfLogin)}
	collectCommentEvents(&tl, pr.Comments, selfLogin, filter)
	collectReviewEvents(&tl, pr.Reviews, selfLogin, filter)
	collectThreadEvents(&tl, pr.ReviewThreads, selfLogin, filter)

	sort.Slice(tl.allHumans, func(i, j int) bool { return tl.allHumans[i].Time.Before(tl.allHumans[j].Time) })
	sort.Slice(tl.actionable, func(i, j int) bool { return tl.actionable[i].Time.Before(tl.actionable[j].Time) })
	return tl
}

func lastSelfCommitDate(pr github.PullRequest, selfLogin string) time.Time {
	var latest time.Time
	for _, c := range pr.RecentCommits {
		if isSelfCommit(c.AuthorLogin, selfLogin) && c.CommittedDate.After(latest) {
			latest = c.CommittedDate
		}
	}
	if !latest.IsZero() {
		return latest
	}
	if len(pr.RecentCommits) == 0 && isSelfCommit(pr.HeadCommitAuthor, selfLogin) {
		return pr.HeadCommitDate
	}
	return time.Time{}
}

func isSelfCommit(commitAuthor, selfLogin string) bool {
	if commitAuthor == "" {
		return true
	}
	return strings.EqualFold(commitAuthor, selfLogin)
}

func collectCommentEvents(tl *prTimeline, comments []github.Comment, selfLogin string, filter *BotFilter) {
	for _, c := range comments {
		if isSameUser(c.Author, selfLogin) {
			tl.bumpSelf(c.CreatedAt)
			continue
		}
		if filter.IsBot(c.Author) || isBotCommandComment(c.Body) {
			continue
		}
		ev := HumanEvent{
			Time:   c.CreatedAt,
			Author: c.Author.Login,
			Kind:   "comment",
			Body:   strings.TrimSpace(c.Body),
		}
		tl.allHumans = append(tl.allHumans, ev)
		tl.actionable = append(tl.actionable, ev)
	}
}

func collectReviewEvents(tl *prTimeline, reviews []github.Review, selfLogin string, filter *BotFilter) {
	for _, r := range reviews {
		if isSameUser(r.Author, selfLogin) {
			tl.bumpSelf(r.SubmittedAt)
			continue
		}
		if filter.IsBot(r.Author) {
			continue
		}
		ev := HumanEvent{
			Time:   r.SubmittedAt,
			Author: r.Author.Login,
			Kind:   "review:" + r.State,
			Body:   strings.TrimSpace(r.Body),
		}
		tl.allHumans = append(tl.allHumans, ev)
		switch r.State {
		case "APPROVED", "DISMISSED":
			tl.recordDecision(r.Author.Login, r.State, r.SubmittedAt)
			continue
		case "CHANGES_REQUESTED":
			tl.recordDecision(r.Author.Login, r.State, r.SubmittedAt)
		}
		// Empty COMMENTED reviews are wrapper envelopes for inline threads.
		if r.State == "CHANGES_REQUESTED" || ev.Body != "" {
			tl.actionable = append(tl.actionable, ev)
		}
	}
}

func collectThreadEvents(tl *prTimeline, threads []github.ReviewThread, selfLogin string, filter *BotFilter) {
	for _, th := range threads {
		if th.IsResolved {
			continue
		}
		var (
			threadSelfAt time.Time
			threadHumans []HumanEvent
		)
		for _, c := range th.Comments {
			if isSameUser(c.Author, selfLogin) {
				if c.CreatedAt.After(threadSelfAt) {
					threadSelfAt = c.CreatedAt
				}
				tl.bumpSelf(c.CreatedAt)
				continue
			}
			if filter.IsBot(c.Author) {
				continue
			}
			ev := makeThreadEvent(th, c)
			tl.allHumans = append(tl.allHumans, ev)
			threadHumans = append(threadHumans, ev)
		}
		for _, ev := range threadHumans {
			if ev.Time.After(threadSelfAt) {
				tl.actionable = append(tl.actionable, ev)
			}
		}
	}
}

func makeThreadEvent(th github.ReviewThread, c github.Comment) HumanEvent {
	line := 0
	if th.Line != nil {
		line = *th.Line
	}
	return HumanEvent{
		Time:     c.CreatedAt,
		Author:   c.Author.Login,
		Kind:     "thread",
		Path:     th.Path,
		Line:     line,
		Body:     strings.TrimSpace(c.Body),
		DiffHunk: c.DiffHunk,
	}
}

func filterUnaddressed(tl prTimeline, approved bool, lastApproval time.Time) []HumanEvent {
	approvalCutoff := lastApproval.Add(approvalGraceWindow)
	var out []HumanEvent
	for _, ev := range tl.actionable {
		if !ev.Time.After(tl.lastSelf) {
			continue
		}
		if approved && !lastApproval.IsZero() && !ev.Time.After(approvalCutoff) {
			continue
		}
		out = append(out, ev)
	}
	return out
}

func failingCheckNames(checks []github.CheckContext) []string {
	var names []string
	for _, ch := range checks {
		if IsFailingConclusion(ch.Conclusion) || IsFailingConclusion(ch.Status) {
			names = append(names, ch.Name)
		}
	}
	return names
}

func formatFailingChecks(failing []string) string {
	const maxPreview = 2
	if len(failing) == 0 {
		return ""
	}
	if len(failing) <= maxPreview {
		return ": " + strings.Join(failing, ", ")
	}
	return fmt.Sprintf(": %s (+%d more)", strings.Join(failing[:maxPreview], ", "), len(failing)-maxPreview)
}

func decideBucket(
	pr github.PullRequest,
	approved bool,
	ackedLocally bool,
	lastHumanBy string,
	hasHumanHistory bool,
	unaddressed []HumanEvent,
	failing []string,
) (bucket Bucket, reason string) {
	ciFailed := pr.CIState == "FAILURE" || pr.CIState == "ERROR" || len(failing) > 0

	switch {
	case len(unaddressed) > 0:
		latest := unaddressed[len(unaddressed)-1]
		if latest.Path != "" {
			return BucketActionRequired, fmt.Sprintf("new feedback from @%s on %s", latest.Author, latest.Path)
		}
		return BucketActionRequired, fmt.Sprintf("new %s from @%s", latest.Kind, latest.Author)
	case pr.Mergeable == "CONFLICTING":
		return BucketConflicting, fmt.Sprintf("merge conflicts against %s", pr.BaseRef)
	case approved && ciFailed:
		return BucketApprovedCIFail, fmt.Sprintf("approved, but %d CI check(s) failing%s (do not force-push blindly)", max(1, len(failing)), formatFailingChecks(failing))
	case ciFailed:
		return BucketCIFailed, fmt.Sprintf("%d CI check(s) failing%s", max(1, len(failing)), formatFailingChecks(failing))
	case approved:
		return BucketApproved, "approved and ready to merge"
	case hasHumanHistory:
		if ackedLocally {
			return BucketAwaitingReReview, fmt.Sprintf("acknowledged locally after @%s; waiting for new activity", lastHumanBy)
		}
		if pr.ReviewDecision == "CHANGES_REQUESTED" {
			return BucketAwaitingReReview, fmt.Sprintf("changes addressed after @%s; awaiting re-review", lastHumanBy)
		}
		return BucketAwaitingReReview, fmt.Sprintf("replied/pushed after @%s; awaiting maintainer", lastHumanBy)
	default:
		return BucketWaitingReview, "clean; waiting for review"
	}
}

func isSameUser(a *github.Author, login string) bool {
	return a != nil && strings.EqualFold(a.Login, login)
}

func IsFailingConclusion(state string) bool {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "FAILURE", "ERROR", "TIMED_OUT", "ACTION_REQUIRED":
		return true
	default:
		return false
	}
}

var botCommandPrefixes = []string{
	"@coderabbitai",
	"@dependabot",
	"@greptile",
	"@copilot",
	"/retest",
	"/test ",
	"/ok-to-test",
	"/lgtm",
	"/approve",
	"/hold",
}

func isBotCommandComment(body string) bool {
	s := strings.ToLower(strings.TrimSpace(body))
	if s == "" || strings.Contains(s, "\n") {
		return false
	}
	for _, prefix := range botCommandPrefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}

// TriageAll classifies and sorts PRs by priority bucket, then most recently updated.
func TriageAll(prs []github.PullRequest, selfLogin string, filter *BotFilter) []TriagedPR {
	return TriageAllWithAcks(prs, selfLogin, filter, nil)
}

// TriageAllWithAcks classifies and sorts PRs while applying local ack timestamps keyed by "owner/repo#number".
func TriageAllWithAcks(prs []github.PullRequest, selfLogin string, filter *BotFilter, acks map[string]time.Time) []TriagedPR {
	out := make([]TriagedPR, 0, len(prs))
	for _, pr := range prs {
		out = append(out, ClassifyWithAck(pr, selfLogin, filter, lookupAck(acks, pr)))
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

func lookupAck(acks map[string]time.Time, pr github.PullRequest) time.Time {
	if len(acks) == 0 {
		return time.Time{}
	}
	key := strings.ToLower(pr.Repo) + "#" + strconv.Itoa(pr.Number)
	if t, ok := acks[key]; ok {
		return t
	}
	return acks[pr.Repo+"#"+strconv.Itoa(pr.Number)]
}
