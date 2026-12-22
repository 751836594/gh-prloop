package gitlab

import (
	"context"
	"errors"

	"github.com/751836594/gh-prloop/internal/review"
)

const (
	statsCountFields = `
    username name
    total: authoredMergeRequests { count }
    open: authoredMergeRequests(state: opened) { count }
    merged: authoredMergeRequests(state: merged) { count }
    closed: authoredMergeRequests(state: closed) { count }
`
	statsProjectFields = `
    recentMerged: authoredMergeRequests(state: merged, first: 100, sort: UPDATED_DESC) {
      nodes { targetProject { fullPath starCount } }
    }
`
	userStatsQuery     = "query UserStats { currentUser {" + statsCountFields + statsProjectFields + "} }"
	statsCountsQuery   = "query UserStatsCounts { currentUser {" + statsCountFields + "} }"
	statsProjectsQuery = "query UserStatsProjects { currentUser {" + statsProjectFields + "} }"
)

// GetUserStats fetches authored MR counts and the projects of recently merged MRs.
func (c *Client) GetUserStats(ctx context.Context) (review.UserStats, error) {
	var data struct {
		CurrentUser *struct {
			Username, Name              string
			Total, Open, Merged, Closed struct{ Count int }
			RecentMerged                *struct {
				Nodes []struct {
					TargetProject struct {
						FullPath  string
						StarCount int
					}
				}
			}
		}
	}
	err := c.query(ctx, userStatsQuery, nil, &data)
	if errors.Is(err, errQueryComplexity) {
		// The two queries fill separate fields of the same currentUser response.
		err = c.query(ctx, statsCountsQuery, nil, &data)
		if err == nil {
			err = c.query(ctx, statsProjectsQuery, nil, &data)
		}
	}
	if err != nil {
		return review.UserStats{}, err
	}
	user := data.CurrentUser
	if user == nil || user.Username == "" || user.RecentMerged == nil {
		return review.UserStats{}, errors.New("cannot read GitLab merge request stats for the current user")
	}
	projects := make([]review.RepoStatCount, 0, len(user.RecentMerged.Nodes))
	for _, node := range user.RecentMerged.Nodes {
		p := node.TargetProject
		if p.FullPath != "" {
			projects = append(projects, review.RepoStatCount{Repo: p.FullPath, Count: 1, Stars: p.StarCount})
		}
	}
	return review.UserStats{
		Login:       user.Username,
		Name:        user.Name,
		TotalPRs:    user.Total.Count,
		OpenPRs:     user.Open.Count,
		MergedPRs:   user.Merged.Count,
		ClosedPRs:   user.Closed.Count,
		RecentRepos: review.AggregateRepoStats(projects),
	}, nil
}
