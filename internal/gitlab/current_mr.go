package gitlab

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrNoMRForBranch indicates no open merge request matched the source project and branch.
var ErrNoMRForBranch = errors.New("no open GitLab merge request found for branch")

const findMRByBranchQuery = `query FindMergeRequest($project: ID!, $branch: String!, $first: Int!, $after: String) {
  project(fullPath: $project) {
    mergeRequests(sourceBranches: [$branch], state: opened, first: $first, after: $after) {
      nodes { iid sourceBranch sourceProject { fullPath } }
      ` + pageFields + `
    }
  }
}`

// FindOpenMRByBranch looks up the unique open merge request from the source project and branch into the target project.
func (c *Client) FindOpenMRByBranch(ctx context.Context, targetProject, sourceProject, branch string) (MRRef, error) {
	if !validProject(targetProject) || !validProject(sourceProject) {
		return MRRef{}, errors.New("expected full GitLab target and source project paths such as group/project")
	}
	if branch == "" {
		return MRRef{}, errors.New("expected a GitLab source branch")
	}
	vars := map[string]any{"project": targetProject, "branch": branch, "first": mrPageSize}
	var iid int
	for {
		var data struct {
			Project struct{ MergeRequests *connection[mergeRequest] }
		}
		if err := c.query(ctx, findMRByBranchQuery, vars, &data); err != nil {
			return MRRef{}, err
		}
		page := data.Project.MergeRequests
		if page == nil {
			return MRRef{}, fmt.Errorf("cannot read GitLab merge requests for project %s", targetProject)
		}
		for i := range page.Nodes {
			mr := &page.Nodes[i]
			if mr.SourceBranch != branch || !strings.EqualFold(mr.SourceProject.FullPath, sourceProject) {
				continue
			}
			if mr.IID <= 0 {
				return MRRef{}, errors.New("missing GitLab merge request identity")
			}
			if iid != 0 && iid != mr.IID {
				return MRRef{}, fmt.Errorf("multiple open GitLab merge requests match branch %q in %s (pass group/project!123 explicitly)", branch, targetProject)
			}
			iid = mr.IID
		}
		if !page.PageInfo.HasNextPage {
			break
		}
		if err := page.PageInfo.advance(vars); err != nil {
			return MRRef{}, err
		}
	}
	if iid == 0 {
		return MRRef{}, ErrNoMRForBranch
	}
	return MRRef{Project: targetProject, IID: iid}, nil
}
