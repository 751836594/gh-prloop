package prloop

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func attachRerunTracker(svc *fakeService) *[]int64 {
	var mu sync.Mutex
	var calls []int64
	svc.onRerun = func(_, _ string, jobID int64) error {
		mu.Lock()
		calls = append(calls, jobID)
		mu.Unlock()
		if err, ok := svc.rerunErrByJob[jobID]; ok {
			return err
		}
		return svc.err
	}
	return &calls
}

func newRerunTestService() *fakeService {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	return &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/app", Number: 77, Title: "fix: parser edge case",
			URL: "https://github.com/org/app/pull/77", HeadCommitDate: t0,
			Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "FAILURE",
			ChangedFiles: []string{"pkg/parser/parse.go"},
			Checks: []github.CheckContext{
				{Name: "unit-flake", Conclusion: "FAILURE", JobID: 1001, DetailsURL: "https://github.com/org/app/actions/runs/9/job/1001"},
				{Name: "ext-forbidden", Conclusion: "FAILURE", JobID: 1002, DetailsURL: "https://github.com/org/app/actions/runs/9/job/1002"},
				{Name: "codecov/patch", Conclusion: "FAILURE", JobID: 0, DetailsURL: "https://app.codecov.io/gh/org/app/pull/77", Description: "HTTP 503 service unavailable"},
				{Name: "unit-regression", Conclusion: "FAILURE", JobID: 1003, DetailsURL: "https://github.com/org/app/actions/runs/9/job/1003"},
			},
		},
		jobLogs: map[int64]string{
			1001: "2026-12-20T10:01:00Z Error: request failed with status code 429 Too Many Requests\n",
			1002: "2026-12-20T10:01:00Z Error: context deadline exceeded\n",
			1003: "2026-12-20T10:01:00Z pkg/parser/parse.go:18: error: undefined: foo\n",
		},
		rerunErrByJob: map[int64]error{
			1002: &github.HTTPError{StatusCode: http.StatusForbidden, Action: "rerun job 1002", Message: "Resource not accessible by integration"},
		},
	}
}

func TestAppCIRerunFlakesDryRunAndLive(t *testing.T) {
	// --dry-run without --rerun-flakes fails with exit code 2.
	hBad := newTestHarness(newRerunTestService(), nil)
	if code := hBad.app.run(context.Background(), []string{"ci", "org/app#77", "--dry-run"}); code != 2 {
		t.Fatalf("--dry-run without --rerun-flakes code=%d, want 2", code)
	}

	// --rerun-flakes --dry-run makes ZERO RerunJob calls and leaves regressions untouched.
	svcDry := newRerunTestService()
	dryCalls := attachRerunTracker(svcDry)
	hDry := newTestHarness(svcDry, nil)
	if code := hDry.app.run(context.Background(), []string{"ci", "org/app#77", "--rerun-flakes", "--dry-run", "--no-color"}); code != 0 {
		t.Fatalf("dry-run code=%d err=%q", code, hDry.stderr.String())
	}
	if len(*dryCalls) != 0 {
		t.Fatalf("dry-run must not call RerunJob, got %v", *dryCalls)
	}
	outDry := hDry.stdout.String()
	for _, want := range []string{
		"FLAKE RERUN PREVIEW (3)",
		"unit-flake", "dry-run · job 1001",
		"ext-forbidden", "dry-run · job 1002",
		"codecov/patch", "external check (no GitHub Actions job ID)",
		"remove --dry-run to trigger re-run for 2 eligible",
		"Left 1 regression/unknown check(s) untouched",
	} {
		if !strings.Contains(outDry, want) {
			t.Fatalf("dry-run output missing %q:\n%s", want, outDry)
		}
	}
	if strings.Contains(outDry, "job 1003") {
		t.Fatalf("regression job 1003 must never appear in rerun list:\n%s", outDry)
	}

	// Live --rerun-flakes triggers only flake Actions jobs, reports 403 clearly with URL in ZH.
	svcLive := newRerunTestService()
	liveCalls := attachRerunTracker(svcLive)
	hLive := newTestHarness(svcLive, nil)
	if code := hLive.app.run(context.Background(), []string{"ci", "org/app#77", "--rerun-flakes", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("live rerun code=%d err=%q", code, hLive.stderr.String())
	}
	if len(*liveCalls) != 2 {
		t.Fatalf("expected 2 RerunJob calls (1001 & 1002 only), got %v", *liveCalls)
	}
	outLive := hLive.stdout.String()
	for _, want := range []string{
		"偶发波动重跑 (3)",
		"已触发重跑 · job 1001",
		"HTTP 403 · 无写权限",
		"外部仓库 org/app 无写权限",
		"https://github.com/org/app/actions/runs/9/job/1002",
		"外部检查（无 GitHub Actions Job ID）",
		"已保留 1 项疑似回归 / 待排查检查未重跑",
	} {
		if !strings.Contains(outLive, want) {
			t.Fatalf("live ZH rerun output missing %q:\n%s", want, outLive)
		}
	}
}

func TestAppCIRerunFlakesJSONAndErrors(t *testing.T) {
	// JSON output with --rerun-flakes returns structured report with results + reruns.
	svcJSON := newRerunTestService()
	hJSON := newTestHarness(svcJSON, nil)
	if code := hJSON.app.run(context.Background(), []string{"ci", "org/app#77", "--rerun-flakes", "--json"}); code != 0 {
		t.Fatalf("json rerun code=%d err=%q", code, hJSON.stderr.String())
	}
	var rep ciRerunReport
	if err := json.Unmarshal(hJSON.stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal ciRerunReport: %v\n%s", err, hJSON.stdout.String())
	}
	if len(rep.Reruns) != 3 || rep.Reruns[0].Status != rerunStatusTriggered || rep.Reruns[1].Status != rerunStatusForbidden || rep.Reruns[2].Status != rerunStatusSkipped {
		t.Fatalf("unexpected rerun statuses: %+v", rep.Reruns)
	}

	// Unexpected rerun error (e.g., HTTP 422) returns exit code 1.
	svcErr := newRerunTestService()
	svcErr.rerunErrByJob[1001] = &github.HTTPError{StatusCode: http.StatusUnprocessableEntity, Action: "rerun job 1001", Message: "run expired"}
	hErr := newTestHarness(svcErr, nil)
	if code := hErr.app.run(context.Background(), []string{"ci", "org/app#77", "--rerun-flakes", "--no-color"}); code != 1 {
		t.Fatalf("expected exit code 1 on HTTP 422 rerun error, got %d", code)
	}
	if !strings.Contains(hErr.stdout.String(), "HTTP 422: run expired") {
		t.Fatalf("expected 422 error detail in output:\n%s", hErr.stdout.String())
	}
}

func newCIFailedScanService() *fakeService {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	approved := github.PullRequest{
		Repo: "org/repo", Number: 12, State: "OPEN", Author: "me", Title: "fix: flaky test",
		Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
		ChangedFiles: []string{"main.go"},
		Checks:       []github.CheckContext{{Name: "test", Conclusion: "FAILURE", JobID: 555}},
	}
	feedback := approved
	feedback.Number, feedback.ReviewDecision = 13, "CHANGES_REQUESTED"
	feedback.Reviews = []github.Review{{
		Author: &github.Author{Login: "reviewer", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t0.Add(time.Minute),
	}}
	feedback.Checks = []github.CheckContext{{Name: "test", Conclusion: "FAILURE", JobID: 556}}
	conflict := approved
	conflict.Number, conflict.Mergeable, conflict.CIState = 14, "CONFLICTING", "PENDING"
	conflict.Checks = []github.CheckContext{{Name: "test", Conclusion: "FAILURE", JobID: 557}}
	green := conflict
	green.Number, green.CIState, green.Checks = 15, "SUCCESS", nil

	const timeoutLog = "2026-12-20T10:01:00Z Error: i/o timeout\n"
	svc := &fakeService{
		viewer:   "me",
		openPRs:  []github.PullRequest{approved, feedback, conflict, green},
		prsByRef: make(map[string]github.PullRequest),
		jobLogs:  map[int64]string{555: timeoutLog, 556: timeoutLog, 557: timeoutLog},
	}
	for _, pr := range svc.openPRs {
		svc.prsByRef[pr.Ref()] = pr
	}
	return svc
}

func TestAppCIFailedScanCandidateScope(t *testing.T) {
	approvedOnly := []string{"org/repo#12"}
	for _, tc := range []struct {
		name      string
		args      []string
		wantPRs   []string
		wantRerun rerunStatus
		wantCalls []int64
	}{
		{"default", nil, []string{"org/repo#12", "org/repo#13", "org/repo#14"}, "", nil},
		{"explicit buckets", []string{"--bucket=CI_FAILED,APPROVED_CI_FAIL"}, approvedOnly, "", nil},
		{"rerun flakes", []string{"--rerun-flakes"}, approvedOnly, rerunStatusTriggered, []int64{555}},
		{"rerun preview", []string{"--summary", "--rerun-flakes", "--dry-run"}, approvedOnly, rerunStatusDryRun, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc := newCIFailedScanService()
			calls := attachRerunTracker(svc)
			h := newTestHarness(svc, nil)
			args := append([]string{"ci", "--failed", "--json"}, tc.args...)
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("%v code=%d err=%q", args, code, h.stderr.String())
			}
			var rep ciFailedReport
			if err := json.Unmarshal(h.stdout.Bytes(), &rep); err != nil {
				t.Fatalf("unmarshal ciFailedReport: %v\n%s", err, h.stdout.String())
			}
			var refs []string
			for _, r := range rep.Results {
				refs = append(refs, r.PR)
				if len(r.Diagnoses) != 1 || r.Diagnoses[0].Classification != triage.CILikelyExternalFlake {
					t.Errorf("%s has unexpected diagnoses: %+v", r.PR, r.Diagnoses)
				}
			}
			slices.Sort(refs)
			if !slices.Equal(refs, tc.wantPRs) || rep.TotalPRs != len(tc.wantPRs) {
				t.Errorf("diagnosed PRs=%v (total %d), want %v", refs, rep.TotalPRs, tc.wantPRs)
			}
			if rep.DryRun != (tc.wantRerun == rerunStatusDryRun) || !slices.Equal(*calls, tc.wantCalls) {
				t.Errorf("dryRun=%t, RerunJob calls=%v, want status %q and calls %v", rep.DryRun, *calls, tc.wantRerun, tc.wantCalls)
			}
			if tc.wantRerun == "" {
				if rep.Reruns != nil {
					t.Errorf("unexpected reruns in read-only report: %+v", *rep.Reruns)
				}
				return
			}
			if rep.Reruns == nil || len(*rep.Reruns) != 1 || (*rep.Reruns)[0].JobID != 555 || (*rep.Reruns)[0].Status != tc.wantRerun {
				t.Errorf("want job 555 with rerun status %s, got %s", tc.wantRerun, h.stdout.String())
			}
		})
	}
}

func TestAppCIFailedRejectsEmptyBucket(t *testing.T) {
	h := newTestHarness(nil, nil)
	h.app.configDir = func() (string, error) {
		t.Fatal("empty bucket reached config or network handling")
		return "", nil
	}
	for _, args := range [][]string{
		{"ci", "--failed", "--bucket=,", "--json", "--compact"},
		{"ci", "--failed", "--platform=gitlab", "--bucket= , , "},
		{"ci", "--failed", "--rerun-flakes", "--bucket="},
		{"ci", "--failed", "--bucket", ""},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), args); code != 2 || h.stdout.Len() != 0 || !strings.Contains(h.stderr.String(), "bucket") {
			t.Errorf("%q: exit=%d, stderr=%q", args, code, h.stderr.String())
		}
	}
}

func TestAppCIRerunFlakesNoEligible(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svcReg := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/repo", Number: 13, Title: "fix: broken",
			Mergeable: "MERGEABLE", CIState: "FAILURE", HeadCommitDate: t0,
			ChangedFiles: []string{"main.go"},
			Checks:       []github.CheckContext{{Name: "test", Conclusion: "FAILURE", JobID: 556}},
		},
		jobLogs: map[int64]string{
			556: "2026-12-20T10:01:00Z main.go:10: error: undefined: x\n",
		},
	}
	regCalls := attachRerunTracker(svcReg)
	hReg := newTestHarness(svcReg, nil)
	if code := hReg.app.run(context.Background(), []string{"ci", "org/repo#13", "--rerun-flakes", "--no-color"}); code != 0 {
		t.Fatalf("regression-only rerun code=%d", code)
	}
	if len(*regCalls) != 0 || !strings.Contains(hReg.stdout.String(), "No LIKELY_EXTERNAL_OR_FLAKE checks eligible") {
		t.Fatalf("unexpected regression-only rerun output (calls=%v):\n%s", *regCalls, hReg.stdout.String())
	}
}

func TestCIMergedPRStateAndRerunSkip(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "wader/fq", Number: 1494, State: "MERGED", Title: "pcapng: fix",
			CIState: "FAILURE", HeadCommitDate: t0,
			Checks: []github.CheckContext{
				{Name: "test", Conclusion: "FAILURE", JobID: 777, DetailsURL: "https://github.com/wader/fq/actions/runs/1/job/777"},
			},
		},
		jobLogs: map[int64]string{
			777: "2026-12-20T10:01:00Z Error: i/o timeout\n",
		},
	}
	calls := attachRerunTracker(svc)
	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"ci", "wader/fq#1494", "--rerun-flakes", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("ci merged PR code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	if len(*calls) != 0 {
		t.Fatalf("expected zero RerunJob calls for merged PR, got %v", *calls)
	}
	for _, want := range []string{"状态: 已合并 (MERGED)", "已跳过", "PR 已合并或已关闭，跳过重跑"} {
		if !strings.Contains(out, want) {
			t.Fatalf("expected %q in merged PR ci output:\n%s", want, out)
		}
	}
}
