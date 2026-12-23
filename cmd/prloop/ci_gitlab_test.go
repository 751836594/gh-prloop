package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func gitLabCIFixture(t *testing.T) (testHarness, *fakeGitLabInbox) {
	t.Helper()
	h, s := gitLabAckCIFixture(t, t.TempDir())
	s.mr = review.Change{
		Platform: review.GitLab, Repo: "g/team/api", Number: 2, Author: "me", State: "OPEN",
		HeadSHA: s.pipeline.SHA, CIState: "FAILURE", Mergeable: "MERGEABLE", ChangedFiles: []string{"main.go"},
	}
	s.openPRs = []review.Change{s.mr}
	s.traces = map[int64]string{17: "Error: main.go:23: unexpected identifier\nERROR: Job failed: exit code 1"}
	h.app.gitlabPack = func(context.Context, string, *triage.BotFilter) (gitlabPackReader, error) {
		return &s.fakeGitLabPack, nil
	}
	return h, s
}

func TestGitLabCIAndPack(t *testing.T) {
	h, s := gitLabCIFixture(t)
	out := h.followUp(t, "ci", "g/team/api!2", "https://alias.test/g/team/api/-/merge_requests/2", "--json")
	var jobs []triage.JobDiagnosis
	if err := json.Unmarshal([]byte(out), &jobs); err != nil || len(jobs) != 1 || jobs[0].Classification != triage.CILikelyPRRegression || s.traceCalls != 1 {
		t.Fatalf("expected one diagnosis for duplicate MR refs: %s", out)
	}
	out = h.followUp(t, "pack", "g/team/api!2", "--json", "--diff=false", "--anchors=false")
	var pack packJSONBundle
	if err := json.Unmarshal([]byte(out), &pack); err != nil || !reflect.DeepEqual(pack.Diagnoses, jobs) || !strings.Contains(pack.Markdown, "main.go:23") || len(pack.FailingChecks) != 1 {
		t.Fatalf("CI and pack disagree: %s", out)
	}
	out = h.followUp(t, "pack", "g/team/api!2", "--ci=false", "--diff=false", "--anchors=false", "--json")
	if strings.Contains(out, "main.go:23") || s.pipelineCalls != 2 || s.jobCalls != 2 || s.traceCalls != 2 || s.fileCalls != 0 {
		t.Fatal("--ci=false must skip job and pipeline lookups")
	}
}

func TestGitLabCIBatchOrder(t *testing.T) {
	h, _ := gitLabCIFixture(t)
	out := h.followUp(t, "ci", "g/team/api!2", "g/sub/app!3", "--json")
	var results []ciPRResult
	if err := json.Unmarshal([]byte(out), &results); err != nil || len(results) != 2 || results[0].PR != "g/team/api!2" || results[1].PR != "g/sub/app!3" || results[1].Platform != review.GitLab {
		t.Fatalf("wrong batch order or identities: %s", out)
	}
}

func TestGitLabCISelection(t *testing.T) {
	h, s := gitLabCIFixture(t)
	for _, args := range [][]string{
		{"ci", "--platform", "gitlab", "--rerun-flakes", "--dry-run"},
		{"ci", "--rerun-flakes", "g/team/api!2"},
		{"ci", "org/app#3", "g/team/api!2"},
		{"ci", "--platform", "github", "g/team/api!2"},
		{"ci", "https://elsewhere.test/g/team/api/-/merge_requests/2"},
		{"ci", "--failed", "--bucket", "APPROVED"},
	} {
		if code := h.app.run(context.Background(), args); code != 2 || s.pipelineCalls != 0 {
			t.Fatalf("%v: exit %d, %s", args, code, h.stderr)
		}
	}
	testFetchRemotes(t, []string{"remote", "add", "origin", "git@alias.test:g/team/api.git"})
	s.find = func(target, source, branch string) (gitlab.MRRef, error) {
		if target != "g/team/api" || source != target || branch != "fix/issue" {
			t.Fatalf("wrong branch lookup: %s %s %s", target, source, branch)
		}
		return gitlab.MRRef{Project: target, IID: 2}, nil
	}
	out := h.followUp(t, "ci", "--platform", "auto")
	assertContainsAll(t, out, "g/team/api!2", "main.go:23")
}

func TestGitLabCIOnlyFetchesCurrentFailures(t *testing.T) {
	h, s := gitLabCIFixture(t)
	for _, state := range []string{"NO_CI", "SUCCESS", "PENDING", "CANCELED"} {
		s.mr.CIState = state
		h.followUp(t, "ci", "g/team/api!2")
	}
	if s.pipelineCalls != 0 {
		t.Fatal("unexpected pipeline lookup for non-failing MR")
	}
	s.mr.CIState = "FAILURE"
	s.pipeline.SHA = "new-commit"
	if code := h.app.run(context.Background(), []string{"ci", "g/team/api!2"}); code != 1 || s.jobCalls != 0 {
		t.Fatal("diagnosed a stale commit")
	}
	s.pipeline.SHA = s.mr.HeadSHA
	s.jobs = nil
	if code := h.app.run(context.Background(), []string{"ci", "g/team/api!2"}); code != 1 || s.traceCalls != 0 {
		t.Fatal("reported success without failed jobs")
	}
}

func TestGitLabCIFailedScan(t *testing.T) {
	h, s := gitLabCIFixture(t)
	other := s.mr
	other.Number, other.CIState = 3, "SUCCESS"
	s.openPRs = append(s.openPRs, other)
	for range 2 {
		out := h.followUp(t, "ci", "--failed", "--cache", "1h", "--summary", "--json")
		var r ciFailedReport
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Platform != review.GitLab || r.TotalPRs != 1 || len(r.Groups) != 1 || r.Groups[0].Classification != triage.CILikelyPRRegression {
			t.Fatalf("invalid scan: %s", out)
		}
	}
	if s.listCalls != 1 || s.fileCalls != 2 || s.traceCalls != 2 {
		t.Fatal("only the inbox should be cached")
	}
	h.followUp(t, "ci", "--failed", "--bucket", "APPROVED_CI_FAIL")
	if s.fileCalls != 2 {
		t.Fatal("filtered-out MRs should not request file lists")
	}
	s.filesErr = errors.New("commit changed")
	if code := h.app.run(context.Background(), []string{"ci", "--failed", "--json"}); code != 1 || s.traceCalls != 2 {
		t.Fatal("classified failures with an unverified file list")
	}
}

func TestGitLabCIFailedIncludesFeedbackAndConflicts(t *testing.T) {
	h, s := gitLabCIFixture(t)
	feedback, conflict := s.mr, s.mr
	feedback.Number = 3
	feedback.Comments = []review.Comment{{
		Author: &review.Author{Login: "dev"}, CreatedAt: h.app.now().Add(-time.Minute), Body: "Please clarify",
	}}
	conflict.Number, conflict.Mergeable = 4, "CONFLICTING"
	s.openPRs = append(s.openPRs, feedback, conflict)

	r := h.compactCI(t, 0, "--failed")
	checkCompactFailures(t, r, map[string]triage.Bucket{
		"g/team/api!2": triage.BucketCIFailed,
		"g/team/api!3": triage.BucketActionRequired,
		"g/team/api!4": triage.BucketConflicting,
	})
	r = h.compactCI(t, 0, "--failed", "--bucket=CI_FAILED")
	checkCompactFailures(t, r, map[string]triage.Bucket{"g/team/api!2": triage.BucketCIFailed})
	if s.pipelineCalls != 4 {
		t.Fatalf("got %d pipeline lookups, want 3 default and 1 filtered", s.pipelineCalls)
	}
}

func TestGitLabPartialLogs(t *testing.T) {
	h, s := gitLabCIFixture(t)
	s.traces[17] = "Error: HTTP 429 Too Many Requests: rate limit exceeded"
	s.jobs = append(s.jobs, review.Check{JobID: 18, Name: "no log", Status: "FAILURE"})
	out := h.followUp(t, "pack", "g/team/api!2", "--json", "--diff=false", "--anchors=false")
	var r packJSONBundle
	if err := json.Unmarshal([]byte(out), &r); err != nil || len(r.Diagnoses) != 2 || r.Diagnoses[1].Classification != triage.CIUnknown || len(r.Warnings) != 1 {
		t.Fatalf("lost partial evidence: %s", out)
	}
	for _, args := range [][]string{{"ci", "--json", "g/team/api!2"}, {"ci", "--failed", "--json"}} {
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), args); code != 1 {
			t.Fatalf("%v did not report a partial failure", args)
		}
		assertContainsAll(t, h.stdout.String(), "UNKNOWN", "LIKELY_EXTERNAL_OR_FLAKE")
	}
	if code := h.app.run(context.Background(), []string{"ack", "--ci", "--all-flakes", "--json"}); code != 1 {
		t.Fatal("did not report missing log")
	}
	if out := h.followUp(t, "ack", "--ci", "--list", "--json"); strings.Contains(out, "g/team/api!2") {
		t.Fatal("snoozed incomplete results")
	}
}

func TestGitLabCIAckVerificationFailure(t *testing.T) {
	h, s := gitLabCIFixture(t)
	h.followUp(t, "ack", "--ci", "g/team/api!2")
	s.filesErr = errors.New("unnecessary file query")
	h.followUp(t, "ack", "--ci", "--all-flakes", "--dry-run")
	if s.fileCalls != 0 || s.traceCalls != 0 {
		t.Fatal("already snoozed job fetched files or logs")
	}
	s.jobsErr = errors.New("jobs unavailable")
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--json"}); code != 0 {
		t.Fatalf("inbox exit %d", code)
	}
	assertContainsAll(t, h.stderr.String(), "cannot verify CI acknowledgment", "g/team/api!2")
	assertContainsAll(t, h.stdout.String(), "CI_FAILED")
	res := h.checkCompactWarning(t, "ci_ack_unverified", "cannot verify CI acknowledgment")
	if len(res.Items) != 1 || res.Items[0].NextAction != "inspect_ci" || res.Items[0].CIAckedLocally {
		t.Fatalf("unverified CI failure should still be visible: %+v", res.Items)
	}
}

func TestGitLabCompactFeedbackWithCIAck(t *testing.T) {
	h, svc := gitLabCIFixture(t)
	svc.openPRs[0].Comments = []review.Comment{{
		Author: &review.Author{Login: "dev"}, CreatedAt: h.app.now().Add(-time.Minute), Body: "Please clarify",
	}}
	h.followUp(t, "ack", "--ci", "g/team/api!2")
	got := h.compactInbox(t).Items[0]
	if got.Bucket != triage.BucketActionRequired || got.NextAction != "inspect_feedback" ||
		!got.CIAckedLocally || got.AckedLocally || got.LatestFeedback == nil || got.LatestFeedback.Excerpt != "Please clarify" {
		t.Fatalf("CI acknowledgment must leave feedback actionable: %+v", got)
	}
	if svc.pipelineCalls != 2 || svc.jobCalls != 2 || svc.traceCalls != 0 {
		t.Fatalf("unexpected requests: pipelines=%d jobs=%d traces=%d", svc.pipelineCalls, svc.jobCalls, svc.traceCalls)
	}
	if raw := h.followUp(t, "inbox", "--json"); strings.Contains(raw, "ciAckedLocally") {
		t.Fatal("changed the legacy CI acknowledgment flag for ACTION_REQUIRED")
	}
	svc.jobs[0].JobID++
	if retried := h.compactInbox(t).Items[0]; retried.CIAckedLocally || retried.NextAction != "inspect_ci" {
		t.Fatalf("new failure inherited the snooze: %+v", retried)
	}
}

func TestGitLabCIAckInboxAndWatch(t *testing.T) {
	h, s := gitLabCIFixture(t)
	check := func(bucket triage.Bucket, acked bool, flags ...string) {
		t.Helper()
		out := h.followUp(t, append([]string{"inbox", "--json"}, flags...)...)
		var items []triage.TriagedPR
		if err := json.Unmarshal([]byte(out), &items); err != nil || len(items) != 1 || items[0].Bucket != bucket || items[0].CIAckedLocally != acked {
			t.Fatalf("wanted %s, ciAcked=%v: %s", bucket, acked, out)
		}
	}
	check(triage.BucketCIFailed, false)
	h.followUp(t, "ack", "--ci", "g/team/api!2", "--until", "1h")
	check(triage.BucketCIFailed, false, "--no-acks")
	s.openPRs[0].HeadSHA = "new"
	check(triage.BucketCIFailed, false)
	s.openPRs[0] = s.mr
	s.id++
	check(triage.BucketCIFailed, false)
	s.id--
	if s.pipelineCalls != 1 {
		t.Fatalf("expected only the ACK lookup, got %d", s.pipelineCalls)
	}
	check(triage.BucketAwaitingReReview, true)
	s.openPRs[0].Comments = []review.Comment{{CreatedAt: h.app.now().Add(-time.Minute), Author: &review.Author{Login: "reviewer"}, Body: "Please clarify"}}
	check(triage.BucketActionRequired, false)
	s.openPRs[0] = s.mr
	s.reviewPRs = []review.Change{s.mr}
	s.reviewPRs[0].Author = "other"
	check(triage.BucketActionRequired, false, "--role", "reviewer")
	watch := []string{"watch", "--count", "1", "--json"}
	h.followUp(t, watch...)
	s.jobs[0].JobID++
	check(triage.BucketCIFailed, false)
	assertContainsAll(t, h.followUp(t, watch...), "g/team/api!2", "CI_FAILED")
	s.jobs[0].JobID--
	later := h.app.now().Add(time.Hour)
	h.app.now = func() time.Time { return later }
	calls := s.pipelineCalls
	check(triage.BucketCIFailed, false)
	if s.pipelineCalls != calls || s.traceCalls != 0 {
		t.Fatal("expired ACK should not check jobs, and inbox must never download traces")
	}
}

func TestGitLabCIAndPackRedactErrorContext(t *testing.T) {
	h, s := gitLabCIFixture(t)
	const marker = "onlysyntheticdata"
	s.traces[17] = "Error: fetch https://oauth2:" + marker + "@example.invalid/repo failed\n" +
		"Error: rejected ghp_" + marker + "\nError: deployment failed\naccess_key=" + marker
	for _, args := range [][]string{
		{"ci", "g/team/api!2", "--json"},
		{"pack", "g/team/api!2", "--json", "--diff=false", "--anchors=false"},
		{"pack", "g/team/api!2", "--raw", "--diff=false", "--anchors=false"},
	} {
		out := h.followUp(t, args...)
		if strings.Contains(out, marker) || !strings.Contains(out, "deployment failed") {
			t.Fatalf("%v exposed a credential or lost the failure", args)
		}
	}
}

func TestGitLabCIMissingDiffStats(t *testing.T) {
	h, s := gitLabCIFixture(t)
	s.mr.ChangedFiles = nil
	s.openPRs[0] = s.mr
	s.diffs = []gitlab.Diff{{DeletedFile: true, OldPath: "main.go"}}
	s.traces[17] = "Error: main.go:23: context deadline exceeded"
	for _, args := range [][]string{
		{"ci", "g/team/api!2", "--json"},
		{"pack", "g/team/api!2", "--json", "--diff=false", "--anchors=false"},
		{"ci", "--failed", "--json"},
	} {
		before := s.diffCalls
		out := h.followUp(t, args...)
		if s.diffCalls != before+1 || !strings.Contains(out, string(triage.CILikelyPRRegression)) || strings.Contains(out, string(triage.CILikelyExternalFlake)) {
			t.Fatalf("%v needs exactly one diff and a regression diagnosis, got %d calls: %s", args, s.diffCalls-before, out)
		}
	}
	s.fakeGitLabPack.diffErr = errors.New("diff unavailable")
	for _, args := range [][]string{{"ci", "g/team/api!2"}, {"ack", "--ci", "--all-flakes", "--json"}} {
		if code := h.app.run(context.Background(), args); code != 1 {
			t.Fatalf("%v diagnosed without a file list", args)
		}
	}
	if out := h.followUp(t, "ack", "--ci", "--list", "--json"); strings.Contains(out, "g/team/api!2") {
		t.Fatal("snoozed a failure with no confirmed files")
	}
	before := s.diffCalls
	out := h.followUp(t, "pack", "g/team/api!2", "--json")
	if s.diffCalls != before+1 || !strings.Contains(out, "diff unavailable") || strings.Contains(out, string(triage.CILikelyExternalFlake)) {
		t.Fatalf("pack retried or classified an unavailable diff: %s", out)
	}
}

func TestGitLabCIFailedRechecksCachedPipeline(t *testing.T) {
	h, s := gitLabCIFixture(t)
	h.followUp(t, "inbox", "--cache", "1h", "--json")
	s.filesErr = errors.New("unnecessary file query")
	for _, status := range []string{"success", "running"} {
		s.pipeline.Status = status
		out := h.followUp(t, "ci", "--failed", "--cache", "1h", "--json")
		var report ciFailedReport
		if err := json.Unmarshal([]byte(out), &report); err != nil || len(report.Results) != 0 || len(report.Groups) != 0 {
			t.Fatalf("unexpected result after retry: %s", out)
		}
	}
	if s.listCalls != 1 || s.pipelineCalls != 2 || s.jobCalls+s.fileCalls+s.traceCalls != 0 {
		t.Fatalf("calls: list=%d pipeline=%d jobs=%d files=%d traces=%d", s.listCalls, s.pipelineCalls, s.jobCalls, s.fileCalls, s.traceCalls)
	}
}

func TestGitLabInboxUsesActiveCIAckNote(t *testing.T) {
	h, s := gitLabCIFixture(t)
	h.followUp(t, "ack", "g/team/api!2", "--until", "1h", "--note", "old feedback")
	later := h.app.now().Add(2 * time.Hour)
	h.app.now = func() time.Time { return later }
	h.followUp(t, "ack", "--ci", "g/team/api!2", "--note", "runner timeout")
	for _, flags := range [][]string{{"--no-color"}, {"--format", "md"}} {
		out := h.followUp(t, append([]string{"inbox", "--all"}, flags...)...)
		if !strings.Contains(out, "runner timeout") || strings.Contains(out, "old feedback") {
			t.Fatalf("wrong ACK note: %s", out)
		}
	}
	s.jobs[0].JobID++
	if out := h.followUp(t, "inbox", "--all"); strings.Contains(out, "runner timeout") || strings.Contains(out, "old feedback") {
		t.Fatalf("retried job inherited a note: %s", out)
	}
}

func TestGitLabCISummaryCountsJobs(t *testing.T) {
	h, s := gitLabCIFixture(t)
	other := s.jobs[0]
	other.JobID++
	s.jobs = append(s.jobs, other)
	s.traces[other.JobID] = s.traces[17]
	out := h.followUp(t, "ci", "--failed", "--summary", "--lang", "en", "--no-color")
	assertContainsAll(t, out, "1 MR · 2 failing checks", "2 jobs")
	if row, _, _ := strings.Cut(out, "Next:"); strings.Count(row, "!2") != 1 {
		t.Fatalf("expected a single MR link for two jobs: %s", out)
	}
	out = h.followUp(t, "ci", "--failed", "--summary", "--lang", "zh", "--no-color")
	assertContainsAll(t, out, "2 个任务")
}

func TestGitLabCIRetryUpdatesPack(t *testing.T) {
	h, s := gitLabCIFixture(t)
	s.pipeline.Status = "success"
	if out := h.followUp(t, "ci", "g/team/api!2", "--json"); strings.TrimSpace(out) != "[]" {
		t.Fatalf("unexpected diagnostics: %s", out)
	}
	out := h.followUp(t, "pack", "g/team/api!2", "--json", "--anchors=false")
	var pack packJSONBundle
	if err := json.Unmarshal([]byte(out), &pack); err != nil || pack.PR.CIState != "SUCCESS" || pack.Bucket == triage.BucketCIFailed || len(pack.Warnings) != 0 {
		t.Fatalf("did not refresh stale CI: %s", out)
	}
}
