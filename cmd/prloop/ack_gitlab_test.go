package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func gitLabAckCIFixture(t *testing.T, dir string) (testHarness, *fakeGitLabInbox) {
	t.Helper()
	h, svc := gitLabFollowUp(t, dir)
	svc.pipeline = gitlab.Pipeline{ID: 123, ProjectID: 456, SHA: "aaaa1111bbbb2222", Status: "failed"}
	svc.jobs = []review.Check{{Name: "unit tests", JobID: 17, Status: "FAILURE", Conclusion: "FAILURE"}}
	return h, svc
}

func gitLabAckCITestDir(t *testing.T, root string) string {
	t.Helper()
	instance, err := gitlabInstanceDir(root, "lab.test")
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(instance, "42", "ci")
}

func TestGitLabAckCIBatchRefsAndLocalManagement(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(dir, "missing-repo"))
	h, svc := gitLabAckCIFixture(t, dir)
	svc.jobs = append(svc.jobs, review.Check{Name: "unit tests", JobID: 29, Status: "FAILURE", Conclusion: "FAILURE"})
	h.followUp(t, "ack", "g/team/api!2", "--note", "human feedback")
	h.followUp(t, "ack", "--ci", "G/Team/API!2", "https://alias.test/g/team/api/-/merge_requests/2", "g/team/api!3",
		"--note", "runner outage", "--until", "2h")

	out := h.followUp(t, "ack", "--ci", "--list", "--json")
	var listed map[string]ackListJSONEntry
	if err := json.Unmarshal([]byte(out), &listed); err != nil || len(listed) != 2 {
		t.Fatalf("CI ack list: %v, %s", err, out)
	}
	wantUntil := h.app.now().Add(2 * time.Hour)
	for _, ref := range []string{"g/team/api!2", "g/team/api!3"} {
		entry := listed[ref]
		if entry.CIHeadSHA != svc.pipeline.SHA || entry.Note != "runner outage" || entry.Until == nil || !entry.Until.Equal(wantUntil) {
			t.Fatalf("%s: unexpected CI acknowledgment %+v", ref, entry)
		}
		if len(entry.CIFailingChecks) != 2 {
			t.Fatalf("%s: expected distinct fingerprints for same-named jobs, got %v", ref, entry.CIFailingChecks)
		}
		assertContainsAll(t, strings.Join(entry.CIFailingChecks, ","), "17", "29")
	}
	h.followUp(t, "ack", "--ci", "--undo", "g/team/api!2")
	if out := h.followUp(t, "ack", "--ci", "--list", "--json"); strings.Contains(out, "g/team/api!2") || !strings.Contains(out, "g/team/api!3") {
		t.Fatalf("CI undo did not remove just its target: %s", out)
	}
	h.followUp(t, "ack", "--ci", "--clear")
	if out := strings.TrimSpace(h.followUp(t, "ack", "--ci", "--list", "--json")); out != "{}" {
		t.Fatalf("CI clear left entries: %s", out)
	}
	out = h.followUp(t, "ack", "--list", "--json")
	assertContainsAll(t, out, "g/team/api!2", "human feedback")
	if strings.Contains(out, "ciHeadSha") || strings.Contains(out, "g/team/api!3") {
		t.Fatalf("ordinary state contains CI entries: %s", out)
	}
	if svc.pipelineCalls != 2 || svc.jobCalls != 2 || svc.traceCalls != 0 {
		t.Fatalf("expected only two pipeline and job lookups, got pipelines=%d jobs=%d traces=%d", svc.pipelineCalls, svc.jobCalls, svc.traceCalls)
	}
}

func TestGitLabAckCICurrentBranch(t *testing.T) {
	dir := testFetchRemotes(t,
		[]string{"remote", "add", "origin", "git@alias.test:me/fork.git"},
		[]string{"remote", "add", "upstream", "https://lab.test/g/team/api.git"})
	h, svc := gitLabAckCIFixture(t, dir)
	svc.find = func(target, source, branch string) (gitlab.MRRef, error) {
		if source != "me/fork" || branch != "fix/issue" {
			t.Fatalf("wrong branch source: %q, %q", source, branch)
		}
		if target == source {
			return gitlab.MRRef{}, gitlab.ErrNoMRForBranch
		}
		return gitlab.MRRef{Project: target, IID: 9}, nil
	}
	assertContainsAll(t, h.followUp(t, "ack", "--platform", "auto", "--ci"), "g/team/api!9", "aaaa1111")
	assertContainsAll(t, h.followUp(t, "ack", "--ci", "--undo"), "g/team/api!9")
	if out := strings.TrimSpace(h.followUp(t, "ack", "--ci", "--list", "--json")); out != "{}" {
		t.Fatalf("current branch CI undo left entries: %s", out)
	}
	if svc.pipelineCalls != 1 || svc.traceCalls != 0 {
		t.Fatalf("expected one pipeline lookup and no traces, got pipelines=%d traces=%d", svc.pipelineCalls, svc.traceCalls)
	}
}

func TestGitLabAckCISkipsMRWithoutFailedJobs(t *testing.T) {
	for _, tc := range []struct {
		name    string
		jobsErr error
		want    string
	}{
		{name: "no failed jobs", want: "no failing CI checks to snooze"},
		{name: "fetch error", jobsErr: errors.New("jobs unavailable"), want: "jobs unavailable"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			h, svc := gitLabAckCIFixture(t, dir)
			svc.jobs, svc.jobsErr = nil, tc.jobsErr
			args := []string{"ack", "--ci", "g/team/api!2", "--lang", "en"}
			if code := h.app.run(context.Background(), args); code != 1 {
				t.Fatalf("%v: exit %d, stderr %q", args, code, h.stderr.String())
			}
			assertContainsAll(t, h.stdout.String()+h.stderr.String(), "g/team/api!2", tc.want)
			if _, err := os.Stat(gitLabAckCITestDir(t, dir)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("CI ack created state or stat failed: %v", err)
			}
		})
	}
}

type gitLabAckTraceHook struct {
	*fakeGitLabInbox
	onTrace func() error
}

func (s gitLabAckTraceHook) FetchJobTrace(ctx context.Context, projectID, jobID int64) (string, error) {
	if err := s.onTrace(); err != nil {
		return "", err
	}
	return s.fakeGitLabInbox.FetchJobTrace(ctx, projectID, jobID)
}

func TestGitLabAckCIAllFlakesDryRunAndApply(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_DIR", filepath.Join(dir, "missing-repo"))
	h, svc := gitLabAckCIFixture(t, dir)
	svc.openPRs = []review.Change{{Platform: review.GitLab, Repo: "g/team/api", Number: 2,
		Author: "me", HeadSHA: svc.pipeline.SHA, CIState: "FAILURE", Mergeable: "MERGEABLE"}}
	feedback, conflict := svc.openPRs[0], svc.openPRs[0]
	feedback.Number, feedback.ReviewDecision = 3, "CHANGES_REQUESTED"
	conflict.Number, conflict.Mergeable = 4, "CONFLICTING"
	svc.openPRs = append(svc.openPRs, feedback, conflict)
	svc.mr.ChangedFiles = []string{"main.go"}
	svc.traces = map[int64]string{17: "Error: HTTP 429 Too Many Requests: rate limit exceeded while downloading runner package\n"}
	ciDir := gitLabAckCITestDir(t, dir)
	args := []string{"ack", "--ci", "--all-flakes", "--repo", "g/team/api", "--limit", "3", "--json"}
	out := h.followUp(t, append(args, "--dry-run")...)
	var rep ackAllFlakesReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || !rep.DryRun || rep.Scanned != 1 || len(rep.Snoozed) != 1 || len(rep.Skipped) != 0 {
		t.Fatalf("unexpected CI dry-run report: %v, %s", err, out)
	}
	if rep.Snoozed[0].PR != "g/team/api!2" || rep.Snoozed[0].HeadSHA != svc.pipeline.SHA {
		t.Fatalf("dry-run returned the wrong MR or commit: %+v", rep.Snoozed[0])
	}
	if _, err := os.Stat(ciDir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("dry-run created CI state or stat failed: %v", err)
	}

	// Simulate another command updating CI state while this one fetches the trace.
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		return gitLabAckTraceHook{fakeGitLabInbox: svc, onTrace: func() error {
			state := config.State{}
			state.SetAckWithMetaEntry("other/project!9", h.app.now(), config.AckMeta{CIHeadSHA: "other-sha", CIFailingChecks: []string{"other-check"}})
			return config.SaveState(ciDir, state)
		}}, nil
	}
	out = h.followUp(t, append(args, "--note", "runner rate limit", "--until", "1h")...)
	assertContainsAll(t, out, `"dryRun": false`, "g/team/api!2")
	state, err := config.LoadState(ciDir)
	if err != nil || len(state.Acks) != 2 || state.AckMeta["other/project!9"].CIHeadSHA != "other-sha" {
		t.Fatalf("CI apply did not retain the acknowledgment added during the fetch: %v, %+v", err, state)
	}
	meta := state.AckMeta["g/team/api!2"]
	if meta.Note != "runner rate limit" || meta.CIHeadSHA != svc.pipeline.SHA || meta.Until == nil || !meta.Until.Equal(h.app.now().Add(time.Hour)) {
		t.Fatalf("unexpected apply metadata: %+v", meta)
	}
	assertContainsAll(t, strings.Join(meta.CIFailingChecks, ","), "17")
	if svc.traceCalls != 2 {
		t.Fatalf("expected one trace for dry-run and one for apply, got %d", svc.traceCalls)
	}
}

func TestGitLabAckRejectsLinkedState(t *testing.T) {
	for _, segment := range []string{"gitlab", "instance", "account", "ci", "state.json"} {
		t.Run(segment, func(t *testing.T) {
			root := t.TempDir()
			h, _ := gitLabAckCIFixture(t, root)
			gh := config.State{}
			gh.SetAckWithMeta("org/project#3", h.app.now(), "private feedback", time.Time{})
			if err := config.SaveState(root, gh); err != nil {
				t.Fatal(err)
			}
			dir := gitLabAckCITestDir(t, root)
			account := filepath.Dir(dir)
			paths := map[string]string{
				"gitlab": filepath.Join(root, "gitlab"), "instance": filepath.Dir(account),
				"account": account, "ci": dir, "state.json": filepath.Join(dir, "state.json"),
			}
			link, target := paths[segment], root
			if segment == "state.json" {
				target = filepath.Join(root, "state.json")
			}
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			for _, op := range []string{"--list", "g/team/api!2", "--all-flakes", "--clear"} {
				h.stdout.Reset()
				code := h.app.run(context.Background(), []string{"ack", "--ci", op})
				if code != 1 || strings.Contains(h.stdout.String(), "private feedback") {
					t.Fatalf("%s followed a linked %s, exit %d", op, segment, code)
				}
			}
			state, err := config.LoadState(root)
			if err != nil || len(state.Acks) != 1 || state.AckNote("org/project#3") != "private feedback" {
				t.Fatalf("GitHub state changed, load error: %v", err)
			}
		})
	}
}
