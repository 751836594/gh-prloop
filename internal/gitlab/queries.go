package gitlab

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/junwen-lu/gh-prloop/internal/review"
)

const (
	mrPageSize     = 20
	pageFields     = "pageInfo { hasNextPage endCursor }"
	approverFields = "{ nodes { username bot } " + pageFields + " }"
	reviewerFields = `{
  nodes { username bot mergeRequestInteraction { reviewState } }
  ` + pageFields + `
}`
	noteFields = `{
  nodes {
    id body url createdAt system author { username bot }
    discussion { id resolved resolvable }
    position { newPath newLine oldPath oldLine diffRefs { headSha } }
  }
  ` + pageFields + `
}`
	// Recent activity dates current reviews and supplies decisions for the status timeline.
	activityFields = `{
  nodes { createdAt author { username bot } systemNoteMetadata { action } }
  pageInfo { hasPreviousPage startCursor }
}`
	mrStatusFields = `
  id iid title webUrl state draft updatedAt author { username }
  diffHeadSha conflicts detailedMergeStatus
  approved approvedBy(first: 20) ` + approverFields + `
  reviewers(first: 20) ` + reviewerFields
	discussionFields = `
  notes(filter: ONLY_COMMENTS, first: 50) ` + noteFields + `
  activity: notes(filter: ONLY_ACTIVITY, last: 50) ` + activityFields
	mrFields = mrStatusFields + `
  sourceProject { fullPath } sourceBranch targetBranch
  commits(first: 1) { nodes { sha title committedDate author { username } } }
  ` + discussionFields

	statusDates  = "mergedAt closedAt mergeUser { username }"
	statusFields = mrStatusFields + `
  targetProject { fullPath }
  headPipeline {
    sha status
    jobs(statuses: [FAILED], retried: false, first: 20) {
      nodes { name allow_failure: allowFailure }
      pageInfo { hasNextPage }
    }
  }
  ` + statusDates
	timelineFields = statusFields + discussionFields + `
  commits(first: 5) {
    nodes { sha webUrl committedDate author { username } }
    pageInfo { hasNextPage }
  }
`

	detailQuery = `query MergeRequest($project: ID!, $iid: String!) {
  currentUser { username }
  project(fullPath: $project) {
    mergeRequest(iid: $iid) {
      targetProject { fullPath } description diffStats { path additions deletions }
      headPipeline { sha status path }
      ` + mrFields + `
    }
  }
}`
)

func inboxQuery(field string) string {
	return `query Inbox($first: Int!, $after: String, $project: String, $stars: Boolean!) {
  currentUser {
    username
    requests: ` + field + `(state: opened, sort: UPDATED_DESC, projectPath: $project, first: $first, after: $after) {
      ` + pageFields + `
      nodes {
        targetProject { fullPath starCount @include(if: $stars) }
        headPipeline { sha status }
        ` + mrFields + `
      }
    }
  }
}`
}

type connection[T any] struct {
	Nodes    []T
	PageInfo pageInfo
}

type pageInfo struct {
	HasNextPage bool
	EndCursor   string
}

func (p pageInfo) advance(vars map[string]any) error {
	if p.EndCursor == "" || p.EndCursor == vars["after"] {
		return errors.New("GitLab pagination did not advance")
	}
	vars["after"] = p.EndCursor
	return nil
}

// CheckHealth verifies that GitLab GraphQL accepts the client's credentials.
func (c *Client) CheckHealth(ctx context.Context) error {
	const query = `query Health { currentUser { username } }`
	var data struct{ CurrentUser user }
	if err := c.query(ctx, query, nil, &data); err != nil {
		return err
	}
	if strings.TrimSpace(data.CurrentUser.Username) == "" {
		return errors.New("cannot identify the current GitLab user")
	}
	return nil
}

// ListOpenPRs lists open merge requests authored by the authenticated user.
func (c *Client) ListOpenPRs(
	ctx context.Context, repoFilter string, limit int, onProgress func(int),
) (review.Viewer, []review.Change, error) {
	return c.list(ctx, "authoredMergeRequests", repoFilter, limit, onProgress)
}

// ListReviewRequestedPRs lists open merge requests assigned to the user for review.
func (c *Client) ListReviewRequestedPRs(
	ctx context.Context, repoFilter string, limit int, onProgress func(int),
) (review.Viewer, []review.Change, error) {
	return c.list(ctx, "reviewRequestedMergeRequests", repoFilter, limit, onProgress)
}

func (c *Client) list(ctx context.Context, field, filter string, limit int, progress func(int)) (review.Viewer, []review.Change, error) {
	query := inboxQuery(field)
	projects, err := ParseProjectFilter(filter)
	if err != nil {
		return review.Viewer{}, nil, err
	}
	vars := map[string]any{"stars": c.IncludeStars}
	// GitLab accepts one projectPath. For several, preserve global order and limit after filtering.
	if len(projects) == 1 {
		for path := range projects {
			vars["project"] = path
		}
	}
	size := mrPageSize
	var changes []review.Change
	for {
		if limit > 0 && len(projects) <= 1 {
			size = min(size, limit-len(changes))
		}
		vars["first"] = size
		var data struct {
			CurrentUser struct {
				Username string
				Requests *connection[mergeRequest]
			}
		}
		err := c.query(ctx, query, vars, &data)
		if errors.Is(err, errQueryComplexity) && size > 1 {
			size /= 2
			continue
		}
		if err != nil {
			return review.Viewer{}, nil, err
		}
		user := data.CurrentUser
		if user.Username == "" || user.Requests == nil {
			return review.Viewer{}, nil, errors.New("cannot read GitLab merge requests for the current user")
		}
		changes, err = c.appendChanges(ctx, changes, user.Requests.Nodes, projects, limit)
		if err != nil {
			return review.Viewer{}, nil, err
		}
		if progress != nil {
			progress(len(changes))
		}
		if !user.Requests.PageInfo.HasNextPage || (limit > 0 && len(changes) >= limit) {
			return review.Viewer{Login: user.Username}, changes, nil
		}
		if err := user.Requests.PageInfo.advance(vars); err != nil {
			return review.Viewer{}, nil, err
		}
	}
}

// ParseProjectFilter validates comma-separated GitLab project paths.
func ParseProjectFilter(filter string) (map[string]bool, error) {
	projects := make(map[string]bool)
	for _, path := range strings.Split(filter, ",") {
		path = strings.TrimSpace(path)
		if path == "" {
			continue
		}
		if !validProject(path) {
			return nil, errors.New("expected a GitLab project path such as group/project")
		}
		projects[strings.ToLower(path)] = true
	}
	return projects, nil
}

func (c *Client) appendChanges(
	ctx context.Context, changes []review.Change, nodes []mergeRequest, projects map[string]bool, limit int,
) ([]review.Change, error) {
	for i := range nodes {
		mr := &nodes[i]
		if len(projects) > 0 && !projects[strings.ToLower(mr.TargetProject.FullPath)] {
			continue
		}
		change, err := c.change(ctx, mr, false)
		if err != nil {
			return nil, err
		}
		changes = append(changes, change)
		if limit > 0 && len(changes) == limit {
			break
		}
	}
	return changes, nil
}

// MergeRequestState retrieves only the state of a GitLab merge request, in uppercase.
func (c *Client) MergeRequestState(ctx context.Context, ref MRRef) (string, error) {
	if !validProject(ref.Project) || ref.IID <= 0 {
		return "", errors.New("invalid GitLab merge request reference")
	}
	const query = `query MergeRequestState($project: ID!, $iid: String!) {
  project(fullPath: $project) { mergeRequest(iid: $iid) { state } }
}`
	var data struct {
		Project struct{ MergeRequest struct{ State string } }
	}
	vars := map[string]any{"project": ref.Project, "iid": strconv.Itoa(ref.IID)}
	if err := c.query(ctx, query, vars, &data); err != nil {
		return "", err
	}
	state := strings.ToUpper(strings.TrimSpace(data.Project.MergeRequest.State))
	if state == "" {
		return "", fmt.Errorf("cannot read GitLab merge request state for %s", ref)
	}
	return state, nil
}

// GetMergeRequest loads a single MR including the description and file statistics.
func (c *Client) GetMergeRequest(ctx context.Context, ref MRRef) (string, review.Change, error) {
	viewer, mr, err := c.fetchMR(ctx, ref, detailQuery)
	if err != nil {
		return "", review.Change{}, err
	}
	change, err := c.change(ctx, mr, false)
	if p := mr.HeadPipeline; p != nil && p.SHA != "" && p.SHA == change.HeadSHA && validPipelinePath(p.Path) {
		change.PipelineURL = c.baseURL + p.Path
	}
	return viewer, change, err
}

// GetMergeRequestStatus follows discussion pages only when a timeline is requested.
func (c *Client) GetMergeRequestStatus(ctx context.Context, ref MRRef, timeline bool) (string, review.Change, error) {
	fields := statusFields
	if timeline {
		fields = timelineFields
	}
	query := `query MergeRequestStatus($project: ID!, $iid: String!) {
  currentUser { username }
  project(fullPath: $project) { mergeRequest(iid: $iid) { ` + fields + ` } }
}`
	viewer, mr, err := c.fetchMR(ctx, ref, query)
	if errors.Is(err, errUnsupportedStatusDates) {
		viewer, mr, err = c.fetchMR(ctx, ref, strings.Replace(query, statusDates, "", 1))
	}
	if err != nil {
		return "", review.Change{}, err
	}
	if !timeline {
		pr, err := mr.toChange()
		pr.HistoryTruncated = mr.ApprovedBy.PageInfo.HasNextPage || mr.Reviewers.PageInfo.HasNextPage
		return viewer, pr, err
	}
	pr, err := c.change(ctx, mr, true)
	if err != nil {
		return "", review.Change{}, err
	}
	pr.HistoryTruncated = pr.HistoryTruncated || mr.Commits.PageInfo.HasNextPage
	for _, commit := range mr.Commits.Nodes {
		pr.RecentCommits = append(pr.RecentCommits, review.Commit{
			SHA: commit.SHA, URL: commit.WebURL, CommittedDate: commit.CommittedDate,
			GitAuthor: commit.Author.Username, AuthorLogin: commit.Author.Username,
		})
	}
	return viewer, pr, nil
}

func (c *Client) fetchMR(ctx context.Context, ref MRRef, query string) (string, *mergeRequest, error) {
	var data struct {
		CurrentUser user
		Project     struct{ MergeRequest *mergeRequest }
	}
	vars := map[string]any{"project": ref.Project, "iid": strconv.Itoa(ref.IID)}
	if err := c.query(ctx, query, vars, &data); err != nil {
		return "", nil, err
	}
	if data.CurrentUser.Username == "" {
		return "", nil, errors.New("cannot identify the current GitLab user")
	}
	mr := data.Project.MergeRequest
	if mr == nil {
		return "", nil, fmt.Errorf("merge request %s not found or inaccessible", ref)
	}
	if mr.TargetProject.FullPath == "" || mr.IID == 0 {
		return "", nil, errors.New("missing GitLab merge request identity")
	}
	return data.CurrentUser.Username, mr, nil
}

// CIChangedFiles checks the inbox commit and returns nil if REST diffs are needed.
func (c *Client) CIChangedFiles(ctx context.Context, ref MRRef, sha string) ([]string, error) {
	const query = `query CIChangedFiles($project: ID!, $iid: String!) {
  project(fullPath: $project) {
    mergeRequest(iid: $iid) { diffHeadSha diffStats { path } }
  }
}`
	var data struct {
		Project struct{ MergeRequest mergeRequest }
	}
	vars := map[string]any{"project": ref.Project, "iid": strconv.Itoa(ref.IID)}
	if err := c.query(ctx, query, vars, &data); err != nil {
		return nil, err
	}
	mr := data.Project.MergeRequest
	if mr.DiffHeadSHA != sha {
		return nil, errors.New("cannot confirm changed files for the current GitLab commit")
	}
	return mr.changedFiles(), nil
}

func validPipelinePath(path string) bool {
	return strings.HasPrefix(path, "/") && !strings.HasPrefix(path, "//") && !strings.ContainsAny(path, " \t\r\n")
}

func (c *Client) change(ctx context.Context, mr *mergeRequest, keepReviewHistory bool) (review.Change, error) {
	if mr.TargetProject.FullPath == "" || mr.IID == 0 {
		return review.Change{}, errors.New("missing GitLab merge request identity")
	}
	if err := mr.ApprovedBy.loadMore(ctx, c, mr.ID, "approvedBy(first: 100, after: $after) "+approverFields); err != nil {
		return review.Change{}, err
	}
	if err := mr.Reviewers.loadMore(ctx, c, mr.ID, "reviewers(first: 100, after: $after) "+reviewerFields); err != nil {
		return review.Change{}, err
	}
	if err := mr.Notes.loadMore(ctx, c, mr.ID, "notes(filter: ONLY_COMMENTS, first: 100, after: $after) "+noteFields); err != nil {
		return review.Change{}, err
	}
	pr, err := mr.toChange()
	if err != nil {
		return review.Change{}, err
	}
	if err := c.loadReviewActivity(ctx, mr, &pr, keepReviewHistory); err != nil {
		return review.Change{}, err
	}
	return pr, nil
}

// Walk backwards only while a current review still needs its timestamp.
func (c *Client) loadReviewActivity(ctx context.Context, mr *mergeRequest, pr *review.Change, keepHistory bool) error {
	const query = `query EarlierActivity($id: MergeRequestID!, $before: String!) {
  mergeRequest(id: $id) { activity: notes(filter: ONLY_ACTIVITY, last: 100, before: $before) ` + activityFields + ` }
}`
	pending := make(map[string]*review.Review, len(pr.Reviews))
	for i := range pr.Reviews {
		if author := pr.Reviews[i].Author; author != nil {
			pending[strings.ToLower(author.Login)] = &pr.Reviews[i]
		}
	}
	page := &mr.Activity
	var before string
	for keepHistory || len(pending) > 0 {
		page.applyReviewActivity(pending, pr, keepHistory)
		// Keep every date we already have. Only visible reviews need older pages.
		for login, r := range pending {
			if !r.SubmittedAt.IsZero() || (c.SkipReviewTime != nil && c.SkipReviewTime(r.Author)) {
				delete(pending, login)
			}
		}
		if len(pending) == 0 || !page.PageInfo.HasPreviousPage {
			break
		}
		cursor := page.PageInfo.StartCursor
		if cursor == "" || cursor == before {
			return errors.New("GitLab activity pagination did not advance")
		}
		before = cursor
		var data struct {
			MergeRequest struct{ Activity *activityPage }
		}
		if err := c.query(ctx, query, map[string]any{"id": mr.ID, "before": before}, &data); err != nil {
			return err
		}
		page = data.MergeRequest.Activity
		if page == nil {
			return errors.New("incomplete GitLab activity page")
		}
	}
	if keepHistory {
		pr.HistoryTruncated = page.PageInfo.HasPreviousPage
		pr.ReviewHistory = deduplicateReviewHistory(pr.ReviewHistory, pr.Reviews)
	}
	return nil
}

// loadMore fetches only the connection that overflowed the initial batch.
func (conn *connection[T]) loadMore(ctx context.Context, c *Client, id, field string) error {
	if !conn.PageInfo.HasNextPage {
		return nil
	}
	vars := map[string]any{"id": id}
	query := `query More($id: MergeRequestID!, $after: String!) {
  mergeRequest(id: $id) { page: ` + field + ` }
}`
	for conn.PageInfo.HasNextPage {
		if err := conn.PageInfo.advance(vars); err != nil {
			return err
		}
		var data struct{ MergeRequest struct{ Page *connection[T] } }
		if err := c.query(ctx, query, vars, &data); err != nil {
			return err
		}
		page := data.MergeRequest.Page
		if page == nil {
			return errors.New("incomplete GitLab merge request page")
		}
		conn.Nodes = append(conn.Nodes, page.Nodes...)
		conn.PageInfo = page.PageInfo
	}
	return nil
}
