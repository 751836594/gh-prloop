package github

import (
	"time"

	"github.com/junwen-lu/gh-prloop/internal/review"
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
	UserStats       = review.UserStats
	RepoStatCount   = review.RepoStatCount
)

// RateLimitBucket reports GitHub API quota capacity and reset timing.
type RateLimitBucket struct {
	Limit     int       `json:"limit"`
	Remaining int       `json:"remaining"`
	ResetAt   time.Time `json:"resetAt"`
}

// APIHealth captures authenticated identity and live GitHub API rate-limit status for `doctor`.
type APIHealth struct {
	Viewer   string           `json:"viewer"`
	ViewerID int64            `json:"-"`
	GraphQL  RateLimitBucket  `json:"graphql"`
	REST     *RateLimitBucket `json:"rest,omitempty"`
}
