package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/751836594/gh-prloop/internal/review"
)

func newOpenPRsTestServer(t *testing.T, pageSizes *[]int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad req", http.StatusBadRequest)
			return
		}
		if ps, ok := req.Variables["pageSize"].(float64); ok {
			*pageSizes = append(*pageSizes, int(ps))
		} else {
			t.Error("expected identity and PRs in a single list request")
		}
		assertViewerFields(t, req.Query)

		if req.Variables["cursor"] == nil {
			_, _ = w.Write([]byte(`{
				"data": {
					"viewer": {
						"databaseId": 123,
						"login": "steven",
						"pullRequests": {
							"pageInfo": {"hasNextPage": true, "endCursor": "cursor-1"},
							"nodes": [{
								"number": 10,
								"state": "OPEN",
								"title": "fix: first",
								"url": "https://github.com/org/alpha/pull/10",
								"mergeable": "MERGEABLE",
								"reviewDecision": "",
								"updatedAt": "2026-12-20T10:00:00Z",
								"baseRefName": "main",
								"headRefName": "fix/first",
								"headRepository": {"nameWithOwner": "steven/alpha"},
								"repository": {"nameWithOwner": "org/alpha", "stargazerCount": 42},
								"commits": {"nodes": [{"commit": {
									"oid": "abc123",
									"committedDate": "2026-12-20T09:00:00Z",
									"messageHeadline": "fix: first",
									"author": {"user": {"login": "steven"}},
									"committer": {"user": {"login": "web-flow"}},
									"statusCheckRollup": {
										"state": "FAILURE",
										"contexts": {"nodes": [
											{"__typename": "CheckRun", "name": "test", "conclusion": "FAILURE", "status": "COMPLETED", "detailsUrl": "https://github.com/org/alpha/actions/runs/11/job/222"},
											{"__typename": "StatusContext", "context": "codecov/patch", "state": "FAILURE", "targetUrl": "https://codecov.io/1"}
										]}
									}
								}}]},
								"recentCommits": {"nodes": [
									{"commit": {"committedDate": "2026-12-20T08:00:00Z", "author": {"user": {"login": "steven"}}, "committer": {"user": {"login": "steven"}}}},
									{"commit": {"committedDate": "2026-12-20T09:00:00Z", "author": {"user": {"login": "steven"}}, "committer": {"user": {"login": "web-flow"}}}}
								]},
								"comments": {"nodes": []},
								"reviews": {"nodes": []},
								"reviewThreads": {"nodes": [{
									"isResolved": false,
									"isOutdated": false,
									"path": "main.go",
									"line": 12,
									"comments": {"nodes": [{"author": {"login": "rev", "__typename": "User"}, "createdAt": "2026-12-20T11:00:00Z", "body": "nit"}]}
								}]}
							}]
						}
					}
				}
			}`))
			return
		}

		_, _ = w.Write([]byte(`{
			"data": {
				"viewer": {
						"databaseId": 123,
					"login": "steven",
					"pullRequests": {
						"pageInfo": {"hasNextPage": false, "endCursor": ""},
						"nodes": [{
							"number": 20,
							"state": "OPEN",
							"title": "feat: beta",
							"url": "https://github.com/org/beta/pull/20",
							"mergeable": "MERGEABLE",
							"updatedAt": "2026-12-20T12:00:00Z",
							"baseRefName": "main",
							"headRefName": "feat/beta",
							"repository": {"nameWithOwner": "org/beta", "stargazerCount": 99},
							"commits": {"nodes": [{"commit": {"oid": "def456", "committedDate": "2026-12-20T11:00:00Z", "messageHeadline": "feat: beta"}}]},
							"comments": {"nodes": []},
							"reviews": {"nodes": []},
							"reviewThreads": {"nodes": [{
								"isResolved": false,
								"isOutdated": false,
								"path": "a.go",
								"line": 10,
								"comments": {"nodes": [{
									"author": {"login": "rev", "__typename": "User"},
									"createdAt": "2026-12-20T11:00:00Z",
									"body": "fix this",
									"diffHunk": "@@ -8,2 +8,3 @@\n+line"
								}]}
							}]}
						}]
					}
				}
			}
		}`))
	}))
}

func TestListOpenPRsPagination(t *testing.T) {
	var seenPageSizes []int
	srv := newOpenPRsTestServer(t, &seenPageSizes)
	defer srv.Close()

	c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
	var progress []int
	viewer, prs, err := c.ListOpenPRs(context.Background(), "", 0, func(loaded int) {
		progress = append(progress, loaded)
	})
	if err != nil {
		t.Fatalf("ListOpenPRs error: %v", err)
	}
	if viewer != (review.Viewer{ID: 123, Login: "steven"}) || len(prs) != 2 {
		t.Fatalf("viewer=%+v len=%d", viewer, len(prs))
	}
	if len(progress) != 2 || progress[0] != 1 || progress[1] != 2 {
		t.Fatalf("unexpected progress counts: %v", progress)
	}
	if len(prs[0].Checks) != 2 || prs[0].Checks[0].JobID != 222 || prs[0].Checks[1].Name != "codecov/patch" {
		t.Fatalf("unexpected checks: %+v", prs[0].Checks)
	}
	if len(prs[0].ReviewThreads) != 1 || *prs[0].ReviewThreads[0].Line != 12 {
		t.Fatalf("unexpected threads: %+v", prs[0].ReviewThreads)
	}
	if prs[1].CIState != "NO_CI" {
		t.Fatalf("expected NO_CI default, got %q", prs[1].CIState)
	}
	if prs[0].HeadCommitAuthor != "steven" || len(prs[0].RecentCommits) != 2 || prs[0].RecentCommits[1].AuthorLogin != "steven" {
		t.Fatalf("unexpected commit actors: headAuthor=%q recent=%+v", prs[0].HeadCommitAuthor, prs[0].RecentCommits)
	}
}

func assertViewerFields(t *testing.T, query string) {
	t.Helper()
	if !strings.Contains(strings.Join(strings.Fields(query), " "), "viewer { databaseId login") {
		t.Error("expected viewer databaseId and login in the same GraphQL request")
	}
}

func TestListPRsViewerAcrossPages(t *testing.T) {
	const viewerFields = `"databaseId":123,"login":"octocat"`
	for _, tc := range []struct{ name, first, next, wantErr string }{
		{"same viewer", viewerFields, viewerFields, ""},
		{"changed ID", viewerFields, `"databaseId":456,"login":"octocat"`, "viewer changed"},
		{"changed login", viewerFields, `"databaseId":123,"login":"other"`, "viewer changed"},
		{"missing ID on first page", `"login":"octocat"`, viewerFields, "cannot identify"},
		{"missing ID on second page", viewerFields, `"login":"octocat"`, "cannot identify"},
	} {
		for _, list := range []struct {
			name string
			run  func(*Client, context.Context, string, int, func(int)) (review.Viewer, []review.Change, error)
		}{
			{"authored", (*Client).ListOpenPRs},
			{"review requested", (*Client).ListReviewRequestedPRs},
		} {
			t.Run(list.name+"/"+tc.name, func(t *testing.T) {
				srv := newPRViewerTestServer(t, tc.first, tc.next)
				defer srv.Close()
				c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
				viewer, prs, err := list.run(c, context.Background(), "", 2, nil)
				if tc.wantErr != "" {
					if err == nil || !strings.Contains(err.Error(), tc.wantErr) || viewer != (review.Viewer{}) || prs != nil {
						t.Fatalf("got viewer=%+v PRs=%+v err=%v, want %q error without results", viewer, prs, err, tc.wantErr)
					}
					return
				}
				if err != nil || viewer != (review.Viewer{ID: 123, Login: "octocat"}) || len(prs) != 2 {
					t.Fatalf("got viewer=%+v and %d PRs, err=%v", viewer, len(prs), err)
				}
				if prs[0].Number != 1 || prs[1].Number != 2 {
					t.Fatalf("expected one PR from each page, got %+v", prs)
				}
			})
		}
	}
}

func newPRViewerTestServer(t *testing.T, firstViewer, nextViewer string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad req", http.StatusBadRequest)
			return
		}
		assertViewerFields(t, req.Query)
		viewer, page := firstViewer, `{"pageInfo":{"hasNextPage":true,"endCursor":"next"},"nodes":[{"number":1}]}`
		if req.Variables["cursor"] == "next" {
			viewer, page = nextViewer, `{"nodes":[{"number":2}]}`
		}
		if req.Variables["q"] == nil {
			fmt.Fprintf(w, `{"data":{"viewer":{%s,"pullRequests":%s}}}`, viewer, page)
			return
		}
		fmt.Fprintf(w, `{"data":{"viewer":{%s},"search":%s}}`, viewer, page)
	}))
}

func TestExtractCommitLogin(t *testing.T) {
	actor := func(login string) *gqlCommitActor {
		return &gqlCommitActor{User: &struct {
			Login string `json:"login"`
		}{Login: login}}
	}
	cases := []struct {
		name      string
		author    *gqlCommitActor
		committer *gqlCommitActor
		want      string
	}{
		{name: "prefers non-web-flow committer over author", author: actor("contrib"), committer: actor("maintainer"), want: "maintainer"},
		{name: "falls back to author when committer is web-flow", author: actor("contrib"), committer: actor("web-flow"), want: "contrib"},
		{name: "falls back to author when committer is nil", author: actor("contrib"), committer: nil, want: "contrib"},
		{name: "returns empty when both nil", author: nil, committer: nil, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := extractCommitLogin(tc.author, tc.committer); got != tc.want {
				t.Fatalf("extractCommitLogin() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestListOpenPRsRepoSearch(t *testing.T) {
	var (
		gotQuery     string
		gotPageSizes []int
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad req", http.StatusBadRequest)
			return
		}
		assertViewerFields(t, req.Query)
		gotQuery, _ = req.Variables["q"].(string)
		if ps, ok := req.Variables["pageSize"].(float64); ok {
			gotPageSizes = append(gotPageSizes, int(ps))
		}
		_, _ = w.Write([]byte(`{
			"data": {
				"viewer": {"databaseId": 123, "login": "steven"},
				"search": {
					"pageInfo": {"hasNextPage": false, "endCursor": ""},
					"nodes": [
						{},
						{
							"number": 20,
							"state": "OPEN",
							"title": "feat: beta",
							"url": "https://github.com/org/beta/pull/20",
							"mergeable": "MERGEABLE",
							"updatedAt": "2026-12-20T12:00:00Z",
							"baseRefName": "main",
							"headRefName": "feat/beta",
							"repository": {"nameWithOwner": "org/beta", "stargazerCount": 99},
							"commits": {"nodes": []},
							"comments": {"nodes": []},
							"reviews": {"nodes": []},
							"reviewThreads": {"nodes": [{
								"isResolved": false,
								"isOutdated": false,
								"path": "a.go",
								"line": 10,
								"comments": {"nodes": [{
									"author": {"login": "rev", "__typename": "User"},
									"createdAt": "2026-12-20T11:00:00Z",
									"body": "fix this",
									"diffHunk": "@@ -8,2 +8,3 @@\n+line"
								}]}
							}]}
						}
					]
				}
			}
		}`))
	}))
	defer srv.Close()

	c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
	viewer, prs, err := c.ListOpenPRs(context.Background(), "ORG/BETA, org/alpha, org/beta", 1, nil)
	if err != nil {
		t.Fatalf("ListOpenPRs filtered error: %v", err)
	}
	if viewer != (review.Viewer{ID: 123, Login: "steven"}) || len(prs) != 1 || prs[0].Repo != "org/beta" {
		t.Fatalf("unexpected filtered PRs: viewer=%+v prs=%+v", viewer, prs)
	}
	if !strings.Contains(gotQuery, "is:pr is:open author:@me") || !strings.Contains(gotQuery, "repo:ORG/BETA repo:org/alpha") {
		t.Fatalf("unexpected search query: %q", gotQuery)
	}
	if strings.Count(gotQuery, "repo:") != 2 {
		t.Fatalf("expected duplicate repo deduplicated, got query %q", gotQuery)
	}
	if len(gotPageSizes) != 1 || gotPageSizes[0] != 1 {
		t.Fatalf("expected server-side pageSize=1, got %v", gotPageSizes)
	}
}

func TestListOpenPRsValidationAndLimit(t *testing.T) {
	t.Run("rejects malformed repoFilter", func(t *testing.T) {
		c := NewClientWithEndpoints("tok", "http://127.0.0.1:0", "http://127.0.0.1:0", http.DefaultClient)
		for _, bad := range []string{"only-owner", "a/b/c", "org/repo extra", "/repo", "owner/", ",", "org/a,", "org/a, invalid"} {
			if _, _, err := c.ListOpenPRs(context.Background(), bad, 0, nil); err == nil {
				t.Errorf("expected error for invalid repoFilter %q", bad)
			}
		}
	})

	t.Run("shrinks pageSize when repoFilter is empty and limit is small", func(t *testing.T) {
		var seenPageSizes []int
		srv := newOpenPRsTestServer(t, &seenPageSizes)
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		_, prs, err := c.ListOpenPRs(context.Background(), "", 1, nil)
		if err != nil {
			t.Fatalf("ListOpenPRs limited error: %v", err)
		}
		if len(prs) != 1 || len(seenPageSizes) != 1 || seenPageSizes[0] != 1 {
			t.Fatalf("prs=%d pageSizes=%v", len(prs), seenPageSizes)
		}
	})

	t.Run("fetches review-requested PRs with real author login and optional repo filter", func(t *testing.T) {
		var gotQuery string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Variables map[string]any `json:"variables"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			gotQuery, _ = body.Variables["q"].(string)
			_, _ = w.Write([]byte(`{
				"data": {
					"viewer": {"databaseId": 456, "login": "me"},
					"search": {
						"pageInfo": {"hasNextPage": false, "endCursor": ""},
						"nodes": [{
							"number": 88,
							"state": "OPEN",
							"title": "feat: add parser",
							"url": "https://github.com/org/a/pull/88",
							"author": {"login": "alice"},
							"mergeable": "MERGEABLE",
							"repository": {"nameWithOwner": "org/a", "stargazerCount": 12},
							"commits": {"nodes": []},
							"comments": {"nodes": []},
							"reviews": {"nodes": []},
							"reviewThreads": {"nodes": []}
						}]
					}
				}
			}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		viewer, prs, err := c.ListReviewRequestedPRs(context.Background(), "org/a,org/b", 10, nil)
		if err != nil {
			t.Fatalf("ListReviewRequestedPRs error: %v", err)
		}
		if viewer != (review.Viewer{ID: 456, Login: "me"}) || len(prs) != 1 || prs[0].Author != "alice" {
			t.Fatalf("unexpected result: viewer=%+v prs=%+v", viewer, prs)
		}
		if !strings.Contains(gotQuery, "review-requested:@me") || !strings.Contains(gotQuery, "repo:org/a repo:org/b") {
			t.Fatalf("unexpected search query: %q", gotQuery)
		}
	})
}

func TestGetPullRequest(t *testing.T) {
	t.Run("fetches PR details including author and changed files", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{
				"data": {
					"viewer": {"login": "viewer-user"},
					"repository": {
						"pullRequest": {
							"number": 7,
							"state": "OPEN",
							"title": "fix: demo",
							"body": "details",
							"url": "https://github.com/o/r/pull/7",
							"author": {"login": "pr-author"},
							"mergeable": "MERGEABLE",
							"repository": {"nameWithOwner": "o/r", "stargazerCount": 5},
							"files": {"totalCount": 123, "nodes": [{"path": "a.go", "additions": 12, "deletions": 4}, {"path": "b.go", "additions": 7, "deletions": 0}]},
							"commits": {"nodes": [{"commit": {
								"oid": "abc123",
								"committedDate": "2026-12-20T10:00:00Z",
								"statusCheckRollup": {
									"state": "FAILURE",
									"contexts": {"nodes": [
										{
											"__typename": "CheckRun",
											"name": "CodeQL",
											"conclusion": "FAILURE",
											"status": "COMPLETED",
											"detailsUrl": "https://github.com/o/r/runs/55",
											"title": "CodeQL found 1 alert",
											"summary": "Security alert summary",
											"annotations": {"nodes": [{
												"path": "a.go",
												"annotationLevel": "FAILURE",
												"title": "Tainted input",
												"message": "unsanitized param",
												"location": {"start": {"line": 12}}
											}]}
										},
										{
											"__typename": "StatusContext",
											"context": "codecov/project",
											"state": "FAILURE",
											"targetUrl": "https://codecov.io/gh/o/r/pull/7",
											"description": "50.00% of diff hit"
										}
									]}
								}
							}}]},
							"comments": {"nodes": []},
							"reviews": {"nodes": []},
							"reviewThreads": {"nodes": [{
								"isResolved": false,
								"isOutdated": false,
								"path": "a.go",
								"line": 10,
								"comments": {"nodes": [{
									"author": {"login": "rev", "__typename": "User"},
									"createdAt": "2026-12-20T11:00:00Z",
									"body": "fix this",
									"diffHunk": "@@ -8,2 +8,3 @@\n+line"
								}]}
							}]}
						}
					}
				}
			}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		viewer, pr, err := c.GetPullRequest(context.Background(), PRRef{Owner: "o", Repo: "r", Number: 7})
		if err != nil {
			t.Fatalf("GetPullRequest error: %v", err)
		}
		firstFile := ChangedFile{Path: "a.go", Additions: 12, Deletions: 4}
		if viewer != "viewer-user" || pr.Author != "pr-author" || pr.ChangedFilesTotal != 123 ||
			len(pr.ChangedFiles) != 2 || len(pr.FileStats) != 2 || pr.FileStats[0] != firstFile {
			t.Fatalf("viewer=%q pr=%+v", viewer, pr)
		}
		if len(pr.ReviewThreads) != 1 || !strings.Contains(pr.ReviewThreads[0].Comments[0].DiffHunk, "@@ -8,2 +8,3 @@") {
			t.Fatalf("expected review thread diffHunk, got %+v", pr.ReviewThreads)
		}
		if len(pr.Checks) != 2 || pr.Checks[0].Title != "CodeQL found 1 alert" || len(pr.Checks[0].Annotations) != 1 || pr.Checks[0].Annotations[0].Line != 12 {
			t.Fatalf("expected decoded CheckRun annotations, got %+v", pr.Checks)
		}
		if pr.Checks[1].Name != "codecov/project" || pr.Checks[1].Description != "50.00% of diff hit" {
			t.Fatalf("expected decoded StatusContext description, got %+v", pr.Checks[1])
		}
	})

	t.Run("returns error when PR is not found", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"viewer":{"login":"u"},"repository":{"pullRequest":null}}}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		_, _, err := c.GetPullRequest(context.Background(), PRRef{Owner: "o", Repo: "r", Number: 999})
		if err == nil || !strings.Contains(err.Error(), "not found") {
			t.Fatalf("expected not found error, got %v", err)
		}
	})
}

func TestFindOpenPRByBranch(t *testing.T) {
	t.Run("prefers matching fork headRepository when multiple PRs share branch name", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{
				"data": {
					"repository": {
						"pullRequests": {
							"nodes": [
								{"number": 10, "headRepository": {"nameWithOwner": "other/app"}},
								{"number": 11, "headRepository": {"nameWithOwner": "myfork/app"}}
							]
						}
					}
				}
			}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		ref, err := c.FindOpenPRByBranch(context.Background(), "org", "app", "fix/typo", "myfork/app")
		if err != nil {
			t.Fatalf("FindOpenPRByBranch error: %v", err)
		}
		if ref != (PRRef{Owner: "org", Repo: "app", Number: 11}) {
			t.Fatalf("got %+v, want #11", ref)
		}
	})

	t.Run("returns ErrNoPRForBranch when no open PR matches", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"data":{"repository":{"pullRequests":{"nodes":[]}}}}`))
		}))
		defer srv.Close()

		c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
		_, err := c.FindOpenPRByBranch(context.Background(), "org", "app", "no-pr", "")
		if !errors.Is(err, ErrNoPRForBranch) {
			t.Fatalf("got err %v, want ErrNoPRForBranch", err)
		}
	})
}

func TestGetUserStats(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{
			"data": {
				"viewer": {
					"login": "steven",
					"name": "Steven",
					"total": {"totalCount": 10},
					"open": {"totalCount": 2},
					"merged": {"totalCount": 6},
					"closed": {"totalCount": 2},
					"recentMerged": {
						"nodes": [
							{"repository": {"nameWithOwner": "org/zeta", "stargazerCount": 100}},
							{"repository": {"nameWithOwner": "org/alpha", "stargazerCount": 100}},
							{"repository": {"nameWithOwner": "org/top", "stargazerCount": 50}},
							{"repository": {"nameWithOwner": "org/top", "stargazerCount": 50}},
							{"repository": {"nameWithOwner": "org/stars", "stargazerCount": 500}}
						]
					}
				}
			}
		}`))
	}))
	defer srv.Close()

	c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
	stats, err := c.GetUserStats(context.Background())
	if err != nil {
		t.Fatalf("GetUserStats error: %v", err)
	}
	if stats.Login != "steven" || stats.MergedPRs != 6 || len(stats.RecentRepos) != 4 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	wantOrder := []string{"org/top", "org/stars", "org/alpha", "org/zeta"}
	for i, want := range wantOrder {
		if stats.RecentRepos[i].Repo != want {
			t.Fatalf("RecentRepos[%d] = %q, want %q (all=%+v)", i, stats.RecentRepos[i].Repo, want, stats.RecentRepos)
		}
	}
}

func TestCurrentUser(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/graphql" {
			t.Errorf("unexpected identity request: %s %s", r.Method, r.URL.Path)
		}
		var req graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad req", http.StatusBadRequest)
			return
		}
		if got := strings.Join(strings.Fields(req.Query), " "); got != "query { viewer { databaseId login } }" {
			t.Errorf("unexpected CurrentUser query: %q", got)
		}
		fmt.Fprint(w, `{"data":{"viewer":{"databaseId":9007199254740993,"login":"octocat"}}}`)
	}))
	defer srv.Close()
	c := NewClientWithEndpoints("tok", srv.URL+"/graphql", srv.URL, srv.Client())
	id, login, err := c.CurrentUser(context.Background())
	if err != nil || id != 9007199254740993 || login != "octocat" {
		t.Fatalf("CurrentUser = (%d, %q, %v), want (9007199254740993, octocat, nil)", id, login, err)
	}
}

func TestAccountQueriesRejectInvalidIdentity(t *testing.T) {
	for _, tc := range []struct{ name, viewer string }{
		{"null viewer", `null`},
		{"missing ID", `{"login":"octocat"}`},
		{"negative ID", `{"databaseId":-1,"login":"octocat"}`},
		{"quoted ID", `{"databaseId":"123","login":"octocat"}`},
		{"missing login", `{"databaseId":123}`},
		{"blank login", `{"databaseId":123,"login":" \t"}`},
		{"login with spaces", `{"databaseId":123,"login":"two words"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				fmt.Fprintf(w, `{"data":{"viewer":%s}}`, tc.viewer)
			}))
			defer srv.Close()
			c := NewClientWithEndpoints("tok", srv.URL, srv.URL, srv.Client())
			id, login, err := c.CurrentUser(context.Background())
			if err == nil || id != 0 || login != "" {
				t.Fatalf("CurrentUser = (%d, %q, %v), want an error without identity", id, login, err)
			}
			if _, err := c.CheckHealth(context.Background()); err == nil {
				t.Fatal("doctor accepted an invalid account")
			}
		})
	}
}

func TestCheckHealth(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/rate_limit" {
			// Exceed 1024 bytes to mirror GitHub's multi-resource /rate_limit response.
			pad := strings.Repeat(" ", 1400)
			_, _ = w.Write([]byte(`{"resources":{"core":{"limit":5000,"remaining":4910,"reset":1798000000},"extra":"` + pad + `"}}`))
			return
		}
		var req graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("decode request: %v", err)
			http.Error(w, "bad req", http.StatusBadRequest)
			return
		}
		assertViewerFields(t, req.Query)
		_, _ = w.Write([]byte(`{
			"data": {
				"viewer": {"databaseId": 123, "login": "octocat"},
				"rateLimit": {"limit": 5000, "remaining": 4820, "resetAt": "2026-12-21T13:00:00Z"}
			}
		}`))
	}))
	defer srv.Close()

	c := NewClientWithEndpoints("tok", srv.URL+"/graphql", srv.URL, srv.Client())
	health, err := c.CheckHealth(context.Background())
	if err != nil {
		t.Fatalf("CheckHealth error: %v", err)
	}
	if health.ViewerID != 123 || health.Viewer != "octocat" || health.GraphQL.Remaining != 4820 || health.REST == nil || health.REST.Remaining != 4910 {
		t.Fatalf("unexpected health: %+v", health)
	}
	body, err := json.Marshal(health)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		t.Fatal(err)
	}
	if len(fields) != 3 || string(fields["viewer"]) != `"octocat"` || fields["graphql"] == nil || fields["rest"] == nil {
		t.Fatalf("unexpected health JSON: %s", body)
	}
}

func checkStatusQuery(t *testing.T, req graphQLRequest) {
	t.Helper()
	for _, field := range []string{"body", "files(", "comments(", "reviewThreads", "annotations", "diffHunk", "recentCommits"} {
		if strings.Contains(req.Query, field) {
			t.Errorf("unexpected detail field %q", field)
		}
	}
	if !strings.Contains(req.Query, "reviews(last: 30)") || req.Variables["num"] != float64(7) {
		t.Error("missing review decisions or wrong reference")
	}
}

func TestGetPullRequestStatus(t *testing.T) {
	for _, tc := range []struct {
		name string
		data string
		fail bool
	}{
		{"merged", `{"data":{"viewer":{"login":"me"},"repository":{"pullRequest":{
		  "number":7,"repository":{"nameWithOwner":"Org/Repo"},"state":"MERGED",
		  "mergedAt":"2026-01-02T10:00:00Z","mergedBy":{"login":"dev"},
		  "reviews":{"nodes":[{"author":{"login":"dev"},"state":"APPROVED"}],"pageInfo":{"hasPreviousPage":true}},
		  "commits":{"nodes":[{"commit":{"oid":"123","statusCheckRollup":{"state":"FAILURE",
		  "contexts":{"pageInfo":{"hasPreviousPage":true},"nodes":[{"__typename":"CheckRun","name":"lint","conclusion":"FAILURE"}]}}}}]}
		}}}}`, false},
		{"inaccessible", `{"data":{"repository":{"pullRequest":null}}}`, true},
		{"API error", `{"errors":[{"message":"not found"}]}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				var req graphQLRequest
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
				}
				checkStatusQuery(t, req)
				_, _ = w.Write([]byte(tc.data))
			}))
			defer srv.Close()
			c := NewClientWithEndpoints("test", srv.URL, srv.URL, srv.Client())
			viewer, pr, err := c.GetPullRequestStatus(context.Background(), PRRef{Owner: "org", Repo: "repo", Number: 7}, false)
			if (err != nil) != tc.fail || calls.Load() != 1 {
				t.Fatalf("calls=%d, error=%v", calls.Load(), err)
			}
			if err == nil {
				if viewer != "me" || pr.Ref() != "Org/Repo#7" || pr.MergedBy != "dev" || pr.MergedAt == nil || pr.MergedAt.Hour() != 10 {
					t.Fatalf("missing lifecycle metadata: %+v", pr)
				}
				if len(pr.Reviews) != 1 || !pr.HistoryTruncated || !pr.ChecksTruncated || pr.HeadSHA != "123" || len(pr.Checks) != 1 || pr.Checks[0].Name != "lint" {
					t.Fatalf("missing checks or review metadata: %+v", pr)
				}
			}
		})
	}
}

func TestDetailHistoryMetadataDoesNotChangeLegacyJSON(t *testing.T) {
	var node gqlPRNode
	if err := json.Unmarshal([]byte(`{
		"mergedBy":{"login":"dev"},"closedAt":"2026-01-01T10:00:00Z",
		"recentCommits":{"nodes":[{"commit":{"oid":"abc12345","url":"https://example.org/commit/abc12345"}}]},
		"reviewThreads":{"nodes":[{"comments":{"pageInfo":{"hasPreviousPage":true}}}]}
	}`), &node); err != nil {
		t.Fatal(err)
	}
	pr := convertPRNode(node, "me")
	if !pr.HistoryTruncated || len(pr.RecentCommits) != 1 || pr.RecentCommits[0].SHA != "abc12345" {
		t.Fatalf("missing detail metadata: %+v", pr)
	}
	data, err := json.Marshal(pr)
	if err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"abc12345", "closedAt", "mergedBy", "historyTruncated"} {
		if strings.Contains(string(data), field) {
			t.Errorf("legacy JSON includes %s", field)
		}
	}
}
