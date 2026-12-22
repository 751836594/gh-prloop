package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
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
	h.followUp(t, "ack", "--ci", "--all-flakes", "--dry-run")
	if s.traceCalls != 0 {
		t.Fatal("already snoozed job fetched its log")
	}
	s.jobsErr = errors.New("jobs unavailable")
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--json"}); code != 0 {
		t.Fatalf("inbox exit %d", code)
	}
	assertContainsAll(t, h.stderr.String(), "cannot verify CI acknowledgment", "g/team/api!2")
	assertContainsAll(t, h.stdout.String(), "CI_FAILED")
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
