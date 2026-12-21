package github

import "time"

type Author struct {
	Login    string `json:"login"`
	TypeName string `json:"__typename"`
}

type Comment struct {
	DatabaseID int64     `json:"databaseId,omitempty"`
	URL        string    `json:"url,omitempty"`
	Author     *Author   `json:"author"`
	CreatedAt  time.Time `json:"createdAt"`
	Body       string    `json:"body"`
	DiffHunk   string    `json:"diffHunk,omitempty"`
}

type Review struct {
	DatabaseID  int64     `json:"databaseId,omitempty"`
	URL         string    `json:"url,omitempty"`
	Author      *Author   `json:"author"`
	State       string    `json:"state"`
	SubmittedAt time.Time `json:"submittedAt"`
	Body        string    `json:"body"`
}

type ReviewThread struct {
	IsResolved bool      `json:"isResolved"`
	IsOutdated bool      `json:"isOutdated"`
	Path       string    `json:"path"`
	Line       *int      `json:"line"`
	Comments   []Comment `json:"comments"`
}

type CheckAnnotation struct {
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	Level   string `json:"level,omitempty"`
	Title   string `json:"title,omitempty"`
	Message string `json:"message"`
}

type CheckContext struct {
	Name        string            `json:"name"`
	Conclusion  string            `json:"conclusion"`
	Status      string            `json:"status"`
	DetailsURL  string            `json:"detailsUrl"`
	JobID       int64             `json:"jobId,omitempty"`
	Title       string            `json:"title,omitempty"`
	Summary     string            `json:"summary,omitempty"`
	Description string            `json:"description,omitempty"`
	Annotations []CheckAnnotation `json:"annotations,omitempty"`
}

type CommitInfo struct {
	CommittedDate time.Time `json:"committedDate"`
	AuthorLogin   string    `json:"authorLogin,omitempty"`
}

type ChangedFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

type PullRequest struct {
	Repo             string         `json:"repo"`
	RepoStars        int            `json:"repoStars"`
	Number           int            `json:"number"`
	State            string         `json:"state"`
	Title            string         `json:"title"`
	Body             string         `json:"body,omitempty"`
	URL              string         `json:"url"`
	Author           string         `json:"author"`
	BaseRef          string         `json:"baseRef"`
	HeadRef          string         `json:"headRef"`
	HeadRepo         string         `json:"headRepo"`
	HeadSHA          string         `json:"headSha"`
	HeadCommitDate   time.Time      `json:"headCommitDate"`
	HeadCommitTitle  string         `json:"headCommitTitle,omitempty"`
	HeadCommitAuthor string         `json:"headCommitAuthor,omitempty"`
	RecentCommits    []CommitInfo   `json:"recentCommits,omitempty"`
	IsDraft          bool           `json:"isDraft"`
	Mergeable        string         `json:"mergeable"`
	ReviewDecision   string         `json:"reviewDecision"`
	CIState          string         `json:"ciState"`
	UpdatedAt        time.Time      `json:"updatedAt"`
	ChangedFiles     []string       `json:"changedFiles,omitempty"`
	FileStats        []ChangedFile  `json:"fileStats,omitempty"`
	Checks           []CheckContext `json:"checks,omitempty"`
	Comments         []Comment      `json:"comments,omitempty"`
	Reviews          []Review       `json:"reviews,omitempty"`
	ReviewThreads    []ReviewThread `json:"reviewThreads,omitempty"`
}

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
