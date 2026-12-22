package github

import (
	"time"

	"github.com/751836594/gh-prloop/internal/review"
)

// Keep the GitHub client and its callers source-compatible with the shared model.
type (
	Author          = review.Author
	Comment         = review.Comment
	Review          = review.Review
	ReviewThread    = review.Thread
	CheckAnnotation = review.Annotation
	CheckContext    = review.Check
	CommitInfo      = review.Commit
	ChangedFile     = review.ChangedFile
	PullRequest     = review.Change
)

type UserStats struct {
	Login       string          `json:"login"`
	Name        string          `json:"name"`
	TotalPRs    int             `json:"totalPRs"`
	OpenPRs     int             `json:"openPRs"`
	MergedPRs   int             `json:"mergedPRs"`
	ClosedPRs   int             `json:"closedPRs"`
	RecentRepos []RepoStatCount `json:"recentRepos,omitempty"`
}

type RepoStatCount struct {
	Repo  string `json:"repo"`
	Count int    `json:"count"`
	Stars int    `json:"stars"`
}

// RateLimitBucket reports GitHub API quota capacity and reset timing.
type RateLimitBucket struct {
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	ResetAt   time.Time `json:"resetAt"`
}

// APIHealth captures authenticated identity and live GitHub API rate-limit status for `doctor`.
type APIHealth struct {
	Viewer  string           `json:"viewer"`
	GraphQL RateLimitBucket  `json:"graphql"`
	REST    *RateLimitBucket `json:"rest,omitempty"`
}
