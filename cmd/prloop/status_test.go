package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

func (f *fakeService) GetPullRequestStatus(ctx context.Context, ref github.PRRef) (string, review.Change, error) {
	f.statusCalls++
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
		wantCalls := 1
		if timeline {
			wantCalls = 0
		}
		if svc.statusCalls != wantCalls || (len(row.FeedbackTimeline) == 1) != timeline {
			t.Fatalf("timeline=%v, status calls=%d, events=%v", timeline, svc.statusCalls, row.FeedbackTimeline)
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
	if row.Ref != pr.Ref() || row.State != "MERGED" || row.NextAction != "none" || row.Bucket != "" ||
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
	row := changeStatus(pr, "me", "", nil, true).Items[0]
	if row.Bucket != triage.BucketAwaitingReReview || row.NextAction != "wait_for_review" || row.MergedBy != "" ||
		row.EffectiveReview != "CHANGES_REQUESTED" || len(row.FeedbackTimeline) != 2 || row.FeedbackTimeline[1].Kind != "author_comment" {
		t.Fatalf("status should follow the author, not the viewer: %+v", row)
	}
	pr.CIState = "FAILURE"
	pr.Checks = []review.Check{{Name: "test", Conclusion: "FAILURE"}}
	pr.Comments = nil // Lightweight status has no author comment to infer progress from.
	row = changeStatus(pr, "me", "", nil, false).Items[0]
	if row.Bucket != "" || row.NextAction != "inspect_ci" || !slices.Equal(row.FailingChecks, []string{"test"}) {
		t.Fatalf("lightweight CI status: %+v", row)
	}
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
		{"--platform=", 2}, {"a/b#1 --lang invalid", 2}, {"bad", 2}, {"https://other.test/g/p/-/merge_requests/7", 2},
		{"", 1}, {"org/p#42", 1},
	} {
		h := newTestHarness(&fakeService{err: errors.New("cannot read PR")}, nil)
		code := h.app.run(context.Background(), append([]string{"status"}, strings.Fields(tc.args)...))
		if code != tc.code || h.stdout.Len() > 0 || h.stderr.Len() == 0 || strings.Contains(h.stderr.String(), "merged") {
			t.Errorf("%q: exit %d, out=%s err=%s", tc.args, code, h.stdout, h.stderr)
		}
	}
}

func BenchmarkStatusJSON(b *testing.B) {
	pr := statusFixture()
	a := app{stdout: io.Discard}
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		if code := a.encodeJSON(changeStatus(pr, "me", "", nil, false), ""); code != 0 {
			b.Fatal(code)
		}
	}
}
