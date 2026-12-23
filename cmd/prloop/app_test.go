package prloop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

type fakeService struct {
	host          string
	userID        int64
	identityCalls int
	identityErr   error
	statusCalls   []bool
	viewer        string
	openPRs       []github.PullRequest
	reviewPRs     []github.PullRequest
	listCalls     int
	reviewCalls   int
	pr            github.PullRequest
	prsByRef      map[string]github.PullRequest
	prErrByRef    map[string]error
	jobLogs       map[int64]string
	onRerun       func(owner, repo string, jobID int64) error
	rerunErrByJob map[int64]error
	diff          string
	diffErr       error
	stats         github.UserStats
	health        github.APIHealth
	healthErr     error
	err           error
}

func (f *fakeService) Host() string {
	if f.host != "" {
		return f.host
	}
	return "github.com"
}

func (f *fakeService) account() review.Viewer {
	id := f.userID
	if id == 0 {
		id = 42
	}
	return review.Viewer{ID: id, Login: f.viewer}
}

func (f *fakeService) CurrentUser(context.Context) (id int64, login string, err error) {
	f.identityCalls++
	return f.account().ID, f.viewer, f.identityErr
}

func (f *fakeService) ListOpenPRs(
	_ context.Context, _ string, _ int, onProgress func(int),
) (viewer review.Viewer, prs []github.PullRequest, err error) {
	f.listCalls++
	if f.err == nil && onProgress != nil {
		onProgress(len(f.openPRs))
	}
	return f.account(), f.openPRs, f.err
}

func (f *fakeService) ListReviewRequestedPRs(
	_ context.Context, _ string, _ int, onProgress func(int),
) (viewer review.Viewer, prs []github.PullRequest, err error) {
	f.reviewCalls++
	if f.err == nil && onProgress != nil {
		onProgress(len(f.reviewPRs))
	}
	return f.account(), f.reviewPRs, f.err
}

func (f *fakeService) GetPullRequest(
	_ context.Context, ref github.PRRef,
) (viewerLogin string, pr github.PullRequest, err error) {
	key := ref.String()
	if err, ok := f.prErrByRef[key]; ok {
		return "", github.PullRequest{}, err
	}
	if pr, ok := f.prsByRef[key]; ok {
		return f.viewer, pr, nil
	}
	return f.viewer, f.pr, f.err
}

func (f *fakeService) FindOpenPRByBranch(_ context.Context, owner, repo, _, _ string) (github.PRRef, error) {
	if f.err != nil {
		return github.PRRef{}, f.err
	}
	if f.pr.Number == 0 {
		return github.PRRef{}, github.ErrNoPRForBranch
	}
	return github.PRRef{Owner: owner, Repo: repo, Number: f.pr.Number}, nil
}

func (f *fakeService) FetchJobLog(_ context.Context, _, _ string, jobID int64) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if log, ok := f.jobLogs[jobID]; ok {
		return log, nil
	}
	return "", errors.New("log not found")
}

func (f *fakeService) RerunJob(_ context.Context, owner, repo string, jobID int64) error {
	if f.onRerun != nil {
		return f.onRerun(owner, repo, jobID)
	}
	if err, ok := f.rerunErrByJob[jobID]; ok {
		return err
	}
	return f.err
}

func (f *fakeService) FetchPRDiff(_ context.Context, _, _ string, _ int) (string, error) {
	if f.diffErr != nil {
		return "", f.diffErr
	}
	return f.diff, f.err
}

func (f *fakeService) GetUserStats(_ context.Context) (github.UserStats, error) {
	return f.stats, f.err
}

func (f *fakeService) CheckHealth(_ context.Context) (github.APIHealth, error) {
	if f.healthErr != nil {
		return github.APIHealth{}, f.healthErr
	}
	if f.err != nil {
		return github.APIHealth{}, f.err
	}
	h := f.health
	h.ViewerID = f.account().ID
	if h.Viewer == "" {
		h.Viewer = f.viewer
	}
	return h, nil
}

type testHarness struct {
	app    *app
	stdout *bytes.Buffer
	stderr *bytes.Buffer
}

func newTestHarness(svc githubService, svcErr error) testHarness {
	var out, errBuf bytes.Buffer
	a := &app{
		stdout: &out,
		stderr: &errBuf,
		service: func(_ context.Context) (githubService, error) {
			if svcErr != nil {
				return nil, svcErr
			}
			return svc, nil
		},
		tokenSource: func(_ context.Context) (string, error) {
			if svcErr != nil {
				return "", svcErr
			}
			return "GH_TOKEN", nil
		},
		currentPR: func(_ context.Context, _ githubService) (github.PRRef, error) {
			return github.PRRef{}, errors.New("no current branch PR configured in test")
		},
		configDir: func() (string, error) { return "", nil },
		now:       func() time.Time { return time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC) },
	}
	return testHarness{app: a, stdout: &out, stderr: &errBuf}
}

func TestAppRoutingAndExitCodes(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	if code := h.app.run(context.Background(), []string{"version"}); code != 0 || !strings.Contains(h.stdout.String(), buildVersion()) {
		t.Fatalf("version: code=%d out=%q", code, h.stdout.String())
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"help"}); code != 0 || !strings.Contains(h.stdout.String(), "gh prloop") {
		t.Fatalf("help: code=%d out=%q", code, h.stdout.String())
	}

	// Leading flags forward to inbox.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"--no-color"}); code != 0 || !strings.Contains(h.stdout.String(), "gh-prloop inbox") {
		t.Fatalf("default flag routing: code=%d out=%q", code, h.stdout.String())
	}

	// Subcommand --help returns exit code 0.
	for _, sub := range []string{"inbox", "ci", "pack", "ack", "stats"} {
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), []string{sub, "--help"}); code != 0 {
			t.Fatalf("%s --help returned code %d, want 0", sub, code)
		}
	}

	// Unexpected or invalid positional arguments return exit code 2.
	for _, args := range [][]string{
		{"bogus"},
		{"inbox", "extra"},
		{"stats", "extra"},
		{"ci", "bad-pr-ref"},
		{"pack", "o/r#1", "o/r#2"},
	} {
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), args); code != 2 {
			t.Fatalf("args %v returned code %d, want 2 (err=%q)", args, code, h.stderr.String())
		}
	}

	// Verify buildVersion respects explicit Version override.
	orig := Version
	t.Cleanup(func() { Version = orig })
	Version = "v1.2.3"
	if got := buildVersion(); got != "v1.2.3" {
		t.Fatalf("buildVersion = %q, want v1.2.3", got)
	}
}

func TestAppInbox(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "751836594",
		openPRs: []github.PullRequest{
			{
				Repo: "samanhappy/mcphub", Number: 1913, Title: "fix(oauth): parse header",
				URL: "https://github.com/samanhappy/mcphub/pull/1913", Author: "751836594",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{
					{Author: &github.Author{Login: "samanhappy", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "Please handle slash"},
				},
			},
			{
				Repo: "org/conflict", Number: 2, Title: "fix: conflict", Author: "751836594",
				BaseRef: "main", Mergeable: "CONFLICTING", CIState: "SUCCESS", HeadCommitDate: t0,
			},
			{
				Repo: "org/cifail", Number: 3, Title: "fix: ci fail", Author: "751836594",
				Mergeable: "MERGEABLE", CIState: "FAILURE", HeadCommitDate: t0,
			},
			{
				Repo: "org/approved-fail", Number: 4, Title: "fix: approved fail", Author: "751836594",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
			},
			{
				Repo: "org/approved", Number: 5, Title: "fix: approved", Author: "751836594",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "SUCCESS", HeadCommitDate: t0,
			},
			{
				Repo: "org/re-review", Number: 6, Title: "fix: addressed", Author: "751836594",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0.Add(2 * time.Hour),
				Reviews: []github.Review{{Author: &github.Author{Login: "rev", TypeName: "User"}, State: "CHANGES_REQUESTED", SubmittedAt: t0, Body: "fix"}},
			},
			{
				Repo: "org/clean", Number: 7, Title: "fix: clean pr", Author: "751836594",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"inbox", "--no-color", "--ignore-bots", "custom-bot"}); code != 0 {
		t.Fatalf("inbox code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "ACTION_REQUIRED") || !strings.Contains(h.stdout.String(), "samanhappy/mcphub#1913") {
		t.Fatalf("unexpected inbox output:\n%s", h.stdout.String())
	}
	if !strings.Contains(h.stdout.String(), "3 approved / awaiting-review PRs hidden") {
		t.Fatalf("expected hidden count notice:\n%s", h.stdout.String())
	}

	// --all renders every bucket header.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--all", "--no-color"}); code != 0 {
		t.Fatalf("inbox --all code=%d", code)
	}
	for _, want := range []string{"CONFLICTING", "CI_FAILED", "APPROVED_CI_FAIL", "● APPROVED (1)", "ready to merge", "AWAITING_RE_REVIEW", "WAITING_REVIEW"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("inbox --all missing %q:\n%s", want, h.stdout.String())
		}
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--json"}); code != 0 {
		t.Fatalf("inbox --json code=%d", code)
	}
	var decoded []triage.TriagedPR
	if err := json.Unmarshal(h.stdout.Bytes(), &decoded); err != nil || len(decoded) != 7 {
		t.Fatalf("decode json: len=%d err=%v", len(decoded), err)
	}

	// Inbox zero with hidden PRs prints tip.
	hClean := newTestHarness(&fakeService{
		viewer: "751836594",
		openPRs: []github.PullRequest{
			{Repo: "org/clean", Number: 7, Author: "751836594", Mergeable: "MERGEABLE", CIState: "SUCCESS"},
		},
	}, nil)
	if code := hClean.app.run(context.Background(), nil); code != 0 || !strings.Contains(hClean.stdout.String(), "Inbox zero") || !strings.Contains(hClean.stdout.String(), "inbox --all") {
		t.Fatalf("inbox zero: code=%d out=%q", code, hClean.stdout.String())
	}

	// API error returns exit code 1.
	hErr := newTestHarness(&fakeService{err: errors.New("api down")}, nil)
	if code := hErr.app.run(context.Background(), []string{"inbox"}); code != 1 {
		t.Fatalf("expected exit code 1 on API error, got %d", code)
	}
}

func TestAppCIAndPack(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "751836594",
		pr: github.PullRequest{
			Repo: "kubescape/kubescape", Number: 7102, Title: "fix(k8scveindex): normalize component",
			URL: "https://github.com/kubescape/kubescape/pull/7102", HeadRepo: "751836594/kubescape",
			HeadRef: "fix/cve", BaseRef: "master", HeadSHA: "abcdef1234567890", HeadCommitDate: t0,
			Mergeable: "MERGEABLE", CIState: "FAILURE",
			ChangedFiles: []string{"core/pkg/k8scveindex/index.go"},
			Checks: []github.CheckContext{
				{Name: "test-embedded-feed", Conclusion: "FAILURE", JobID: 1001, DetailsURL: "https://github.com/kubescape/kubescape/actions/runs/1/job/1001"},
				{Name: "unit-lint", Conclusion: "FAILURE", JobID: 1002},
				{Name: "missing-log", Conclusion: "FAILURE", JobID: 9999},
				{Name: "external-status", Conclusion: "FAILURE", JobID: 0},
			},
		},
		jobLogs: map[int64]string{
			1001: "2026-12-19T21:50:03Z --- FAIL: TestEmbeddedFeedFreshness (0.00s)\n2026-12-19T21:50:03Z Error: feed is stale; wait for an upstream update\n",
			1002: "2026-12-19T21:50:03Z core/pkg/k8scveindex/index.go:10: error: undefined: foo\n",
		},
		diff: "diff --git a/core/pkg/k8scveindex/index.go b/core/pkg/k8scveindex/index.go\n+ok\n",
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"ci", "kubescape/kubescape#7102", "--no-color"}); code != 0 {
		t.Fatalf("ci code=%d", code)
	}
	for _, want := range []string{"LIKELY_EXTERNAL_OR_FLAKE", "LIKELY_PR_REGRESSION", "UNKNOWN", "external-status", "could not download log"} {
		if !strings.Contains(h.stdout.String(), want) {
			t.Fatalf("ci output missing %q:\n%s", want, h.stdout.String())
		}
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "--json", "kubescape/kubescape#7102"}); code != 0 {
		t.Fatalf("ci --json code=%d", code)
	}
	var diags []triage.JobDiagnosis
	if err := json.Unmarshal(h.stdout.Bytes(), &diags); err != nil || len(diags) != 4 {
		t.Fatalf("ci --json decode: len=%d err=%v", len(diags), err)
	}

	// Clean head PR reports no failing checks.
	hClean := newTestHarness(&fakeService{
		pr: github.PullRequest{Repo: "o/r", Number: 1, Title: "green", CIState: "SUCCESS"},
	}, nil)
	if code := hClean.app.run(context.Background(), []string{"ci", "o/r#1"}); code != 0 || !strings.Contains(hClean.stdout.String(), "No failing CI checks") {
		t.Fatalf("clean ci: code=%d out=%q", code, hClean.stdout.String())
	}

	// Pack with interspersed --diff flag and --ci=false.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "kubescape/kubescape#7102", "--diff", "--"}); code != 0 {
		t.Fatalf("pack code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "## Failing CI Diagnosis") || !strings.Contains(h.stdout.String(), "## Current PR Diff") {
		t.Fatalf("unexpected pack output:\n%s", h.stdout.String())
	}

	// Pack warns on diff error without failing exit code.
	svcDiffErr := *svc
	svcDiffErr.diffErr = errors.New("diff too large")
	hDiffErr := newTestHarness(&svcDiffErr, nil)
	if code := hDiffErr.app.run(context.Background(), []string{"pack", "kubescape/kubescape#7102", "--diff", "--ci=false", "--ignore-bots", "bot1"}); code != 0 {
		t.Fatalf("pack diff warning code=%d", code)
	}
	if !strings.Contains(hDiffErr.stderr.String(), "warning: could not fetch diff") {
		t.Fatalf("expected diff warning on stderr, got %q", hDiffErr.stderr.String())
	}

	// Bad explicit ref returns exit code 2.
	hBad := newTestHarness(svc, nil)
	if code := hBad.app.run(context.Background(), []string{"pack", "bad-ref"}); code != 2 {
		t.Fatalf("expected exit code 2 on bad pack ref, got %d", code)
	}
}

func TestAppAutoDetectCurrentPR(t *testing.T) {
	svc := &fakeService{
		viewer: "751836594",
		pr: github.PullRequest{
			Repo: "org/app", Number: 42, Title: "feat: auto-detect",
			URL: "https://github.com/org/app/pull/42", Mergeable: "MERGEABLE", CIState: "SUCCESS",
		},
	}

	h := newTestHarness(svc, nil)
	h.app.currentPR = func(_ context.Context, _ githubService) (github.PRRef, error) {
		return github.PRRef{Owner: "org", Repo: "app", Number: 42}, nil
	}
	if code := h.app.run(context.Background(), []string{"ci", "--no-color"}); code != 0 || !strings.Contains(h.stdout.String(), "org/app#42") {
		t.Fatalf("auto ci failed: code=%d out=%q err=%q", code, h.stdout.String(), h.stderr.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "--ci=false"}); code != 0 || !strings.Contains(h.stdout.String(), "# PR Follow-up Context: org/app#42") {
		t.Fatalf("auto pack failed: code=%d out=%q err=%q", code, h.stdout.String(), h.stderr.String())
	}

	// Failed current-branch auto-detection returns exit code 1.
	hFail := newTestHarness(svc, nil)
	if code := hFail.app.run(context.Background(), []string{"ci"}); code != 1 || !strings.Contains(hFail.stderr.String(), "no current branch PR") {
		t.Fatalf("expected exit code 1 on failed auto-detect, got %d err=%q", code, hFail.stderr.String())
	}
	hFail.stderr.Reset()
	if code := hFail.app.run(context.Background(), []string{"pack"}); code != 1 || !strings.Contains(hFail.stderr.String(), "no current branch PR") {
		t.Fatalf("expected exit code 1 on failed auto-detect pack, got %d err=%q", code, hFail.stderr.String())
	}
}

func TestAppPackDiffOptions(t *testing.T) {
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/app", Number: 9, Title: "fix: cap diff",
			Mergeable: "MERGEABLE", CIState: "SUCCESS",
		},
		diff: "diff --git a/go.sum b/go.sum\n+mod\ndiff --git a/main.go b/main.go\n+a\n+b\n+c\n",
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"pack", "org/app#9", "--diff", "--max-diff-lines=2", "--ci=false"}); code != 0 {
		t.Fatalf("pack code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Skipped lockfile/generated diff(s)") || !strings.Contains(h.stdout.String(), "diff truncated") {
		t.Fatalf("expected filtered/truncated diff output:\n%s", h.stdout.String())
	}

	hNeg := newTestHarness(svc, nil)
	if code := hNeg.app.run(context.Background(), []string{"pack", "org/app#9", "--max-diff-lines=-1"}); code != 2 {
		t.Fatalf("expected exit code 2 on negative --max-diff-lines, got %d", code)
	}
}

func TestAppAckAndVerboseInbox(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/deck", Number: 3662, Title: "fix: ipv6",
				URL: "https://github.com/org/deck/pull/3662", Author: "me",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "Line one status.\nNothing needed from you."},
				},
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// Verbose inbox shows multi-line feedback body.
	if code := h.app.run(context.Background(), []string{"inbox", "--verbose", "--no-color"}); code != 0 {
		t.Fatalf("verbose inbox code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Nothing needed from you.") {
		t.Fatalf("expected full verbose body, got:\n%s", h.stdout.String())
	}

	// Ack PR locally, then verify inbox reaches inbox zero while --no-acks still shows ACTION_REQUIRED.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "org/deck#3662"}); code != 0 {
		t.Fatalf("ack code=%d err=%q", code, h.stderr.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--no-color"}); code != 0 || !strings.Contains(h.stdout.String(), "Inbox zero") || !strings.Contains(h.stdout.String(), "1 PR(s) locally acknowledged") {
		t.Fatalf("expected inbox zero with local ack tip, code=%d out=%q", code, h.stdout.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--no-acks", "--no-color"}); code != 0 || !strings.Contains(h.stdout.String(), "ACTION_REQUIRED") {
		t.Fatalf("expected ACTION_REQUIRED with --no-acks, code=%d out=%q", code, h.stdout.String())
	}

	// List, undo, and clear.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list"}); code != 0 || !strings.Contains(h.stdout.String(), "org/deck#3662") {
		t.Fatalf("ack --list: code=%d out=%q", code, h.stdout.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--undo", "org/deck#3662"}); code != 0 || !strings.Contains(h.stdout.String(), "Removed") {
		t.Fatalf("ack --undo: code=%d out=%q", code, h.stdout.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--clear"}); code != 0 || !strings.Contains(h.stdout.String(), "Cleared 0") {
		t.Fatalf("ack --clear: code=%d out=%q", code, h.stdout.String())
	}
}

func TestAppAckEdgeCases(t *testing.T) {
	dir := t.TempDir()
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.currentPR = func(_ context.Context, _ githubService) (github.PRRef, error) {
		return github.PRRef{Owner: "org", Repo: "auto", Number: 7}, nil
	}

	// Zero-arg ack uses currentPR auto-detection, then --list --json outputs JSON map.
	if code := h.app.run(context.Background(), []string{"ack"}); code != 0 || !strings.Contains(h.stdout.String(), "org/auto#7") {
		t.Fatalf("auto ack: code=%d out=%q err=%q", code, h.stdout.String(), h.stderr.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list", "--json"}); code != 0 || !strings.Contains(h.stdout.String(), "org/auto#7") {
		t.Fatalf("ack --list --json: code=%d out=%q", code, h.stdout.String())
	}

	// Undo on missing key is a clean no-op; invalid refs/extra args return exit code 2.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--undo", "org/missing#99"}); code != 0 || !strings.Contains(h.stdout.String(), "No local acknowledgment") {
		t.Fatalf("ack --undo missing: code=%d out=%q", code, h.stdout.String())
	}
	for _, badArgs := range [][]string{
		{"ack", "bad-ref"},
		{"ack", "--list", "extra"},
		{"ack", "--clear", "extra"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), badArgs); code != 2 {
			t.Fatalf("args %v returned code %d, want 2", badArgs, code)
		}
	}
}

func TestAppBatchAck(t *testing.T) {
	dir := t.TempDir()
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// Invalid arg in batch fails upfront without persisting any entries.
	if code := h.app.run(context.Background(), []string{"ack", "org/a#1", "bad-ref"}); code != 2 {
		t.Fatalf("expected exit code 2 on partial bad batch, got %d", code)
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list"}); code != 0 || !strings.Contains(h.stdout.String(), "No locally acknowledged") {
		t.Fatalf("expected no state written on failed batch, got code=%d out=%q", code, h.stdout.String())
	}

	// Batch ack deduplicates and saves all refs in one call; batch --undo removes them.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "org/a#1", "org/b#2", "ORG/A#1"}); code != 0 {
		t.Fatalf("batch ack failed: code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "org/a#1") || !strings.Contains(h.stdout.String(), "org/b#2") {
		t.Fatalf("unexpected batch ack output:\n%s", h.stdout.String())
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--undo", "org/a#1", "org/b#2", "org/c#3"}); code != 0 {
		t.Fatalf("batch undo failed: code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Removed local acknowledgment for org/a#1") || !strings.Contains(h.stdout.String(), "No local acknowledgment found for org/c#3") {
		t.Fatalf("unexpected batch undo output:\n%s", h.stdout.String())
	}
}

func TestAppBatchAckRejectsMixedPlatforms(t *testing.T) {
	const (
		mrURL      = "https://lab.test/team/api/pull/123/-/merge_requests/4"
		existingPR = "team/api#123" // The GitHub parser can mistake the MR URL for this PR.
	)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"ack", []string{"ack", "owner/repo#1", mrURL}},
		{"undo", []string{"ack", "--undo", "owner/repo#1", mrURL}},
		{"explicit GitHub", []string{"ack", "--platform", "github", "owner/repo#1", mrURL}},
		{"auto", []string{"ack", "--platform", "auto", "owner/repo#1", mrURL}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h, _ := gitLabFollowUp(t, dir)
			ackedAt := h.app.now().Add(-time.Hour)
			before := config.State{Acks: map[string]time.Time{existingPR: ackedAt}}
			if err := config.SaveState(dir, before); err != nil {
				t.Fatal(err)
			}

			if code := h.app.run(context.Background(), tc.args); code != 2 || !strings.Contains(h.stderr.String(), "cannot mix GitHub and GitLab references") {
				t.Errorf("mixed batch: exit=%d stderr=%q, want exit 2 and a mixed-platform error", code, h.stderr.String())
			}
			after, err := config.LoadState(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(after.Acks) != 1 || !after.Acks[existingPR].Equal(ackedAt) {
				t.Errorf("mixed batch changed acknowledgments: got %v, want %v", after.Acks, before.Acks)
			}
		})
	}
}

func TestAppConfigAndInboxFilters(t *testing.T) {
	dir := t.TempDir()
	cfgJSON := `{"ignoreBots":["custom-review-bot"],"excludeDrafts":true,"maxDiffLines":2}`
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfgJSON), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}

	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/draft", Number: 1, Title: "wip draft", Author: "me",
				IsDraft: true, Mergeable: "CONFLICTING", BaseRef: "main", CIState: "SUCCESS", HeadCommitDate: t0,
			},
			{
				Repo: "org/botonly", Number: 2, Title: "bot comment only", Author: "me",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{
					{Author: &github.Author{Login: "custom-review-bot", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "automated check"},
				},
			},
			{
				Repo: "org/approved", Number: 3, Title: "approved ready", Author: "me",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
		pr: github.PullRequest{
			Repo: "org/app", Number: 10, Title: "pack config test", Author: "me",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			Comments: []github.Comment{
				{Author: &github.Author{Login: "custom-review-bot", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "bot noise"},
			},
		},
		diff: "diff --git a/main.go b/main.go\n+a\n+b\n+c\n",
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// Config excludes draft PR and ignores custom-review-bot.
	if code := h.app.run(context.Background(), []string{"inbox", "--all", "--no-color"}); code != 0 {
		t.Fatalf("inbox code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	if strings.Contains(out, "org/draft#1") || strings.Contains(out, "ACTION_REQUIRED —") {
		t.Fatalf("expected draft excluded and custom-review-bot filtered:\n%s", out)
	}

	// Explicit --no-drafts=false overrides config.json, and --bucket filters both text and JSON.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--no-drafts=false", "--bucket", "CONFLICTING", "--json"}); code != 0 {
		t.Fatalf("inbox --bucket json code=%d err=%q", code, h.stderr.String())
	}
	var filtered []triage.TriagedPR
	if err := json.Unmarshal(h.stdout.Bytes(), &filtered); err != nil || len(filtered) != 1 || filtered[0].PR.Number != 1 {
		t.Fatalf("unexpected bucket JSON: len=%d err=%v out=%s", len(filtered), err, h.stdout.String())
	}

	// Invalid --bucket returns exit code 2.
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--bucket", "NOT_A_BUCKET"}); code != 2 {
		t.Fatalf("expected exit code 2 for invalid bucket, got %d", code)
	}

	// Pack applies config ignoreBots and maxDiffLines=2 when CLI flag is omitted.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "org/app#10", "--diff", "--ci=false"}); code != 0 {
		t.Fatalf("pack code=%d err=%q", code, h.stderr.String())
	}
	if strings.Contains(h.stdout.String(), "bot noise") || !strings.Contains(h.stdout.String(), "diff truncated") {
		t.Fatalf("expected config ignoreBots + maxDiffLines applied in pack:\n%s", h.stdout.String())
	}
}

func TestAppStatsAndPullSharkProgress(t *testing.T) {
	svc := &fakeService{
		stats: github.UserStats{
			Login:     "751836594",
			Name:      "Steven",
			TotalPRs:  712,
			MergedPRs: 427,
			OpenPRs:   217,
			ClosedPRs: 68,
			RecentRepos: []github.RepoStatCount{
				{Repo: "dagucloud/dagu", Count: 22, Stars: 4876},
			},
		},
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"stats", "--no-color"}); code != 0 {
		t.Fatalf("stats code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "x3 Silver") || !strings.Contains(h.stdout.String(), "dagucloud/dagu") {
		t.Fatalf("unexpected stats output:\n%s", h.stdout.String())
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"stats", "--json"}); code != 0 {
		t.Fatalf("stats --json code=%d", code)
	}
	var decoded github.UserStats
	if err := json.Unmarshal(h.stdout.Bytes(), &decoded); err != nil || decoded.MergedPRs != 427 {
		t.Fatalf("stats json decode: %+v err=%v", decoded, err)
	}

	// Max tier Gold path.
	hGold := newTestHarness(&fakeService{stats: github.UserStats{Login: "legend", MergedPRs: 1500}}, nil)
	if code := hGold.app.run(context.Background(), []string{"stats"}); code != 0 || !strings.Contains(hGold.stdout.String(), "Max tier unlocked") {
		t.Fatalf("gold stats: code=%d out=%q", code, hGold.stdout.String())
	}

	for _, tc := range []struct {
		merged int
		want   string
	}{
		{0, "Locked"},
		{2, "x1 Base (2+)"},
		{16, "x2 Bronze (16+)"},
		{128, "x3 Silver (128+)"},
		{1024, "x4 Gold (1024+)"},
	} {
		got, _, _ := pullSharkProgress(tc.merged)
		if got != tc.want {
			t.Errorf("pullSharkProgress(%d) = %q, want %q", tc.merged, got, tc.want)
		}
	}

	// Service init error returns exit code 1.
	hErr := newTestHarness(nil, errors.New("no token"))
	if code := hErr.app.run(context.Background(), []string{"stats"}); code != 1 || !strings.Contains(hErr.stderr.String(), "no token") {
		t.Fatalf("expected exit code 1, got %d err=%q", code, hErr.stderr.String())
	}
}

func TestAppInboxBucketAckFooterAndCache(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	now := t0.Add(2 * time.Hour)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"cacheTTL":"60s"}`), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/one", Number: 1, Title: "action PR", URL: "https://github.com/org/one/pull/1",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "please update"}},
			},
			{
				Repo: "org/two", Number: 2, Title: "non-blocking note", URL: "https://github.com/org/two/pull/2",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "queued for merge"}},
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// Ack PR #2 locally.
	if code := h.app.run(context.Background(), []string{"ack", "org/two#2"}); code != 0 {
		t.Fatalf("ack code=%d err=%q", code, h.stderr.String())
	}

	// First inbox call fetches live and writes cache; --bucket ACTION_REQUIRED still shows local ack footer.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--bucket", "ACTION_REQUIRED", "--no-color"}); code != 0 {
		t.Fatalf("inbox --bucket code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 1 {
		t.Fatalf("expected 1 live fetch, got %d", svc.listCalls)
	}
	if !strings.Contains(h.stdout.String(), "1 PR(s) locally acknowledged") {
		t.Fatalf("expected ack footer under --bucket filter, got:\n%s", h.stdout.String())
	}

	// Second call within config cacheTTL reuses cache without calling ListOpenPRs, even for another bucket.
	now = now.Add(20 * time.Second)
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--bucket", "CONFLICTING", "--no-color"}); code != 0 {
		t.Fatalf("cached inbox code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 1 {
		t.Fatalf("expected cache hit with still 1 live fetch, got %d", svc.listCalls)
	}
	out := h.stdout.String()
	if !strings.Contains(out, "cached 20s ago") || !strings.Contains(out, "No PRs matched") || !strings.Contains(out, "1 PR(s) locally acknowledged") {
		t.Fatalf("expected cache note and ack tip on empty filtered bucket, got:\n%s", out)
	}

	// Explicit --cache=0 bypasses config cacheTTL and fetches fresh.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--cache=0", "--no-color"}); code != 0 {
		t.Fatalf("inbox --cache=0 code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 2 {
		t.Fatalf("expected --cache=0 to bypass cache (listCalls=2), got %d", svc.listCalls)
	}

	// Negative --cache returns exit code 2.
	if code := h.app.run(context.Background(), []string{"inbox", "--cache=-5s"}); code != 2 {
		t.Fatalf("expected exit code 2 for negative --cache, got %d", code)
	}
}

func TestAppCIBatchAndEffectiveReview(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		prsByRef: map[string]github.PullRequest{
			"org/one#1": {
				Repo: "org/one", Number: 1, Title: "unprotected approved PR", Author: "me",
				ReviewDecision: "", CIState: "FAILURE", ChangedFiles: []string{"pkg/a.go"},
				Reviews: []github.Review{{Author: &github.Author{Login: "maint", TypeName: "User"}, State: "APPROVED", SubmittedAt: t0}},
				Checks:  []github.CheckContext{{Name: "test-win", Conclusion: "FAILURE", JobID: 101}},
			},
			"org/two#2": {
				Repo: "org/two", Number: 2, Title: "clean PR", Author: "me",
				ReviewDecision: "APPROVED", CIState: "SUCCESS", ChangedFiles: []string{"pkg/b.go"},
			},
		},
		prErrByRef: map[string]error{
			"org/missing#9": errors.New("PR not found"),
		},
		jobLogs: map[int64]string{
			101: "--- FAIL: TestFlake (1.00s)\ncontext deadline exceeded\n",
		},
	}

	h := newTestHarness(svc, nil)

	// Upfront invalid PR ref fails with exit code 2 before fetching.
	if code := h.app.run(context.Background(), []string{"ci", "org/one#1", "not-a-pr"}); code != 2 {
		t.Fatalf("invalid batch ci code=%d, want 2", code)
	}

	// Batch text output deduplicates args, preserves order, and derives Review: APPROVED for unprotected PRs.
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "org/one#1", "org/two#2", "org/one#1", "--no-color"}); code != 0 {
		t.Fatalf("batch ci code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	idx1 := strings.Index(out, "org/one#1")
	idx2 := strings.Index(out, "org/two#2")
	if idx1 < 0 || idx2 <= idx1 || !strings.Contains(out, "Review: APPROVED  ·  CI: FAILURE") || !strings.Contains(out, "╭─ gh-prloop ci") {
		t.Fatalf("unexpected batch ci output:\n%s", out)
	}

	// Batch JSON output returns structured array of PR results and exits 1 on partial fetch error.
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "org/one#1", "org/missing#9", "--json"}); code != 1 {
		t.Fatalf("partial-error batch ci json code=%d, want 1", code)
	}
	var batch []ciPRResult
	if err := json.Unmarshal(h.stdout.Bytes(), &batch); err != nil || len(batch) != 2 {
		t.Fatalf("decode batch json: err=%v len=%d out=%s", err, len(batch), h.stdout.String())
	}
	if batch[0].Review != "APPROVED" || len(batch[0].Diagnoses) != 1 || batch[1].Error == "" {
		t.Fatalf("unexpected batch json items: %+v", batch)
	}

	out = h.followUp(t, "ci", "org/two#2", "--summary", "--lang=en", "--no-color")
	assertContainsAll(t, out, "gh-prloop ci", "✓ No failing CI checks")

	// Partial error in batch text mode renders valid PR, logs error to stderr, and returns 1.
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "org/one#1", "org/missing#9", "--no-color"}); code != 1 {
		t.Fatalf("partial-error batch ci text code=%d, want 1", code)
	}
	if !strings.Contains(h.stdout.String(), "org/one#1") || !strings.Contains(h.stderr.String(), "org/missing#9") {
		t.Fatalf("unexpected partial error text output: out=%q err=%q", h.stdout.String(), h.stderr.String())
	}
}

func TestAppPackFileFilter(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/app", Number: 10, Title: "multi-file PR", Author: "me",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			ChangedFiles: []string{"pkg/a.go", "pkg/b.go"},
		},
		diff: "diff --git a/pkg/a.go b/pkg/a.go\n--- a/pkg/a.go\n+++ b/pkg/a.go\n+alpha\ndiff --git a/pkg/b.go b/pkg/b.go\n--- a/pkg/b.go\n+++ b/pkg/b.go\n+beta\n",
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"pack", "org/app#10", "--file", "b.go", "--ci=false"}); code != 0 {
		t.Fatalf("pack --file code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	if !strings.Contains(out, "- `pkg/b.go` (+1/-0)") || !strings.Contains(out, "+beta") || strings.Contains(out, "+alpha") {
		t.Fatalf("unexpected pack --file output:\n%s", out)
	}
}

func TestAppPackSmartAnchors(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/app", Number: 15, Title: "fix: anchor context", Author: "me",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			ChangedFiles: []string{"internal/server.go"},
			Comments: []github.Comment{
				{
					Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(time.Hour),
					Body: "Please check `server.go:11-12` for nil guard.",
				},
			},
		},
		diff: "diff --git a/internal/server.go b/internal/server.go\n--- a/internal/server.go\n+++ b/internal/server.go\n@@ -10,2 +10,4 @@\n func run() {\n+\tif s == nil {\n+\t\treturn\n+\t}\n }\n",
	}

	// Without --diff, pack auto-fetches diff for comment anchors and embeds only the referenced hunk.
	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"pack", "org/app#15", "--ci=false"}); code != 0 {
		t.Fatalf("pack anchors code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(), "Referenced diff context (`internal/server.go:11-12`)", "+	if s == nil {")
	if strings.Contains(h.stdout.String(), "## Current PR Diff") {
		t.Fatalf("did not expect full diff section without --diff:\n%s", h.stdout.String())
	}

	// --anchors=false disables automatic anchor snippet extraction.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "org/app#15", "--ci=false", "--anchors=false"}); code != 0 {
		t.Fatalf("pack --anchors=false code=%d err=%q", code, h.stderr.String())
	}
	if strings.Contains(h.stdout.String(), "Referenced diff context") {
		t.Fatalf("expected no anchor snippet with --anchors=false:\n%s", h.stdout.String())
	}
}

func TestAppInboxChanges(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 8, 0, 0, 0, time.UTC)
	now := t0.Add(time.Hour)
	dir := t.TempDir()

	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{Repo: "org/a", Number: 1, Title: "ready pr", URL: "https://github.com/org/a/pull/1", Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "SUCCESS", HeadCommitDate: t0},
			{Repo: "org/a", Number: 2, Title: "clean pr", URL: "https://github.com/org/a/pull/2", Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0},
		},
		prsByRef: map[string]github.PullRequest{
			"org/a#1": {Repo: "org/a", Number: 1, State: "MERGED", Title: "ready pr"},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// First run saves baseline snapshot.
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--no-color"}); code != 0 {
		t.Fatalf("baseline --changes code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Saved baseline snapshot (2 open PRs)") {
		t.Fatalf("expected baseline notice, got:\n%s", h.stdout.String())
	}

	// Simulate #1 merged (removed from openPRs), #2 developed conflict, and #3 opened.
	now = now.Add(45 * time.Minute)
	svc.openPRs = []github.PullRequest{
		{Repo: "org/a", Number: 2, Title: "clean pr", URL: "https://github.com/org/a/pull/2", BaseRef: "main", Mergeable: "CONFLICTING", CIState: "SUCCESS", HeadCommitDate: t0},
		{Repo: "org/a", Number: 3, Title: "fresh pr", URL: "https://github.com/org/a/pull/3", Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: now},
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--no-color"}); code != 0 {
		t.Fatalf("second --changes code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{"● MERGED (1)", "org/a#1", "● STATUS CHANGES (1)", "WAITING_REVIEW -> CONFLICTING", "● NEW PRs (1)", "org/a#3"} {
		if !strings.Contains(out, want) {
			t.Errorf("changes output missing %q:\n%s", want, out)
		}
	}

	// Immediate re-run with no further edits reports no changes in JSON mode too.
	now = now.Add(5 * time.Minute)
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--json"}); code != 0 {
		t.Fatalf("third --changes json code=%d err=%q", code, h.stderr.String())
	}
	var decoded triage.InboxDelta
	if err := json.Unmarshal(h.stdout.Bytes(), &decoded); err != nil || len(decoded.Changes) != 0 || decoded.CurrentOpen != 2 {
		t.Fatalf("unexpected no-change json: err=%v decoded=%+v", err, decoded)
	}
}

func TestAppCIFailedAutoScanAndGrouping(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/katana", Number: 1, Title: "approved flake 1", Mergeable: "MERGEABLE",
				ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "Test Builds (windows-latest)", Conclusion: "FAILURE", JobID: 201}},
			},
			{
				Repo: "org/katana", Number: 2, Title: "approved flake 2", Mergeable: "MERGEABLE",
				ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "Test Builds (macOS-latest)", Conclusion: "FAILURE", JobID: 202}},
			},
			{
				Repo: "org/app", Number: 3, Title: "real regression", Mergeable: "MERGEABLE",
				CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "unit", Conclusion: "FAILURE", JobID: 203}},
			},
			{
				Repo: "org/clean", Number: 4, Title: "green pr", Mergeable: "MERGEABLE",
				CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
		prsByRef: map[string]github.PullRequest{
			"org/katana#1": {
				Repo: "org/katana", Number: 1, Title: "approved flake 1", ReviewDecision: "APPROVED",
				CIState: "FAILURE", ChangedFiles: []string{"pkg/scope/scope.go"},
				Checks: []github.CheckContext{{Name: "Test Builds (windows-latest)", Conclusion: "FAILURE", JobID: 201}},
			},
			"org/katana#2": {
				Repo: "org/katana", Number: 2, Title: "approved flake 2", ReviewDecision: "APPROVED",
				CIState: "FAILURE", ChangedFiles: []string{"pkg/output/har.go"},
				Checks: []github.CheckContext{{Name: "Test Builds (macOS-latest)", Conclusion: "FAILURE", JobID: 202}},
			},
			"org/app#3": {
				Repo: "org/app", Number: 3, Title: "real regression",
				CIState: "FAILURE", ChangedFiles: []string{"pkg/auth.go"},
				Checks: []github.CheckContext{{Name: "unit", Conclusion: "FAILURE", JobID: 203}},
			},
		},
		jobLogs: map[int64]string{
			201: "--- FAIL: TestFormFill (31.0s)\ncontext deadline exceeded\n",
			202: "--- FAIL: TestFormFill (29.0s)\ncontext deadline exceeded\n",
			203: "--- FAIL: TestAuthToken (0.1s)\npkg/auth.go:42: expected nil\n",
		},
	}

	h := newTestHarness(svc, nil)

	// Invalid flag combinations return exit code 2.
	for _, args := range [][]string{
		{"ci", "--failed", "org/app#3"},
		{"ci", "--failed", "--bucket", "APPROVED"},
		{"ci", "--repo", "org/app"},
		{"ci", "--failed", "--cache=-5s"},
	} {
		if code := h.app.run(context.Background(), args); code != 2 {
			t.Fatalf("args %v code=%d, want 2", args, code)
		}
	}

	// Full --failed --summary groups the 2 katana flakes and orders regression first.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "--failed", "--summary", "--no-color"}); code != 0 {
		t.Fatalf("ci --failed --summary code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	idxReg := strings.Index(out, "● REGRESSION")
	idxFlake := strings.Index(out, "● FLAKE")
	if idxReg < 0 || idxFlake <= idxReg {
		t.Fatalf("expected REGRESSION before FLAKE:\n%s", out)
	}
	assertContainsAll(t, out,
		"● REGRESSION 1  ·  ○ UNKNOWN 0  ·  ● FLAKE 2",
		"TestFormFill  [2 PRs · timeout]",
		"#1*",
		"Test Builds / windows-latest",
		"Next: gh prloop ci org/app#3",
	)
	if strings.Contains(out, "Changed files:") {
		t.Fatalf("--summary should omit per-PR detail blocks:\n%s", out)
	}

	// --failed --bucket APPROVED_CI_FAIL --json returns structured report for approved flakes only.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "--failed", "--bucket", "APPROVED_CI_FAIL", "--json"}); code != 0 {
		t.Fatalf("ci --failed json code=%d err=%q", code, h.stderr.String())
	}
	var report ciFailedReport
	if err := json.Unmarshal(h.stdout.Bytes(), &report); err != nil || report.TotalPRs != 2 || len(report.Groups) != 1 {
		t.Fatalf("unexpected ciFailedReport: err=%v report=%+v", err, report)
	}

	// Zero failing PRs prints clean green message.
	svc.openPRs = []github.PullRequest{{Repo: "org/clean", Number: 4, Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0}}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "--failed", "--no-color"}); code != 0 || !strings.Contains(h.stdout.String(), "No open PRs with failing CI checks found") {
		t.Fatalf("zero failing PRs: code=%d out=%q", code, h.stdout.String())
	}
}

func TestAppCIFailedMissingCheckDetails(t *testing.T) {
	svc := newCIFailedScanService()
	diagnosed, feedback, conflict := svc.openPRs[0], svc.openPRs[1], svc.openPRs[2]
	feedback.Checks = nil
	conflict.CIState, conflict.Checks = "ERROR", nil
	svc.openPRs = []github.PullRequest{feedback, conflict}
	svc.prsByRef[feedback.Ref()], svc.prsByRef[conflict.Ref()] = feedback, conflict
	h := newTestHarness(svc, nil)

	for _, tc := range []struct {
		lang, warning string
	}{
		{"en", "CI failed"},
		{"zh", "CI 失败"},
	} {
		for _, summary := range []string{"--summary=false", "--summary"} {
			out := h.followUp(t, "ci", "--failed", "--no-color", "--lang="+tc.lang, summary)
			assertContainsAll(t, out, feedback.Ref(), conflict.Ref())
			if strings.Contains(out, "✓") || strings.Count(out, tc.warning) != 2 {
				t.Errorf("expected a warning for each failure without check details:\n%s", out)
			}
		}
	}

	svc.openPRs = append(svc.openPRs, diagnosed)
	out := h.followUp(t, "ci", "--failed", "--summary", "--no-color", "--lang=en")
	assertContainsAll(t, out, "#12*", "timeout", feedback.Ref(), conflict.Ref(), "CI failed")
}

func assertContainsAll(t *testing.T, output string, needles ...string) {
	t.Helper()
	for _, want := range needles {
		if !strings.Contains(output, want) {
			t.Fatalf("output missing %q:\n%s", want, output)
		}
	}
}

func TestAppLanguageSelectionAndChineseUI(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"lang":"zh"}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}

	svc := &fakeService{
		viewer: "751836594",
		openPRs: []github.PullRequest{
			{
				Repo: "org/a", Number: 1, Title: "fix: auth", URL: "https://github.com/org/a/pull/1",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "Test Builds (windows-latest)", Conclusion: "FAILURE", JobID: 301}},
			},
			{
				Repo: "org/b", Number: 2, Title: "fix: lint", URL: "https://github.com/org/b/pull/2",
				Mergeable: "MERGEABLE", CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "Test Builds (ubuntu-latest)", Conclusion: "FAILURE", JobID: 302}},
			},
		},
		prsByRef: map[string]github.PullRequest{
			"org/a#1": {
				Repo: "org/a", Number: 1, Title: "fix: auth", ReviewDecision: "APPROVED",
				CIState: "FAILURE", ChangedFiles: []string{"pkg/x.go"},
				Checks: []github.CheckContext{{Name: "Test Builds (windows-latest)", Conclusion: "FAILURE", JobID: 301}},
			},
			"org/b#2": {
				Repo: "org/b", Number: 2, Title: "fix: lint",
				CIState: "FAILURE", ChangedFiles: []string{"pkg/y.go"},
				Checks: []github.CheckContext{{Name: "Test Builds (ubuntu-latest)", Conclusion: "FAILURE", JobID: 302}},
			},
		},
		jobLogs: map[int64]string{
			301: "--- FAIL: TestFlakeAlpha (1.0s)\ncontext deadline exceeded\n",
			302: "--- FAIL: TestFlakeBeta (1.0s)\nwait for an upstream update\n",
		},
		stats: github.UserStats{
			Login: "751836594", Name: "Steven", TotalPRs: 20, MergedPRs: 16, OpenPRs: 2, ClosedPRs: 2,
			RecentRepos: []github.RepoStatCount{{Repo: "org/a", Count: 10, Stars: 120}},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.getenv = func(string) string { return "" }

	for _, tc := range []struct {
		args []string
		want []string
	}{
		{[]string{"inbox", "--no-color"}, []string{"已审批但 CI 失败", "待处理"}},
		{[]string{"ci", "--failed", "--summary", "--no-color"}, []string{"偶发波动", "零星单 PR 波动 (2)", "#1*"}},
		{[]string{"stats", "--no-color"}, []string{"Pull Shark 成就进度", "高频贡献仓库"}},
		{[]string{"ack", "org/a#1", "--no-color"}, []string{"已在本地确认"}},
		{[]string{"help"}, []string{"子命令:"}},
		{[]string{"--lang", "en", "stats", "--no-color"}, []string{"Pull Shark Progress"}},
	} {
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), tc.args); code != 0 {
			t.Fatalf("args %v code=%d err=%q", tc.args, code, h.stderr.String())
		}
		assertContainsAll(t, h.stdout.String(), tc.want...)
	}

	// Invalid or missing --lang returns exit code 2.
	for _, bad := range [][]string{{"--lang", "fr", "inbox"}, {"--lang"}, {"inbox", "--lang", "invalid"}, {"help", "--lang", "invalid"}} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), bad); code != 2 {
			t.Fatalf("args %v returned code %d, want 2", bad, code)
		}
	}
}

func TestAppExternalCheckDiagnostics(t *testing.T) {
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/app", Number: 77, Title: "feat: external checks",
			CIState: "FAILURE", ChangedFiles: []string{"pkg/auth.go"},
			Checks: []github.CheckContext{
				{
					Name: "CodeQL", Conclusion: "FAILURE", DetailsURL: "https://github.com/org/app/runs/10",
					Title: "CodeQL found 1 alert",
					Annotations: []github.CheckAnnotation{
						{Path: "pkg/auth.go", Line: 42, Level: "FAILURE", Title: "SQLi", Message: "unsanitized query"},
					},
				},
				{
					Name: "codecov/project", Conclusion: "FAILURE", DetailsURL: "https://codecov.io/gh/org/app/pull/77",
					Description: "50.00% of diff hit (target 80.00%)",
				},
				{
					Name: "Actions fallback", Conclusion: "FAILURE", JobID: 9999,
					Title: "Lint failed", Summary: "pkg/auth.go:10: unused var",
				},
			},
		},
		jobLogs: map[int64]string{}, // JobID 9999 missing -> falls back to CheckRun title/summary
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"ci", "org/app#77", "--no-color"}); code != 0 {
		t.Fatalf("ci external checks code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(),
		"CodeQL",
		"LIKELY_PR_REGRESSION",
		"pkg/auth.go:42: SQLi: unsanitized query",
		"codecov/project",
		"50.00% of diff hit (target 80.00%)",
		"Actions fallback",
		"pkg/auth.go:10: unused var",
	)
}

func TestAppInboxReviewerRole(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	svc := &fakeService{
		viewer: "reviewer",
		openPRs: []github.PullRequest{
			{Repo: "org/mine", Number: 1, Title: "my authored PR", Author: "reviewer", Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0},
		},
		reviewPRs: []github.PullRequest{
			{
				Repo: "org/team", Number: 55, Title: "feat: rate limiter", Author: "alice",
				URL: "https://github.com/org/team/pull/55", Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			},
			{
				Repo: "org/team", Number: 56, Title: "wip: draft refactor", Author: "bob",
				URL: "https://github.com/org/team/pull/56", IsDraft: true, Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// Invalid --role returns exit code 2.
	if code := h.app.run(context.Background(), []string{"inbox", "--role", "owner"}); code != 2 {
		t.Fatalf("invalid --role code=%d, want 2", code)
	}

	// Reviewer inbox shows requested PRs with author tag in English & Chinese, isolated from author cache/snapshots.
	if code := h.app.run(context.Background(), []string{"inbox", "--role", "reviewer", "--cache", "60s", "--no-color"}); code != 0 {
		t.Fatalf("reviewer inbox code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(), "gh-prloop inbox (reviewer)", "org/team#55", "(@alice)", "initial review requested by @alice")
	if svc.reviewCalls != 1 || svc.listCalls != 0 {
		t.Fatalf("expected reviewCalls=1 listCalls=0, got %d/%d", svc.reviewCalls, svc.listCalls)
	}

	// Author inbox does NOT reuse reviewer cache key.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--cache", "60s", "--all", "--no-color"}); code != 0 {
		t.Fatalf("author inbox code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 1 || !strings.Contains(h.stdout.String(), "org/mine#1") {
		t.Fatalf("expected separate author fetch, listCalls=%d out:\n%s", svc.listCalls, h.stdout.String())
	}

	// Chinese reviewer inbox + --changes baseline use reviewer title.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--role", "reviewer", "--changes", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("zh reviewer changes code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(), "gh-prloop changes · 审稿视图", "已保存基线快照")

	// Empty reviewer queue renders reviewer-specific copy in EN and ZH.
	svc.reviewPRs = nil
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--role", "reviewer", "--no-color"}); code != 0 {
		t.Fatalf("empty reviewer en code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), "No open pull requests are currently requesting your review.")
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--role", "reviewer", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("empty reviewer zh code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), "当前没有请求你评审的 Open PR。")
}

func TestAppInboxPreservesUnseenAcksAndAlignsDividers(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	dir := t.TempDir()

	st := config.State{}
	st.SetAck("org/app#1", t0)
	st.SetAck("org/old#999", t0)
	if err := config.SaveState(testGitHubDir(t, dir), st); err != nil {
		t.Fatalf("SaveState: %v", err)
	}

	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/app", Number: 1, Title: "fix: approved item", URL: "https://github.com/org/app/pull/1",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// Filtered --repo inbox must NOT prune stale acks from other repos.
	if code := h.app.run(context.Background(), []string{"inbox", "--repo", "org/app", "--no-color"}); code != 0 {
		t.Fatalf("filtered inbox code=%d", code)
	}
	afterFiltered, err := config.LoadState(testGitHubDir(t, dir))
	if err != nil || len(afterFiltered.Acks) != 2 {
		t.Fatalf("filtered inbox should not prune acks: err=%v acks=%+v", err, afterFiltered.Acks)
	}

	// Absence from the full author inbox does not establish that a PR has closed.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--all", "--no-color"}); code != 0 {
		t.Fatalf("full inbox --all code=%d", code)
	}
	afterFull, err := config.LoadState(testGitHubDir(t, dir))
	if err != nil || len(afterFull.Acks) != 2 || afterFull.Acks["org/old#999"].IsZero() {
		t.Fatalf("full inbox removed an unseen ACK: err=%v acks=%+v", err, afterFull.Acks)
	}
	inboxOut := h.stdout.String()
	if strings.Contains(inboxOut, "approved and ready to merge") {
		t.Fatalf("expected compact APPROVED item without redundant reason:\n%s", inboxOut)
	}
	assertCardAndDividerMatch(t, inboxOut, "── ● APPROVED")
}

func assertCardAndDividerMatch(t *testing.T, out, dividerPrefix string) {
	t.Helper()
	var cardW, divW int
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "╰") && cardW == 0 {
			cardW = render.DisplayWidth(line)
		}
		if strings.HasPrefix(line, dividerPrefix) {
			divW = render.DisplayWidth(line)
		}
	}
	if cardW == 0 || divW != cardW {
		t.Fatalf("expected divider width (%d) to match header card width (%d):\n%s", divW, cardW, out)
	}
}

func TestAppCIFailedDetailModeOmitsInspectHint(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/app", Number: 2, Title: "fix: flake", URL: "https://github.com/org/app/pull/2",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "unit", Conclusion: "FAILURE", JobID: 1}},
			},
		},
		prsByRef: map[string]github.PullRequest{
			"org/app#2": {
				Repo: "org/app", Number: 2, Title: "fix: flake", ReviewDecision: "APPROVED", CIState: "FAILURE",
				ChangedFiles: []string{"a.go"},
				Checks:       []github.CheckContext{{Name: "unit", Conclusion: "FAILURE", JobID: 1}},
			},
		},
		jobLogs: map[int64]string{1: "--- FAIL: TestFlaky (0.1s)\ncontext deadline exceeded\n"},
	}

	h := newTestHarness(svc, nil)
	if code := h.app.run(context.Background(), []string{"ci", "--failed", "--no-color"}); code != 0 {
		t.Fatalf("ci --failed detail code=%d", code)
	}
	detailOut := h.stdout.String()
	if strings.Contains(detailOut, "Inspect logs:") {
		t.Fatalf("detail mode should omit Inspect logs hint:\n%s", detailOut)
	}
	assertContainsAll(t, detailOut, "* = approved PR (do not force-push)", "Key error lines:")

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ci", "--failed", "--summary", "--no-color"}); code != 0 {
		t.Fatalf("ci --failed summary code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), "Inspect logs: gh prloop ci <owner/repo#number>")
}

func TestAppPackReviewerRole(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "reviewer",
		pr: github.PullRequest{
			Repo: "org/team", Number: 77, Author: "alice", Title: "feat: add cache",
			Body: "Adds bounded LRU cache.", URL: "https://github.com/org/team/pull/77",
			BaseRef: "main", HeadRef: "feat/cache", HeadRepo: "alice/team",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			ChangedFiles: []string{"cache.go"},
			FileStats:    []github.ChangedFile{{Path: "cache.go", Additions: 15, Deletions: 1}},
		},
		diff: "diff --git a/cache.go b/cache.go\n@@ -1,1 +1,2 @@\n+func NewCache() {}\n",
	}
	h := newTestHarness(svc, nil)

	if code := h.app.run(context.Background(), []string{"pack", "--role", "invalid", "org/team#77"}); code != 2 {
		t.Fatalf("invalid pack --role code=%d, want 2", code)
	}

	// Reviewer mode includes PR description, checklist, and defaults to --diff=true.
	if code := h.app.run(context.Background(), []string{"pack", "--role", "reviewer", "org/team#77"}); code != 0 {
		t.Fatalf("pack reviewer code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(),
		"# PR Review Context: org/team#77",
		"- **Author**: @alice",
		"## PR Description",
		"Adds bounded LRU cache.",
		"## Current PR Diff",
		"+func NewCache() {}",
		"## Review Checklist (Reviewer Perspective)",
	)

	// Explicit --diff=false suppresses diff output even in reviewer mode.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "--role", "reviewer", "--diff=false", "org/team#77"}); code != 0 {
		t.Fatalf("pack reviewer --diff=false code=%d", code)
	}
	if strings.Contains(h.stdout.String(), "## Current PR Diff") {
		t.Fatalf("expected --diff=false to omit diff:\n%s", h.stdout.String())
	}
}

func TestAppAckNoteAndUntilExpiry(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	now := t0
	dir := t.TempDir()
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/deck", Number: 42, Title: "fix: race", URL: "https://github.com/org/deck/pull/42",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0.Add(-2 * time.Hour),
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(-time.Hour), Body: "Queued for Saturday merge."},
				},
			},
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// Reject invalid combinations and bad --until.
	for _, bad := range [][]string{
		{"ack", "--undo", "--note", "x", "org/deck#42"},
		{"ack", "--list", "--until", "3d"},
		{"ack", "--until", "bad", "org/deck#42"},
		{"ack", "--list", "--clear"},
		{"ack", "--list", "--undo"},
		{"ack", "--clear", "--undo"},
		{"ack", "--clear", "--json"},
		{"ack", "org/deck#42", "--json"},
	} {
		if code := h.app.run(context.Background(), bad); code != 2 {
			t.Fatalf("args %v code=%d, want 2", bad, code)
		}
	}

	// Ack with --note and --until 2d hides PR from ACTION_REQUIRED and surfaces note in --all and --list.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "org/deck#42", "--note", "Saturday merge", "--until", "2d"}); code != 0 {
		t.Fatalf("ack with note/until code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(), "Saturday merge", "2026-12-23")

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--all", "--no-color"}); code != 0 {
		t.Fatalf("inbox --all code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), "AWAITING_RE_REVIEW", "Saturday merge")

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list", "--no-color"}); code != 0 {
		t.Fatalf("ack --list code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), "expires in 2d", "     \"Saturday merge\"")

	// Advance clock past expiry: PR automatically resurfaces into ACTION_REQUIRED and --list marks it expired.
	now = t0.Add(49 * time.Hour)
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--no-color"}); code != 0 {
		t.Fatalf("inbox after expiry code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), "ACTION_REQUIRED (1)", "org/deck#42")

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list", "--json"}); code != 0 {
		t.Fatalf("ack --list --json code=%d", code)
	}
	assertContainsAll(t, h.stdout.String(), `"note": "Saturday merge"`, `"expired": true`)
}

func TestAppWatchIncrementalPollingAndNotify(t *testing.T) {
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	now := t0
	dir := t.TempDir()

	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/app", Number: 10, Title: "fix: watch test", URL: "https://github.com/org/app/pull/10",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0.Add(-time.Hour),
			},
		},
	}

	var notifiedTitle, notifiedBody string
	tick := 0
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }
	h.app.notify = func(_ context.Context, title, body string) error {
		notifiedTitle = title
		notifiedBody = body
		return nil
	}
	h.app.sleep = func(_ context.Context, _ time.Duration) error {
		tick++
		now = now.Add(5 * time.Minute)
		if tick == 2 {
			svc.openPRs[0].Comments = []github.Comment{
				{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: now.Add(-time.Minute), Body: "Please add a test."},
			}
		}
		return nil
	}

	// Reject too-short --interval and negative --count.
	for _, bad := range [][]string{
		{"watch", "--interval", "5s"},
		{"watch", "--count", "-1"},
		{"watch", "extra-arg"},
	} {
		if code := h.app.run(context.Background(), bad); code != 2 {
			t.Fatalf("args %v code=%d, want 2", bad, code)
		}
	}

	// Run 3 ticks: tick 1 baseline, tick 2 quiet no-op, tick 3 new feedback -> renders delta & notifies.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"watch", "--interval", "30s", "--count", "3", "--notify", "--no-color"}); code != 0 {
		t.Fatalf("watch code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(),
		"gh-prloop watch",
		"gh-prloop watch · ",
		"Saved baseline snapshot (1 open PRs)",
		"NEW FEEDBACK (1)",
		"org/app#10",
	)
	if strings.Contains(h.stdout.String(), "gh-prloop changes") {
		t.Fatalf("watch delta should embed timestamp in watch header, not render gh-prloop changes:\n%s", h.stdout.String())
	}
	if notifiedTitle != "gh-prloop PR update" || !strings.Contains(notifiedBody, "NEW_FEEDBACK 1") {
		t.Fatalf("unexpected notification: title=%q body=%q", notifiedTitle, notifiedBody)
	}

	// NDJSON mode emits one JSON line when a change occurs and stays silent when unchanged.
	now = now.Add(5 * time.Minute)
	svc.openPRs = nil
	svc.prsByRef = map[string]github.PullRequest{"org/app#10": {Repo: "org/app", Number: 10, State: "MERGED"}}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"watch", "--interval", "30s", "--count", "1", "--json"}); code != 0 {
		t.Fatalf("watch json code=%d err=%q", code, h.stderr.String())
	}
	var delta triage.InboxDelta
	if err := json.Unmarshal(h.stdout.Bytes(), &delta); err != nil || len(delta.Changes) != 1 || delta.Changes[0].Kind != triage.DeltaMerged {
		t.Fatalf("unexpected NDJSON delta: err=%v out=%q", err, h.stdout.String())
	}

	// Fresh baseline NDJSON emits "changes":[] (never null).
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"watch", "--repo", "org/fresh", "--interval", "30s", "--count", "1", "--json"}); code != 0 {
		t.Fatalf("watch baseline json code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), `"changes":[]`) {
		t.Fatalf("expected non-null empty changes array in NDJSON baseline, got %q", h.stdout.String())
	}
}

func TestAppHelpNoAcksAndJSONNoHTMLEscape(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	for _, cmd := range []string{"inbox", "watch"} {
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), []string{cmd, "--help"}); code != 0 {
			t.Fatalf("%s --help code=%d", cmd, code)
		}
		if strings.Contains(h.stdout.String(), "-no-acks gh prloop ack") || !strings.Contains(h.stdout.String(), "--no-acks") {
			t.Fatalf("%s --help unexpected --no-acks rendering:\n%s", cmd, h.stdout.String())
		}
	}

	// Both pretty JSON and NDJSON must keep "->" and "&" unescaped.
	h.stdout.Reset()
	payload := map[string]string{"summary": "A -> B & C"}
	if code := h.app.writeJSON(payload); code != 0 {
		t.Fatalf("writeJSON code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "A -> B & C") || strings.Contains(h.stdout.String(), `\u003e`) {
		t.Fatalf("writeJSON escaped HTML characters: %q", h.stdout.String())
	}

	h.stdout.Reset()
	if code := h.app.writeJSONLine(payload); code != 0 {
		t.Fatalf("writeJSONLine code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "A -> B & C") || strings.Contains(h.stdout.String(), `\u003e`) {
		t.Fatalf("writeJSONLine escaped HTML characters: %q", h.stdout.String())
	}
}

func TestAppInboxChangesBypassesConfigCacheTTL(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"cacheTTL":"60s"}`), 0o600); err != nil {
		t.Fatalf("write config.json: %v", err)
	}
	t0 := time.Date(2026, 12, 21, 9, 0, 0, 0, time.UTC)
	now := t0
	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{Repo: "org/app", Number: 1, Title: "feat: one", Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0},
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// Populate inbox-cache.json via normal inbox run.
	if code := h.app.run(context.Background(), []string{"inbox", "--no-color"}); code != 0 {
		t.Fatalf("inbox code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 1 {
		t.Fatalf("listCalls=%d, want 1", svc.listCalls)
	}

	// Default `inbox --changes` ignores config.json cacheTTL and fetches fresh live data.
	now = t0.Add(10 * time.Second)
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--no-color"}); code != 0 {
		t.Fatalf("inbox --changes code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 2 {
		t.Fatalf("inbox --changes reused config cacheTTL (listCalls=%d, want 2)", svc.listCalls)
	}

	// An older cache cannot roll back a newer baseline, even with an explicit TTL.
	now = t0.Add(20 * time.Second)
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--cache", "60s", "--no-color"}); code != 0 {
		t.Fatalf("inbox --changes --cache code=%d err=%q", code, h.stderr.String())
	}
	if svc.listCalls != 3 {
		t.Fatalf("stale cache reused (listCalls=%d, want 3)", svc.listCalls)
	}
	now = t0.Add(30 * time.Second)
	h.followUp(t, "inbox", "--changes", "--cache", "60s", "--no-color")
	if svc.listCalls != 3 {
		t.Fatalf("fresh cache missed (listCalls=%d, want 3)", svc.listCalls)
	}
}
