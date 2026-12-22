package prloop

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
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
	Items        []inboxItem           `json:"items"`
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

type inboxItem struct {
	Ref                string                `json:"ref"`
	Title              string                `json:"title"`
	URL                string                `json:"url"`
	State              string                `json:"state"`
	Author             string                `json:"author,omitempty"`
	IsDraft            bool                  `json:"isDraft,omitempty"`
	UpdatedAt          *time.Time            `json:"updatedAt,omitempty"`
	Bucket             triage.Bucket         `json:"bucket"`
	ReviewDecision     string                `json:"reviewDecision"`
	EffectiveReview    string                `json:"effectiveReview,omitempty"`
	ChangesRequestedAt *time.Time            `json:"changesRequestedAt,omitempty"`
	AuthorCommentAt    *time.Time            `json:"authorCommentAt,omitempty"`
	FeedbackCount      int                   `json:"feedbackCount,omitempty"`
	LatestFeedback     *triage.ProgressEvent `json:"latestFeedback,omitempty"`
	CIState            string                `json:"ciState"`
	FailingChecks      []string              `json:"failingChecks,omitempty"`
	AckedLocally       bool                  `json:"ackedLocally,omitempty"`
	CIAckedLocally     bool                  `json:"ciAckedLocally,omitempty"`
	NextAction         string                `json:"nextAction"`
}

func summarizeInbox(opts inboxOptions, fetched inboxFetchResult, showAll bool) inboxSummary {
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
	res := inboxSummary{
		summarySource: newSummarySource(opts.platform, opts.gitlabHost, fetched.viewer),
		BucketCounts:  make(map[triage.Bucket]int, len(allBucketsOrdered)),
		Items:         []inboxItem{},
		Limitations:   []string{"recent_history"},
		Warnings:      append([]string{}, fetched.warnings...),
	}
	if opts.role == triage.RoleReviewer {
		scope.Source = "review_requested"
		res.Limitations = append(res.Limitations, "historical_reviews_not_included")
	}
	for _, b := range allBucketsOrdered {
		res.BucketCounts[b] = 0
	}
	if showAll && len(opts.bucketFilter) == 0 {
		res.Items = make([]inboxItem, 0, len(fetched.triaged))
	}
	// Count the whole filtered queue, but only project visible items.
	for i := range fetched.triaged {
		t := &fetched.triaged[i]
		res.BucketCounts[t.Bucket]++
		if slices.Contains(scope.Buckets, t.Bucket) {
			res.Items = append(res.Items, summarizeChange(t, opts.role))
		}
	}
	scope.Returned = len(res.Items)
	res.CheckedScope = scope
	return res
}

func summarizeChange(t *triage.TriagedPR, role triage.Role) inboxItem {
	pr := &t.PR
	item := inboxItem{
		Ref: pr.Ref(), Title: pr.Title, URL: pr.URL, State: pr.State, IsDraft: pr.IsDraft,
		Bucket: t.Bucket, ReviewDecision: pr.ReviewDecision,
		FeedbackCount: len(t.UnaddressedFeedback), LatestFeedback: t.LatestFeedback(),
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
