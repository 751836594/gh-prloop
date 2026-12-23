package prloop

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

// Schema v1 describes one source. Add optional fields without changing existing meanings.
type summarySource struct {
	SchemaVersion int    `json:"schemaVersion"`
	Platform      string `json:"platform"`
	Host          string `json:"host"`
	Viewer        string `json:"viewer"`
}

func newSummarySource(platform, gitlabHost, viewer string) summarySource {
	s := summarySource{SchemaVersion: 1, Platform: platformGitHub, Host: "github.com", Viewer: viewer}
	if platform == review.GitLab {
		s.Platform, s.Host = review.GitLab, cmp.Or(gitlabHost, gitlab.DefaultHost)
	}
	return s
}

type inboxSummary struct {
	summarySource
	CheckedScope inboxScope            `json:"checkedScope"`
	BucketCounts map[triage.Bucket]int `json:"bucketCounts"`
	Items        []changeSummary       `json:"items"`
	Limitations  []string              `json:"limitations"`
	Warnings     []string              `json:"warnings"`
}

type inboxScope struct {
	Source          string          `json:"source"`
	Role            triage.Role     `json:"role"`
	Fetched         int             `json:"fetched"`
	Matched         int             `json:"matched"`
	Returned        int             `json:"returned"`
	Buckets         []triage.Bucket `json:"buckets"`
	Repo            string          `json:"repo,omitempty"`
	RepoExclusions  bool            `json:"repoExclusions,omitempty"`
	Match           string          `json:"match,omitempty"`
	Limit           int             `json:"limit,omitempty"`
	NoDrafts        bool            `json:"noDrafts,omitempty"`
	NoAcks          bool            `json:"noAcks,omitempty"`
	IncludeBots     bool            `json:"includeBots,omitempty"`
	CustomBotFilter bool            `json:"customBotFilter,omitempty"`
	Stale           string          `json:"stale,omitempty"`
	FromCache       bool            `json:"fromCache,omitempty"`
}

// Review evidence can differ between the author and reviewer of the same change.
type reviewEvidence struct {
	EffectiveReview    string     `json:"effectiveReview,omitempty"`
	ChangesRequestedAt *time.Time `json:"changesRequestedAt,omitempty"`
	AuthorCommentAt    *time.Time `json:"authorCommentAt,omitempty"`
}

type changeSummary struct {
	Ref            string        `json:"ref"`
	Title          string        `json:"title"`
	URL            string        `json:"url"`
	State          string        `json:"state"`
	Author         string        `json:"author,omitempty"`
	HeadSHA        string        `json:"headSha,omitempty"`
	Mergeable      string        `json:"mergeable,omitempty"`
	IsDraft        bool          `json:"isDraft,omitempty"`
	UpdatedAt      *time.Time    `json:"updatedAt,omitempty"`
	Bucket         triage.Bucket `json:"bucket,omitempty"`
	ReviewDecision string        `json:"reviewDecision"`
	reviewEvidence
	FeedbackCount  int                   `json:"feedbackCount,omitempty"`
	LatestFeedback *triage.ProgressEvent `json:"latestFeedback,omitempty"`
	CIState        string                `json:"ciState"`
	FailingChecks  []string              `json:"failingChecks,omitempty"`
	AckedLocally   bool                  `json:"ackedLocally,omitempty"`
	CIAckedLocally bool                  `json:"ciAckedLocally,omitempty"`
	NextAction     string                `json:"nextAction"`
}

func summarizeScope(opts inboxOptions, fetched inboxFetchResult, showAll bool) inboxScope {
	hasRepoExclusions := slices.ContainsFunc(opts.excludeRepos, func(repo string) bool {
		return strings.TrimSpace(repo) != ""
	})
	scope := inboxScope{
		Source: "authored_open", Role: opts.role, Fetched: len(fetched.prs), Matched: len(fetched.triaged),
		Buckets: inboxBucketsToShow(showAll, opts.bucketFilter), FromCache: fetched.fromCache,
		Repo: opts.repoFilter, Match: opts.match, Limit: max(opts.limit, 0), NoDrafts: opts.noDrafts,
		NoAcks: opts.noAcks, IncludeBots: opts.includeBots, CustomBotFilter: opts.customBots,
		RepoExclusions: hasRepoExclusions,
	}
	if opts.staleAfter > 0 {
		scope.Stale = opts.staleAfter.String()
	}
	if opts.role == triage.RoleReviewer {
		scope.Source = "review_requested"
	}
	return scope
}

func inboxLimitations(role triage.Role) []string {
	limitations := []string{"recent_history"}
	if role == triage.RoleReviewer {
		limitations = append(limitations, "historical_reviews_not_included")
	}
	return limitations
}

func summarizeInbox(opts inboxOptions, fetched inboxFetchResult, showAll bool) inboxSummary {
	scope := summarizeScope(opts, fetched, showAll)
	res := inboxSummary{
		summarySource: newSummarySource(opts.platform, opts.gitlabHost, fetched.viewer),
		BucketCounts:  make(map[triage.Bucket]int, len(allBucketsOrdered)),
		Items:         []changeSummary{},
		Limitations:   inboxLimitations(opts.role),
		Warnings:      append([]string{}, fetched.warnings...),
	}
	for _, b := range allBucketsOrdered {
		res.BucketCounts[b] = 0
	}
	if showAll && len(opts.bucketFilter) == 0 {
		res.Items = make([]changeSummary, 0, len(fetched.triaged))
	}
	// Count the whole filtered queue, but only project visible items.
	for i := range fetched.triaged {
		t := &fetched.triaged[i]
		res.BucketCounts[t.Bucket]++
		if slices.Contains(scope.Buckets, t.Bucket) {
			item := summarizeChange(t, opts.role)
			item.LatestFeedback = t.LatestFeedback()
			res.Items = append(res.Items, item)
		}
	}
	scope.Returned = len(res.Items)
	res.CheckedScope = scope
	return res
}

func summarizeChange(t *triage.TriagedPR, role triage.Role) changeSummary {
	pr := &t.PR
	item := changeSummary{
		Ref: pr.Ref(), Title: pr.Title, URL: pr.URL, State: pr.State, IsDraft: pr.IsDraft,
		Bucket: t.Bucket, ReviewDecision: pr.ReviewDecision, FeedbackCount: len(t.UnaddressedFeedback),
		CIState: pr.CIState, FailingChecks: t.FailingChecks, NextAction: t.InboxAction(role),
		AckedLocally: t.AckedLocally, CIAckedLocally: t.CISnoozed(),
	}
	if !pr.UpdatedAt.IsZero() {
		item.UpdatedAt = &pr.UpdatedAt
	}
	if role == triage.RoleReviewer {
		item.Author = pr.Author
	}
	if t.EffectiveReview != pr.ReviewDecision {
		item.EffectiveReview = t.EffectiveReview
	}
	if !t.ChangesRequestedAt.IsZero() {
		item.ChangesRequestedAt = &t.ChangesRequestedAt
	}
	if !t.AuthorCommentAt.IsZero() {
		item.AuthorCommentAt = &t.AuthorCommentAt
	}
	return item
}

// Compact author views follow the change's author even when the viewer is
// a reviewer. Keep the original viewer perspective for legacy output.
func classifyAuthor(pr review.Change, viewer string, filter *triage.BotFilter, compact bool) triage.TriagedPR {
	if compact {
		viewer = pr.Author
	}
	return triage.Classify(pr, viewer, filter)
}

// Pack and CI can also inspect closed changes, where the open-inbox bucket
// and pending feedback no longer describe work to do.
func summarizeContext(t *triage.TriagedPR, role triage.Role) changeSummary {
	item := summarizeChange(t, role)
	item.Author, item.HeadSHA, item.Mergeable = t.PR.Author, t.PR.HeadSHA, t.PR.Mergeable
	if state := t.PR.TerminalState(); state != "" {
		item.State, item.Bucket = state, ""
		item.FeedbackCount = 0
		item.ChangesRequestedAt, item.AuthorCommentAt = nil, nil
	}
	return item
}

func compactDiagnoses(jobs []triage.JobDiagnosis) []triage.JobDiagnosis {
	out := make([]triage.JobDiagnosis, len(jobs))
	for i, job := range jobs {
		out[i] = job.Compact()
	}
	return out
}

func appendCoverageWarnings(warnings []string, pr *review.Change) []string {
	if pr.HistoryTruncated {
		warnings = append(warnings, "history_incomplete")
	}
	if pr.ChecksTruncated {
		warnings = append(warnings, "checks_incomplete")
	}
	if pr.ChangedFilesIncomplete() {
		warnings = append(warnings, "changed_files_incomplete")
	}
	return warnings
}
