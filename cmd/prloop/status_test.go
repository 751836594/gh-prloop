package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func (f *fakeService) GetPullRequestStatus(ctx context.Context, ref github.PRRef, timeline bool) (string, review.Change, error) {
	f.statusCalls = append(f.statusCalls, timeline)
	return f.GetPullRequest(ctx, ref)
}

func (s *fakeGitLabPack) GetMergeRequestStatus(ctx context.Context, ref gitlab.MRRef, timeline bool) (string, review.Change, error) {
	s.statusTimeline = timeline
	return s.GetMergeRequest(ctx, ref)
}

func statusFixture() review.Change {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return review.Change{
		Repo: "org/project", Number: 42, Author: "alice", Title: "Fix a configuration issue",
		URL: "https://github.com/org/project/pull/42", HeadSHA: strings.Repeat("a", 40),
		State: "MERGED", MergedAt: &at, MergedBy: "dev", UpdatedAt: at.Add(time.Hour),
		CIState: "SUCCESS", Mergeable: "UNKNOWN", Body: "Full description",
	}
}

func TestStatusMergedJSON(t *testing.T) {
	pr := statusFixture()
	pr.Comments = []review.Comment{{Author: &review.Author{Login: "dev"}, CreatedAt: pr.UpdatedAt, Body: "historical comment"}}
	for _, timeline := range []bool{false, true} {
		svc := &fakeService{viewer: "me", pr: pr}
		h := newTestHarness(svc, nil)
		args := []string{"status", pr.URL, "--json"}
		if timeline {
			args = append(args, "--timeline")
		}
		if code := h.app.run(context.Background(), args); code != 0 {
			t.Fatalf("status exit %d: %s", code, h.stderr)
		}
		var res statusResult
		if err := json.Unmarshal(h.stdout.Bytes(), &res); err != nil || len(res.Items) != 1 {
			t.Fatalf("JSON: %s (%v)", h.stdout, err)
		}
		checkMergedStatus(t, res, pr)
		row := res.Items[0]
		if !slices.Equal(svc.statusCalls, []bool{timeline}) || (len(row.FeedbackTimeline) == 1) != timeline {
			t.Fatalf("timeline=%v, status calls=%v, events=%v", timeline, svc.statusCalls, row.FeedbackTimeline)
		}
		if !timeline && h.stdout.Len() > 600 || strings.Contains(h.stdout.String(), pr.Body) {
			t.Fatalf("unexpected payload (%d bytes): %s", h.stdout.Len(), h.stdout)
		}
	}
}

func checkMergedStatus(t *testing.T, res statusResult, pr review.Change) {
	t.Helper()
	if res.SchemaVersion != 1 || res.Platform != "github" || res.Host != "github.com" ||
		res.Viewer != "me" || res.CheckedScope["source"] != "change" || res.Warnings == nil {
		t.Fatalf("unexpected response: %+v", res)
	}
	row := res.Items[0]
	if row.Ref != pr.Ref() || row.Author != pr.Author || row.State != "MERGED" || row.NextAction != "none" || row.Bucket != "" ||
		row.MergedAt == nil || !row.MergedAt.Equal(*pr.MergedAt) || row.MergedBy != "dev" || row.ClosedAt != nil {
		t.Fatalf("terminal status: %+v", row)
	}
}

func TestStatusReviewProgress(t *testing.T) {
	pr := statusFixture()
	at := *pr.MergedAt
	pr.State, pr.ReviewDecision = "OPEN", "CHANGES_REQUESTED"
	pr.Reviews = []review.Review{{Author: &review.Author{Login: "me"}, SubmittedAt: at, State: pr.ReviewDecision}}
	pr.Comments = []review.Comment{{Author: &review.Author{Login: pr.Author}, CreatedAt: pr.UpdatedAt, Body: "Fixed."}}
	row := changeStatus(pr, "me", "", triage.RoleAuthor, nil, true).Items[0]
	if row.Bucket != triage.BucketAwaitingReReview || row.NextAction != "wait_for_review" || row.MergedBy != "" ||
		row.EffectiveReview != "CHANGES_REQUESTED" || len(row.FeedbackTimeline) != 2 || row.FeedbackTimeline[1].Kind != "author_comment" {
		t.Fatalf("status should follow the author, not the viewer: %+v", row)
	}
	pr.CIState = "FAILURE"
	pr.Checks = []review.Check{{Name: "test", Conclusion: "FAILURE"}}
	pr.Comments = nil // Lightweight status has no author comment to infer progress from.
	row = changeStatus(pr, "me", "", triage.RoleAuthor, nil, false).Items[0]
	if row.Bucket != "" || row.NextAction != "inspect_ci" || !slices.Equal(row.FailingChecks, []string{"test"}) {
		t.Fatalf("lightweight CI status: %+v", row)
	}
}

func TestStatusReviewerRole(t *testing.T) {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	pr := review.Change{
		Repo: "org/project", Number: 42, Author: "alice", Title: "Preserve JSON null",
		URL: "https://github.com/org/project/pull/42", HeadSHA: strings.Repeat("a", 40),
		State: "OPEN", UpdatedAt: base.Add(2 * time.Minute), CIState: "SUCCESS", Mergeable: "MERGEABLE",
		ReviewDecision: "REVIEW_REQUIRED",
		RecentCommits:  []review.Commit{{SHA: "12345678", AuthorLogin: "alice", CommittedDate: base}},
		Reviews:        []review.Review{{Author: &review.Author{Login: "me"}, State: "COMMENTED", SubmittedAt: base.Add(time.Minute), Body: "Looks good."}},
	}

	h := newTestHarness(&fakeService{viewer: "me", pr: pr}, nil)
	var res statusResult
	if err := json.Unmarshal([]byte(h.followUp(t, "status", pr.Ref(), "--role", "reviewer", "--timeline", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	row := res.Items[0]
	if res.CheckedScope["role"] != "reviewer" || row.Author != "alice" || row.Bucket != triage.BucketAwaitingReReview || row.NextAction != "none" {
		t.Fatalf("reviewed PR should wait on author in reviewer mode: scope=%+v row=%+v", res.CheckedScope, row)
	}

	// Lightweight reviewer status without --timeline skips guessing review action when CI is green.
	res = statusResult{}
	if err := json.Unmarshal([]byte(h.followUp(t, "status", pr.Ref(), "--role", "reviewer", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	if res.CheckedScope["role"] != "reviewer" || res.Items[0].Bucket != "" || res.Items[0].NextAction != "" {
		t.Fatalf("lightweight reviewer status should omit bucket and nextAction: %+v", res)
	}

	// Author pushes after viewer's review -> reviewer action required.
	pr.RecentCommits = append(pr.RecentCommits, review.Commit{SHA: "abcdef01", AuthorLogin: "alice", CommittedDate: base.Add(3 * time.Minute)})
	h = newTestHarness(&fakeService{viewer: "me", pr: pr}, nil)
	res = statusResult{}
	if err := json.Unmarshal([]byte(h.followUp(t, "status", pr.Ref(), "--role", "reviewer", "--timeline", "--json")), &res); err != nil {
		t.Fatal(err)
	}
	if res.Items[0].Bucket != triage.BucketActionRequired || res.Items[0].NextAction != "review" {
		t.Fatalf("author push after review should require reviewer action: %+v", res.Items[0])
	}
	assertContainsAll(t, h.followUp(t, "status", pr.Ref(), "--role", "reviewer", "--timeline", "--no-color"), "Review the latest changes")
	assertContainsAll(t, h.followUp(t, "status", pr.Ref(), "--role", "reviewer", "--timeline", "--lang=zh", "--no-color"), "评审最新改动")
}

func TestStatusGitLab(t *testing.T) {
	dir := t.TempDir()
	const host = "gitlab.example.org:8443"
	if err := config.SaveConfig(dir, config.Config{GitLabHost: host}); err != nil {
		t.Fatal(err)
	}
	svc := &fakeGitLabPack{mr: review.Change{Platform: review.GitLab, State: "CLOSED", UpdatedAt: time.Unix(300, 0), CIState: "UNKNOWN"}}
	h := gitLabPackHarness(svc)
	h.app.configDir = func() (string, error) { return dir, nil }
	for _, ref := range []string{"g/sub/p!8", "https://" + host + "/g/sub/p/-/merge_requests/8"} {
		h.stdout.Reset()
		if code := h.app.run(context.Background(), []string{"status", "--platform", "auto", ref, "--timeline", "--json"}); code != 0 {
			t.Fatalf("status exit %d: %s", code, h.stderr)
		}
		var res statusResult
		if err := json.Unmarshal(h.stdout.Bytes(), &res); err != nil || res.Platform != review.GitLab || res.Host != host ||
			len(res.Items) != 1 || res.Items[0].Ref != "g/sub/p!8" || res.Items[0].ClosedAt != nil ||
			!slices.Contains(res.Warnings, "close_time_unavailable") || !svc.statusTimeline {
			t.Fatalf("status: %s (%v)", h.stdout, err)
		}
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"status", "g/sub/p!8", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatal(h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "已关闭", "无法获取关闭时间")
	if svc.statusTimeline || svc.diffCalls+svc.pipelineCalls+svc.traceCalls+svc.jobCalls+svc.fileCalls != 0 {
		t.Error("unexpected detail, diff or CI requests")
	}
}

func TestStatusCurrentBranchIsReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("not JSON"), 0o600); err != nil {
		t.Fatal(err)
	}
	pr := statusFixture()
	h := newTestHarness(&fakeService{pr: pr}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.currentPR = func(context.Context, githubService) (github.PRRef, error) { return github.ParsePRRef(pr.Ref()) }
	if code := h.app.run(context.Background(), []string{"status", "--no-color"}); code != 0 || h.stderr.Len() > 0 {
		t.Fatalf("current branch: %d %s", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), pr.Ref(), "MERGED", "2026-01-01T12:00:00Z", "dev")
	if data, err := os.ReadFile(path); err != nil || string(data) != "not JSON" {
		t.Fatal("modified state")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 1 {
		t.Fatal("unexpected local files")
	}
}

func TestStatusErrors(t *testing.T) {
	for _, tc := range []struct {
		args string
		code int
	}{
		{"a/b#1 a/b#2", 2}, {"a/b!3 --platform github", 2}, {"a/b#1 --platform gitlab", 2},
		{"--platform=", 2}, {"--role=owner org/p#1", 2}, {"a/b#1 --lang invalid", 2}, {"bad", 2}, {"https://other.test/g/p/-/merge_requests/7", 2},
		{"", 1}, {"org/p#42", 1},
	} {
		h := newTestHarness(&fakeService{err: errors.New("cannot read PR")}, nil)
		code := h.app.run(context.Background(), append([]string{"status"}, strings.Fields(tc.args)...))
		if code != tc.code || h.stdout.Len() > 0 || h.stderr.Len() == 0 || strings.Contains(h.stderr.String(), "merged") {
			t.Errorf("%q: exit %d, out=%s err=%s", tc.args, code, h.stdout, h.stderr)
		}
	}
}

func TestStatusRejectsForeignPRBeforeAuthentication(t *testing.T) {
	h := newTestHarness(nil, nil)
	h.app.service = func(context.Context) (githubService, error) {
		t.Fatal("looked up credentials for an unsupported host")
		return nil, nil
	}
	for _, host := range []string{"enterprise.example.org", "github.com:8443"} {
		args := []string{"status", "https://" + host + "/org/project/pull/42", "--platform=auto", "--json"}
		if code := h.app.run(context.Background(), args); code != 2 || h.stdout.Len() != 0 {
			t.Errorf("%s: exit %d, output %q", host, code, h.stdout)
		}
	}
}

func TestStatusIndividualRequestWithFailingCI(t *testing.T) {
	at := time.Unix(60, 0).UTC()
	pr := review.Change{State: "OPEN", Author: "alice", CIState: "FAILURE", Reviews: []review.Review{
		{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED", SubmittedAt: at},
	}}
	h := newTestHarness(&fakeService{viewer: "dev", pr: pr}, nil)
	var res statusResult
	out := h.followUp(t, "status", "org/project#42", "--json")
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	row := res.Items[0]
	if row.ChangesRequestedAt == nil || !row.ChangesRequestedAt.Equal(at) || row.NextAction != "inspect_ci" ||
		row.EffectiveReview != "NONE" || row.ReviewDecision != "" || row.Bucket != "" {
		t.Fatalf("lost personal request or conflated it with the overall decision: %s", out)
	}
	assertContainsAll(t, h.followUp(t, "status", "org/project#42", "--lang=zh"), "有评审人要求修改", "排查失败的检查")
}

func TestStatusGitHubAttribution(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Query string }
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || !strings.Contains(strings.Join(strings.Fields(req.Query), " "), "nodes { id isResolved") {
			t.Error("missing GitHub review thread ID")
		}
		_, _ = io.WriteString(w, `{"data":{"viewer":{"login":"dev"},"repository":{"pullRequest":{
			"number":42,"state":"OPEN","author":null,"repository":{"nameWithOwner":"org/project"},
			"recentCommits":{"nodes":[{"commit":{"oid":"abc12345","committedDate":"2026-01-01T01:00:00Z",
				"author":{"user":{"login":"contrib"}},"committer":{"user":{"login":"maintainer"}}}}]},
			"comments":{"nodes":[{"author":{"login":"dev"},"body":"Please check.","createdAt":"2026-01-01T02:00:00Z"}]},
			"reviewThreads":{"nodes":[{"id":"thread-1","comments":{"nodes":[
				{"author":{"login":"dev"},"body":"Missing test","createdAt":"2026-01-01T03:00:00Z"}
			]}}]}
		}}}}`)
	}))
	defer srv.Close()
	client := github.NewClientWithEndpoints("test", srv.URL, srv.URL, srv.Client())
	h := newTestHarness(client, nil)
	var result statusResult
	out := h.followUp(t, "status", "org/project#42", "--timeline", "--json")
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	events := result.Items[0].FeedbackTimeline
	if len(events) != 3 || events[0].Author != "contrib" || events[1].Kind != "comment" || events[1].Author != "dev" ||
		events[2].DiscussionID != "thread-1" {
		t.Fatalf("misattributed events: %+v", events)
	}
	viewer, pr, err := client.GetPullRequest(context.Background(), github.PRRef{Owner: "org", Repo: "project", Number: 42})
	if err != nil || pr.Author != viewer || pr.RecentCommits[0].AuthorLogin != "maintainer" || pr.ReviewThreads[0].DiscussionID != "" {
		t.Fatalf("legacy PR attribution changed: %v %+v", err, pr)
	}
}

func TestStatusSameLineDiscussions(t *testing.T) {
	at := time.Unix(60, 0)
	dev := &review.Author{Login: "dev"}
	line := 10
	mr := review.Change{Platform: review.GitLab, State: "OPEN", Author: "alice", ReviewThreads: []review.Thread{
		{DiscussionID: "a", Path: "server.go", Line: &line, DiffSide: "old", Comments: []review.Comment{
			{Author: dev, CreatedAt: at, Body: "Check the error."},
			{Author: &review.Author{Login: "alice"}, CreatedAt: at.Add(2 * time.Minute), Body: "Done."},
		}},
		{DiscussionID: "b", Path: "server.go", Line: &line, DiffSide: "new", Comments: []review.Comment{
			{Author: dev, CreatedAt: at.Add(time.Minute), Body: "Add a test."},
		}},
	}}
	h := gitLabPackHarness(&fakeGitLabPack{mr: mr})
	out := h.followUp(t, "status", "g/p!1", "--timeline", "--json")
	var res statusResult
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatal(err)
	}
	events := res.Items[0].FeedbackTimeline
	if len(events) != 3 || events[0].DiscussionID != "a" || events[1].DiscussionID != "b" ||
		events[2].Kind != "author_comment" || events[2].DiscussionID != "a" || events[2].DiffSide != "old" {
		t.Fatalf("lost reply attribution: %s", out)
	}
}

func TestStatusThreadEvidence(t *testing.T) {
	line := 42
	at := time.Unix(60, 0)
	dev := &review.Author{Login: "dev"}
	pr := review.Change{State: "OPEN", Author: "alice", ReviewThreads: []review.Thread{
		{Path: "a.go", Line: &line, IsResolved: true, IsOutdated: true, Comments: []review.Comment{
			{Author: dev, Body: "Old feedback", CreatedAt: at},
			{Author: &review.Author{Login: "alice"}, Body: "Done", CreatedAt: at.Add(time.Minute)},
		}},
		{Path: "a.go", Comments: []review.Comment{{Author: dev, Body: "Still open", CreatedAt: at.Add(2 * time.Minute)}}},
	}}
	h := newTestHarness(&fakeService{pr: pr}, nil)
	out := h.followUp(t, "status", "org/project#42", "--timeline", "--json")
	assertContainsAll(t, out, `"line":42`, `"resolved":true`, `"outdated":true`, `"resolved":false`, `"outdated":false`)
	assertContainsAll(t, h.followUp(t, "status", "org/project#42", "--timeline", "--lang=zh"), "已解决", "已过时", "a.go:42", "作者留言")
}

func BenchmarkStatusJSON(b *testing.B) {
	pr := statusFixture()
	a := app{stdout: io.Discard}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if code := a.encodeJSON(changeStatus(pr, "me", "", triage.RoleAuthor, nil, false), ""); code != 0 {
			b.Fatal(code)
		}
	}
}
