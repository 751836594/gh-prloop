package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

var actionsJobRe = regexp.MustCompile(`/actions/runs/\d+/job/(\d+)`)

func extractJobID(rawURL string) int64 {
	m := actionsJobRe.FindStringSubmatch(rawURL)
	if len(m) != 2 {
		return 0
	}
	id, err := strconv.ParseInt(m[1], 10, 64)
	if err != nil {
		return 0
	}
	return id
}

const prListFields = `
        number
        state
        title
        url
        isDraft
        mergeable
        reviewDecision
        updatedAt
        baseRefName
        headRefName
        author { login }
        headRepository { nameWithOwner }
        repository { nameWithOwner stargazerCount }
        commits(last: 1) {
          nodes {
            commit {
              oid
              committedDate
              messageHeadline
              author { user { login } }
              committer { user { login } }
              statusCheckRollup {
                state
                contexts(last: 30) {
                  nodes {
                    __typename
                    ... on CheckRun { name conclusion status detailsUrl }
                    ... on StatusContext { context state targetUrl }
                  }
                }
              }
            }
          }
        }
        recentCommits: commits(last: 5) {
          nodes {
            commit {
              committedDate
              author { user { login } }
              committer { user { login } }
            }
          }
        }
        comments(last: 10) {
          nodes {
            author { login __typename }
            createdAt
            body
          }
        }
        reviews(last: 10) {
          nodes {
            author { login __typename }
            state
            submittedAt
            body
          }
        }
        reviewThreads(last: 20) {
          nodes {
            isResolved
            isOutdated
            path
            line
            comments(last: 8) {
              nodes {
                author { login __typename }
                createdAt
                body
              }
            }
          }
        }
`

const openPRsQuery = `
query($cursor: String, $pageSize: Int!) {
  viewer {
    databaseId
    login
    pullRequests(states: [OPEN], first: $pageSize, after: $cursor, orderBy: {field: UPDATED_AT, direction: DESC}) {
      pageInfo { hasNextPage endCursor }
      nodes {` + prListFields + `      }
    }
  }
}
`

const repoOpenPRsQuery = `
query($q: String!, $cursor: String, $pageSize: Int!) {
  viewer { databaseId login }
  search(query: $q, type: ISSUE, first: $pageSize, after: $cursor) {
    pageInfo { hasNextPage endCursor }
    nodes {
      ... on PullRequest {` + prListFields + `      }
    }
  }
}
`

// Match the detail query's review window without fetching bodies or discussion.
const statusQuery = `
query PullRequestStatus($owner: String!, $repo: String!, $num: Int!) {
  viewer { login }
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $num) {
      number state title url isDraft updatedAt mergeable reviewDecision
      mergedAt closedAt mergedBy { login }
      author { login }
      repository { nameWithOwner }
      reviews(last: 30) {
        pageInfo { hasPreviousPage }
        nodes { author { login __typename } state submittedAt }
      }
      commits(last: 1) {
        nodes {
          commit {
            oid
            statusCheckRollup {
              state
              contexts(last: 50) {
                pageInfo { hasPreviousPage }
                nodes {
                  __typename
                  ... on CheckRun { name conclusion status }
                  ... on StatusContext { context state }
                }
              }
            }
          }
        }
      }
    }
  }
}
`

const singlePRQuery = `
query($owner: String!, $repo: String!, $num: Int!) {
  viewer { login }
  repository(owner: $owner, name: $repo) {
    pullRequest(number: $num) {
      number
      state
      mergedAt closedAt mergedBy { login }
      title
      body
      url
      isDraft
      mergeable
      reviewDecision
      updatedAt
      baseRefName
      headRefName
      author { login }
      headRepository { nameWithOwner }
      repository { nameWithOwner stargazerCount }
      files(first: 100) {
        totalCount
        nodes { path additions deletions }
      }
      commits(last: 1) {
        nodes {
          commit {
            oid
            committedDate
            messageHeadline
            author { user { login } }
            committer { user { login } }
            statusCheckRollup {
              state
              contexts(last: 50) {
                pageInfo { hasPreviousPage }
                nodes {
                  __typename
                  ... on CheckRun {
                    name
                    conclusion
                    status
                    detailsUrl
                    title
                    summary
                    annotations(first: 10) {
                      nodes {
                        path
                        annotationLevel
                        title
                        message
                        location {
                          start { line }
                        }
                      }
                    }
                  }
                  ... on StatusContext { context state targetUrl description }
                }
              }
            }
          }
        }
      }
      recentCommits: commits(last: 5) {
        pageInfo { hasPreviousPage }
        nodes {
          commit {
            oid url
            committedDate
            author { user { login } }
            committer { user { login } }
          }
        }
      }
      comments(last: 30) {
        pageInfo { hasPreviousPage }
        nodes {
          databaseId
          url
          author { login __typename }
          createdAt
          body
        }
      }
      reviews(last: 30) {
        pageInfo { hasPreviousPage }
        nodes {
          databaseId
          url
          author { login __typename }
          state
          submittedAt
          body
        }
      }
      reviewThreads(last: 50) {
        pageInfo { hasPreviousPage }
        nodes {
          id
          isResolved
          isOutdated
          path
          line
          comments(last: 10) {
            pageInfo { hasPreviousPage }
            nodes {
              databaseId
              url
              author { login __typename }
              createdAt
              body
              diffHunk
            }
          }
        }
      }
    }
  }
}
`

const findPRByBranchQuery = `
query($owner: String!, $repo: String!, $branch: String!) {
  repository(owner: $owner, name: $repo) {
    pullRequests(headRefName: $branch, states: [OPEN], first: 5, orderBy: {field: UPDATED_AT, direction: DESC}) {
      nodes {
        number
        headRepository { nameWithOwner }
      }
    }
  }
}
`

const userStatsQuery = `
query {
  viewer {
    login
    name
    total: pullRequests { totalCount }
    open: pullRequests(states: [OPEN]) { totalCount }
    merged: pullRequests(states: [MERGED]) { totalCount }
    closed: pullRequests(states: [CLOSED]) { totalCount }
    recentMerged: pullRequests(states: [MERGED], first: 100, orderBy: {field: UPDATED_AT, direction: DESC}) {
      nodes {
        repository { nameWithOwner stargazerCount }
      }
    }
  }
}
`

type gqlCheckAnnotation struct {
	Path            string `json:"path"`
	AnnotationLevel string `json:"annotationLevel"`
	Title           string `json:"title"`
	Message         string `json:"message"`
	Location        *struct {
		Start *struct {
			Line int `json:"line"`
		} `json:"start"`
	} `json:"location"`
}

type gqlCheckNode struct {
	TypeName    string `json:"__typename"`
	Name        string `json:"name"`
	Conclusion  string `json:"conclusion"`
	Status      string `json:"status"`
	DetailsURL  string `json:"detailsUrl"`
	Title       string `json:"title"`
	Summary     string `json:"summary"`
	Annotations *struct {
		Nodes []gqlCheckAnnotation `json:"nodes"`
	} `json:"annotations"`
	Context     string `json:"context"`
	State       string `json:"state"`
	TargetURL   string `json:"targetUrl"`
	Description string `json:"description"`
}

type gqlCommitActor struct {
	User *struct {
		Login string `json:"login"`
	} `json:"user"`
}

type historyPage struct {
	HasPreviousPage bool
}

type gqlCommit struct {
	URL               string          `json:"url"`
	OID               string          `json:"oid"`
	CommittedDate     time.Time       `json:"committedDate"`
	MessageHeadline   string          `json:"messageHeadline"`
	Author            *gqlCommitActor `json:"author"`
	Committer         *gqlCommitActor `json:"committer"`
	StatusCheckRollup *struct {
		State    string `json:"state"`
		Contexts struct {
			PageInfo historyPage
			Nodes    []gqlCheckNode `json:"nodes"`
		} `json:"contexts"`
	} `json:"statusCheckRollup"`
}

type gqlPRNode struct {
	MergedAt       *time.Time
	ClosedAt       *time.Time
	MergedBy       struct{ Login string }
	Number         int       `json:"number"`
	State          string    `json:"state"`
	Title          string    `json:"title"`
	Body           string    `json:"body"`
	URL            string    `json:"url"`
	IsDraft        bool      `json:"isDraft"`
	Mergeable      string    `json:"mergeable"`
	ReviewDecision string    `json:"reviewDecision"`
	UpdatedAt      time.Time `json:"updatedAt"`
	BaseRefName    string    `json:"baseRefName"`
	HeadRefName    string    `json:"headRefName"`
	Author         *struct {
		Login string `json:"login"`
	} `json:"author"`
	HeadRepository *struct {
		NameWithOwner string `json:"nameWithOwner"`
	} `json:"headRepository"`
	Repository struct {
		NameWithOwner  string `json:"nameWithOwner"`
		StargazerCount int    `json:"stargazerCount"`
	} `json:"repository"`
	Files *struct {
		TotalCount int `json:"totalCount"`
		Nodes      []struct {
			Path      string `json:"path"`
			Additions int    `json:"additions"`
			Deletions int    `json:"deletions"`
		} `json:"nodes"`
	} `json:"files"`
	Commits struct {
		Nodes []struct {
			Commit gqlCommit `json:"commit"`
		} `json:"nodes"`
	} `json:"commits"`
	RecentCommits struct {
		PageInfo historyPage
		Nodes    []struct {
			Commit gqlCommit `json:"commit"`
		} `json:"nodes"`
	} `json:"recentCommits"`
	Comments struct {
		PageInfo historyPage
		Nodes    []Comment `json:"nodes"`
	} `json:"comments"`
	Reviews struct {
		PageInfo historyPage
		Nodes    []Review `json:"nodes"`
	} `json:"reviews"`
	ReviewThreads struct {
		PageInfo historyPage
		Nodes    []struct {
			ID         string `json:"id"`
			IsResolved bool   `json:"isResolved"`
			IsOutdated bool   `json:"isOutdated"`
			Path       string `json:"path"`
			Line       *int   `json:"line"`
			Comments   struct {
				PageInfo historyPage
				Nodes    []Comment `json:"nodes"`
			} `json:"comments"`
		} `json:"nodes"`
	} `json:"reviewThreads"`
}

func convertPRNode(n gqlPRNode, defaultAuthor string) PullRequest {
	pr := PullRequest{
		MergedAt: n.MergedAt, ClosedAt: n.ClosedAt, MergedBy: n.MergedBy.Login,
		HistoryTruncated: n.Comments.PageInfo.HasPreviousPage || n.Reviews.PageInfo.HasPreviousPage ||
			n.ReviewThreads.PageInfo.HasPreviousPage || n.RecentCommits.PageInfo.HasPreviousPage,
		Repo:           n.Repository.NameWithOwner,
		RepoStars:      n.Repository.StargazerCount,
		Number:         n.Number,
		State:          n.State,
		Title:          n.Title,
		Body:           n.Body,
		URL:            n.URL,
		Author:         defaultAuthor,
		BaseRef:        n.BaseRefName,
		HeadRef:        n.HeadRefName,
		IsDraft:        n.IsDraft,
		Mergeable:      n.Mergeable,
		ReviewDecision: n.ReviewDecision,
		CIState:        "NO_CI",
		UpdatedAt:      n.UpdatedAt,
		Comments:       n.Comments.Nodes,
		Reviews:        n.Reviews.Nodes,
	}
	if n.Author != nil && n.Author.Login != "" {
		pr.Author = n.Author.Login
	}
	if n.HeadRepository != nil {
		pr.HeadRepo = n.HeadRepository.NameWithOwner
	}
	if n.Files != nil {
		pr.ChangedFilesTotal = n.Files.TotalCount
		for _, f := range n.Files.Nodes {
			pr.ChangedFiles = append(pr.ChangedFiles, f.Path)
			pr.FileStats = append(pr.FileStats, ChangedFile{
				Path:      f.Path,
				Additions: f.Additions,
				Deletions: f.Deletions,
			})
		}
	}
	if len(n.Commits.Nodes) > 0 {
		applyHeadCommit(&pr, n.Commits.Nodes[0].Commit)
	}
	for _, rc := range n.RecentCommits.Nodes {
		pr.RecentCommits = append(pr.RecentCommits, CommitInfo{
			SHA: rc.Commit.OID, URL: rc.Commit.URL,
			GitAuthor:     extractCommitLogin(rc.Commit.Author, nil),
			CommittedDate: rc.Commit.CommittedDate,
			AuthorLogin:   extractCommitLogin(rc.Commit.Author, rc.Commit.Committer),
		})
	}
	for _, th := range n.ReviewThreads.Nodes {
		pr.HistoryTruncated = pr.HistoryTruncated || th.Comments.PageInfo.HasPreviousPage
		pr.ReviewThreads = append(pr.ReviewThreads, ReviewThread{
			DiscussionID: th.ID,
			IsResolved:   th.IsResolved,
			IsOutdated:   th.IsOutdated,
			Path:         th.Path,
			Line:         th.Line,
			Comments:     th.Comments.Nodes,
		})
	}
	return pr
}

func applyHeadCommit(pr *PullRequest, c gqlCommit) {
	pr.HeadSHA = c.OID
	pr.HeadCommitDate = c.CommittedDate
	pr.HeadCommitTitle = c.MessageHeadline
	pr.HeadCommitAuthor = extractCommitLogin(c.Author, c.Committer)
	if c.StatusCheckRollup == nil {
		return
	}
	if c.StatusCheckRollup.State != "" {
		pr.CIState = c.StatusCheckRollup.State
	}
	pr.ChecksTruncated = c.StatusCheckRollup.Contexts.PageInfo.HasPreviousPage
	for _, node := range c.StatusCheckRollup.Contexts.Nodes {
		pr.Checks = append(pr.Checks, convertCheckNode(node))
	}
}

func extractCommitLogin(author, committer *gqlCommitActor) string {
	if committer != nil && committer.User != nil && committer.User.Login != "" && !strings.EqualFold(committer.User.Login, "web-flow") {
		return committer.User.Login
	}
	if author != nil && author.User != nil {
		return author.User.Login
	}
	return ""
}

func convertCheckNode(ctx gqlCheckNode) CheckContext {
	if ctx.TypeName == "StatusContext" {
		return CheckContext{
			Name:        ctx.Context,
			Conclusion:  ctx.State,
			Status:      ctx.State,
			DetailsURL:  ctx.TargetURL,
			JobID:       extractJobID(ctx.TargetURL),
			Description: strings.TrimSpace(ctx.Description),
		}
	}
	out := CheckContext{
		Name:       ctx.Name,
		Conclusion: ctx.Conclusion,
		Status:     ctx.Status,
		DetailsURL: ctx.DetailsURL,
		JobID:      extractJobID(ctx.DetailsURL),
		Title:      strings.TrimSpace(ctx.Title),
		Summary:    strings.TrimSpace(ctx.Summary),
	}
	if ctx.Annotations == nil {
		return out
	}
	for _, a := range ctx.Annotations.Nodes {
		msg := strings.TrimSpace(a.Message)
		title := strings.TrimSpace(a.Title)
		if msg == "" && title == "" {
			continue
		}
		line := 0
		if a.Location != nil && a.Location.Start != nil {
			line = a.Location.Start.Line
		}
		out.Annotations = append(out.Annotations, CheckAnnotation{
			Path:    strings.TrimSpace(a.Path),
			Line:    line,
			Level:   strings.TrimSpace(a.AnnotationLevel),
			Title:   title,
			Message: msg,
		})
	}
	return out
}

const defaultOpenPRsPageSize = 75

// ListOpenPRs fetches open PRs authored by the authenticated viewer, up to limit (0 = all).
// When repoFilter is non-empty ("owner/repo" or comma-separated "owner/a,owner/b"), a server-side
// search query is used instead of paging through all open PRs. Optional onProgress is invoked
// after each fetched page.
func (c *Client) ListOpenPRs(
	ctx context.Context,
	repoFilter string,
	limit int,
	onProgress func(loaded int),
) (review.Viewer, []review.Change, error) {
	repos, err := ParseRepoFilters(repoFilter)
	if err != nil {
		return review.Viewer{}, nil, err
	}
	pageSize := defaultOpenPRsPageSize
	if limit > 0 && limit < pageSize {
		pageSize = limit
	}
	if len(repos) > 0 {
		return c.listRepoOpenPRs(ctx, repos, limit, pageSize, onProgress)
	}
	return c.listAllOpenPRs(ctx, limit, pageSize, onProgress)
}

// ListReviewRequestedPRs fetches open PRs where the authenticated viewer's review is requested,
// optionally filtered by comma-separated owner/repo values and capped at limit (0 = all).
func (c *Client) ListReviewRequestedPRs(
	ctx context.Context,
	repoFilter string,
	limit int,
	onProgress func(loaded int),
) (review.Viewer, []review.Change, error) {
	repos, err := ParseRepoFilters(repoFilter)
	if err != nil {
		return review.Viewer{}, nil, err
	}
	pageSize := defaultOpenPRsPageSize
	if limit > 0 && limit < pageSize {
		pageSize = limit
	}
	searchQuery := "is:pr is:open review-requested:@me sort:updated-desc"
	if len(repos) > 0 {
		searchQuery += " repo:" + strings.Join(repos, " repo:")
	}
	return c.listSearchOpenPRs(ctx, searchQuery, false, limit, pageSize, onProgress)
}

// ParseRepoFilters validates and deduplicates comma-separated owner/repo names.
func ParseRepoFilters(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return nil, nil
	}
	parts := strings.Split(raw, ",")
	seen := make(map[string]struct{}, len(parts))
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		s := strings.TrimSpace(part)
		owner, repo, ok := strings.Cut(s, "/")
		if !ok || owner == "" || repo == "" || strings.Contains(repo, "/") || strings.ContainsAny(s, " \t\r\n\"'") {
			return nil, fmt.Errorf("invalid repo filter %q (expected owner/repo[,owner/repo...])", raw)
		}
		cleaned := owner + "/" + repo
		key := strings.ToLower(cleaned)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		out = append(out, cleaned)
	}
	return out, nil
}

func (c *Client) listAllOpenPRs(
	ctx context.Context,
	limit, pageSize int,
	onProgress func(loaded int),
) (review.Viewer, []review.Change, error) {
	var (
		viewer review.Viewer
		prs    []review.Change
		cursor *string
	)
	for {
		vars := map[string]any{"pageSize": pageSize}
		if cursor != nil {
			vars["cursor"] = *cursor
		}
		var resp struct {
			Viewer struct {
				review.Viewer
				PullRequests struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []gqlPRNode `json:"nodes"`
				} `json:"pullRequests"`
			} `json:"viewer"`
		}
		if err := c.DoGraphQL(ctx, openPRsQuery, vars, &resp); err != nil {
			return review.Viewer{}, nil, err
		}
		if err := checkPRPageViewer(viewer, resp.Viewer.Viewer); err != nil {
			return review.Viewer{}, nil, err
		}
		viewer = resp.Viewer.Viewer
		for _, node := range resp.Viewer.PullRequests.Nodes {
			prs = append(prs, convertPRNode(node, viewer.Login))
			if limit > 0 && len(prs) >= limit {
				notifyProgress(onProgress, len(prs))
				return viewer, prs, nil
			}
		}
		notifyProgress(onProgress, len(prs))
		if !resp.Viewer.PullRequests.PageInfo.HasNextPage {
			break
		}
		end := resp.Viewer.PullRequests.PageInfo.EndCursor
		cursor = &end
	}
	return viewer, prs, nil
}

func (c *Client) listRepoOpenPRs(
	ctx context.Context,
	repos []string,
	limit, pageSize int,
	onProgress func(loaded int),
) (review.Viewer, []review.Change, error) {
	searchQuery := "is:pr is:open author:@me sort:updated-desc repo:" + strings.Join(repos, " repo:")
	return c.listSearchOpenPRs(ctx, searchQuery, true, limit, pageSize, onProgress)
}

func (c *Client) listSearchOpenPRs(
	ctx context.Context,
	searchQuery string,
	defaultViewerAsAuthor bool,
	limit, pageSize int,
	onProgress func(loaded int),
) (review.Viewer, []review.Change, error) {
	var (
		viewer review.Viewer
		prs    []review.Change
		cursor *string
	)
	for {
		vars := map[string]any{"q": searchQuery, "pageSize": pageSize}
		if cursor != nil {
			vars["cursor"] = *cursor
		}
		var resp struct {
			Viewer review.Viewer `json:"viewer"`
			Search struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []gqlPRNode `json:"nodes"`
			} `json:"search"`
		}
		if err := c.DoGraphQL(ctx, repoOpenPRsQuery, vars, &resp); err != nil {
			return review.Viewer{}, nil, err
		}
		if err := checkPRPageViewer(viewer, resp.Viewer); err != nil {
			return review.Viewer{}, nil, err
		}
		viewer = resp.Viewer
		fallbackAuthor := ""
		if defaultViewerAsAuthor {
			fallbackAuthor = viewer.Login
		}
		for _, node := range resp.Search.Nodes {
			if node.Number == 0 {
				continue
			}
			prs = append(prs, convertPRNode(node, fallbackAuthor))
			if limit > 0 && len(prs) >= limit {
				notifyProgress(onProgress, len(prs))
				return viewer, prs, nil
			}
		}
		notifyProgress(onProgress, len(prs))
		if !resp.Search.PageInfo.HasNextPage {
			break
		}
		end := resp.Search.PageInfo.EndCursor
		cursor = &end
	}
	return viewer, prs, nil
}

func checkPRPageViewer(previous, page review.Viewer) error {
	if err := validateViewer(page); err != nil {
		return err
	}
	if previous.ID != 0 && previous != page {
		return errors.New("GitHub viewer changed during pull request pagination")
	}
	return nil
}

func notifyProgress(fn func(loaded int), loaded int) {
	if fn != nil {
		fn(loaded)
	}
}

// GetPullRequest fetches rich details for a single PR including changed files and threads.
func (c *Client) GetPullRequest(ctx context.Context, ref PRRef) (string, review.Change, error) {
	viewer, pr, err := c.getPullRequest(ctx, ref, singlePRQuery)
	if err == nil && pr.Author == "" {
		pr.Author = viewer
	}
	// Keep thread IDs out of legacy GitHub JSON.
	for i := range pr.ReviewThreads {
		pr.ReviewThreads[i].DiscussionID = ""
	}
	return viewer, pr, err
}

// GetPullRequestStatus leaves unknown authors unattributed, even when the viewer commented.
func (c *Client) GetPullRequestStatus(ctx context.Context, ref PRRef, timeline bool) (string, review.Change, error) {
	query := statusQuery
	if timeline {
		query = singlePRQuery
	}
	return c.getPullRequest(ctx, ref, query)
}

func (c *Client) getPullRequest(ctx context.Context, ref PRRef, query string) (string, review.Change, error) {
	vars := map[string]any{
		"owner": ref.Owner,
		"repo":  ref.Repo,
		"num":   ref.Number,
	}
	var resp struct {
		Viewer struct {
			Login string `json:"login"`
		} `json:"viewer"`
		Repository *struct {
			PullRequest *gqlPRNode `json:"pullRequest"`
		} `json:"repository"`
	}
	if err := c.DoGraphQL(ctx, query, vars, &resp); err != nil {
		return "", PullRequest{}, err
	}
	if resp.Repository == nil || resp.Repository.PullRequest == nil {
		return "", PullRequest{}, fmt.Errorf("pull request %s not found", ref)
	}
	return resp.Viewer.Login, convertPRNode(*resp.Repository.PullRequest, ""), nil
}

// FindOpenPRByBranch looks up an open pull request for the given repository and head branch.
func (c *Client) FindOpenPRByBranch(ctx context.Context, owner, repo, branch, headRepo string) (PRRef, error) {
	vars := map[string]any{
		"owner":  owner,
		"repo":   repo,
		"branch": branch,
	}
	var resp struct {
		Repository *struct {
			PullRequests struct {
				Nodes []struct {
					Number         int `json:"number"`
					HeadRepository *struct {
						NameWithOwner string `json:"nameWithOwner"`
					} `json:"headRepository"`
				} `json:"nodes"`
			} `json:"pullRequests"`
		} `json:"repository"`
	}
	if err := c.DoGraphQL(ctx, findPRByBranchQuery, vars, &resp); err != nil {
		return PRRef{}, err
	}
	if resp.Repository == nil || len(resp.Repository.PullRequests.Nodes) == 0 {
		return PRRef{}, ErrNoPRForBranch
	}
	nodes := resp.Repository.PullRequests.Nodes
	if headRepo != "" {
		for _, n := range nodes {
			if n.HeadRepository != nil && strings.EqualFold(n.HeadRepository.NameWithOwner, headRepo) {
				return PRRef{Owner: owner, Repo: repo, Number: n.Number}, nil
			}
		}
	}
	return PRRef{Owner: owner, Repo: repo, Number: nodes[0].Number}, nil
}

// GetUserStats fetches overall PR counts and recent merged repository breakdown.
func (c *Client) GetUserStats(ctx context.Context) (UserStats, error) {
	var resp struct {
		Viewer struct {
			Login        string                   `json:"login"`
			Name         string                   `json:"name"`
			Total        struct{ TotalCount int } `json:"total"`
			Open         struct{ TotalCount int } `json:"open"`
			Merged       struct{ TotalCount int } `json:"merged"`
			Closed       struct{ TotalCount int } `json:"closed"`
			RecentMerged struct {
				Nodes []struct {
					Repository struct {
						NameWithOwner  string `json:"nameWithOwner"`
						StargazerCount int    `json:"stargazerCount"`
					} `json:"repository"`
				} `json:"nodes"`
			} `json:"recentMerged"`
		} `json:"viewer"`
	}
	if err := c.DoGraphQL(ctx, userStatsQuery, nil, &resp); err != nil {
		return UserStats{}, err
	}
	viewer := resp.Viewer
	repos := make([]RepoStatCount, len(viewer.RecentMerged.Nodes))
	for i, n := range viewer.RecentMerged.Nodes {
		repos[i] = RepoStatCount{Repo: n.Repository.NameWithOwner, Count: 1, Stars: n.Repository.StargazerCount}
	}
	return UserStats{
		Login:       viewer.Login,
		Name:        viewer.Name,
		TotalPRs:    viewer.Total.TotalCount,
		OpenPRs:     viewer.Open.TotalCount,
		MergedPRs:   viewer.Merged.TotalCount,
		ClosedPRs:   viewer.Closed.TotalCount,
		RecentRepos: review.AggregateRepoStats(repos),
	}, nil
}

const currentUserQuery = `query { viewer { databaseId login } }`

// CurrentUser returns the authenticated GitHub user's numeric ID and login.
func (c *Client) CurrentUser(ctx context.Context) (id int64, login string, err error) {
	var resp struct {
		Viewer review.Viewer `json:"viewer"`
	}
	if err := c.DoGraphQL(ctx, currentUserQuery, nil, &resp); err != nil {
		return 0, "", err
	}
	if err := validateViewer(resp.Viewer); err != nil {
		return 0, "", err
	}
	return resp.Viewer.ID, resp.Viewer.Login, nil
}

func validateViewer(viewer review.Viewer) error {
	if viewer.ID <= 0 || viewer.Login == "" || strings.ContainsFunc(viewer.Login, unicode.IsSpace) {
		return errors.New("cannot identify the current GitHub user")
	}
	return nil
}

const doctorHealthQuery = `
query {
  viewer { databaseId login }
  rateLimit {
    limit
    remaining
    resetAt
  }
}
`

// CheckHealth verifies GitHub GraphQL connectivity and retrieves GraphQL and REST rate limits.
func (c *Client) CheckHealth(ctx context.Context) (APIHealth, error) {
	var gqlResp struct {
		Viewer    review.Viewer `json:"viewer"`
		RateLimit struct {
			Limit     int       `json:"limit"`
			Remaining int       `json:"remaining"`
			ResetAt   time.Time `json:"resetAt"`
		} `json:"rateLimit"`
	}
	if err := c.DoGraphQL(ctx, doctorHealthQuery, nil, &gqlResp); err != nil {
		return APIHealth{}, err
	}
	if err := validateViewer(gqlResp.Viewer); err != nil {
		return APIHealth{}, err
	}
	health := APIHealth{
		Viewer:   gqlResp.Viewer.Login,
		ViewerID: gqlResp.Viewer.ID,
		GraphQL: RateLimitBucket{
			Limit:     gqlResp.RateLimit.Limit,
			Remaining: gqlResp.RateLimit.Remaining,
			ResetAt:   gqlResp.RateLimit.ResetAt.UTC(),
		},
	}
	if restBucket := c.fetchRESTCoreRateLimit(ctx); restBucket != nil {
		health.REST = restBucket
	}
	return health, nil
}

const maxRateLimitBodyBytes = 64 << 10 // 64 KiB

func (c *Client) fetchRESTCoreRateLimit(ctx context.Context) *RateLimitBucket {
	body, err := c.doAuthenticatedGET(ctx, c.restBase+"/rate_limit", "application/vnd.github+json", maxRateLimitBodyBytes, "rate limit")
	if err != nil {
		return nil
	}
	var parsed struct {
		Resources struct {
			Core struct {
				Limit     int   `json:"limit"`
				Remaining int   `json:"remaining"`
				Reset     int64 `json:"reset"`
			} `json:"core"`
		} `json:"resources"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil || parsed.Resources.Core.Limit <= 0 {
		return nil
	}
	return &RateLimitBucket{
		Limit:     parsed.Resources.Core.Limit,
		Remaining: parsed.Resources.Core.Remaining,
		ResetAt:   time.Unix(parsed.Resources.Core.Reset, 0).UTC(),
	}
}
