package triage

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/review"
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
	DiscussionID string    `json:"discussionId,omitempty"`
	ID           int64     `json:"id,omitempty"`
	URL          string    `json:"url,omitempty"`
	Time         time.Time `json:"time"`
	Author       string    `json:"author"`
	Kind         string    `json:"kind"` // comment, review:CHANGES_REQUESTED, review:COMMENTED, review:APPROVED, thread
	Path         string    `json:"path,omitempty"`
	Line         int       `json:"line,omitempty"`
	DiffSide     string    `json:"diffSide,omitempty"`
	Outdated     bool      `json:"outdated,omitempty"`
	Body         string    `json:"body"`
	DiffHunk     string    `json:"diffHunk,omitempty"`
	Resolved     bool      `json:"resolved,omitempty"`

	// Legacy JSON only reports Outdated for threads with a known diff side.
	rawOutdated bool
}

// AckInfo holds local acknowledgment state for a single PR: an optional timestamp
// for human feedback and an optional (CIHeadSHA, CIFailingChecks) fingerprint for snoozing known CI flakes.
type AckInfo struct {
	At              time.Time
	CIHeadSHA       string
	CIFailingChecks []string
}

type TriagedPR struct {
	PR                  review.Change `json:"pr"`
	Platform            string        `json:"platform,omitempty"`
	Bucket              Bucket        `json:"bucket"`
	Reason              string        `json:"reason"`
	EffectiveReview     string        `json:"effectiveReview,omitempty"`
	UnaddressedFeedback []HumanEvent  `json:"unaddressedFeedback,omitempty"`
	FailingChecks       []string      `json:"failingChecks,omitempty"`
	AckedLocally        bool          `json:"ackedLocally,omitempty"`
	CIAckedLocally      bool          `json:"ciAckedLocally,omitempty"`
	LastHumanAt         *time.Time    `json:"lastHumanAt,omitempty"`
	LastHumanBy         string        `json:"lastHumanBy,omitempty"`
	LastSelfActionAt    time.Time     `json:"lastSelfActionAt"`

	// These timestamps describe remote activity only. A local ACK can advance LastSelfActionAt.
	ChangesRequestedAt time.Time `json:"-"`
	AuthorCommentAt    time.Time `json:"-"`
	lastApprovalAt     time.Time
	ciAckMatched       bool
}

// IsActionable reports whether the user likely needs to act on this PR right now.
func (t TriagedPR) IsActionable() bool {
	return t.PR.TerminalState() == "" &&
		(t.Bucket == BucketActionRequired || t.Bucket == BucketConflicting || t.Bucket == BucketCIFailed)
}

func (t *TriagedPR) finalize(acked, ciAcked bool) {
	// Keep the original bucket for JSON consumers. The lifecycle takes precedence.
	switch t.PR.TerminalState() {
	case "MERGED":
		t.Reason = "already merged"
	case "CLOSED":
		t.Reason = "closed without merging"
	}
	t.ciAckMatched = ciAcked
	t.CIAckedLocally = ciAcked && (t.Bucket == BucketApproved || t.Bucket == BucketAwaitingReReview)
	t.AckedLocally = (acked && t.Bucket == BucketAwaitingReReview) || t.CIAckedLocally
}

// CISnoozed includes verified GitLab jobs even when feedback takes priority.
// The legacy CIAckedLocally flag only records when the snooze changed the bucket.
func (t *TriagedPR) CISnoozed() bool {
	return t.CIAckedLocally || (t.PR.Platform == review.GitLab && t.ciAckMatched)
}

// ActedAfterFeedback compares the last known actions, including a local acknowledgment.
func (t *TriagedPR) ActedAfterFeedback() bool {
	return t.LastHumanAt != nil && t.LastSelfActionAt.After(*t.LastHumanAt)
}

func (t *TriagedPR) setFeedback(tl *prTimeline, selfLogin string) {
	if t.PR.ReviewDecision == "CHANGES_REQUESTED" || (t.PR.Platform != review.GitLab && t.PR.ReviewDecision == "") {
		t.ChangesRequestedAt = tl.latestChangeRequest()
		if !t.ChangesRequestedAt.IsZero() && tl.lastAuthorComment.After(t.ChangesRequestedAt) {
			t.AuthorCommentAt = tl.lastAuthorComment
		}
	}

	events := tl.allHumans
	for len(events) > 0 && strings.EqualFold(events[len(events)-1].Author, selfLogin) {
		events = events[:len(events)-1]
	}
	if len(events) == 0 {
		return
	}
	last := events[len(events)-1]
	t.LastHumanBy = last.Author
	if t.Platform != review.GitLab || !last.Time.IsZero() {
		t.LastHumanAt = &last.Time
	}
}

type reviewerDecision struct {
	state string
	at    time.Time
}

type prTimeline struct {
	firstSelf         time.Time
	lastSelf          time.Time
	lastSelfOverview  time.Time
	lastAuthorComment time.Time
	reviewerDecisions map[string]reviewerDecision
	allHumans         []HumanEvent
	actionable        []HumanEvent
}

func (tl *prTimeline) bumpSelf(t time.Time) {
	if !t.IsZero() && (tl.firstSelf.IsZero() || t.Before(tl.firstSelf)) {
		tl.firstSelf = t
	}
	tl.lastSelf = later(tl.lastSelf, t)
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}

func (tl *prTimeline) recordDecision(login, state string, at time.Time) {
	if state != "APPROVED" && state != "CHANGES_REQUESTED" && state != "DISMISSED" {
		return
	}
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

func (tl prTimeline) decisionFor(login string) reviewerDecision {
	return tl.reviewerDecisions[strings.ToLower(strings.TrimSpace(login))]
}

func (tl *prTimeline) latestChangeRequest() time.Time {
	var latest time.Time
	for _, decision := range tl.reviewerDecisions {
		if decision.state != "CHANGES_REQUESTED" {
			continue
		}
		// An undated request could be newer than the author's last comment.
		if decision.at.IsZero() {
			return time.Time{}
		}
		latest = later(latest, decision.at)
	}
	return latest
}

func (tl prTimeline) effectiveReview(pr *review.Change, selfLogin string) (string, time.Time) {
	if pr.ReviewDecision != "" && pr.ReviewDecision != "APPROVED" {
		return pr.ReviewDecision, time.Time{}
	}
	var (
		lastApproval        time.Time
		hasApproved         bool
		hasChangesRequested bool
	)
	for login, dec := range tl.reviewerDecisions {
		// Keep the viewer's review as evidence without counting it as a peer approval in author mode.
		if pr.Platform != review.GitLab && strings.EqualFold(login, selfLogin) {
			continue
		}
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
	// A GitLab aggregate approval needs a counted approver when review data is available.
	if pr.Platform == review.GitLab && pr.ReviewDecision == "APPROVED" && len(pr.Reviews) > 0 && !hasApproved {
		return "REVIEW_REQUIRED", time.Time{}
	}
	return effectiveReviewStatus(pr.ReviewDecision, hasApproved && !hasChangesRequested), lastApproval
}

// EffectiveReviewDecision returns the effective review status for a PR, deriving
// approval when GitHub returns an empty reviewDecision and applying bot filters to GitLab approvals.
func EffectiveReviewDecision(pr review.Change, selfLogin string, filter *BotFilter) string {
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
func Classify(pr review.Change, selfLogin string, filter *BotFilter) TriagedPR {
	return ClassifyWithAck(pr, selfLogin, filter, time.Time{})
}

// ClassifyWithAck classifies a PR while optionally applying a local acknowledgment timestamp.
// Ordinary feedback at or before ackAt is treated as acknowledged.
func ClassifyWithAck(pr review.Change, selfLogin string, filter *BotFilter, ackAt time.Time) TriagedPR {
	return ClassifyWithAckInfo(pr, selfLogin, filter, AckInfo{At: ackAt})
}

// ClassifyWithAckInfo classifies a PR while applying both timestamp acks and optional CI flake fingerprints.
func ClassifyWithAckInfo(pr review.Change, selfLogin string, filter *BotFilter, ack AckInfo) TriagedPR {
	if filter == nil {
		filter = NewBotFilter(false, nil)
	}
	if selfLogin == "" {
		selfLogin = pr.Author
	}

	tl := collectTimeline(pr, selfLogin, filter, RoleAuthor, time.Time{})
	ackedLocally := !ack.At.IsZero() && ack.At.After(tl.lastSelf)
	lastSelf := later(tl.lastSelf, ack.At)
	reviewStatus, lastApproval := tl.effectiveReview(&pr, selfLogin)
	cutoff := lastSelf
	if pr.Platform == review.GitLab {
		cutoff = tl.lastSelfOverview
	} else if reviewStatus == "APPROVED" && !lastApproval.IsZero() {
		cutoff = later(cutoff, lastApproval.Add(approvalGraceWindow))
	}
	unaddressed := tl.unaddressed(&pr, RoleAuthor, cutoff, ack.At)
	failing, ciFailed, ciAcked := classifyCI(&pr, ack)

	res := TriagedPR{
		PR:                  pr,
		Platform:            pr.Platform,
		EffectiveReview:     reviewStatus,
		lastApprovalAt:      lastApproval,
		UnaddressedFeedback: unaddressed,
		FailingChecks:       failing,
		LastSelfActionAt:    lastSelf,
	}
	res.setFeedback(&tl, selfLogin)

	res.Bucket, res.Reason = res.decideBucket(ackedLocally, ciFailed, ciAcked, len(tl.allHumans) > 0)
	res.finalize(ackedLocally, ciAcked)
	return res
}

func collectTimeline(pr review.Change, selfLogin string, filter *BotFilter, role Role, ackAt time.Time) prTimeline {
	var tl prTimeline
	if role == RoleAuthor {
		tl.lastSelf = lastSelfCommitDate(pr, selfLogin)
	}
	isBot := filter.IsBot
	if pr.Platform == review.GitLab {
		isBot = filter.IsGitLabBot
	}
	collectCommentEvents(&tl, &pr, selfLogin, isBot)
	collectReviewEvents(&tl, &pr, selfLogin, isBot)
	// Inline replies count as activity, but do not answer feedback on the MR overview.
	tl.lastSelfOverview = tl.lastSelf
	collectThreadEvents(&tl, pr.ReviewThreads, selfLogin, isBot, pr.Platform == review.GitLab && role == RoleReviewer, ackAt)

	sort.Slice(tl.allHumans, func(i, j int) bool { return tl.allHumans[i].Time.Before(tl.allHumans[j].Time) })
	sort.Slice(tl.actionable, func(i, j int) bool { return tl.actionable[i].Time.Before(tl.actionable[j].Time) })
	return tl
}

func lastSelfCommitDate(pr review.Change, selfLogin string) time.Time {
	// GitLab inbox and pack only use the verified head. Older commits in
	// status are for display and must not change the discussion cutoff.
	if pr.Platform == review.GitLab || len(pr.RecentCommits) == 0 {
		if isSelfCommit(pr.HeadCommitAuthor, selfLogin, pr.Platform) {
			return pr.HeadCommitDate
		}
		return time.Time{}
	}
	var latest time.Time
	for _, c := range pr.RecentCommits {
		if isSelfCommit(c.AuthorLogin, selfLogin, pr.Platform) && c.CommittedDate.After(latest) {
			latest = c.CommittedDate
		}
	}
	return latest
}

func isSelfCommit(commitAuthor, selfLogin, platform string) bool {
	if commitAuthor == "" {
		return platform != review.GitLab
	}
	return strings.EqualFold(commitAuthor, selfLogin)
}

// Only overview comments with text establish activity after a change request.
func (tl *prTimeline) recordAuthorComment(by *review.Author, author, body string, at time.Time) {
	if body != "" && isSameUser(by, author) {
		tl.lastAuthorComment = later(tl.lastAuthorComment, at)
	}
}

func collectCommentEvents(tl *prTimeline, pr *review.Change, selfLogin string, isBot func(*review.Author) bool) {
	for _, c := range pr.Comments {
		self := isSameUser(c.Author, selfLogin)
		if self {
			tl.bumpSelf(c.CreatedAt)
		}
		body := strings.TrimSpace(c.Body)
		if isBot(c.Author) || isBotCommandComment(body) {
			continue
		}
		tl.recordAuthorComment(c.Author, pr.Author, body, c.CreatedAt)
		if self {
			continue
		}
		ev := HumanEvent{
			ID:     c.DatabaseID,
			URL:    c.URL,
			Time:   c.CreatedAt,
			Author: c.Author.Login,
			Kind:   "comment",
			Body:   body,
		}
		tl.allHumans = append(tl.allHumans, ev)
		tl.actionable = append(tl.actionable, ev)
	}
}

func collectReviewEvents(tl *prTimeline, pr *review.Change, selfLogin string, isBot func(*review.Author) bool) {
	for _, r := range pr.Reviews {
		self := isSameUser(r.Author, selfLogin)
		bot := isBot(r.Author)
		if bot && (!self || pr.Platform == review.GitLab) {
			continue
		}
		tl.recordDecision(r.Author.Login, r.State, r.SubmittedAt)
		if self {
			tl.bumpSelf(r.SubmittedAt)
		}
		body := strings.TrimSpace(r.Body)
		if r.State == "COMMENTED" {
			if bot || isBotCommandComment(body) {
				continue
			}
			tl.recordAuthorComment(r.Author, pr.Author, body, r.SubmittedAt)
		}
		if self {
			continue
		}
		ev := HumanEvent{
			ID:     r.DatabaseID,
			URL:    r.URL,
			Time:   r.SubmittedAt,
			Author: r.Author.Login,
			Kind:   "review:" + r.State,
			Body:   body,
		}
		tl.allHumans = append(tl.allHumans, ev)
		if r.State == "APPROVED" || r.State == "DISMISSED" {
			continue
		}
		// GitLab reports the decision separately from the actual notes.
		if ev.Body != "" || (pr.Platform != review.GitLab && r.State == "CHANGES_REQUESTED") {
			tl.actionable = append(tl.actionable, ev)
		}
	}
}

func collectThreadEvents(tl *prTimeline, threads []review.Thread, selfLogin string, isBot func(*review.Author) bool, gitLabReviewer bool, ackAt time.Time) {
	followUpAt, decision := tl.discussionFollowUpStart(threads, selfLogin, gitLabReviewer, ackAt)
	for _, th := range threads {
		if th.IsResolved && !gitLabReviewer {
			continue
		}
		cutoff := decision.at
		predatesFollowUp := false
		start := len(tl.allHumans)
		for _, c := range th.Comments {
			if gitLabReviewer && !c.CreatedAt.After(followUpAt) {
				predatesFollowUp = true
			}
			self := isSameUser(c.Author, selfLogin)
			if self {
				cutoff = later(cutoff, c.CreatedAt)
				tl.bumpSelf(c.CreatedAt)
			}
			if th.IsResolved || (self && !gitLabReviewer) || isBot(c.Author) {
				continue
			}
			ev := makeThreadEvent(th, c)
			if isBotCommandComment(ev.Body) {
				continue
			}
			tl.allHumans = append(tl.allHumans, ev)
		}
		if gitLabReviewer && cutoff.IsZero() {
			// Overview comments and initial acks only start follow-up in new discussions.
			if followUpAt.IsZero() || (decision.state == "" && predatesFollowUp) {
				continue
			}
			cutoff = followUpAt
		}
		tl.addThreadReplies(tl.allHumans[start:], cutoff)
	}
}

func (tl prTimeline) discussionFollowUpStart(threads []review.Thread, selfLogin string, gitLabReviewer bool, ackAt time.Time) (time.Time, reviewerDecision) {
	if !gitLabReviewer {
		return time.Time{}, reviewerDecision{}
	}
	decision := tl.decisionFor(selfLogin)
	followUpAt := tl.firstSelf
	if ackAt.IsZero() || decision.state != "" || (!followUpAt.IsZero() && !followUpAt.After(ackAt)) {
		return followUpAt, decision
	}
	// An initial ACK can start follow-up if it came before the reviewer participated.
	for _, th := range threads {
		for _, c := range th.Comments {
			if isSameUser(c.Author, selfLogin) && !c.CreatedAt.IsZero() && !c.CreatedAt.After(ackAt) {
				return followUpAt, decision
			}
		}
	}
	return ackAt, decision
}

// Keep the whole discussion for Pack, but only later replies need attention.
func (tl *prTimeline) addThreadReplies(events []HumanEvent, cutoff time.Time) {
	for _, ev := range events {
		if ev.Time.After(cutoff) {
			tl.actionable = append(tl.actionable, ev)
		}
	}
}

func makeThreadEvent(th review.Thread, c review.Comment) HumanEvent {
	line := 0
	if th.Line != nil {
		line = *th.Line
	}
	return HumanEvent{
		ID:           c.DatabaseID,
		URL:          c.URL,
		Time:         c.CreatedAt,
		Author:       c.Author.Login,
		Kind:         "thread",
		Path:         th.Path,
		Line:         line,
		DiscussionID: th.DiscussionID,
		DiffSide:     th.DiffSide,
		Outdated:     th.DiffSide != "" && th.IsOutdated,
		rawOutdated:  th.IsOutdated,
		Body:         strings.TrimSpace(c.Body),
		DiffHunk:     c.DiffHunk,
	}
}

func (tl *prTimeline) unaddressed(pr *review.Change, role Role, cutoff, ackAt time.Time) []HumanEvent {
	var out []HumanEvent
	for _, ev := range tl.actionable {
		if ev.Kind == "review:CHANGES_REQUESTED" {
			state := tl.decisionFor(ev.Author).state
			if state == "DISMISSED" || (pr.Platform != review.GitLab && state == "APPROVED") {
				continue
			}
		}
		if pr.Platform == review.GitLab {
			if role == RoleReviewer && !strings.EqualFold(ev.Author, pr.Author) {
				continue
			}
			if !ackAt.IsZero() && ev.Kind != "review:CHANGES_REQUESTED" && !ev.Time.After(ackAt) {
				continue
			}
			// Each discussion already has its own reply cutoff.
			if ev.Kind == "thread" {
				out = append(out, ev)
				continue
			}
			if role == RoleReviewer && cutoff.IsZero() {
				continue
			}
		}
		if ev.Time.After(cutoff) {
			out = append(out, ev)
		}
	}
	return out
}

func classifyCI(pr *review.Change, ack AckInfo) (failing []string, failed, acked bool) {
	failing = FailingCheckNames(pr.Checks)
	failed = IsCIFailed(pr.CIState, failing)
	acked = failed && ack.CIHeadSHA != "" && ack.MatchesCI(pr.HeadSHA, FailingCheckKeys(pr.Checks))
	return failing, failed, acked
}

// FailingCheckNames returns the names of all failing check runs/contexts on a PR.
func FailingCheckNames(checks []review.Check) []string {
	return failingChecks(checks, false)
}

// FailingCheckKeys distinguishes retries of the same job without changing display names.
// Checks without a job ID retain their name-only key.
func FailingCheckKeys(checks []review.Check) []string {
	return failingChecks(checks, true)
}

func failingChecks(checks []review.Check, withJobID bool) []string {
	var names []string
	for _, ch := range checks {
		if !IsFailingConclusion(ch.Conclusion) && !IsFailingConclusion(ch.Status) {
			continue
		}
		name := ch.Name
		if withJobID && ch.JobID > 0 {
			name = fmt.Sprintf("%s@%d", strings.TrimSpace(name), ch.JobID)
		}
		names = append(names, name)
	}
	return names
}

// IsCIFailed also catches failed checks while the overall status is still pending.
func IsCIFailed(state string, failing []string) bool {
	return state == "FAILURE" || state == "ERROR" || len(failing) > 0
}

// MatchesCI reports whether the same commit has no new failures since the acknowledgment.
func (ack AckInfo) MatchesCI(sha string, failing []string) bool {
	ackSHA := strings.TrimSpace(ack.CIHeadSHA)
	prSHA := strings.TrimSpace(sha)
	if ackSHA == "" || prSHA == "" || !strings.EqualFold(prSHA, ackSHA) {
		return false
	}
	if len(failing) == 0 {
		return len(ack.CIFailingChecks) == 0
	}
	if len(ack.CIFailingChecks) == 0 {
		return false
	}
	acked := make(map[string]struct{}, len(ack.CIFailingChecks))
	for _, name := range ack.CIFailingChecks {
		if norm := strings.ToLower(strings.TrimSpace(name)); norm != "" {
			acked[norm] = struct{}{}
		}
	}
	for _, name := range failing {
		if _, ok := acked[strings.ToLower(strings.TrimSpace(name))]; !ok {
			return false
		}
	}
	return true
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

func (t *TriagedPR) decideBucket(ackedLocally, ciFailed, ciAcked, hasHumanHistory bool) (bucket Bucket, reason string) {
	pr := &t.PR
	approved := t.EffectiveReview == "APPROVED"
	unaddressed := t.UnaddressedFeedback
	effectiveCIFailed := ciFailed && !ciAcked

	switch {
	case len(unaddressed) > 0:
		return BucketActionRequired, feedbackReason(pr.Platform, unaddressed[len(unaddressed)-1])
	case pr.Platform == review.GitLab && pr.ReviewDecision == "CHANGES_REQUESTED":
		return BucketActionRequired, "changes requested on this MR"
	case pr.Mergeable == "CONFLICTING":
		return BucketConflicting, fmt.Sprintf("merge conflicts against %s", pr.BaseRef)
	case effectiveCIFailed:
		return failedCIBucket(pr.Platform, approved, RoleAuthor, t.FailingChecks)
	case approved:
		if ciAcked {
			return BucketApproved, "approved; known CI flake acknowledged locally"
		}
		return BucketApproved, t.approvalReason(RoleAuthor)
	case ciAcked:
		return BucketAwaitingReReview, "known CI flake acknowledged locally; awaiting maintainer"
	case hasHumanHistory:
		if ackedLocally {
			return BucketAwaitingReReview, fmt.Sprintf("acknowledged locally after @%s; waiting for new activity", t.LastHumanBy)
		}
		if pr.Platform == review.GitLab {
			return BucketAwaitingReReview, "waiting for further review on this MR"
		}
		if t.HasChangeRequest() {
			return BucketAwaitingReReview, "awaiting re-review of requested changes"
		}
		if t.ActedAfterFeedback() {
			return BucketAwaitingReReview, fmt.Sprintf("replied/pushed after @%s; awaiting maintainer", t.LastHumanBy)
		}
		return BucketAwaitingReReview, "waiting for further review"
	case t.HasChangeRequest():
		return BucketWaitingReview, "changes requested, check the latest review"
	default:
		return BucketWaitingReview, "clean; waiting for review"
	}
}

func feedbackReason(platform string, latest HumanEvent) string {
	if latest.Path != "" {
		return fmt.Sprintf("new feedback from @%s on %s", latest.Author, latest.Path)
	}
	if platform == review.GitLab {
		switch latest.Kind {
		case "review:CHANGES_REQUESTED":
			return fmt.Sprintf("changes requested by @%s", latest.Author)
		case "thread":
			return fmt.Sprintf("unanswered discussion from @%s", latest.Author)
		}
	}
	return fmt.Sprintf("new %s from @%s", latest.Kind, latest.Author)
}

func failedCIBucket(platform string, approved bool, role Role, failing []string) (bucket Bucket, reason string) {
	if platform == review.GitLab {
		if !approved {
			return BucketCIFailed, "pipeline failed"
		}
		if role == RoleReviewer {
			return BucketApprovedCIFail, "approved by you with a failed pipeline"
		}
		return BucketApprovedCIFail, "approved with a failed pipeline"
	}
	failure := fmt.Sprintf("%d CI check(s) failing%s", max(1, len(failing)), formatFailingChecks(failing))
	if !approved {
		return BucketCIFailed, failure
	}
	if role == RoleReviewer {
		return BucketApprovedCIFail, "approved by you, but " + failure
	}
	return BucketApprovedCIFail, "approved, but " + failure + " (do not force-push blindly)"
}

// HasChangeRequest includes individual reviews when GitHub supplies no aggregate decision.
func (t *TriagedPR) HasChangeRequest() bool {
	return t.PR.ReviewDecision == "CHANGES_REQUESTED" || !t.ChangesRequestedAt.IsZero()
}

func (t *TriagedPR) approvalReason(role Role) string {
	pr := &t.PR
	reason := "approved"
	if role == RoleReviewer {
		reason = "approved by you"
	}
	switch {
	case t.HasChangeRequest():
		if pr.Platform == review.GitLab {
			return reason + ", changes requested on this MR"
		}
		return reason + ", changes requested by another reviewer"
	case pr.ReviewDecision == "REVIEW_REQUIRED" || (pr.Platform == review.GitLab && pr.ReviewDecision != "APPROVED"):
		return reason + ", waiting for remaining approvals"
	case pr.Platform == review.GitLab && pr.CIState == "PENDING":
		return reason + ", waiting for pipeline"
	case pr.IsDraft || pr.Mergeable != "MERGEABLE" || (pr.CIState != "SUCCESS" && pr.CIState != "NO_CI"):
		return reason
	case role == RoleReviewer && pr.Platform != review.GitLab:
		if pr.ReviewDecision != "APPROVED" {
			return reason
		}
		return "approved by you; ready to merge"
	default:
		return reason + " and ready to merge"
	}
}

func isSameUser(a *review.Author, login string) bool {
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

// Keep mixed comments if any non-empty line contains ordinary text.
func isBotCommandComment(body string) bool {
	for hasBotCommandPrefix(body) {
		_, rest, more := strings.Cut(body, "\n")
		if !more {
			return true
		}
		body = strings.TrimSpace(rest)
	}
	return false
}

func hasBotCommandPrefix(s string) bool {
	for _, prefix := range botCommandPrefixes {
		if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// TriageAll classifies and sorts PRs by priority bucket, then most recently updated.
func TriageAll(prs []review.Change, selfLogin string, filter *BotFilter) []TriagedPR {
	return TriageAllWithAcks(prs, selfLogin, filter, nil)
}

// TriageAllWithAcks classifies and sorts changes with local ack timestamps keyed by their refs.
func TriageAllWithAcks(prs []review.Change, selfLogin string, filter *BotFilter, acks map[string]time.Time) []TriagedPR {
	return TriageAllWithAckInfo(prs, selfLogin, filter, ackTimesToInfo(acks))
}

// TriageAllWithAckInfo classifies and sorts PRs while applying timestamp and CI flake acks.
func TriageAllWithAckInfo(prs []review.Change, selfLogin string, filter *BotFilter, acks map[string]AckInfo) []TriagedPR {
	out := make([]TriagedPR, 0, len(prs))
	for _, pr := range prs {
		out = append(out, ClassifyWithAckInfo(pr, selfLogin, filter, lookupAckInfo(acks, pr)))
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

func ackTimesToInfo(acks map[string]time.Time) map[string]AckInfo {
	if len(acks) == 0 {
		return nil
	}
	out := make(map[string]AckInfo, len(acks))
	for k, ts := range acks {
		out[k] = AckInfo{At: ts}
	}
	return out
}

func lookupAckInfo(acks map[string]AckInfo, pr review.Change) AckInfo {
	if len(acks) == 0 {
		return AckInfo{}
	}
	if info, ok := acks[pr.Key()]; ok || pr.Platform == review.GitLab {
		return info
	}
	return acks[pr.Ref()]
}
