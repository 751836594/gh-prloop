package gitlab

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func branchLookupPage(nodes, next string) string {
	return fmt.Sprintf(`{"data":{"project":{"mergeRequests":{
		"nodes":[%s],"pageInfo":{"hasNextPage":%t,"endCursor":%q}
	}}}}`, nodes, next != "", next)
}

func TestFindOpenMRByBranch(t *testing.T) {
	const target, source, branch = "group/sub/project", "dev/forks/project", "fix/Topic"
	const match = `{"iid":"12","sourceBranch":"fix/Topic","sourceProject":{"fullPath":"dev/Forks/project"}}`
	const secondMatch = `{"iid":"13","sourceBranch":"fix/Topic","sourceProject":{"fullPath":"dev/forks/project"}}`
	const otherFork = `{"iid":"14","sourceBranch":"fix/Topic","sourceProject":{"fullPath":"other/forks/project"}}`
	const otherBranch = `{"iid":"15","sourceBranch":"fix/topic","sourceProject":{"fullPath":"dev/forks/project"}}`
	const deletedFork = `{"iid":"16","sourceBranch":"fix/Topic","sourceProject":null}`
	const nonMatches = otherFork + "," + otherBranch + "," + deletedFork
	want := MRRef{Project: target, IID: 12}
	for _, tt := range []struct {
		name          string
		pages         []string
		want          MRRef
		wantErr       error
		wantErrorText string
	}{
		{name: "match after other forks and branches", pages: []string{branchLookupPage(nonMatches, "next"), branchLookupPage(match, "")}, want: want},
		{name: "same IID on both pages", pages: []string{branchLookupPage(match, "next"), branchLookupPage(match, "")}, want: want},
		{name: "no matching source", pages: []string{branchLookupPage(nonMatches, "")}, wantErr: ErrNoMRForBranch},
		{name: "empty result", pages: []string{branchLookupPage("", "")}, wantErr: ErrNoMRForBranch},
		{name: "ambiguous across pages", pages: []string{branchLookupPage(match, "next"), branchLookupPage(secondMatch, "")}, wantErrorText: "pass group/project!123 explicitly"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := graphClient(t, len(tt.pages), func(req graphQLRequest) string {
				if req.Variables["project"] != target || req.Variables["branch"] != branch ||
					!strings.Contains(req.Query, "sourceBranches: [$branch], state: opened") {
					t.Errorf("unexpected branch lookup: %+v", req)
				}
				switch req.Variables["after"] {
				case nil:
					return tt.pages[0]
				case "next":
					if len(tt.pages) > 1 {
						return tt.pages[1]
					}
				}
				t.Errorf("unexpected cursor: %v", req.Variables["after"])
				return `{}`
			})
			ref, err := client.FindOpenMRByBranch(context.Background(), target, source, branch)
			if tt.wantErrorText != "" {
				if ref != (MRRef{}) || err == nil || errors.Is(err, ErrNoMRForBranch) || !strings.Contains(err.Error(), tt.wantErrorText) {
					t.Fatalf("branch lookup = %+v, %v, want an ambiguity error with %q", ref, err, tt.wantErrorText)
				}
				return
			}
			if ref != tt.want || !errors.Is(err, tt.wantErr) {
				t.Fatalf("branch lookup = %+v, %v, want %+v, %v", ref, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestFindOpenMRByBranchQueryErrors(t *testing.T) {
	const noIID = `{"sourceBranch":"topic","sourceProject":{"fullPath":"dev/project"}}`
	for _, tt := range []struct {
		name, response, wantErrorText string
		calls                         int
	}{
		{"inaccessible project", `{"data":{"project":null}}`, "cannot read GitLab merge requests", 1},
		{"GraphQL error", `{"errors":[{"message":"invalid request"}]}`, "GitLab GraphQL returned errors", 1},
		{"missing IID", branchLookupPage(noIID, ""), "missing GitLab merge request identity", 1},
		{"stalled cursor", branchLookupPage("", "same"), "GitLab pagination did not advance", 2},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := graphClient(t, tt.calls, func(graphQLRequest) string { return tt.response })
			ref, err := client.FindOpenMRByBranch(context.Background(), "group/project", "dev/project", "topic")
			if ref != (MRRef{}) || err == nil || errors.Is(err, ErrNoMRForBranch) || !strings.Contains(err.Error(), tt.wantErrorText) {
				t.Fatalf("branch lookup = %+v, %v, want error with %q", ref, err, tt.wantErrorText)
			}
		})
	}
}

func TestFindOpenMRByBranchRejectsInvalidInput(t *testing.T) {
	client := graphClient(t, 0, func(graphQLRequest) string { return "" })
	for _, tt := range []struct{ target, source, branch string }{
		{"project", "dev/project", "topic"},
		{"group/project", "", "topic"},
		{"group/project", "dev/project", ""},
	} {
		ref, err := client.FindOpenMRByBranch(context.Background(), tt.target, tt.source, tt.branch)
		if ref != (MRRef{}) || err == nil || errors.Is(err, ErrNoMRForBranch) {
			t.Errorf("branch lookup for %+v = %+v, %v, want an input error", tt, ref, err)
		}
	}
}
