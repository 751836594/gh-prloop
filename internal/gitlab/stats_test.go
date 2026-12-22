package gitlab

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/751836594/gh-prloop/internal/review"
)

const statsTestCounts = `"username":"dev","name":"Example Dev",
	"total":{"count":128},"open":{"count":20},"merged":{"count":100},"closed":{"count":8}`

func TestGetUserStats(t *testing.T) {
	client := graphClient(t, 1, func(req graphQLRequest) string {
		for _, want := range []string{
			"query UserStats { currentUser", "total: authoredMergeRequests { count }",
			"open: authoredMergeRequests(state: opened) { count }",
			"merged: authoredMergeRequests(state: merged) { count }",
			"closed: authoredMergeRequests(state: closed) { count }",
			"recentMerged: authoredMergeRequests(state: merged, first: 100, sort: UPDATED_DESC)",
			"targetProject { fullPath starCount }",
		} {
			if !strings.Contains(req.Query, want) {
				t.Errorf("stats query is missing %q", want)
			}
		}
		return `{"data":{"currentUser":{` + statsTestCounts + `,"recentMerged":{"nodes":[
			{"targetProject":{"fullPath":"group/sub/repeated","starCount":9}},
			{"targetProject":{"fullPath":"group/zeta","starCount":20}},
			{"targetProject":{"fullPath":"group/alpha","starCount":20}},
			{"targetProject":{"fullPath":"group/sub/repeated","starCount":8}},
			{"targetProject":{"fullPath":"group/popular","starCount":50}},
			{"targetProject":null}
		]}}}}`
	})
	want := review.UserStats{
		Login: "dev", Name: "Example Dev", TotalPRs: 128, OpenPRs: 20, MergedPRs: 100, ClosedPRs: 8,
		RecentRepos: []review.RepoStatCount{
			{Repo: "group/sub/repeated", Count: 2, Stars: 8},
			{Repo: "group/popular", Count: 1, Stars: 50},
			{Repo: "group/alpha", Count: 1, Stars: 20},
			{Repo: "group/zeta", Count: 1, Stars: 20},
		},
	}
	got, err := client.GetUserStats(context.Background())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("GetUserStats = (%+v, %v), want %+v", got, err, want)
	}
}

func TestGetUserStatsSplitsComplexQuery(t *testing.T) {
	client := graphClient(t, 3, func(req graphQLRequest) string {
		switch {
		case strings.HasPrefix(req.Query, "query UserStats {"):
			return `{"errors":[{"message":"Query has complexity of 260, which exceeds max complexity of 250"}]}`
		case strings.HasPrefix(req.Query, "query UserStatsCounts {"):
			if strings.Contains(req.Query, "recentMerged") {
				t.Error("counts query requested recent projects")
			}
			return `{"data":{"currentUser":{` + statsTestCounts + `}}}`
		case strings.HasPrefix(req.Query, "query UserStatsProjects {"):
			if strings.Contains(req.Query, "{ count }") || !strings.Contains(req.Query, "first: 100, sort: UPDATED_DESC") {
				t.Error("projects query must only request the same recent merged page")
			}
			return `{"data":{"currentUser":{"recentMerged":{"nodes":[{"targetProject":{"fullPath":"group/project","starCount":7}}]}}}}`
		default:
			t.Errorf("unexpected stats query: %s", req.Query)
			return `{}`
		}
	})
	want := review.UserStats{
		Login: "dev", Name: "Example Dev", TotalPRs: 128, OpenPRs: 20, MergedPRs: 100, ClosedPRs: 8,
		RecentRepos: []review.RepoStatCount{{Repo: "group/project", Count: 1, Stars: 7}},
	}
	got, err := client.GetUserStats(context.Background())
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("GetUserStats = (%+v, %v), want %+v", got, err, want)
	}
}

func TestGetUserStatsDoesNotRetryOtherFailures(t *testing.T) {
	for _, tc := range []struct{ name, response, wantErr string }{
		{"GraphQL error", `{"errors":[{"message":"unauthorized"}]}`, "GitLab GraphQL returned errors"},
		{"missing current user", `{"data":{"currentUser":null}}`, "current user"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := graphClient(t, 1, func(graphQLRequest) string { return tc.response })
			if _, err := client.GetUserStats(context.Background()); err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("GetUserStats error = %v, want %q", err, tc.wantErr)
			}
		})
	}
}
