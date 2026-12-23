// Package review defines the data shared by review clients, triage, and output.
package review

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

// GitLab marks merge requests. The zero value preserves existing GitHub data.
const GitLab = "gitlab"

// Viewer identifies an inbox owner. GitLab resolves its numeric ID separately.
type Viewer struct {
	ID    int64  `json:"databaseId"`
	Login string `json:"login"`
}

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

type Thread struct {
	DiscussionID string    `json:"discussionId,omitempty"`
	IsResolved   bool      `json:"isResolved"`
	IsOutdated   bool      `json:"isOutdated"`
	DiffSide     string    `json:"diffSide,omitempty"`
	Path         string    `json:"path"`
	Line         *int      `json:"line"`
	Comments     []Comment `json:"comments"`
}

type Annotation struct {
	Path    string `json:"path,omitempty"`
	Line    int    `json:"line,omitempty"`
	Level   string `json:"level,omitempty"`
	Title   string `json:"title,omitempty"`
	Message string `json:"message"`
}

type Check struct {
	Name        string       `json:"name"`
	Conclusion  string       `json:"conclusion"`
	Status      string       `json:"status"`
	DetailsURL  string       `json:"detailsUrl"`
	JobID       int64        `json:"jobId,omitempty"`
	Title       string       `json:"title,omitempty"`
	Summary     string       `json:"summary,omitempty"`
	Description string       `json:"description,omitempty"`
	Annotations []Annotation `json:"annotations,omitempty"`
}

type Commit struct {
	SHA           string    `json:"-"`
	URL           string    `json:"-"`
	GitAuthor     string    `json:"-"` // The recorded author, independent of the committer used for triage.
	CommittedDate time.Time `json:"committedDate"`
	AuthorLogin   string    `json:"authorLogin,omitempty"`
}

type ChangedFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// UserStats reports a user's authored changes and their recent merge activity.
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

// AggregateRepoStats sums counts by repository, keeping the last observed star
// count. It sorts by descending count, descending stars, then ascending path.
func AggregateRepoStats(observations []RepoStatCount) []RepoStatCount {
	counts := make(map[string]RepoStatCount)
	for _, repo := range observations {
		repo.Count += counts[repo.Repo].Count
		counts[repo.Repo] = repo
	}
	repos := make([]RepoStatCount, 0, len(counts))
	for _, repo := range counts {
		repos = append(repos, repo)
	}
	slices.SortFunc(repos, func(a, b RepoStatCount) int {
		if byCount := cmp.Compare(b.Count, a.Count); byCount != 0 {
			return byCount
		}
		if byStars := cmp.Compare(b.Stars, a.Stars); byStars != 0 {
			return byStars
		}
		return cmp.Compare(a.Repo, b.Repo)
	})
	return repos
}

// Change describes a proposed code change and its review history.
type Change struct {
	// Detail metadata stays out of existing JSON and cached changes.
	MergedAt          *time.Time `json:"-"`
	ClosedAt          *time.Time `json:"-"`
	MergedBy          string     `json:"-"`
	ReviewHistory     []Review   `json:"-"`
	HistoryTruncated  bool       `json:"-"`
	ChecksTruncated   bool       `json:"-"`
	ChangedFilesTotal int        `json:"-"`

	Platform         string        `json:"-"`
	Repo             string        `json:"repo"`
	RepoStars        int           `json:"repoStars"`
	Number           int           `json:"number"`
	State            string        `json:"state"`
	Title            string        `json:"title"`
	Body             string        `json:"body,omitempty"`
	URL              string        `json:"url"`
	Author           string        `json:"author"`
	BaseRef          string        `json:"baseRef"`
	HeadRef          string        `json:"headRef"`
	HeadRepo         string        `json:"headRepo"`
	HeadSHA          string        `json:"headSha"`
	HeadCommitDate   time.Time     `json:"headCommitDate"`
	HeadCommitTitle  string        `json:"headCommitTitle,omitempty"`
	HeadCommitAuthor string        `json:"headCommitAuthor,omitempty"`
	RecentCommits    []Commit      `json:"recentCommits,omitempty"`
	IsDraft          bool          `json:"isDraft"`
	Mergeable        string        `json:"mergeable"`
	ReviewDecision   string        `json:"reviewDecision"`
	CIState          string        `json:"ciState"`
	PipelineURL      string        `json:"pipelineUrl,omitempty"`
	UpdatedAt        time.Time     `json:"updatedAt"`
	ChangedFiles     []string      `json:"changedFiles,omitempty"`
	FileStats        []ChangedFile `json:"fileStats,omitempty"`
	Checks           []Check       `json:"checks,omitempty"`
	Comments         []Comment     `json:"comments,omitempty"`
	Reviews          []Review      `json:"reviews,omitempty"`
	ReviewThreads    []Thread      `json:"reviewThreads,omitempty"`
}

// ChangedFilesIncomplete reports whether the source returned fewer files than its total.
func (c *Change) ChangedFilesIncomplete() bool {
	return c.ChangedFilesTotal > max(len(c.ChangedFiles), len(c.FileStats))
}

// TerminalState returns the final lifecycle state, or "" for an open or unknown change.
func (c *Change) TerminalState() string {
	switch state := strings.ToUpper(strings.TrimSpace(c.State)); state {
	case "MERGED", "CLOSED":
		return state
	default:
		return ""
	}
}

// NumberRef is the project-local identifier used in grouped inbox rows.
func (c *Change) NumberRef() string {
	prefix := "#"
	if c.Platform == GitLab {
		prefix = "!"
	}
	return prefix + strconv.Itoa(c.Number)
}

// Ref includes the full project path for use outside a project group.
func (c *Change) Ref() string {
	return c.Repo + c.NumberRef()
}

// Key is the canonical reference used in local acknowledgments and snapshots.
func (c *Change) Key() string {
	return strings.ToLower(strings.TrimSpace(c.Repo)) + c.NumberRef()
}

// SameWebOrigin matches review and blob URLs, including an explicit HTTPS port 443.
func SameWebOrigin(a, b *url.URL) bool {
	if a.Scheme != b.Scheme || a.Host == "" {
		return false
	}
	if a.Scheme == "https" {
		return strings.EqualFold(a.Hostname(), b.Hostname()) && HTTPSPort(a) == HTTPSPort(b)
	}
	return a.Scheme == "http" && strings.EqualFold(a.Host, b.Host)
}

// HTTPSPort returns the canonical port, including the implicit HTTPS default.
func HTTPSPort(u *url.URL) string {
	return strings.TrimLeft(cmp.Or(u.Port(), "443"), "0")
}
