package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

type countedGitHubCI struct {
	*fakeService
	detailCalls atomic.Int32
	logCalls    atomic.Int32
	listedRepo  string
	listedLimit int
}

func (s *countedGitHubCI) GetPullRequestStatus(ctx context.Context, ref github.PRRef, timeline bool) (viewer string, pr review.Change, err error) {
	if !timeline {
		return "", review.Change{}, errors.New("CI needs the full PR query")
	}
	s.detailCalls.Add(1)
	return s.GetPullRequest(ctx, ref)
}

func (s *countedGitHubCI) FetchJobLog(ctx context.Context, owner, repo string, id int64) (string, error) {
	s.logCalls.Add(1)
	return s.fakeService.FetchJobLog(ctx, owner, repo, id)
}

func (s *countedGitHubCI) ListOpenPRs(ctx context.Context, repo string, limit int, progress func(int)) (viewer review.Viewer, prs []review.Change, err error) {
	s.listedRepo, s.listedLimit = repo, limit
	return s.fakeService.ListOpenPRs(ctx, repo, limit, progress)
}

func (h testHarness) compactCI(t *testing.T, wantCode int, args ...string) ciCompactReport {
	t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	args = append([]string{"ci", "--json", "--compact"}, args...)
	if code := h.app.run(context.Background(), args); code != wantCode {
		t.Fatalf("%v: exit %d, want %d: %s", args, code, wantCode, h.stderr)
	}
	var r ciCompactReport
	if err := json.Unmarshal(h.stdout.Bytes(), &r); err != nil || strings.Count(h.stdout.String(), "\n") != 1 {
		t.Fatalf("expected one JSON line, got %q (%v)", h.stdout.String(), err)
	}
	if r.SchemaVersion != 1 || r.Items == nil || r.Groups == nil || r.Warnings == nil {
		t.Fatalf("missing compact metadata or arrays: %s", h.stdout)
	}
	return r
}

func TestCICompactValidation(t *testing.T) {
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) {
		t.Fatal("invalid flags reached config or network handling")
		return "", nil
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"org/app#1", "--compact"}, "--compact requires --json"},
		{[]string{"--json", "--compact", "--rerun-flakes", "org/app#1"}, "--compact cannot be combined with --rerun-flakes"},
		{[]string{"--platform=gitlab", "--failed", "--json", "--compact", "--rerun-flakes", "--dry-run"}, "--compact cannot be combined with --rerun-flakes"},
	} {
		h.stderr.Reset()
		code := h.app.run(context.Background(), append([]string{"ci"}, tc.args...))
		if code != 2 || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), tc.want) {
			t.Errorf("%v: exit=%d, stdout=%q, stderr=%q", tc.args, code, h.stdout, h.stderr)
		}
	}
}

func addCIReviewProgress(change *review.Change) {
	at := time.Unix(100, 0).UTC()
	maintainer := &review.Author{Login: "me", TypeName: "User"}
	change.Author = "contributor"
	change.ReviewDecision = "CHANGES_REQUESTED"
	change.Reviews = []review.Review{{Author: maintainer, State: "CHANGES_REQUESTED", Body: "Fix the test", SubmittedAt: at}}
	change.Comments = []review.Comment{
		{Author: &review.Author{Login: change.Author, TypeName: "User"}, Body: "Updated the test", CreatedAt: at.Add(time.Second)},
		{Author: maintainer, Body: "Please cover this branch too", CreatedAt: at.Add(2 * time.Second)},
	}
}

func checkCIReviewProgress(t *testing.T, r ciCompactReport, ref string) {
	t.Helper()
	if r.Viewer != "me" || len(r.Items) == 0 {
		t.Fatalf("wrong CI result source: %+v", r)
	}
	item := r.Items[0]
	if item.Ref != ref || item.Author != "contributor" || item.ChangesRequestedAt == nil || item.AuthorCommentAt == nil ||
		item.Bucket != triage.BucketActionRequired || item.FeedbackCount != 1 || item.LatestFeedback == nil ||
		item.LatestFeedback.Excerpt != "Please cover this branch too" || item.NextAction != "inspect_ci" || item.Error != "" {
		t.Fatalf("lost author-side review/CI evidence: %+v", item)
	}
}

func TestCICompactGitHubChanges(t *testing.T) {
	pr := review.Change{
		Repo: "org/app", Number: 1, State: "OPEN", HeadSHA: "abc123", CIState: "FAILURE", ChangedFiles: []string{"main.go"},
		URL: "https://github.com/org/app/pull/1", Checks: []review.Check{{Name: "unit", JobID: 11, Conclusion: "FAILURE"}},
	}
	addCIReviewProgress(&pr)
	merged := pr
	merged.Number, merged.State, merged.CIState, merged.Checks = 2, "MERGED", "SUCCESS", nil
	svc := &countedGitHubCI{fakeService: &fakeService{
		viewer: "me", prsByRef: map[string]review.Change{"org/app#1": pr, "org/app#2": merged},
		prErrByRef: map[string]error{"org/app#9": errors.New("pull request unavailable")},
		jobLogs:    map[int64]string{11: "--- FAIL: TestConfig (0.1s)\nmain.go:23: expected nil\n"},
	}}
	h := newTestHarness(svc, nil)
	h.app.currentPR = func(context.Context, githubService) (github.PRRef, error) {
		return github.PRRef{Owner: "org", Repo: "app", Number: 1}, nil
	}
	for _, args := range [][]string{{"org/app#1"}, nil} {
		r := h.compactCI(t, 0, args...)
		if r.Platform != "github" || r.Host != "github.com" || r.CheckedScope.Source != "change" || len(r.Items) != 1 ||
			len(r.Groups) != 1 || r.Groups[0].Signature != "TestConfig" || len(r.Warnings) != 0 {
			t.Fatalf("unexpected single-change report: %s", h.stdout)
		}
		checkCIReviewProgress(t, r, "org/app#1")
	}
	checkCompactGitHubBatch(t, h)
	if svc.detailCalls.Load() != 5 || svc.logCalls.Load() != 3 || svc.listCalls != 0 || len(svc.statusCalls) != 0 {
		t.Fatalf("unexpected CI requests: details=%d logs=%d list=%d status=%v", svc.detailCalls.Load(), svc.logCalls.Load(), svc.listCalls, svc.statusCalls)
	}
}

func checkCompactGitHubBatch(t *testing.T, h testHarness) {
	t.Helper()
	r := h.compactCI(t, 1, "org/app#9", "org/app#2", "org/app#1", "org/app#1", "--summary")
	if len(r.Items) != 3 || r.Items[0].Ref != "org/app#9" || r.Items[0].Error != "pull request unavailable" ||
		r.Items[2].Ref != "org/app#1" || len(r.Items[2].Diagnoses) != 1 || len(r.Groups) != 1 ||
		!slices.Contains(r.Warnings, ciDiagnosisIncomplete) {
		t.Fatalf("lost partial failure, order or grouping: %s", h.stdout)
	}
	end := r.Items[1]
	if end.Ref != "org/app#2" || end.State != "MERGED" || end.NextAction != "none" || end.Bucket != "" || end.Error != "" ||
		end.Diagnoses == nil || len(end.Diagnoses) != 0 || end.LatestFeedback != nil || end.ChangesRequestedAt != nil {
		t.Fatalf("incorrect terminal change: %+v", end)
	}
}

func TestCICompactGitHubFailed(t *testing.T) {
	pr := review.Change{
		Repo: "org/app", Number: 1, State: "OPEN", Author: "me", ReviewDecision: "APPROVED", CIState: "FAILURE",
		ChangedFiles: []string{"main.go"}, Checks: []review.Check{{Name: "unit", JobID: 11, Conclusion: "FAILURE"}},
	}
	other := pr
	other.Number, other.Checks = 2, []review.Check{{Name: "unit", JobID: 12, Conclusion: "FAILURE"}}
	svc := &countedGitHubCI{fakeService: &fakeService{
		viewer: "me", openPRs: []review.Change{pr, other},
		prsByRef: map[string]review.Change{"org/app#1": pr, "org/app#2": other},
		jobLogs: map[int64]string{
			11: "--- FAIL: TestConfig (0.1s)\nmain.go:23: expected nil\nError: Authorization: Bearer ghp_fixtureonly\n",
			12: "--- FAIL: TestRetry (0.1s)\ncontext deadline exceeded\n",
		},
	}}
	dir := t.TempDir()
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	args := []string{"--failed", "--summary", "--repo=org/app", "--limit=2", "--cache=1h"}
	r := h.compactCI(t, 0, append(slices.Clone(args), "--bucket=approved_ci_fail")...)
	checkCompactGitHubFailureGroups(t, r)
	if h.stdout.Len() > 8<<10 || strings.Contains(h.stdout.String(), "ghp_fixtureonly") {
		t.Fatalf("compact CI budget or log redaction failed (%d bytes)", h.stdout.Len())
	}
	delete(svc.jobLogs, 12)
	r = h.compactCI(t, 0, args...)
	if !r.CheckedScope.FromCache || !slices.Equal(r.CheckedScope.Buckets, allBucketsOrdered[:4]) || len(r.Items) != 2 ||
		len(r.Items[1].Diagnoses) != 1 || r.Items[1].Diagnoses[0].Classification != triage.CIUnknown ||
		!slices.Contains(r.Warnings, ciDiagnosisIncomplete) {
		t.Fatalf("missing warning or default buckets: %s", h.stdout)
	}
	r = h.compactCI(t, 0, append(slices.Clone(args), "--bucket=ci_failed")...)
	checkCompactCIEmptyCacheScan(t, r)
	svc.prErrByRef = map[string]error{"org/app#2": errors.New("pull request unavailable")}
	pr.HistoryTruncated, pr.ChecksTruncated = true, true
	svc.prsByRef["org/app#1"] = pr
	r = h.compactCI(t, 1, args...)
	if len(r.Items) != 2 || r.Items[0].Error != "" || r.Items[1].Error != "pull request unavailable" || len(r.Groups) != 1 ||
		!slices.Equal(r.Warnings, []string{"history_incomplete", "checks_incomplete", ciDiagnosisIncomplete}) {
		t.Fatalf("lost partial fetch failure or incomplete history warnings: %s", h.stdout)
	}
	calls := []int{svc.listCalls, int(svc.detailCalls.Load()), int(svc.logCalls.Load())}
	if !slices.Equal(calls, []int{1, 6, 5}) || svc.listedRepo != "org/app" || svc.listedLimit != 2 {
		t.Fatalf("scope filters were lost or extra queries were made: list=%d details=%d jobs=%d", svc.listCalls, svc.detailCalls.Load(), svc.logCalls.Load())
	}
	checkCIFailedJSONMatchesCompact(t, h, 1, r, args...)
}

func checkCompactGitHubFailureGroups(t *testing.T, r ciCompactReport) {
	t.Helper()
	scope := r.CheckedScope
	if scope.Source != "authored_open" || scope.Repo != "org/app" || scope.Limit != 2 || scope.FromCache || scope.Fetched != 2 ||
		!slices.Equal(scope.Buckets, []triage.Bucket{triage.BucketApprovedCIFail}) || r.Viewer != "me" || len(r.Items) != 2 || len(r.Warnings) != 0 {
		t.Fatalf("wrong GitHub failed scan: %+v", r)
	}
	first := []triage.CIFailureItem{{PR: "org/app#1", CheckName: "unit", JobID: 11}}
	second := []triage.CIFailureItem{{PR: "org/app#2", CheckName: "unit", JobID: 12}}
	if len(r.Groups) != 2 || r.Groups[0].Signature != "TestConfig" || r.Groups[1].Signature != "TestRetry" ||
		!slices.Equal(r.Groups[0].Items, first) || !slices.Equal(r.Groups[1].Items, second) {
		t.Fatalf("lost root-cause grouping or membership: %+v", r.Groups)
	}
}

func checkCompactCIEmptyCacheScan(t *testing.T, r ciCompactReport) {
	t.Helper()
	if !r.CheckedScope.FromCache || r.CheckedScope.Returned != 0 || len(r.Items) != 0 || len(r.Groups) != 0 || len(r.Warnings) != 0 || r.Viewer != "me" {
		t.Fatalf("wrong empty cached scan: %+v", r)
	}
}

func addCIReviewComment(pr *review.Change) {
	pr.Comments = []review.Comment{{
		Author:    &review.Author{Login: "reviewer", TypeName: "User"},
		Body:      "Please update the tests",
		CreatedAt: pr.HeadCommitDate.Add(time.Second),
	}}
}

func TestCICompactGitHubFailedWithFeedbackOrConflict(t *testing.T) {
	svc := &countedGitHubCI{fakeService: newCIFailedScanService()}
	h := newTestHarness(svc, nil)
	r := h.compactCI(t, 0, "--failed")
	checkCompactFailures(t, r, map[string]triage.Bucket{
		"org/repo#12": triage.BucketApprovedCIFail,
		"org/repo#13": triage.BucketActionRequired,
		"org/repo#14": triage.BucketConflicting,
	})
	if svc.detailCalls.Load() != 3 || svc.logCalls.Load() != 3 {
		t.Fatalf("unexpected requests: details=%d logs=%d", svc.detailCalls.Load(), svc.logCalls.Load())
	}
}

func checkCompactFailures(t *testing.T, r ciCompactReport, want map[string]triage.Bucket) {
	t.Helper()
	got := make(map[string]triage.Bucket)
	for _, item := range r.Items {
		if len(item.Diagnoses) != 1 || item.Error != "" {
			t.Fatalf("missing diagnosis: %+v", item)
		}
		got[item.Ref] = item.Bucket
	}
	if !maps.Equal(got, want) || r.CheckedScope.Returned != len(want) || len(r.Items) != len(want) || len(r.Groups) == 0 {
		t.Fatalf("expected grouped failures for %v, got %+v", want, r)
	}
}

func TestCICompactFailedWithoutCheckDetails(t *testing.T) {
	pr := review.Change{Repo: "org/app", Number: 1, State: "OPEN", Author: "me", CIState: "ERROR", Mergeable: "CONFLICTING"}
	h := newTestHarness(&fakeService{viewer: "me", openPRs: []review.Change{pr}, pr: pr}, nil)
	r := h.compactCI(t, 0, "--failed")
	if len(r.Items) != 1 || r.Items[0].CIState != "ERROR" || len(r.Groups) != 0 || !slices.Contains(r.Warnings, ciDiagnosisIncomplete) {
		t.Fatalf("missing CI error or incomplete diagnostics warning: %+v", r)
	}
}

func TestCICompactRechecksGitHubCandidates(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	pr.Author, pr.CIState = "me", "FAILURE"
	pr.Checks = []review.Check{{Name: "unit", JobID: 7, Conclusion: "FAILURE"}}
	svc := &countedGitHubCI{fakeService: &fakeService{
		viewer: "me", openPRs: []review.Change{pr}, pr: pr, jobLogs: map[int64]string{7: "--- FAIL: TestBuild"},
	}}
	h := newTestHarness(svc, nil)
	dir := t.TempDir()
	if err := config.SaveConfig(dir, config.Config{ExcludeDrafts: true}); err != nil {
		t.Fatal(err)
	}
	h.app.configDir = func() (string, error) { return dir, nil }
	args := []string{"--failed", "--cache=1h"}
	bucketArgs := append(slices.Clone(args), "--bucket=CI_FAILED")
	r := h.compactCI(t, 0, bucketArgs...)
	checkCompactFailures(t, r, map[string]triage.Bucket{pr.Ref(): triage.BucketCIFailed})
	if r.CheckedScope.FromCache {
		t.Fatal("initial scan used cached candidates")
	}
	for _, tc := range []struct {
		name   string
		update func(*review.Change)
		bucket triage.Bucket
	}{
		{"recovered", func(p *review.Change) { p.CIState, p.Checks = "SUCCESS", nil }, ""},
		{"recovered with feedback", func(p *review.Change) {
			addCIReviewComment(p)
			p.CIState, p.Checks = "SUCCESS", nil
		}, ""},
		{"merged", func(p *review.Change) { p.State = "MERGED" }, ""},
		{"closed", func(p *review.Change) { p.State = "CLOSED" }, ""},
		{"new feedback", addCIReviewComment, triage.BucketActionRequired},
		{"conflict", func(p *review.Change) { p.Mergeable = "CONFLICTING" }, triage.BucketConflicting},
		{"approved", func(p *review.Change) { p.ReviewDecision = "APPROVED" }, triage.BucketApprovedCIFail},
		{"draft", func(p *review.Change) { p.IsDraft = true }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc.pr = pr
			tc.update(&svc.pr)
			logs := svc.logCalls.Load()
			r := h.compactCI(t, 0, bucketArgs...)
			checkCompactCIEmptyCacheScan(t, r)
			checkCIFailedJSONMatchesCompact(t, h, 0, r, bucketArgs...)
			if svc.logCalls.Load() != logs {
				t.Fatal("downloaded logs for a PR outside the selected bucket")
			}
			r = h.compactCI(t, 0, args...)
			checkCIFailedJSONMatchesCompact(t, h, 0, r, args...)
			if tc.bucket == "" {
				checkCompactCIEmptyCacheScan(t, r)
				out := h.followUp(t, "ci", "--failed", "--cache=1h", "--lang=en", "--no-color")
				assertContainsAll(t, out, "No open PRs with failing CI checks")
				if svc.logCalls.Load() != logs {
					t.Fatal("downloaded logs for an excluded PR")
				}
				return
			}
			checkCompactFailures(t, r, map[string]triage.Bucket{pr.Ref(): tc.bucket})
		})
	}
	svc.pr = pr
	svc.viewer, svc.userID, svc.openPRs = "other", 23, nil
	details := svc.detailCalls.Load()
	r = h.compactCI(t, 0, bucketArgs...)
	if r.Viewer != "other" || r.CheckedScope.FromCache || len(r.Items) != 0 || svc.listCalls != 2 || svc.detailCalls.Load() != details {
		t.Fatalf("used another account's CI candidates: %+v", r)
	}
}

func checkCIFailedJSONMatchesCompact(t *testing.T, h testHarness, wantCode int, compact ciCompactReport, args ...string) {
	t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	args = append([]string{"ci", "--json"}, args...)
	if code := h.app.run(context.Background(), args); code != wantCode {
		t.Fatalf("%v: exit %d, want %d: %s", args, code, wantCode, h.stderr)
	}
	var report ciFailedReport
	if err := json.Unmarshal(h.stdout.Bytes(), &report); err != nil {
		t.Fatalf("%v: invalid CI report: %v", args, err)
	}
	if report.TotalPRs != len(compact.Items) || len(report.Results) != len(compact.Items) || len(report.Groups) != len(compact.Groups) {
		t.Errorf("%v: totalPRs=%d results=%d groups=%d, want %d PRs and %d groups",
			args, report.TotalPRs, len(report.Results), len(report.Groups), len(compact.Items), len(compact.Groups))
		return
	}
	for i, result := range report.Results {
		item := compact.Items[i]
		if result.PR != item.Ref || result.CIState != item.CIState || result.Error != item.Error || len(result.Diagnoses) != len(item.Diagnoses) {
			t.Errorf("%v: legacy result %+v differs from compact result %+v", args, result, item)
		}
	}
}

func TestCompactPartialGitHubFiles(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	pr.CIState, pr.ChangedFilesTotal = "FAILURE", 101
	for i := 1; i < 100; i++ {
		pr.ChangedFiles = append(pr.ChangedFiles, fmt.Sprintf("src/file%d.go", i))
	}
	pr.Checks = []review.Check{
		{Name: "unit", JobID: 7, Conclusion: "FAILURE"},
		{Name: "lint", Conclusion: "FAILURE", Annotations: []review.Annotation{{Path: "b/widget_test.go", Message: "invalid return"}}},
	}
	h, svc := compactGitHubPackHarness(pr)
	svc.jobLogs = map[int64]string{7: "--- FAIL: TestWidget\nb/widget_test.go:8: expected nil"}
	ci := h.compactCI(t, 0, pr.Ref())
	pack := runCompactPack(t, h, pr.Ref())
	if !slices.Equal(ci.Warnings, []string{"changed_files_incomplete"}) || len(pack.Warnings) != 2 ||
		!slices.Contains(pack.Warnings, "changed_files_incomplete") || !slices.Contains(pack.Warnings, "changed_files_truncated") {
		t.Fatalf("file coverage: CI %v, Pack %v", ci.Warnings, pack.Warnings)
	}
	for _, jobs := range [][]triage.JobDiagnosis{ci.Items[0].Diagnoses, pack.Items[0].Diagnoses} {
		if len(jobs) != 2 || jobs[0].Classification != triage.CIUnknown || jobs[1].Classification != triage.CIUnknown {
			t.Fatalf("incomplete list interpreted as proof of an external failure: %+v", jobs)
		}
	}
}

func TestCICompactGitLabChanges(t *testing.T) {
	h, s := gitLabCIFixture(t)
	addCIReviewProgress(&s.mr)
	s.mr.ChecksTruncated = true
	r := h.compactCI(t, 0, "g/team/api!2", "g/team/api!3", "--summary")
	members := []triage.CIFailureItem{{PR: "g/team/api!2", CheckName: "unit tests", JobID: 17}, {PR: "g/team/api!3", CheckName: "unit tests", JobID: 17}}
	if r.Platform != review.GitLab || r.Host != "lab.test" || r.CheckedScope.Source != "change" || len(r.Items) != 2 ||
		len(r.Groups) != 1 || r.Groups[0].Count != 2 || !slices.Equal(r.Groups[0].Items, members) ||
		!slices.Equal(r.Items[0].FailingChecks, []string{"unit tests"}) || len(r.Warnings) != 0 || h.stdout.Len() > 8<<10 {
		t.Fatalf("incorrect GitLab batch: %s", h.stdout)
	}
	checkCIReviewProgress(t, r, "g/team/api!2")
	checkCICompactGitLabRequests(t, s, []int{2, 2, 2, 0, 0, 0, 0})
}

func TestCompactGroupJobIDs(t *testing.T) {
	h, s := gitLabCIFixture(t)
	second := s.jobs[0]
	second.JobID = 21
	s.jobs = []review.Check{second, s.jobs[0]}
	s.traces[21] = s.traces[17]
	r := h.compactCI(t, 0, "--failed")
	if len(r.Groups) != 1 || r.Groups[0].Count != 2 || len(r.Groups[0].Items) != 2 {
		t.Fatalf("same-name jobs should share one root cause: %+v", r.Groups)
	}
	jobs := r.Groups[0].Items
	if jobs[0].JobID != 17 || jobs[1].JobID != 21 || jobs[0].CheckName != jobs[1].CheckName {
		t.Fatalf("lost job identity: %+v", jobs)
	}
	var legacy ciFailedReport
	out := h.followUp(t, "ci", "--failed", "--json")
	if err := json.Unmarshal([]byte(out), &legacy); err != nil || len(legacy.Groups) != 1 ||
		len(legacy.Groups[0].Items) != 2 || legacy.Groups[0].Items[0].JobID != 0 || legacy.Results[0].Diagnoses[0].JobID != 21 {
		t.Fatalf("changed plain JSON: %s", out)
	}
}

func TestCompactGroupsKeepRedactedCausesDistinct(t *testing.T) {
	groups := compactCIGroups([]ciPRResult{{
		PR: "org/app#1",
		Diagnoses: []triage.JobDiagnosis{
			{CheckName: "unit", JobID: 7, Classification: triage.CIUnknown, Signature: "first token=fixture"},
			{CheckName: "unit", JobID: 8, Classification: triage.CIUnknown, Signature: "second token=fixture"},
		},
	}})
	if len(groups) != 2 || groups[0].Signature != "[redacted credential]" || groups[1].Signature != groups[0].Signature ||
		groups[0].Items[0].JobID != 7 || groups[1].Items[0].JobID != 8 {
		t.Fatalf("lost job identity after redaction: %+v", groups)
	}
}

func TestCICompactGitLabRetry(t *testing.T) {
	h, s := gitLabCIFixture(t)
	addCIReviewProgress(&s.mr)
	testFetchRemotes(t, []string{"remote", "add", "origin", "git@alias.test:g/team/api.git"})
	s.find = func(target, source, branch string) (gitlab.MRRef, error) {
		if target != "g/team/api" || source != target || branch != "fix/issue" {
			t.Fatalf("wrong branch lookup: %s %s %s", target, source, branch)
		}
		return gitlab.MRRef{Project: target, IID: 2}, nil
	}
	s.mr.Checks = []review.Check{{Name: "stale job", JobID: 17, Status: "FAILURE"}}
	s.pipeline.Status = "success"
	r := h.compactCI(t, 0, "--platform=auto")
	if len(r.Items) != 1 || len(r.Groups) != 0 || len(r.Warnings) != 0 {
		t.Fatalf("retry no longer fails: %s", h.stdout)
	}
	item := r.Items[0]
	if item.Ref != "g/team/api!2" || item.CIState != "SUCCESS" || item.NextAction != "inspect_feedback" ||
		len(item.Diagnoses) != 0 || len(item.FailingChecks) != 0 || item.Error != "" {
		t.Fatalf("stale CI state after retry: %s", h.stdout)
	}
	checkCICompactGitLabRequests(t, s, []int{1, 0, 0, 0, 0, 0, 0})
}

func TestCICompactGitLabFailed(t *testing.T) {
	h, s := gitLabCIFixture(t)
	s.jobs = append(s.jobs, review.Check{JobID: 18, Name: "missing trace", Status: "FAILURE"})
	args := []string{"--failed", "--summary", "--repo=g/team/api", "--limit=2", "--cache=1h"}
	r := h.compactCI(t, 1, args...)
	scope := r.CheckedScope
	if scope.Source != "authored_open" || scope.Repo != "g/team/api" || scope.Limit != 2 || scope.FromCache || !slices.Equal(scope.Buckets, allBucketsOrdered[:4]) ||
		r.Viewer != "me" || len(r.Items) != 1 || r.Items[0].Ref != "g/team/api!2" || r.Items[0].Error != "could not download 1 of 2 job logs" ||
		len(r.Items[0].Diagnoses) != 2 || len(r.Groups) != 2 || r.Groups[0].Items[0].PR != "g/team/api!2" ||
		!slices.Contains(r.Warnings, ciDiagnosisIncomplete) {
		t.Fatalf("missing partial scan evidence: %s", h.stdout)
	}
	s.pipeline.Status = "running"
	r = h.compactCI(t, 0, args...)
	checkCompactCIEmptyCacheScan(t, r)
	checkCICompactGitLabRequests(t, s, []int{2, 1, 2, 1, 0, 2, 1})
}

func checkCICompactGitLabRequests(t *testing.T, s *fakeGitLabInbox, want []int) {
	t.Helper()
	calls := []int{s.pipelineCalls, s.jobCalls, s.traceCalls, s.fileCalls, s.diffCalls, s.identityCalls, s.listCalls}
	if !slices.Equal(calls, want) || s.statusTimeline {
		t.Fatalf("pipeline, jobs, traces, files, diffs, identity, list calls = %v, want %v", calls, want)
	}
}
