package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

type compactPackGitHubFake struct {
	fakeService
	diffCalls int
	logCalls  atomic.Int32
}

func (s *compactPackGitHubFake) FetchPRDiff(ctx context.Context, owner, repo string, number int) (string, error) {
	s.diffCalls++
	return s.fakeService.FetchPRDiff(ctx, owner, repo, number)
}

func (s *compactPackGitHubFake) FetchJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error) {
	s.logCalls.Add(1)
	return s.fakeService.FetchJobLog(ctx, owner, repo, jobID)
}

func compactGitHubPackHarness(pr review.Change) (testHarness, *compactPackGitHubFake) {
	s := &compactPackGitHubFake{fakeService: fakeService{pr: pr, viewer: "me"}}
	return newTestHarness(s, nil), s
}

func compactPackFixture(platform string) review.Change {
	pr := review.Change{
		Repo: "example/project", Number: 42, Author: "alice", HeadSHA: "abcdef012345", State: "OPEN",
		Title: "Handle duplicate requests", URL: "https://github.com/example/project/pull/42",
		HeadCommitAuthor: "alice", HeadCommitDate: time.Unix(100, 0).UTC(), ChangedFiles: []string{"server.go"}, CIState: "SUCCESS",
	}
	if platform == review.GitLab {
		pr.Platform, pr.URL = review.GitLab, "https://gitlab.com/example/project/-/merge_requests/42"
	}
	return pr
}

func runCompactPack(t *testing.T, h testHarness, ref string, flags ...string) packSummary {
	t.Helper()
	h.stdout.Reset()
	h.stderr.Reset()
	args := append([]string{"pack", ref, "--json", "--compact"}, flags...)
	if code := h.app.run(context.Background(), args); code != 0 {
		t.Fatalf("pack exit %d: %s", code, h.stderr)
	}
	out := h.stdout.String()
	if !strings.HasSuffix(out, "\n") || strings.Count(out, "\n") != 1 {
		t.Fatalf("expected one JSON line, got %.400q", out)
	}
	for _, field := range []string{"pr", "markdown", "latestFeedback", "unaddressedFeedback", "diffHunk"} {
		if strings.Contains(out, `"`+field+`":`) {
			t.Errorf("unexpected field %q in compact pack", field)
		}
	}
	var got packSummary
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.SchemaVersion != 1 || got.CheckedScope.Source != "change" || len(got.Items) != 1 || got.Warnings == nil {
		t.Fatalf("unexpected envelope: %.400s", out)
	}
	return got
}

func TestCompactPackFlagValidation(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		flags         []string
	}{
		{"requires json", "--compact requires --json", []string{"--compact"}},
		{"raw conflict", "--raw cannot be combined with --json", []string{"--json", "--compact", "--raw"}},
		{"anchor conflict", "--anchors=true cannot be combined with --compact", []string{"--json", "--compact", "--anchors=true"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newTestHarness(nil, errors.New("unexpected service call"))
			args := append([]string{"pack", "example/project#42"}, tc.flags...)
			if code := h.app.run(context.Background(), args); code != 2 || !strings.Contains(h.stderr.String(), tc.message) {
				t.Fatalf("exit %d: %s", code, h.stderr)
			}
		})
	}
}

func TestCompactPackGitHubPerspectives(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	line := 37
	reply := review.Comment{
		Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(103, 0).UTC(), URL: pr.URL + "#discussion_r5",
		Body: "Check the duplicate call", DiffHunk: "inline hunk is omitted",
	}
	pr.Comments = []review.Comment{
		{Author: &review.Author{Login: "me"}, CreatedAt: time.Unix(101, 0).UTC(), Body: "Where is this called?"},
		{Author: &review.Author{Login: pr.Author}, CreatedAt: time.Unix(102, 0).UTC(), Body: "Updated the call"},
	}
	pr.ReviewThreads = []review.Thread{{Path: "server.go", Line: &line, IsOutdated: true, Comments: []review.Comment{reply}}}
	outdated := true
	wantReply := packFeedbackItem{
		Unaddressed: true,
		ProgressEvent: triage.ProgressEvent{
			Kind: "thread", At: reply.CreatedAt, Author: reply.Author.Login, URL: reply.URL,
			Path: "server.go", Line: &line, Outdated: &outdated, Excerpt: reply.Body,
		},
	}
	for _, tc := range []struct {
		role, action string
		count        int
	}{
		{"author", "inspect_feedback", 1},
		{"reviewer", "review", 2},
	} {
		t.Run(tc.role, func(t *testing.T) {
			h, svc := compactGitHubPackHarness(pr)
			got := runCompactPack(t, h, pr.Ref(), "--role="+tc.role)
			item := got.Items[0]
			if got.Platform != platformGitHub || got.Host != "github.com" || got.Viewer != "me" || string(got.CheckedScope.Role) != tc.role {
				t.Fatalf("wrong source or perspective: %+v / %+v", got.summarySource, got.CheckedScope)
			}
			if svc.diffCalls != 0 || !slices.Equal(svc.statusCalls, []bool{true}) || got.CheckedScope.Diff {
				t.Errorf("detail calls %v, diff calls %d, scope %+v", svc.statusCalls, svc.diffCalls, got.CheckedScope)
			}
			if item.Author != pr.Author || item.HeadSHA != pr.HeadSHA || item.NextAction != tc.action || item.FeedbackCount != tc.count || len(item.Feedback) != tc.count {
				t.Fatalf("unexpected item for %s: %+v", tc.role, item)
			}
			ev := item.Feedback[len(item.Feedback)-1]
			if !reflect.DeepEqual(ev, wantReply) {
				t.Errorf("unexpected reply: %+v", ev)
			}
		})
	}
}

func TestCompactPackGitLabDiscussion(t *testing.T) {
	mr := compactPackFixture(review.GitLab)
	line := 12
	mr.ReviewThreads = []review.Thread{
		{Path: "server.go", Line: &line, DiffSide: "old", DiscussionID: "open", Comments: []review.Comment{
			{Author: &review.Author{Login: "me"}, CreatedAt: time.Unix(101, 0).UTC(), Body: "Can we add a case?"},
			{Author: &review.Author{Login: mr.Author}, CreatedAt: time.Unix(102, 0).UTC(), Body: "Added another case"},
			{Author: &review.Author{Login: mr.Author}, CreatedAt: time.Unix(102, 500_000_000).UTC(), Body: "@coderabbitai review"},
			{Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(103, 0).UTC(), Body: "One more case to consider"},
		}},
		{IsResolved: true, Comments: []review.Comment{
			{Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(104, 0).UTC(), Body: "Resolved"},
		}},
	}
	for _, tc := range []struct {
		role, action string
		pending      []bool
	}{
		{"author", "inspect_feedback", []bool{true}},
		{"reviewer", "review", []bool{false, true, false}},
	} {
		t.Run(tc.role, func(t *testing.T) {
			svc := &fakeGitLabPack{mr: mr}
			got := runCompactPack(t, gitLabPackHarness(svc), mr.Ref(), "--role="+tc.role, "--anchors=false")
			item := got.Items[0]
			if svc.diffCalls != 0 || got.CheckedScope.Diff || got.Platform != review.GitLab || got.Host != "gitlab.com" {
				t.Errorf("unexpected diff call or scope: %d / %+v / %+v", svc.diffCalls, got.CheckedScope, got.summarySource)
			}
			if item.NextAction != tc.action || item.FeedbackCount != 1 || len(item.Feedback) != len(tc.pending) {
				t.Fatalf("unexpected discussion for %s: %+v", tc.role, item)
			}
			for i, ev := range item.Feedback {
				if ev.Unaddressed != tc.pending[i] || ev.DiscussionID != "open" || ev.DiffSide != "old" ||
					ev.Path != "server.go" || ev.Line == nil || *ev.Line != line {
					t.Errorf("feedback[%d] = %+v", i, ev)
				}
			}
		})
	}
}

func TestCompactPackGitLabDiscussionTruncation(t *testing.T) {
	mr := compactPackFixture(review.GitLab)
	author := &review.Author{Login: mr.Author}
	at := time.Unix(101, 0).UTC()
	comments := []review.Comment{
		{Author: &review.Author{Login: "me"}, CreatedAt: at, Body: "Can we cover the error case?"},
		{Author: author, CreatedAt: at.Add(time.Second), Body: "I'll add a test."},
		{Author: author, CreatedAt: at.Add(2 * time.Second), Body: "The new test is ready."},
	}
	peer := &review.Author{Login: "dev"}
	for i := range maxPackFeedback {
		comments = append(comments, review.Comment{
			Author: peer, CreatedAt: at.Add(time.Duration(i+3) * time.Second), Body: fmt.Sprintf("Context note %d", i),
		})
	}
	for _, tc := range []struct {
		name, state               string
		keepOlder, replyInPreview bool
		pending                   int
	}{
		{"displaced reply", "OPEN", true, false, 2},
		{"visible reply", "OPEN", false, true, 3},
		{"merged", "MERGED", false, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			notes := slices.Clone(comments)
			if tc.replyInPreview {
				notes[len(notes)-1].Author = author
			}
			change := mr
			change.State = tc.state
			change.ReviewThreads = []review.Thread{{Path: "server.go", Comments: notes}}
			h := gitLabPackHarness(&fakeGitLabPack{mr: change})
			got := runCompactPack(t, h, change.Ref(), "--role=reviewer")
			item := got.Items[0]
			if len(item.Feedback) != maxPackFeedback || item.FeedbackCount != tc.pending || !slices.Contains(got.Warnings, "feedback_truncated") {
				t.Fatalf("unexpected feedback count or warning: %+v / %v", item, got.Warnings)
			}
			for i, ev := range item.Feedback {
				want := notes[len(notes)-maxPackFeedback+i]
				if i == 0 && tc.keepOlder {
					want = notes[2]
				}
				if ev.Excerpt != want.Body || !ev.At.Equal(want.CreatedAt) || ev.Unaddressed != (tc.state == "OPEN" && want.Author == author) {
					t.Errorf("feedback[%d] = %+v, want note %q at %v", i, ev, want.Body, want.CreatedAt)
				}
			}
			if tc.keepOlder {
				markdown := h.followUp(t, "pack", change.Ref(), "--role=reviewer", "--raw", "--anchors=false")
				assertContainsAll(t, markdown, notes[1].Body, notes[2].Body, notes[3].Body)
			}
		})
	}
}

func TestCompactPackInlineCommandFeedback(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	pr.Author, pr.HeadCommitAuthor = "me", "me"
	dev := &review.Author{Login: "dev"}
	const mixed = "/retest\nPlease cover the error case."
	pr.ReviewThreads = []review.Thread{{Path: "server.go", Comments: []review.Comment{
		{Author: dev, CreatedAt: time.Unix(101, 0).UTC(), Body: mixed},
		{Author: dev, CreatedAt: time.Unix(102, 0).UTC(), Body: " /retest "},
		{Author: dev, CreatedAt: time.Unix(103, 0).UTC(), Body: "@CodeRabbitAI review"},
	}}}
	h, svc := compactGitHubPackHarness(pr)
	svc.openPRs = []review.Change{pr}
	item := runCompactPack(t, h, pr.Ref()).Items[0]
	if item.FeedbackCount != 1 || len(item.Feedback) != 1 || !item.Feedback[0].Unaddressed || item.Feedback[0].Excerpt != mixed {
		t.Fatalf("pack feedback = %+v", item)
	}
	ci, inbox := h.compactCI(t, 0, pr.Ref()), h.compactInbox(t)
	if len(ci.Items) != 1 || len(inbox.Items) != 1 {
		t.Fatalf("expected one CI and inbox item, got %d and %d", len(ci.Items), len(inbox.Items))
	}
	for _, summary := range []changeSummary{ci.Items[0].changeSummary, inbox.Items[0]} {
		if summary.FeedbackCount != 1 || !reflect.DeepEqual(summary.LatestFeedback, &item.Feedback[0].ProgressEvent) {
			t.Errorf("feedback differs from pack: %+v", summary)
		}
	}
}

func compactPackDiffHarness(platform string) (h testHarness, ref string, calls func() int) {
	pr := compactPackFixture(platform)
	pr.ChangedFiles = []string{"server.go", "go.sum", "other.go"}
	diffs := []gitlab.Diff{
		{NewPath: "server.go", Patch: "@@ -0,0 +1 @@\n+new server line\n"},
		{NewPath: "go.sum", Patch: "@@ -0,0 +1 @@\n+new lock line\n"},
		{NewPath: "other.go", Patch: "@@ -0,0 +1 @@\n+other line\n"},
	}
	if platform == review.GitLab {
		svc := &fakeGitLabPack{mr: pr, diffs: diffs}
		return gitLabPackHarness(svc), pr.Ref(), func() int { return svc.diffCalls }
	}
	h, svc := compactGitHubPackHarness(pr)
	svc.diff, _ = gitlab.UnifiedDiff(diffs)
	return h, pr.Ref(), func() int { return svc.diffCalls }
}

func TestCompactPackDiffOptions(t *testing.T) {
	for _, platform := range []string{platformGitHub, review.GitLab} {
		for _, tc := range []struct {
			name, match, diff, warning string
			maxLines                   int
			flags                      []string
		}{
			{"line cap", "", "+++ b/server.go", "diff_truncated", 3, []string{"--diff", "--max-diff-lines=3"}},
			{"file implies diff", "go.sum", "+new lock line", "", 0, []string{"--diff=false", "--file=go.sum", "--max-diff-lines=0"}},
			{"unmatched file", "missing.go", "", "diff_no_match", 400, []string{"--file=missing.go"}},
		} {
			t.Run(platform+"/"+tc.name, func(t *testing.T) {
				h, ref, calls := compactPackDiffHarness(platform)
				got := runCompactPack(t, h, ref, tc.flags...)
				item, scope := got.Items[0], got.CheckedScope
				if calls() != 1 || !scope.Diff || scope.MaxDiffLines == nil || *scope.MaxDiffLines != tc.maxLines || strings.Join(scope.FileFilters, ",") != tc.match {
					t.Errorf("diff calls %d, scope %+v", calls(), scope)
				}
				if !strings.HasSuffix(item.Diff, tc.diff) || (tc.diff == "" && item.Diff != "") || strings.Contains(item.Diff, "other.go") {
					t.Errorf("unexpected diff: %q", item.Diff)
				}
				warnings := strings.Join(got.Warnings, "\n")
				if tc.warning != "" && !strings.Contains(warnings, tc.warning) {
					t.Errorf("warnings %v missing %q", got.Warnings, tc.warning)
				}
				if tc.name == "line cap" {
					assertContainsAll(t, warnings, "diff_files_skipped", "diff_files_omitted")
				}
			})
		}
	}
}

func TestCompactPackGitHubDiffUnavailable(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	h, svc := compactGitHubPackHarness(pr)
	svc.diffErr = errors.New("synthetic diff fetch failure")
	got := runCompactPack(t, h, pr.Ref(), "--diff")
	if svc.diffCalls != 1 || !got.CheckedScope.Diff || got.Items[0].Diff != "" || !slices.Equal(got.Warnings, []string{"diff_unavailable"}) {
		t.Errorf("diff calls %d, scope %+v, warnings %v", svc.diffCalls, got.CheckedScope, got.Warnings)
	}
}

func TestCompactPackKeepsLegacyJSON(t *testing.T) {
	for _, platform := range []string{platformGitHub, review.GitLab} {
		t.Run(platform, func(t *testing.T) {
			h, ref, calls := compactPackDiffHarness(platform)
			args := []string{"pack", ref, "--role=reviewer", "--json", "--compact=false"}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("pack exit %d: %s", code, h.stderr)
			}
			var got packJSONBundle
			if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
				t.Fatal(err)
			}
			if calls() != 1 || got.PR.Repo != "example/project" || got.PR.Number != 42 || got.Role != triage.RoleReviewer || strings.Contains(h.stdout.String(), `"schemaVersion"`) {
				t.Fatalf("legacy pack changed: %d diff calls, repo %q, number %d, role %q", calls(), got.PR.Repo, got.PR.Number, got.Role)
			}
			assertContainsAll(t, got.Markdown, "## Changed Files", "+new server line", "## Review Checklist")
		})
	}
}

func TestCompactPackGitLabFileFallback(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		knownEmpty bool
		fail, diff bool
		calls      int
		warnings   []string
	}{
		{name: "missing list", file: "fallback.go", calls: 1, warnings: []string{"changed_files_from_diff"}},
		{name: "known empty list", knownEmpty: true},
		{name: "diff requested", file: "fallback.go", diff: true, calls: 1, warnings: []string{"changed_files_from_diff"}},
		{name: "unavailable", fail: true, calls: 1, warnings: []string{"changed_files_unavailable"}},
		{name: "requested diff unavailable", fail: true, diff: true, calls: 1, warnings: []string{"changed_files_unavailable", "diff_unavailable"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := compactPackFixture(review.GitLab)
			mr.ChangedFiles = nil
			if tc.knownEmpty {
				mr.FileStats = []review.ChangedFile{}
			}
			svc := &fakeGitLabPack{mr: mr, diffs: []gitlab.Diff{{NewPath: "fallback.go", Patch: "@@ -0,0 +1 @@\n+fallback line\n"}}}
			if tc.fail {
				svc.diffErr = errors.New("synthetic diff fetch failure")
			}
			got := runCompactPack(t, gitLabPackHarness(svc), mr.Ref(), fmt.Sprintf("--diff=%t", tc.diff))
			item := got.Items[0]
			if svc.diffCalls != tc.calls || !slices.Equal(got.Warnings, tc.warnings) {
				t.Errorf("diff calls %d, warnings %v", svc.diffCalls, got.Warnings)
			}
			if item.ChangedFiles == nil || strings.Join(item.ChangedFiles, ",") != tc.file || item.ChangedFilesTotal != len(item.ChangedFiles) {
				t.Errorf("got files %v with total %d", item.ChangedFiles, item.ChangedFilesTotal)
			}
			if strings.Contains(item.Diff, "+fallback line") != (tc.diff && !tc.fail) {
				t.Errorf("unexpected diff: %q", item.Diff)
			}
		})
	}
}

func TestCompactPackGitHubCI(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	pr.CIState = "FAILURE"
	pr.Checks = []review.Check{{Name: "test", Conclusion: "FAILURE", JobID: 7, DetailsURL: pr.URL + "/checks"}}
	h, svc := compactGitHubPackHarness(pr)
	svc.jobLogs = map[int64]string{7: compactPackJobLog}
	withoutCI := runCompactPack(t, h, pr.Ref(), "--ci=false")
	assertCompactPackCIUnfetched(t, withoutCI, pr)
	if svc.logCalls.Load() != 0 {
		t.Fatal("--ci=false fetched a job log")
	}
	withCI := runCompactPack(t, h, pr.Ref())
	assertCompactPackJob(t, h, withCI, pr.Checks[0])
	if svc.logCalls.Load() != 1 || svc.diffCalls != 0 {
		t.Errorf("unexpected requests: %d logs, %d diffs", svc.logCalls.Load(), svc.diffCalls)
	}
	svc.jobLogs = nil
	missingLog := runCompactPack(t, h, pr.Ref())
	if svc.logCalls.Load() != 2 || !slices.Contains(missingLog.Warnings, ciDiagnosisIncomplete) {
		t.Errorf("unavailable log produced %d total log requests and warnings %v", svc.logCalls.Load(), missingLog.Warnings)
	}
}

func TestCompactPackGitLabCI(t *testing.T) {
	mr := compactPackFixture(review.GitLab)
	mr.CIState, mr.PipelineURL = "FAILURE", "https://gitlab.com/example/project/-/pipelines/8"
	check := review.Check{Name: "test", Conclusion: "FAILURE", JobID: 7, DetailsURL: "https://gitlab.com/example/project/-/jobs/7"}
	mr.Checks = []review.Check{{Name: check.Name, Conclusion: check.Conclusion}}
	svc := &fakeGitLabPack{
		mr: mr, jobs: []review.Check{check}, traces: map[int64]string{7: compactPackJobLog},
		pipeline: gitlab.Pipeline{ID: 8, Status: "failed", SHA: mr.HeadSHA, ProjectID: 9},
	}
	h := gitLabPackHarness(svc)
	withoutCI := runCompactPack(t, h, mr.Ref(), "--ci=false")
	assertCompactPackCIUnfetched(t, withoutCI, mr)
	if svc.pipelineCalls+svc.jobCalls+svc.traceCalls != 0 {
		t.Fatal("--ci=false requested CI diagnoses")
	}
	svc.mr.Checks = []review.Check{{Name: "stale failure", Conclusion: "FAILURE"}}
	svc.mr.ChecksTruncated = true
	withCI := runCompactPack(t, h, mr.Ref())
	assertCompactPackJob(t, h, withCI, check)
	if withCI.Items[0].PipelineURL != mr.PipelineURL || slices.Contains(withCI.Warnings, "checks_incomplete") {
		t.Fatalf("missing pipeline or stale job warning: %+v", withCI)
	}
	if svc.pipelineCalls != 1 || svc.jobCalls != 1 || svc.traceCalls != 1 || svc.diffCalls != 0 || svc.fileCalls != 0 {
		t.Errorf("unexpected requests: %d pipelines, %d jobs, %d traces, %d diffs, %d file lists", svc.pipelineCalls, svc.jobCalls, svc.traceCalls, svc.diffCalls, svc.fileCalls)
	}
	svc.pipeline.Status = "success"
	updated := runCompactPack(t, h, mr.Ref()).Items[0]
	if updated.CIState != "SUCCESS" || len(updated.Diagnoses) != 0 || len(updated.FailingChecks) != 0 || updated.NextAction == "inspect_ci" {
		t.Errorf("new pipeline status retained stale failures: %+v", updated)
	}
}

const compactPackJobLog = "unrelated full log line\nerror: server.go invalid value\nError: Authorization: Bearer synthetic-marker\nerror: second\nerror: third\nerror: fourth\n"

func assertCompactPackCIUnfetched(t *testing.T, got packSummary, pr review.Change) {
	t.Helper()
	item := got.Items[0]
	if got.CheckedScope.CI || len(item.Diagnoses) != 0 || item.CIState != pr.CIState || item.PipelineURL != "" || !slices.Equal(item.FailingChecks, []string{"test"}) {
		t.Errorf("--ci=false did not retain CI facts: scope %+v, item %+v", got.CheckedScope, item)
	}
}

func assertCompactPackJob(t *testing.T, h testHarness, got packSummary, expected review.Check) {
	t.Helper()
	item := got.Items[0]
	if !got.CheckedScope.CI || len(item.Diagnoses) != 1 || !slices.Equal(item.FailingChecks, []string{expected.Name}) {
		t.Fatalf("unexpected diagnoses: scope %+v, item %+v", got.CheckedScope, item)
	}
	job := item.Diagnoses[0]
	if job.Classification != triage.CILikelyPRRegression || job.Signature == "" || job.DetailsURL != expected.DetailsURL || len(job.ErrorLines) != 3 {
		t.Errorf("incomplete diagnosis: %+v", job)
	}
	for _, unwanted := range []string{"unrelated full log line", "synthetic-marker"} {
		if strings.Contains(h.stdout.String(), unwanted) {
			t.Errorf("compact diagnosis included %q", unwanted)
		}
	}
}

func TestCompactPackTerminalContext(t *testing.T) {
	for _, platform := range []string{platformGitHub, review.GitLab} {
		for _, state := range []string{"MERGED", "CLOSED"} {
			t.Run(platform+"/"+state, func(t *testing.T) {
				pr := compactPackFixture(platform)
				pr.State = state
				pr.Comments = []review.Comment{{Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(110, 0).UTC(), Body: "For next time"}}
				var h testHarness
				role := "author"
				if platform == review.GitLab {
					h = gitLabPackHarness(&fakeGitLabPack{mr: pr})
					role = "reviewer"
				} else {
					h, _ = compactGitHubPackHarness(pr)
				}
				got := runCompactPack(t, h, pr.Ref(), "--role="+role).Items[0]
				if got.State != state || got.NextAction != "none" || got.Bucket != "" || got.FeedbackCount != 0 || strings.Contains(h.stdout.String(), `"bucket"`) {
					t.Errorf("unexpected terminal context: %+v", got)
				}
				if len(got.Feedback) != 1 || got.Feedback[0].Unaddressed || got.Feedback[0].Excerpt != "For next time" {
					t.Errorf("unexpected historical feedback: %+v", got.Feedback)
				}
			})
		}
	}
}

func TestCompactPackBoundedOutputAndCopy(t *testing.T) {
	pr := compactPackFixture(platformGitHub)
	pr.HistoryTruncated, pr.ChecksTruncated = true, true
	pr.ChangedFilesTotal = 123
	pr.Body = strings.Repeat("large description ", 800)
	for i := range 99 {
		pr.ChangedFiles = append(pr.ChangedFiles, fmt.Sprintf("pkg/file-%d.go", i))
	}
	for i := range 14 {
		pr.Comments = append(pr.Comments, review.Comment{
			Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(110+int64(i), 0).UTC(),
			Body: fmt.Sprintf("Comment %d <tag> ", i) + strings.Repeat("反馈", 600),
		})
	}
	h, svc := compactGitHubPackHarness(pr)
	got := runCompactPack(t, h, pr.Ref())
	compact := h.stdout.String()
	item := got.Items[0]
	if len(item.ChangedFiles) != 12 || item.ChangedFilesTotal != 123 || item.FeedbackCount != 14 || len(item.Feedback) != 8 {
		t.Fatalf("file and feedback limits differ: %d of %d paths, %d of %d feedback", len(item.ChangedFiles), item.ChangedFilesTotal, len(item.Feedback), item.FeedbackCount)
	}
	for i, ev := range item.Feedback {
		if !ev.Unaddressed || !ev.Truncated || utf8.RuneCountInString(ev.Excerpt) != 240 || !strings.HasPrefix(ev.Excerpt, fmt.Sprintf("Comment %d <tag>", i+6)) {
			t.Errorf("feedback[%d] = %+v", i, ev)
		}
	}
	assertContainsAll(t, strings.Join(got.Warnings, "\n"), "history_incomplete", "checks_incomplete", "changed_files_truncated",
		"changed_files_incomplete", "feedback_truncated", "feedback_excerpt_truncated")
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", pr.Ref(), "--json"}); code != 0 || len(compact)*6 >= h.stdout.Len() {
		t.Fatalf("legacy exit %d, sizes compact=%d legacy=%d", code, len(compact), h.stdout.Len())
	}
	var copied string
	h.app.copyClipboard = func(_ context.Context, payload string) error { copied = payload; return nil }
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", pr.Ref(), "--json", "--compact", "--copy"}); code != 0 {
		t.Fatalf("copy exit %d: %s", code, h.stderr)
	}
	if copied != compact || svc.diffCalls != 0 {
		t.Errorf("copy differs from stdout or fetched %d diffs", svc.diffCalls)
	}
	assertContainsAll(t, h.stdout.String(), "Copied", "raw JSON")
}
