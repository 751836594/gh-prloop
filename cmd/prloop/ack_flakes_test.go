package prloop

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/github"
)

func newAckFlakesFixture(t *testing.T) (h testHarness, cfgDir string, svc *fakeService) {
	t.Helper()
	t0 := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	flakyPR := github.PullRequest{
		Repo:           "org/flaky",
		Number:         101,
		Title:          "fix(net): retry safely",
		HeadSHA:        "1111aaaa2222bbbb",
		HeadCommitDate: t0,
		Mergeable:      "MERGEABLE",
		ReviewDecision: "APPROVED",
		CIState:        "FAILURE",
		Checks: []github.CheckContext{
			{Name: "Test Builds (windows-latest)", Conclusion: "FAILURE", JobID: 1001, DetailsURL: "https://github.com/org/flaky/actions/runs/1/job/1001"},
		},
	}
	regressionPR := github.PullRequest{
		Repo:           "org/real",
		Number:         202,
		Title:          "fix(parser): break test",
		HeadSHA:        "9999cccc8888dddd",
		HeadCommitDate: t0,
		Mergeable:      "MERGEABLE",
		CIState:        "FAILURE",
		ChangedFiles:   []string{"pkg/parser.go"},
		Checks: []github.CheckContext{
			{Name: "Unit Tests", Conclusion: "FAILURE", JobID: 2002, DetailsURL: "https://github.com/org/real/actions/runs/2/job/2002"},
		},
	}
	partialPR := flakyPR
	partialPR.Number = 303
	partialDetail := partialPR
	partialDetail.ChecksTruncated = true
	conflict := flakyPR
	conflict.Number, conflict.Mergeable = 404, "CONFLICTING"
	svc = &fakeService{
		viewer:  "me",
		openPRs: []github.PullRequest{flakyPR, regressionPR, partialPR, conflict},
		prsByRef: map[string]github.PullRequest{
			"org/flaky#101": flakyPR,
			"org/real#202":  regressionPR,
			"org/flaky#303": partialDetail,
			"org/flaky#404": conflict,
		},
		jobLogs: map[int64]string{
			1001: "Error: HTTP 429 Too Many Requests: rate limit exceeded while downloading runner package\n",
			2002: "pkg/parser.go:42:10: undefined: badSymbol\nFAIL\tgithub.com/org/real/pkg\n",
		},
	}
	cfgDir = t.TempDir()
	h = newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return cfgDir, nil }
	h.app.now = func() time.Time { return t0.Add(time.Hour) }
	return h, cfgDir, svc
}

func TestAckCIAllFlakesDryRun(t *testing.T) {
	h, cfgDir, _ := newAckFlakesFixture(t)

	if code := h.app.run(context.Background(), []string{"ack", "--ci", "--all-flakes", "--dry-run", "--lang", "en", "--no-color"}); code != 0 {
		t.Fatalf("dry-run code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(), "org/flaky#101", "1111aaaa", "org/real#202", "LIKELY_PR_REGRESSION", "--dry-run",
		"org/flaky#303  GitHub returned only part of the checks")

	// JSON dry-run returns structured snoozed/skipped arrays.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--ci", "--all-flakes", "--dry-run", "--json"}); code != 0 {
		t.Fatalf("json dry-run code=%d err=%q", code, h.stderr.String())
	}
	var rep ackAllFlakesReport
	if err := json.Unmarshal(h.stdout.Bytes(), &rep); err != nil {
		t.Fatalf("unmarshal report: %v\n%s", err, h.stdout.String())
	}
	if !rep.DryRun || rep.Scanned != 3 || len(rep.Snoozed) != 1 || rep.Snoozed[0].PR != "org/flaky#101" || len(rep.Skipped) != 2 {
		t.Fatalf("unexpected JSON report: %+v", rep)
	}
	want := ackFlakeSkipped{PR: "org/flaky#303", Kind: "checks_incomplete"}
	if !slices.Contains(rep.Skipped, want) {
		t.Fatalf("expected %+v in skipped entries: %+v", want, rep.Skipped)
	}
	st, err := config.LoadState(testGitHubDir(t, cfgDir))
	if err != nil || len(st.Acks) != 0 {
		t.Fatalf("dry-run must not write acks, got st=%+v err=%v", st, err)
	}
}

func TestAckCIAllFlakesApply(t *testing.T) {
	h, cfgDir, svc := newAckFlakesFixture(t)
	const flakyRef = "org/flaky#101"
	flakyPR := svc.prsByRef[flakyRef]

	if code := h.app.run(context.Background(), []string{
		"ack", "--ci", "--all-flakes", "--note", "runner flake", "--until", "7d", "--lang", "zh", "--no-color",
	}); code != 0 {
		t.Fatalf("apply code=%d err=%q", code, h.stderr.String())
	}
	assertContainsAll(t, h.stdout.String(), "已本地静默 org/flaky#101", "org/real#202", "org/flaky#303  GitHub 仅返回了此提交的部分检查项")
	st, err := config.LoadState(testGitHubDir(t, cfgDir))
	if err != nil {
		t.Fatalf("LoadState: %v", err)
	}
	if _, ok := st.Acks[flakyRef]; !ok {
		t.Fatalf("expected org/flaky#101 in state.json: %+v", st)
	}
	if _, ok := st.Acks["org/real#202"]; ok {
		t.Fatalf("regression PR must not be snoozed: %+v", st)
	}
	if _, ok := st.Acks["org/flaky#303"]; ok {
		t.Fatalf("PR with truncated checks must not be snoozed: %+v", st)
	}
	meta := st.AckMeta[flakyRef]
	if meta.CIHeadSHA != flakyPR.HeadSHA || meta.Note != "runner flake" || meta.Until == nil {
		t.Fatalf("unexpected ack meta: %+v", meta)
	}

	inboxArgs := []string{"inbox", "--unified", "--platform=github", "--role=author", "--cache=0", "--no-color"}
	assertInboxContains(t, &h, inboxArgs, "org/real#202")
	if strings.Contains(h.stdout.String(), flakyRef) {
		t.Fatalf("inbox shows the acknowledged job:\n%s", h.stdout.String())
	}

	flakyPR.Checks = slices.Clone(flakyPR.Checks)
	flakyPR.Checks[0].JobID = 1002
	flakyPR.Checks[0].DetailsURL = "https://github.com/org/flaky/actions/runs/1/job/1002"
	svc.openPRs[0] = flakyPR
	svc.prsByRef[flakyRef] = flakyPR
	assertInboxContains(t, &h, inboxArgs, flakyRef)
}

func TestAckCIAllFlakesValidationAndEmpty(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	h.app.configDir = func() (string, error) { return t.TempDir(), nil }

	for _, argv := range [][]string{
		{"ack", "--all-flakes"},
		{"ack", "--ci", "--all-flakes", "org/repo#1"},
		{"ack", "--dry-run", "org/repo#1"},
		{"ack", "--repo", "org/repo", "org/repo#1"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), argv); code != 2 {
			t.Fatalf("%v code=%d, want 2 (stderr=%q)", argv, code, h.stderr.String())
		}
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--ci", "--all-flakes", "--no-color"}); code != 0 {
		t.Fatalf("empty all-flakes code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "No unacknowledged failing PRs found.") {
		t.Fatalf("unexpected empty output:\n%s", h.stdout.String())
	}
}
