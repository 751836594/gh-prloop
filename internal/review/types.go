// Package review defines the data shared by review clients, triage, and output.
package review

import (
	"cmp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// GitLab marks merge requests. The zero value preserves existing GitHub data.
const GitLab = "gitlab"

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
	CommittedDate time.Time `json:"committedDate"`
	AuthorLogin   string    `json:"authorLogin,omitempty"`
}

type ChangedFile struct {
	Path      string `json:"path"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
}

// Change describes a proposed code change and its review history.
type Change struct {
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
