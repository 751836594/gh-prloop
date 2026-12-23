package gitlab

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

func graphClient(t *testing.T, wantCalls int, respond func(graphQLRequest) string) *Client {
	t.Helper()
	var calls atomic.Int32
	t.Cleanup(func() {
		if got := int(calls.Load()); got != wantCalls {
			t.Errorf("GraphQL requests = %d, want %d", got, wantCalls)
		}
	})
	return testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if int(calls.Add(1)) > wantCalls {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var req graphQLRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		fmt.Fprint(w, respond(req))
	})
}

func inboxPage(nodes, next string) string {
	return fmt.Sprintf(`{"data":{"currentUser":{"username":"me","requests":{
		"nodes":[%s],"pageInfo":{"hasNextPage":%t,"endCursor":%q}
	}}}}`, nodes, next != "", next)
}

func TestReviewQueriesSeparateCommentsAndActivity(t *testing.T) {
	for _, query := range []string{inboxQuery("authoredMergeRequests"), inboxQuery("reviewRequestedMergeRequests"), detailQuery} {
		if strings.Contains(query, "approvedAt") || !strings.Contains(query, "notes(filter: ONLY_COMMENTS, first:") ||
			!strings.Contains(query, "activity: notes(filter: ONLY_ACTIVITY, last:") ||
			!strings.Contains(query, "systemNoteMetadata { action }") {
			t.Fatalf("expected separate comments and recent activity without approvedAt: %s", query)
		}
	}
}

func TestInboxOnlyPagesActivityForMissingReviewTimes(t *testing.T) {
	const event = `{"author":{"username":"alice"},"createdAt":"2026-01-01T00:00:00Z","systemNoteMetadata":{"action":"approved"}}`
	const active = `"approved":true,"approvedBy":{"nodes":[{"username":"alice"}]},`
	const node = `{"id":"gid://gitlab/MergeRequest/%d","iid":"%d","targetProject":{"fullPath":"team/project"},
		%s"activity":{"nodes":[%s],"pageInfo":{"hasPreviousPage":true,"startCursor":"older"}}}`
	for _, tc := range []struct {
		name, decision, recent string
		calls                  int
	}{
		{"no active reviews", "", event, 1},
		{"recent approvals", active, event, 1},
		{"older approvals", active, "", 1 + mrPageSize},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := graphClient(t, tc.calls, func(req graphQLRequest) string {
				if strings.Contains(req.Query, "query Inbox") {
					var rows []string
					for i := 1; i <= mrPageSize; i++ {
						rows = append(rows, fmt.Sprintf(node, i, i, tc.decision, tc.recent))
					}
					return inboxPage(strings.Join(rows, ","), "")
				}
				if req.Variables["before"] != "older" || !strings.Contains(req.Query, "ONLY_ACTIVITY") || strings.Contains(req.Query, "body") {
					t.Errorf("expected only earlier review events, got %s", req.Query)
				}
				return `{"data":{"mergeRequest":{"activity":{"nodes":[` + event + `],"pageInfo":{"hasPreviousPage":true,"startCursor":"unused"}}}}}`
			})
			_, changes, err := client.ListOpenPRs(context.Background(), "", 0, nil)
			if err != nil || len(changes) != mrPageSize {
				t.Fatalf("got %d changes: %v", len(changes), err)
			}
			for _, pr := range changes {
				if tc.decision != "" && (len(pr.Reviews) != 1 || pr.Reviews[0].SubmittedAt.IsZero()) {
					t.Fatalf("approval time missing for %s", pr.Ref())
				}
				if len(pr.ReviewHistory) != 0 {
					t.Fatalf("inbox returned review history for %s", pr.Ref())
				}
			}
		})
	}
}

func TestFilteredApprovalsDoNotRequireOlderActivity(t *testing.T) {
	const mr = `{"id":"gid://gitlab/MergeRequest/1","iid":"1","targetProject":{"fullPath":"g/p"},
		"approved":true,"approvedBy":{"nodes":[{"username":"build","bot":true},{"username":"release"}]},
		"activity":{"pageInfo":{"hasPreviousPage":true,"startCursor":"older"}}}`
	for _, tc := range []struct {
		name    string
		include bool
		calls   int
	}{
		{"filtered", false, 1},
		{"included", true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := graphClient(t, tc.calls, func(req graphQLRequest) string {
				if req.Variables["before"] == "older" {
					return `{"data":{"mergeRequest":{"activity":{"nodes":[{"author":{"username":"build"},
						"createdAt":"2026-01-01T00:00:00Z","systemNoteMetadata":{"action":"approved"}}]}}}}`
				}
				return inboxPage(mr, "")
			})
			filter := triage.NewBotFilter(tc.include, []string{"release"})
			client.SkipReviewTime = filter.IsGitLabBot
			_, changes, err := client.ListOpenPRs(context.Background(), "", 0, nil)
			if err != nil || len(changes) != 1 {
				t.Fatalf("got %d changes: %v", len(changes), err)
			}
			reviews := changes[0].Reviews
			if len(reviews) != 2 || reviews[0].SubmittedAt.IsZero() == tc.include {
				t.Fatalf("unexpected raw approvals: %+v", reviews)
			}
		})
	}
}

func TestInboxBatches(t *testing.T) {
	for _, count := range []int{20, 100} {
		t.Run(strconv.Itoa(count), func(t *testing.T) {
			var loaded []int
			client := graphClient(t, count/20, func(req graphQLRequest) string {
				if !strings.Contains(req.Query, "authoredMergeRequests") ||
					strings.Contains(req.Query, "description") || strings.Contains(req.Query, "diffStats") {
					t.Error("expected a lightweight author query")
				}
				after, _ := req.Variables["after"].(string)
				start, _ := strconv.Atoi(after)
				if req.Variables["first"] != float64(20) || start >= count {
					t.Errorf("unexpected page: %v", req.Variables)
					return "{}"
				}
				var rows []string
				for i := start + 1; i <= start+20; i++ {
					rows = append(rows, fmt.Sprintf(`{"iid":"%d","targetProject":{"fullPath":"org/project"}}`, i))
				}
				next := ""
				if start+20 < count {
					next = strconv.Itoa(start + 20)
				}
				return inboxPage(strings.Join(rows, ","), next)
			})
			viewer, changes, err := client.ListOpenPRs(context.Background(), "", 0, func(n int) { loaded = append(loaded, n) })
			if err != nil || viewer.Login != "me" || len(changes) != count || changes[count-1].Number != count || len(loaded) != count/20 {
				t.Fatalf("viewer %q, %d changes, progress %v: %v", viewer.Login, len(changes), loaded, err)
			}
		})
	}
}

func TestReviewerFilterAndLimit(t *testing.T) {
	const first = `{"iid":"1","targetProject":{"fullPath":"group/sub/repo"}}`
	const other = `{"iid":"2","targetProject":{"fullPath":"other/repo"}}`
	for _, tc := range []struct {
		filter, project string
		first, calls    int
	}{
		{"group/sub/repo", "group/sub/repo", 1, 1},
		{"group/sub/REPO, group/other", "", mrPageSize, 2},
	} {
		t.Run(tc.filter, func(t *testing.T) {
			client := graphClient(t, tc.calls, func(req graphQLRequest) string {
				project, _ := req.Variables["project"].(string)
				if !strings.Contains(req.Query, "reviewRequestedMergeRequests") ||
					project != tc.project || req.Variables["first"] != float64(tc.first) {
					t.Errorf("unexpected reviewer query: %v", req.Variables)
				}
				if project == "" && req.Variables["after"] == nil {
					return inboxPage(other, "next")
				}
				return inboxPage(first, "unused")
			})
			_, changes, err := client.ListReviewRequestedPRs(context.Background(), tc.filter, 1, nil)
			if err != nil || len(changes) != 1 || changes[0].Number != 1 {
				t.Fatalf("filtered changes = %+v, %v", changes, err)
			}
		})
	}
}

func TestInboxQueryComplexity(t *testing.T) {
	client := graphClient(t, 3, func(req graphQLRequest) string {
		if req.Variables["first"] == float64(10) {
			return inboxPage("", "")
		}
		return `{"errors":[{"message":"Query exceeds max complexity"}]}`
	})
	if _, _, err := client.ListOpenPRs(context.Background(), "", 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, _, err := client.ListOpenPRs(context.Background(), "", 1, nil); !errors.Is(err, errQueryComplexity) {
		t.Fatalf("expected the complexity error at minimum page size, got %v", err)
	}
}

func TestMergeRequestState(t *testing.T) {
	const wantQuery = `query MergeRequestState($project: ID!, $iid: String!) {
  project(fullPath: $project) { mergeRequest(iid: $iid) { state } }
}`
	ref := MRRef{Project: "g/sub/p", IID: 12}
	for _, tt := range []struct{ state, want string }{
		{"opened", "OPENED"},
		{"merged", "MERGED"},
		{"closed", "CLOSED"},
	} {
		t.Run(tt.state, func(t *testing.T) {
			client := graphClient(t, 1, func(req graphQLRequest) string {
				if req.Query != wantQuery || len(req.Variables) != 2 ||
					req.Variables["project"] != "g/sub/p" || req.Variables["iid"] != "12" {
					t.Errorf("unexpected state query: %+v", req)
				}
				return fmt.Sprintf(`{"data":{"project":{"mergeRequest":{"state":%q}}}}`, tt.state)
			})
			if got, err := client.MergeRequestState(context.Background(), ref); got != tt.want || err != nil {
				t.Fatalf("MergeRequestState = (%q, %v), want (%q, nil)", got, err, tt.want)
			}
		})
	}
}

func TestMergeRequestStateUnavailable(t *testing.T) {
	for _, tt := range []struct{ name, body string }{
		{"inaccessible project", `{"data":{"project":null}}`},
		{"inaccessible merge request", `{"data":{"project":{"mergeRequest":null}}}`},
		{"missing state", `{"data":{"project":{"mergeRequest":{}}}}`},
		{"partial data", `{"data":{"project":{"mergeRequest":{"state":"closed"}}},"errors":[{"message":"synthetic-secret"}]}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client := graphClient(t, 1, func(graphQLRequest) string { return tt.body })
			got, err := client.MergeRequestState(context.Background(), MRRef{Project: "g/p", IID: 1})
			if got != "" || err == nil {
				t.Fatalf("MergeRequestState = (%q, %v), want an error without state", got, err)
			}
			if strings.Contains(err.Error(), "synthetic-secret") {
				t.Errorf("MergeRequestState error includes response details: %v", err)
			}
		})
	}
}

func TestMergeRequestStateRejectsInvalidRef(t *testing.T) {
	client := graphClient(t, 0, func(graphQLRequest) string { return "" })
	for _, ref := range []MRRef{{Project: "p", IID: 1}, {Project: "g/p"}} {
		if got, err := client.MergeRequestState(context.Background(), ref); got != "" || err == nil {
			t.Errorf("MergeRequestState(%v) = (%q, %v), want an error without state", ref, got, err)
		}
	}
}

func TestGetMergeRequest(t *testing.T) {
	client := graphClient(t, 1, func(req graphQLRequest) string {
		if req.Variables["project"] != "g/sub/p" || req.Variables["iid"] != "12" ||
			!strings.Contains(req.Query, "diffStats") || !strings.Contains(req.Query, "description") ||
			!strings.Contains(req.Query, "headPipeline { sha status path }") {
			t.Errorf("unexpected detail query: %v", req.Variables)
		}
		return `{"data":{"currentUser":{"username":"me"},"project":{"mergeRequest":{
			"iid":"12","title":"Change","description":"Details","webUrl":"https://example.org/g/sub/p/-/merge_requests/12",
			"targetProject":{"fullPath":"g/sub/p"},"sourceProject":{"fullPath":"me/fork"},"author":{"username":"me"},
			"state":"opened","draft":true,"detailedMergeStatus":"MERGEABLE","sourceBranch":"topic","targetBranch":"main",
			"diffHeadSha":"abc","commits":{"nodes":[{"sha":"abc","title":"Fix","author":{"username":"dev"},"committedDate":"2026-01-01T00:00:00Z"}]},
			"headPipeline":{"sha":"abc","status":"FAILED","path":"/g/sub/p/-/pipelines/8"},
			"diffStats":[{"path":"file.go","additions":3,"deletions":2}]
		}}}}`
	})
	viewer, pr, err := client.GetMergeRequest(context.Background(), MRRef{Project: "g/sub/p", IID: 12})
	want := review.Change{
		Platform: review.GitLab,
		Repo:     "g/sub/p", Number: 12, Title: "Change", Body: "Details", Author: "me",
		URL: "https://example.org/g/sub/p/-/merge_requests/12", State: "OPEN", IsDraft: true,
		HeadRepo: "me/fork", HeadRef: "topic", BaseRef: "main", HeadSHA: "abc",
		HeadCommitAuthor: "dev", HeadCommitTitle: "Fix", HeadCommitDate: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		CIState: "FAILURE", Mergeable: "MERGEABLE", ReviewDecision: "REVIEW_REQUIRED",
		PipelineURL:  client.baseURL + "/g/sub/p/-/pipelines/8",
		ChangedFiles: []string{"file.go"}, FileStats: []review.ChangedFile{{Path: "file.go", Additions: 3, Deletions: 2}},
	}
	if err != nil || viewer != "me" || !reflect.DeepEqual(pr, want) {
		t.Fatalf("viewer %q, merge request %+v, error %v", viewer, pr, err)
	}
}

func TestMergeRequestLinksExcludeStalePipeline(t *testing.T) {
	const mrURL = "https://gitlab.example.test/g/p/-/merge_requests/12"
	client := graphClient(t, 1, func(graphQLRequest) string {
		return `{"data":{"currentUser":{"username":"me"},"project":{"mergeRequest":{
			"iid":"12","targetProject":{"fullPath":"g/p"},"webUrl":"` + mrURL + `","diffHeadSha":"new",
			"headPipeline":{"sha":"old","status":"FAILED","path":"/g/p/-/pipelines/123"},
			"notes":{"nodes":[{"id":"gid://gitlab/Note/42","body":"check this"}]}
		}}}}`
	})
	_, mr, err := client.GetMergeRequest(context.Background(), MRRef{Project: "g/p", IID: 12})
	if err != nil || mr.PipelineURL != "" || mr.CIState != "UNKNOWN" || len(mr.Comments) != 1 || mr.Comments[0].URL != mrURL+"#note_42" {
		t.Fatalf("incorrect merge request links: %+v, %v", mr, err)
	}
}

func TestMergeRequestRejectsMalformedPipelinePath(t *testing.T) {
	for _, path := range []string{"other.example.test/pipeline", "//other.example.test/pipeline", "/group/invalid path"} {
		t.Run(path, func(t *testing.T) {
			client := graphClient(t, 1, func(graphQLRequest) string {
				return fmt.Sprintf(`{"data":{"currentUser":{"username":"me"},"project":{"mergeRequest":{
					"iid":"2","targetProject":{"fullPath":"g/p"},"diffHeadSha":"abc",
					"headPipeline":{"sha":"abc","status":"FAILED","path":%q}
				}}}}`, path)
			})
			_, mr, err := client.GetMergeRequest(context.Background(), MRRef{Project: "g/p", IID: 2})
			if err != nil || mr.PipelineURL != "" || mr.CIState != "FAILURE" {
				t.Fatalf("pipeline %q, state %q, error %v", mr.PipelineURL, mr.CIState, err)
			}
		})
	}
}

func TestInboxCompletesOnlyMissingConnections(t *testing.T) {
	const node = `{"id":"gid://gitlab/MergeRequest/123","iid":"9","targetProject":{"fullPath":"org/project"},
		"approved":true,"approvedBy":{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":"approvers"}},
		"reviewers":{"nodes":[],"pageInfo":{"hasNextPage":true,"endCursor":"reviewers"}},
		"activity":{"nodes":[{"author":{"username":"alice"},"createdAt":"2026-01-01T00:00:00Z","systemNoteMetadata":{"action":"approved"}}]},
		"notes":{"nodes":[{"id":"gid://gitlab/Note/1"}],"pageInfo":{"hasNextPage":true,"endCursor":"notes"}}}`
	client := graphClient(t, 4, func(req graphQLRequest) string {
		if req.Variables["after"] == nil {
			return inboxPage(node, "")
		}
		if req.Variables["id"] != "gid://gitlab/MergeRequest/123" {
			t.Error("wrong merge request ID for nested page")
		}
		var row string
		switch req.Variables["after"] {
		case "approvers":
			row = `{"username":"alice"}`
		case "reviewers":
			if strings.Contains(req.Query, "approvedAt") {
				t.Error("reviewer pagination requested unsupported approvedAt")
			}
			row = `{"username":"alice","mergeRequestInteraction":{"reviewState":"APPROVED"}}`
		case "notes":
			if !strings.Contains(req.Query, "ONLY_COMMENTS") || strings.Contains(req.Query, "systemNoteMetadata") {
				t.Error("comment pagination should only request comments")
			}
			row = `{"id":"gid://gitlab/Note/2","body":"Please update"}`
		default:
			t.Errorf("unexpected page: %v", req.Variables)
		}
		return `{"data":{"mergeRequest":{"page":{"nodes":[` + row + `]}}}}`
	})
	_, changes, err := client.ListOpenPRs(context.Background(), "", 0, nil)
	if err != nil || len(changes) != 1 {
		t.Fatalf("load nested pages: %v", err)
	}
	pr := changes[0]
	if len(pr.Comments) != 2 || pr.Comments[1].Body != "Please update" ||
		pr.ReviewDecision != "APPROVED" || len(pr.Reviews) != 1 || pr.Reviews[0].SubmittedAt.IsZero() {
		t.Fatalf("incomplete merge request: %+v", pr)
	}
}

func TestIncompleteMergeRequests(t *testing.T) {
	const node = `{"iid":"1","targetProject":{"fullPath":"g/p"},"notes":{"pageInfo":{"hasNextPage":true,"endCursor":"x"}}}`
	const pending = `{"iid":"1","id":"gid://gitlab/MergeRequest/1","targetProject":{"fullPath":"g/p"},
		"approvedBy":{"nodes":[{"username":"dev"}]},"activity":{"pageInfo":{"hasPreviousPage":true,"startCursor":"x"}}}`
	for _, tc := range []struct {
		name, response string
		calls          int
	}{
		{"missing user", `{"data":{"currentUser":null}}`, 1},
		{"missing identity", inboxPage(`{}`, ""), 1},
		{"missing nested page", inboxPage(node, ""), 2},
		{"missing activity page", inboxPage(pending, ""), 2},
		{"repeated cursor", inboxPage("", "same"), 2},
		{"empty cursor", `{"data":{"currentUser":{"username":"me","requests":{"pageInfo":{"hasNextPage":true}}}}}`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := graphClient(t, tc.calls, func(graphQLRequest) string { return tc.response })
			if _, got, err := client.ListOpenPRs(context.Background(), "", 0, nil); err == nil || got != nil {
				t.Fatalf("expected error without partial results, got %+v, %v", got, err)
			}
		})
	}
}

func TestInaccessibleMergeRequest(t *testing.T) {
	for _, response := range []string{`{"data":{}}`, `{"data":{"currentUser":{"username":"me"},"project":null}}`, `{"errors":[{"message":"private"}]}`} {
		client := graphClient(t, 1, func(graphQLRequest) string { return response })
		if _, _, err := client.GetMergeRequest(context.Background(), MRRef{Project: "g/p", IID: 1}); err == nil {
			t.Fatal("expected an error for an inaccessible merge request")
		}
	}
}

func TestInvalidProjectFilter(t *testing.T) {
	client := graphClient(t, 0, func(graphQLRequest) string { return "" })
	if _, _, err := client.ListOpenPRs(context.Background(), "g/p,group/../p", 0, nil); err == nil {
		t.Fatal("expected invalid project filter to be rejected before querying")
	}
}

func TestInboxProjectStars(t *testing.T) {
	for _, stars := range []bool{false, true} {
		client := graphClient(t, 1, func(req graphQLRequest) string {
			if req.Variables["stars"] != stars || !strings.Contains(req.Query, "starCount @include(if: $stars)") {
				t.Errorf("unexpected star selection: %v", req.Variables)
			}
			if stars {
				return inboxPage(`{"iid":"1","targetProject":{"fullPath":"g/p","starCount":125}}`, "")
			}
			return inboxPage(`{"iid":"1","targetProject":{"fullPath":"g/p"}}`, "")
		})
		client.IncludeStars = stars
		_, changes, err := client.ListOpenPRs(context.Background(), "", 0, nil)
		if err != nil || len(changes) != 1 || changes[0].Platform != review.GitLab || (changes[0].RepoStars == 125) != stars {
			t.Fatalf("stars=%v, changes=%+v, err=%v", stars, changes, err)
		}
	}
}

func TestCIChangedFilesChecksHead(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		want       []string
		wantErr    bool
	}{
		{"matching", `{"diffHeadSha":"abc","diffStats":[{"path":"main.go"}]}`, []string{"main.go"}, false},
		{"new commit", `{"diffHeadSha":"def","diffStats":[{"path":"main.go"}]}`, nil, true},
		{"unavailable", `{"diffHeadSha":"abc","diffStats":null}`, nil, false},
		{"empty", `{"diffHeadSha":"abc","diffStats":[]}`, []string{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := graphClient(t, 1, func(req graphQLRequest) string {
				if req.Variables["project"] != "g/sub/app" || req.Variables["iid"] != "7" || strings.Contains(req.Query, "notes") {
					t.Errorf("unexpected CI file query: %+v", req)
				}
				return `{"data":{"project":{"mergeRequest":` + tc.body + `}}}`
			})
			files, err := c.CIChangedFiles(context.Background(), MRRef{Project: "g/sub/app", IID: 7}, "abc")
			if (err != nil) != tc.wantErr || !reflect.DeepEqual(files, tc.want) {
				t.Fatalf("files %v, error %v", files, err)
			}
		})
	}
}

func TestMergeRequestStatusLightweight(t *testing.T) {
	c := graphClient(t, 1, func(req graphQLRequest) string {
		for _, field := range []string{"notes(", "description", "diffStats", "commits(", "activity:", "trace"} {
			if strings.Contains(req.Query, field) {
				t.Errorf("lightweight status requested %s", field)
			}
		}
		if req.Variables["project"] != "Group/Sub/p" || req.Variables["iid"] != "7" {
			t.Errorf("wrong lookup: %v", req.Variables)
		}
		return `{"data":{"currentUser":{"username":"me"},"project":{"mergeRequest":{
			"iid":"7","targetProject":{"fullPath":"Group/Sub/p"},"state":"merged","approved":true,
			"mergedAt":"2026-01-01T04:00:00Z","mergeUser":{"username":"dev"},
			"diffHeadSha":"abc","headPipeline":{"sha":"other","status":"SUCCESS"},
			"approvedBy":{"nodes":[{"username":"alice"}],"pageInfo":{"hasNextPage":true}},
			"reviewers":{"pageInfo":{"hasNextPage":true}}
		}}}}`
	})
	viewer, mr, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "Group/Sub/p", IID: 7}, false)
	if err != nil || viewer != "me" || mr.Ref() != "Group/Sub/p!7" || mr.State != "MERGED" || mr.MergedBy != "dev" || mr.MergedAt == nil {
		t.Fatalf("viewer=%q mr=%+v err=%v", viewer, mr, err)
	}
	if mr.ReviewDecision != "APPROVED" || mr.CIState != "UNKNOWN" || !mr.HistoryTruncated {
		t.Fatalf("incorrect approval, CI or truncation: %+v", mr)
	}
}

func TestMergeRequestStatusTimeline(t *testing.T) {
	c := graphClient(t, 2, func(req graphQLRequest) string {
		if strings.Contains(req.Query, "query More") {
			return `{"data":{"mergeRequest":{"page":{"nodes":[{"id":"gid://gitlab/Note/1","body":"Following up","author":{"username":"alice"}}]}}}}`
		}
		if !strings.Contains(req.Query, "ONLY_ACTIVITY") || strings.Contains(req.Query, "diffStats") {
			t.Errorf("unexpected timeline query: %s", req.Query)
		}
		return `{"data":{"currentUser":{"username":"me"},"project":{"mergeRequest":{
			"id":"x","iid":"1","targetProject":{"fullPath":"org/p"},"state":"opened","approved":true,
			"approvedBy":{"nodes":[{"username":"me"}]},"diffHeadSha":"abc",
			"activity":{"nodes":[{"author":{"username":"me"},"createdAt":"2026-01-01T10:00:00Z","systemNoteMetadata":{"action":"approved"}}]},
			"notes":{"pageInfo":{"hasNextPage":true,"endCursor":"next"}},
			"commits":{"nodes":[{"sha":"abc","committedDate":"2026-01-01T11:00:00Z","author":{"username":"alice"}}],"pageInfo":{"hasNextPage":true}}
		}}}}`
	})
	_, mr, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "org/p", IID: 1}, true)
	if err != nil || mr.State != "OPEN" || !mr.HistoryTruncated || len(mr.RecentCommits) != 1 || mr.RecentCommits[0].SHA != "abc" {
		t.Fatalf("unexpected commit history: %+v err=%v", mr, err)
	}
	if len(mr.Comments) != 1 || len(mr.Reviews) != 1 || mr.Reviews[0].SubmittedAt.Hour() != 10 {
		t.Fatalf("missing reviews or comments: %+v", mr)
	}
}

func TestStatusOlderGitLabOmitsUnsupportedDates(t *testing.T) {
	c := graphClient(t, 2, func(req graphQLRequest) string {
		if strings.Contains(req.Query, "mergedAt") {
			return `{"errors":[{"extensions":{"code":"undefinedField","fieldName":"mergedAt"}}]}`
		}
		if !strings.Contains(req.Query, "retried: false") {
			t.Error("retried jobs should be excluded")
		}
		return `{"data":{"currentUser":{"username":"me"},"project":{"mergeRequest":{
		  "iid":"1","targetProject":{"fullPath":"org/p"},"state":"merged","updatedAt":"2026-01-01T10:00:00Z",
		  "diffHeadSha":"abc","headPipeline":{"sha":"abc","status":"FAILED","jobs":{
		    "nodes":[{"name":"test"},{"name":"optional","allow_failure":true}],"pageInfo":{"hasNextPage":true}}}
		}}}}`
	})
	_, mr, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "org/p", IID: 1}, false)
	if err != nil || mr.State != "MERGED" || mr.MergedAt != nil || mr.UpdatedAt.IsZero() {
		t.Fatalf("fallback: %+v, error=%v", mr, err)
	}
	if !mr.ChecksTruncated || len(mr.Checks) != 1 || mr.Checks[0].Name != "test" {
		t.Fatalf("wrong job selection: %+v", mr.Checks)
	}
}

func TestStatusPermissionErrorDoesNotRetry(t *testing.T) {
	c := graphClient(t, 1, func(graphQLRequest) string {
		return `{"errors":[{"message":"denied","extensions":{"code":"forbidden"}}]}`
	})
	if _, _, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "org/p", IID: 1}, true); err == nil {
		t.Fatal("expected a permission error")
	}
}

func TestMergeRequestStatusReviewHistory(t *testing.T) {
	const activity = `"activity":{"nodes":[
		{"author":{"username":"dev"},"createdAt":"2026-01-01T09:00:00Z","systemNoteMetadata":{"action":"requested_changes"}},
		{"author":{"username":"dev"},"createdAt":"2026-01-01T10:00:00Z","systemNoteMetadata":{"action":"approved"}},
		{"author":{"username":"dev"},"createdAt":"2026-01-01T11:00:00Z","systemNoteMetadata":{"action":"unapproved"}},
		{"author":{"username":"dev"},"createdAt":"2026-01-01T12:00:00Z","systemNoteMetadata":{"action":"approved"}},
		{"author":{"username":"DEV"},"createdAt":"2026-01-01T12:00:00Z","systemNoteMetadata":{"action":"approved"}}
	],"pageInfo":{"hasPreviousPage":true,"startCursor":"older"}}`
	wantHistory := []struct {
		state string
		hour  int
	}{{"CHANGES_REQUESTED", 9}, {"APPROVED", 10}, {"APPROVED", 12}}
	for _, tc := range []struct {
		name, current, decision string
		reviews, history        int
	}{
		{"active approval", `"approved":true,"approvedBy":{"nodes":[{"username":"Dev"}]},`, "APPROVED", 1, 2},
		{"no active review", "", "REVIEW_REQUIRED", 0, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := graphClient(t, 1, func(graphQLRequest) string {
				return `{"data":{"currentUser":{"username":"owner"},"project":{"mergeRequest":{
					"iid":"1","targetProject":{"fullPath":"org/p"},"state":"opened","author":{"username":"owner"},
				` + tc.current + activity + `}}}}`
			})
			viewer, mr, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "org/p", IID: 1}, true)
			if err != nil || mr.ReviewDecision != tc.decision || len(mr.Reviews) != tc.reviews {
				t.Fatalf("current decision %q, reviews %+v, error %v", mr.ReviewDecision, mr.Reviews, err)
			}
			if len(mr.Reviews) > 0 && (mr.Reviews[0].State != "APPROVED" || mr.Reviews[0].SubmittedAt.Hour() != 12) {
				t.Fatalf("unexpected current approval: %+v", mr.Reviews[0])
			}
			if got := triage.Classify(mr, viewer, nil).EffectiveReview; got != tc.decision {
				t.Errorf("effective review = %q, want %q", got, tc.decision)
			}
			if !mr.HistoryTruncated || len(mr.ReviewHistory) != tc.history {
				t.Fatalf("history truncated = %t, reviews %+v", mr.HistoryTruncated, mr.ReviewHistory)
			}
			for i, want := range wantHistory[:tc.history] {
				r := mr.ReviewHistory[i]
				if r.State != want.state || r.SubmittedAt.Hour() != want.hour || r.Author == nil || r.Author.Login != "dev" {
					t.Errorf("historical review %d = %+v, want %s by dev at %02d:00", i, r, want.state, want.hour)
				}
			}
		})
	}
}

func TestMergeRequestStatusReviewHistoryIncludesLoadedPage(t *testing.T) {
	c := graphClient(t, 2, func(req graphQLRequest) string {
		if !strings.Contains(req.Query, "author { username bot } systemNoteMetadata") {
			t.Error("activity should identify bot authors")
		}
		if req.Variables["before"] == "older" {
			return `{"data":{"mergeRequest":{"activity":{"nodes":[
				{"author":{"username":"build","bot":true},"createdAt":"2026-01-01T09:00:00Z","systemNoteMetadata":{"action":"approved"}},
				{"author":{"username":"dev"},"createdAt":"2026-01-01T10:00:00Z","systemNoteMetadata":{"action":"approved"}}
			],"pageInfo":{"hasPreviousPage":true,"startCursor":"unused"}}}}}`
		}
		return `{"data":{"currentUser":{"username":"owner"},"project":{"mergeRequest":{
			"id":"gid://gitlab/MergeRequest/1","iid":"1","targetProject":{"fullPath":"org/p"},
			"approved":true,"approvedBy":{"nodes":[{"username":"dev"}]},
			"activity":{"nodes":[
				{"author":{"username":"alice"},"createdAt":"2026-01-01T11:00:00Z","systemNoteMetadata":{"action":"requested_changes"}}
			],"pageInfo":{"hasPreviousPage":true,"startCursor":"older"}}
		}}}}`
	})
	_, mr, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "org/p", IID: 1}, true)
	if err != nil || len(mr.Reviews) != 1 || mr.Reviews[0].SubmittedAt.Hour() != 10 {
		t.Fatalf("current reviews %+v, error %v", mr.Reviews, err)
	}
	if len(mr.ReviewHistory) != 2 || mr.ReviewHistory[0].State != "CHANGES_REQUESTED" || mr.ReviewHistory[1].State != "APPROVED" {
		t.Fatalf("missing reviews from loaded activity pages: %+v", mr.ReviewHistory)
	}
	if author := mr.ReviewHistory[1].Author; author == nil || author.Login != "build" || author.TypeName != "Bot" {
		t.Fatalf("incorrect bot author from activity: %+v", author)
	}
	got := triage.Classify(mr, mr.Author, nil)
	events, partial := triage.FeedbackTimeline(&got, nil)
	if !partial || len(events) != 2 || events[0].State != "APPROVED" || events[1].State != "CHANGES_REQUESTED" {
		t.Fatalf("unexpected timeline from paginated activities: %+v", events)
	}
}

func TestStatusReviewRoundTrip(t *testing.T) {
	c := graphClient(t, 2, func(req graphQLRequest) string {
		if req.Variables["before"] == "older" {
			return `{"data":{"mergeRequest":{"activity":{"nodes":[
				{"author":{"username":"dev"},"createdAt":"2026-01-01T01:00:00Z","systemNoteMetadata":{"action":"requested_changes"}},
				{"author":{"username":"dev"},"createdAt":"2026-01-01T03:00:00Z","systemNoteMetadata":{"action":"approved"}}
			]}}}}`
		}
		return `{"data":{"currentUser":{"username":"alice"},"project":{"mergeRequest":{
			"id":"gid://gitlab/MergeRequest/1","iid":"1","targetProject":{"fullPath":"org/p"},"author":{"username":"alice"},
			"approved":true,"approvedBy":{"nodes":[{"username":"dev"}]},
			"notes":{"nodes":[{"id":"gid://gitlab/Note/1","body":"Added tests","author":{"username":"alice"},"createdAt":"2026-01-01T02:00:00Z"}]},
			"activity":{"pageInfo":{"hasPreviousPage":true,"startCursor":"older"}}
		}}}}`
	})
	viewer, mr, err := c.GetMergeRequestStatus(context.Background(), MRRef{Project: "org/p", IID: 1}, true)
	if err != nil {
		t.Fatal(err)
	}
	got := triage.Classify(mr, viewer, nil)
	events, partial := triage.FeedbackTimeline(&got, nil)
	if partial || len(events) != 3 || events[0].State != "CHANGES_REQUESTED" || events[1].Kind != "author_comment" ||
		events[2].State != "APPROVED" || got.EffectiveReview != "APPROVED" || got.HasChangeRequest() {
		t.Fatalf("expected request, author reply and approval, got %+v (partial=%t)", events, partial)
	}
}

func TestStatusCommitsDoNotChangePackFeedback(t *testing.T) {
	c := graphClient(t, 2, func(req graphQLRequest) string {
		commits := `{"sha":"bbb","committedDate":"2026-01-01T03:00:00Z","author":{"username":"maintainer"}}`
		if strings.Contains(req.Query, "commits(first: 5)") {
			commits += `,{"sha":"aaa","committedDate":"2026-01-01T02:00:00Z","author":{"username":"alice"}}`
		}
		return `{"data":{"currentUser":{"username":"alice"},"project":{"mergeRequest":{
			"iid":"1","targetProject":{"fullPath":"org/p"},"state":"opened","author":{"username":"alice"},
			"diffHeadSha":"bbb","commits":{"nodes":[` + commits + `]},
			"notes":{"nodes":[{"id":"gid://gitlab/Note/1","createdAt":"2026-01-01T01:00:00Z",
				"body":"Please add tests","author":{"username":"dev"}}]}
		}}}}`
	})
	ctx, ref := context.Background(), MRRef{Project: "org/p", IID: 1}
	viewer, mr, err := c.GetMergeRequest(ctx, ref)
	if err != nil {
		t.Fatal(err)
	}
	pack := triage.Classify(mr, viewer, nil)
	_, mr, err = c.GetMergeRequestStatus(ctx, ref, true)
	if err != nil {
		t.Fatal(err)
	}
	status := triage.Classify(mr, mr.Author, nil)
	if pack.Bucket != triage.BucketActionRequired || status.Bucket != pack.Bucket ||
		!reflect.DeepEqual(pack.UnaddressedFeedback, status.UnaddressedFeedback) || status.NextAction(true) != "inspect_feedback" {
		t.Fatalf("pack %s, status %s: %+v", pack.Bucket, status.Bucket, status.UnaddressedFeedback)
	}
	events, partial := triage.FeedbackTimeline(&status, nil)
	if partial || len(events) != 3 || events[1].Author != "alice" || events[2].Author != "maintainer" {
		t.Fatalf("missing commit history: %+v", events)
	}
}
