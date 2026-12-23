package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

type fakeGitLabPack struct {
	statusTimeline                                 bool
	mu                                             sync.Mutex
	pipeline                                       gitlab.Pipeline
	jobs                                           []review.Check
	jobsErr                                        error
	traces                                         map[int64]string
	traceCalls, pipelineCalls, jobCalls, fileCalls int
	filesErr                                       error
	mr                                             review.Change
	ref                                            gitlab.MRRef
	diffs                                          []gitlab.Diff
	diffErr                                        error
	diffCalls                                      int
	find                                           func(target, source, branch string) (gitlab.MRRef, error)
}

func (s *fakeGitLabPack) FindOpenMRByBranch(_ context.Context, target, source, branch string) (gitlab.MRRef, error) {
	return s.find(target, source, branch)
}

func (s *fakeGitLabPack) GetMergeRequest(_ context.Context, ref gitlab.MRRef) (string, review.Change, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ref = ref
	mr := s.mr
	mr.Repo, mr.Number = ref.Project, ref.IID
	return "me", mr, nil
}

func (s *fakeGitLabPack) HeadPipeline(context.Context, gitlab.MRRef) (gitlab.Pipeline, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pipelineCalls++
	return s.pipeline, nil
}

func (s *fakeGitLabPack) FailedJobs(context.Context, gitlab.Pipeline) ([]review.Check, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.jobCalls++
	return s.jobs, s.jobsErr
}

func (s *fakeGitLabPack) FetchJobTrace(_ context.Context, projectID, jobID int64) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.traceCalls++
	trace, ok := s.traces[jobID]
	if projectID != s.pipeline.ProjectID || !ok {
		return "", errors.New("trace unavailable")
	}
	return trace, nil
}

func (s *fakeGitLabPack) CIChangedFiles(context.Context, gitlab.MRRef, string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.fileCalls++
	return s.mr.ChangedFiles, s.filesErr
}

func (s *fakeGitLabPack) FetchMRDiff(_ context.Context, ref gitlab.MRRef) ([]gitlab.Diff, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.diffCalls++
	if s.ref.Project != "" && ref != s.ref {
		return nil, errors.New("diff requested for a different MR")
	}
	return s.diffs, s.diffErr
}

func gitLabPackHarness(s *fakeGitLabPack) testHarness {
	h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
	h.app.gitlabPack = func(context.Context, string, *triage.BotFilter) (gitlabPackReader, error) { return s, nil }
	return h
}

func TestGitLabPackMatchesInbox(t *testing.T) {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	dev := &review.Author{Login: "dev"}
	line := 8
	mr := review.Change{
		Platform: review.GitLab, Repo: "g/sub/p", Number: 12, Author: "me", State: "OPEN",
		HeadSHA: "abc", ChangedFiles: []string{"new name.go"}, CIState: "SUCCESS",
		Comments: []review.Comment{
			{DatabaseID: 1, Author: dev, CreatedAt: at, Body: "Please add a test"},
			{DatabaseID: 2, Author: &review.Author{Login: "checks"}, CreatedAt: at, Body: "bot"},
		},
		ReviewThreads: []review.Thread{
			{IsResolved: true, Comments: []review.Comment{{DatabaseID: 3, Author: dev, CreatedAt: at}}},
			{DiscussionID: "unresolved", Path: "old name.go", Line: &line, DiffSide: "old", Comments: []review.Comment{
				{DatabaseID: 4, Author: dev, CreatedAt: at.Add(time.Minute), Body: "why remove it?", URL: "https://gitlab.example.test/g/sub/p/-/merge_requests/12#note_4"},
			}},
		},
	}
	s := &fakeGitLabPack{mr: mr, diffs: []gitlab.Diff{{OldPath: "old name.go", NewPath: "new name.go", RenamedFile: true, Patch: "@@ -8 +1 @@\n-old value\n+replacement\n"}}}
	h := gitLabPackHarness(s)
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		return &fakeGitLabInbox{fakeService: &fakeService{viewer: "me", openPRs: []review.Change{mr}}, id: 1}, nil
	}
	var inbox []triage.TriagedPR
	var pack packJSONBundle
	for _, tc := range []struct {
		args []string
		dst  any
	}{
		{[]string{"inbox", "--platform=gitlab"}, &inbox},
		{[]string{"pack", "g/sub/p!12"}, &pack},
	} {
		h.stdout.Reset()
		if code := h.app.run(context.Background(), append(tc.args, "--json", "--ignore-bots=checks")); code != 0 {
			t.Fatalf("%s exit %d: %s", tc.args[0], code, h.stderr)
		}
		if err := json.Unmarshal(h.stdout.Bytes(), tc.dst); err != nil {
			t.Fatal(err)
		}
	}
	if len(inbox) != 1 || pack.Platform != review.GitLab || pack.Role != triage.RoleAuthor || pack.Bucket != inbox[0].Bucket ||
		len(pack.UnaddressedFeedback) != 2 || pack.UnaddressedFeedback[1].DiscussionID != "unresolved" || !reflect.DeepEqual(pack.UnaddressedFeedback, inbox[0].UnaddressedFeedback) {
		t.Fatalf("inbox and pack disagree: %+v, %+v", inbox, pack)
	}
	assertContainsAll(t, pack.Markdown, "# MR Follow-up Context: g/sub/p!12", "old name.go:8", "(old side)", "#note_4", "-old value")
	if s.diffCalls != 1 || strings.Contains(pack.Markdown, "Current MR Diff") || strings.Contains(pack.Markdown, "0001-01-01") {
		t.Fatalf("unexpected author diff or date: %s", pack.Markdown)
	}
}

func TestGitLabPackInitialReviewDiscussion(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	author, dev := &review.Author{Login: "alice"}, &review.Author{Login: "dev"}
	mr := review.Change{
		Platform: review.GitLab, Author: author.Login, Repo: "g/p", Number: 1, ChangedFiles: []string{"main.go"},
		Comments: []review.Comment{
			{Author: author, CreatedAt: at, Body: "See main.go:1 for context"},
			{Author: &review.Author{Login: "checks"}, CreatedAt: at, Body: "automated check"},
		},
		ReviewThreads: []review.Thread{
			{Comments: []review.Comment{{Author: dev, CreatedAt: at.Add(time.Minute), Body: "still open"}}},
			{IsResolved: true, Comments: []review.Comment{{Author: dev, CreatedAt: at, Body: "already resolved"}}},
		},
		Reviews: []review.Review{{Author: dev, State: "APPROVED"}},
	}
	s := &fakeGitLabPack{mr: mr, diffs: []gitlab.Diff{{NewPath: "main.go", Patch: "@@ -0,0 +1 @@\n+first line\n"}}}
	h := gitLabPackHarness(s)
	args := []string{"pack", "g/p!1", "--role=reviewer", "--ignore-bots=checks", "--diff=false", "--json"}
	if code := h.app.run(context.Background(), args); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	var got packJSONBundle
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Bucket != triage.BucketActionRequired || len(got.UnaddressedFeedback) != 0 || s.diffCalls != 1 {
		t.Fatalf("initial review: bucket %s, %d pending replies, %d diff calls", got.Bucket, len(got.UnaddressedFeedback), s.diffCalls)
	}
	assertContainsAll(t, got.Markdown, "See main.go:1 for context", "still open", "Referenced diff context", "+first line")
	for _, unexpected := range []string{"automated check", "already resolved", "0001-01-01", "## Current MR Diff"} {
		if strings.Contains(got.Markdown, unexpected) {
			t.Errorf("unexpected %q in reviewer pack", unexpected)
		}
	}
}

func TestGitLabReviewerPackKeepsBothSidesOfOpenDiscussion(t *testing.T) {
	at := time.Date(2026, 1, 2, 10, 0, 0, 0, time.UTC)
	me, author := &review.Author{Login: "me"}, &review.Author{Login: "alice"}
	mr := review.Change{
		Platform: review.GitLab, Repo: "g/p", Number: 1, Author: author.Login,
		ReviewThreads: []review.Thread{
			{DiscussionID: "open", Comments: []review.Comment{
				{Author: me, CreatedAt: at, Body: "Should we retry?"},
				{Author: author, CreatedAt: at.Add(time.Minute), Body: "Yes, updated."},
			}},
			{IsResolved: true, Comments: []review.Comment{{Author: me, CreatedAt: at, Body: "Resolved question"}}},
		},
	}
	h := gitLabPackHarness(&fakeGitLabPack{mr: mr})
	if code := h.app.run(context.Background(), []string{"pack", "g/p!1", "--role=reviewer", "--json"}); code != 0 {
		t.Fatal(h.stderr.String())
	}
	var got packJSONBundle
	if err := json.Unmarshal(h.stdout.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, got.Markdown, "Should we retry?", "Yes, updated.")
	if strings.Contains(got.Markdown, "Resolved question") || len(got.UnaddressedFeedback) != 1 || got.UnaddressedFeedback[0].Author != author.Login {
		t.Fatalf("expected only the author's reply to be pending: %+v", got.UnaddressedFeedback)
	}
}

func TestGitLabPackDiffPolicy(t *testing.T) {
	line := 1
	for _, tc := range []struct {
		name                         string
		flags                        []string
		link                         string
		reviewer, position, outdated bool
		calls                        int
		full, snippet                bool
	}{
		{name: "author metadata only"},
		{name: "author diff", flags: []string{"--diff"}, calls: 1, full: true},
		{name: "file implies diff", flags: []string{"--file=main.go"}, calls: 1, full: true},
		{name: "only position", position: true, calls: 1, snippet: true},
		{name: "source branch link", link: "https://gitlab.com/g/p/-/blob/feature/test/main.go#L1", calls: 1, snippet: true},
		{name: "other project link", link: "https://gitlab.com/other/p/-/blob/feature/test/main.go#L1"},
		{name: "target branch link", link: "https://gitlab.com/g/p/-/blob/main/main.go#L1"},
		{name: "old version", position: true, outdated: true},
		{name: "anchors disabled", position: true, flags: []string{"--anchors=false"}},
		{name: "same diff for both", position: true, flags: []string{"--diff"}, calls: 1, full: true, snippet: true},
		{name: "reviewer", reviewer: true, calls: 1, full: true},
		{name: "reviewer suppresses diff", reviewer: true, flags: []string{"--diff=false"}},
		{name: "reviewer snippet only", reviewer: true, position: true, flags: []string{"--diff=false"}, calls: 1, snippet: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mr := review.Change{Platform: review.GitLab, Author: "me", Repo: "g/p", Number: 1, Body: "Review description", ChangedFiles: []string{"main.go"}}
			if tc.link != "" {
				mr.URL = "https://gitlab.com/g/p/-/merge_requests/1"
				mr.HeadRepo, mr.HeadRef, mr.BaseRef = mr.Repo, "feature/test", "main"
				mr.Comments = []review.Comment{{Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(2, 0), Body: tc.link}}
			}
			if tc.position {
				mr.ReviewThreads = []review.Thread{{DiffSide: "new", Path: "main.go", Line: &line, IsOutdated: tc.outdated, Comments: []review.Comment{
					{Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(2, 0), Body: "follow up"},
				}}}
			}
			args := []string{"pack", "g/p!1", "--raw"}
			if tc.reviewer {
				mr.Author = "dev"
				args = append(args, "--role=reviewer")
				mr.Comments = []review.Comment{{Author: &review.Author{Login: "me"}, CreatedAt: time.Unix(1, 0), Body: "question"}}
			}
			s := &fakeGitLabPack{mr: mr, diffs: []gitlab.Diff{{NewPath: "main.go", Patch: "@@ -0,0 +1 @@\n+first line\n"}}}
			h := gitLabPackHarness(s)
			if code := h.app.run(context.Background(), append(args, tc.flags...)); code != 0 {
				t.Fatalf("exit %d: %s", code, h.stderr)
			}
			got := h.stdout.String()
			if tc.link != "" && !strings.Contains(got, tc.link) {
				t.Errorf("missing original link %s", tc.link)
			}
			if s.diffCalls != tc.calls || strings.Contains(got, "## Current MR Diff") != tc.full || strings.Contains(got, "Referenced diff context") != tc.snippet ||
				strings.Contains(got, "(outdated)") != tc.outdated || strings.Contains(got, "## MR Description") != tc.reviewer || strings.Contains(got, "GitHub") {
				t.Fatalf("%d diff call(s), unexpected output:\n%s", s.diffCalls, got)
			}
		})
	}
}

func TestGitLabPackGeneratedDiff(t *testing.T) {
	const path = "api/client.ts"
	line := 401
	s := &fakeGitLabPack{
		mr: review.Change{
			Platform: review.GitLab, Repo: "g/p", Number: 5, Author: "alice",
			ReviewThreads: []review.Thread{{Path: path, Line: &line, DiffSide: "new", Comments: []review.Comment{
				{Author: &review.Author{Login: "dev"}, CreatedAt: time.Unix(1, 0), Body: "Check the generated client"},
			}}},
		},
		diffs: []gitlab.Diff{
			{NewPath: path, GeneratedFile: true, Patch: "@@ -0,0 +1,401 @@\n" + strings.Repeat("+generated line\n", 400) + "+anchored change\n"},
			{NewPath: "app/client.ts", Patch: "@@ -1 +1 @@\n-old\n+business change\n"},
		},
	}
	for _, tc := range []struct{ file, want, unwanted string }{
		{"", "+business change", "+generated line"},
		{path, "+generated line", "+business change"},
	} {
		h := gitLabPackHarness(s)
		s.diffCalls = 0
		args := []string{"pack", "g/p!5", "--role=reviewer", "--file=" + tc.file}
		if code := h.app.run(context.Background(), args); code != 0 {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		beforeDiff, diff, ok := strings.Cut(h.stdout.String(), "## Current MR Diff\n")
		if !ok || s.diffCalls != 1 || !strings.Contains(diff, tc.want) || strings.Contains(diff, tc.unwanted) {
			t.Fatalf("--file=%q, %d diff calls, unexpected diff: %.400s", tc.file, s.diffCalls, diff)
		}
		if strings.Contains(diff, "Skipped lockfile/generated diff(s)*: `api/client.ts`") != (tc.file == "") {
			t.Errorf("--file=%q: unexpected generated file notice", tc.file)
		}
		assertContainsAll(t, beforeDiff, "`api/client.ts` (+401/-0)", "`app/client.ts` (+1/-1)", "Referenced diff context", "+anchored change")
	}
}

func TestGitLabPackCopyAndWarnings(t *testing.T) {
	s := &fakeGitLabPack{
		mr:    review.Change{Platform: review.GitLab, Repo: "g/p", Number: 5, HeadSHA: "abc", CIState: "FAILURE", PipelineURL: "https://gitlab.example.test/g/p/-/pipelines/7"},
		diffs: []gitlab.Diff{{NewPath: "a.go", Patch: "@@ -0,0 +1 @@\n+value\n"}, {NewPath: "big.go", TooLarge: true}},
	}
	h := gitLabPackHarness(s)
	var copied string
	h.app.copyClipboard = func(_ context.Context, text string) error { copied = text; return nil }
	args := []string{"pack", "--platform=auto", "g/p!5", "--json", "--copy", "--diff"}
	if code := h.app.run(context.Background(), args); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	var bundle packJSONBundle
	if err := json.Unmarshal([]byte(copied), &bundle); err != nil {
		t.Fatal(err)
	}
	assertContainsAll(t, h.stdout.String(), "Copied g/p!5 raw JSON")
	if s.diffCalls != 1 || len(bundle.Warnings) != 2 || s.pipelineCalls != 1 || len(bundle.PR.ChangedFiles) != 2 || strings.Contains(bundle.Markdown, "gh prloop ci") {
		t.Fatalf("unexpected bundle or extra requests: %+v", bundle)
	}
	assertContainsAll(t, bundle.Markdown, bundle.Warnings[0], bundle.Warnings[1], "GitLab CI", "big.go", "too large", s.mr.PipelineURL, "failed jobs", "a.go")
	s.diffErr = errors.New("offline")
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"pack", "g/p!5", "--copy", "--ci=false", "--role=reviewer"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	assertContainsAll(t, copied, "MR Review Context", "Warning", "offline", "inspect missing diffs in GitLab")
	if s.pipelineCalls != 1 || strings.Contains(copied, s.mr.PipelineURL) || strings.Contains(copied, "--diff=false") {
		t.Fatalf("unexpected pipeline link: %s", copied)
	}
}

func TestGitLabPackRefreshesPipeline(t *testing.T) {
	const oldURL = "https://lab.test/g/team/api/-/pipelines/122"
	const newURL = "https://lab.test/g/team/api/-/pipelines/123"
	for _, tc := range []struct {
		name, status, restURL, wantURL string
	}{
		{"failed pipeline", "failed", newURL, newURL},
		{"recovered pipeline", "success", newURL, newURL},
		{"missing REST link", "failed", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, svc := gitLabCIFixture(t)
			svc.mr.PipelineURL = oldURL
			svc.mr.Checks = []review.Check{{Name: "outdated job", Conclusion: "FAILURE"}}
			svc.pipeline.Status, svc.pipeline.WebURL = tc.status, tc.restURL
			ref := svc.mr.Ref()
			out := h.followUp(t, "pack", ref, "--json", "--anchors=false")
			var bundle packJSONBundle
			if err := json.Unmarshal([]byte(out), &bundle); err != nil {
				t.Fatal(err)
			}
			compact := runCompactPack(t, h, ref).Items[0]
			if bundle.PR.PipelineURL != tc.wantURL || compact.PipelineURL != tc.wantURL {
				t.Errorf("pipeline links: standard %q, compact %q, want %q", bundle.PR.PipelineURL, compact.PipelineURL, tc.wantURL)
			}
			if strings.Contains(bundle.Markdown, oldURL) || (tc.wantURL != "" && !strings.Contains(bundle.Markdown, tc.wantURL)) {
				t.Errorf("Markdown did not reflect pipeline link %q", tc.wantURL)
			}
			wantChecks := []string{svc.jobs[0].Name}
			if tc.status == "success" {
				wantChecks = nil
			}
			wantState := svc.pipeline.CIState()
			if bundle.PR.CIState != wantState || compact.CIState != wantState ||
				!reflect.DeepEqual(bundle.FailingChecks, wantChecks) || !reflect.DeepEqual(compact.FailingChecks, wantChecks) ||
				!reflect.DeepEqual(triage.FailingCheckNames(bundle.PR.Checks), wantChecks) {
				t.Errorf("standard CI %s %v (%v in PR), compact CI %s %v, want %s %v",
					bundle.PR.CIState, bundle.FailingChecks, bundle.PR.Checks, compact.CIState, compact.FailingChecks, wantState, wantChecks)
			}
			wantJobCalls := 2 * len(wantChecks)
			if svc.pipelineCalls != 2 || svc.jobCalls != wantJobCalls || svc.traceCalls != wantJobCalls {
				t.Errorf("unexpected requests: %d pipelines, %d job lists, %d traces", svc.pipelineCalls, svc.jobCalls, svc.traceCalls)
			}
		})
	}
}

func TestGitLabPackMissingFeedbackAndDiff(t *testing.T) {
	s := &fakeGitLabPack{mr: review.Change{
		Platform: review.GitLab, Repo: "g/p", Number: 2, ReviewDecision: "CHANGES_REQUESTED",
		Reviews:      []review.Review{{Author: &review.Author{Login: "alice"}, State: "CHANGES_REQUESTED", SubmittedAt: time.Unix(10, 0)}},
		ChangedFiles: []string{"a.go", "b.go"},
	}, diffs: []gitlab.Diff{{NewPath: "a.go", Patch: "@@ -0,0 +1 @@\n+added\n"}}}
	h := gitLabPackHarness(s)
	if code := h.app.run(context.Background(), []string{"pack", "g/p!2", "--diff"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "1 of 2 changed files", "Check the change request on the MR", "+added")
	if strings.Contains(h.stdout.String(), "Push the commit") || strings.Contains(h.stdout.String(), "Unaddressed Human Feedback") {
		t.Fatal("a change request without a note must not invent feedback or suggest pushing")
	}
}

func TestGitLabPackKeepsAllWarningsInJSON(t *testing.T) {
	s := &fakeGitLabPack{mr: review.Change{Platform: review.GitLab, Repo: "g/p", Number: 2}}
	for _, name := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		s.diffs = append(s.diffs, gitlab.Diff{NewPath: name, Collapsed: true})
	}
	h := gitLabPackHarness(s)
	if code := h.app.run(context.Background(), []string{"pack", "g/p!2", "--json", "--diff"}); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	var bundle packJSONBundle
	if err := json.Unmarshal(h.stdout.Bytes(), &bundle); err != nil {
		t.Fatal(err)
	}
	if len(bundle.Warnings) != 7 || strings.Contains(bundle.Markdown, bundle.Warnings[6]) {
		t.Fatalf("unexpected warning list: %v", bundle.Warnings)
	}
	assertContainsAll(t, bundle.Markdown, bundle.Warnings[4], "Additional files with omitted diffs: 2")
}

func TestPackPlatformSelection(t *testing.T) {
	dir := t.TempDir()
	cfg := config.Config{DefaultPlatform: "gitlab", GitLabHost: "gitlab.example.test:8443", GitLabRemoteHosts: []string{"mirror.example.test"}}
	if err := config.SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	h := newTestHarness(&fakeService{pr: review.Change{Repo: "org/repo", Number: 8}}, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	s := &fakeGitLabPack{mr: review.Change{Platform: review.GitLab, Repo: "g/sub/p", Number: 8, ChangedFiles: []string{"src.go"}}}
	authCalls := 0
	h.app.gitlabPack = func(_ context.Context, host string, _ *triage.BotFilter) (gitlabPackReader, error) {
		authCalls++
		if host != cfg.GitLabHost {
			t.Fatalf("unexpected API host %q", host)
		}
		return s, nil
	}
	for _, tc := range []struct {
		args []string
		want string
		code int
	}{
		{[]string{"org/repo#8"}, "PR Follow-up Context: org/repo#8", 0},
		{[]string{"--platform=auto", "https://github.com/org/repo/pull/8"}, "PR Follow-up Context: org/repo#8", 0},
		{[]string{"https://github.com/org/repo/pulls/8/files"}, "PR Follow-up Context: org/repo#8", 0},
		{[]string{"https://github.example.test/org/repo/pulls/8/files"}, "unsupported GitHub PR URL host", 2},
		{[]string{"https://mirror.example.test/g/sub/p/-/merge_requests/8/diffs#note_3"}, "MR Follow-up Context: g/sub/p!8", 0},
		{[]string{"--platform=gitlab", "org/repo#8"}, "--platform conflicts", 2},
		{[]string{"--platform=gitlab", "https://github.example.test/org/repo/pulls/8/files"}, "--platform conflicts", 2},
		{[]string{"g/p!8", "--platform=github"}, "--platform conflicts", 2},
		{[]string{"--platform", "gitlab", "123"}, "expected a GitLab reference", 2},
		{[]string{"--platform", "gitlab", "group/project/123"}, "expected a GitLab reference", 2},
		{[]string{"--platform", "gitlab", "https://mirror.example.test/g/sub/p/merge_requests/8#note_3"}, "invalid GitLab merge request URL path", 2},
		{[]string{"123"}, "expected a GitLab reference", 2},
		{[]string{"--platform", "github", "123"}, "expected owner/repo#123 or GitHub URL", 2},
		{[]string{"--platform=unknown", "g/p!8"}, "--platform", 2},
		{[]string{"--platform=", "g/p!8"}, "--platform", 2},
		{[]string{"https://other.test/g/p/-/merge_requests/8"}, "host", 2},
		{[]string{"g/p!0"}, "IID", 2},
	} {
		h.stdout.Reset()
		h.stderr.Reset()
		code := h.app.run(context.Background(), append([]string{"pack"}, tc.args...))
		if code != tc.code || !strings.Contains(h.stdout.String()+h.stderr.String(), tc.want) {
			t.Errorf("%v exit %d: %s %s", tc.args, code, h.stdout, h.stderr)
		}
	}
	if authCalls != 1 || s.ref != (gitlab.MRRef{Project: "g/sub/p", IID: 8}) {
		t.Fatalf("got %d GitLab auth calls and ref %v", authCalls, s.ref)
	}
}

func TestPackUnreadableGitLabConfig(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"gitlabHost":`), 0o600); err != nil {
		t.Fatal(err)
	}
	h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.gitlabPack = func(context.Context, string, *triage.BotFilter) (gitlabPackReader, error) {
		t.Fatal("must not fall back to gitlab.com when the host configuration is unreadable")
		return nil, nil
	}
	if code := h.app.run(context.Background(), []string{"pack", "g/p!1"}); code != 1 || !strings.Contains(h.stderr.String(), "readable config") {
		t.Fatalf("unexpected result: %d %s", code, h.stderr)
	}
}

func TestGitLabPackChecksLocalSourceBeforeAuth(t *testing.T) {
	testFetchRemotes(t, []string{"remote", "add", "origin", "git@github.com:org/repo.git"})
	h := newTestHarness(nil, nil)
	h.app.gitlabPack = func(context.Context, string, *triage.BotFilter) (gitlabPackReader, error) {
		t.Fatal("unusable local source should not trigger authentication")
		return nil, nil
	}
	if code := h.app.run(context.Background(), []string{"pack", "--platform", "gitlab"}); code != 1 ||
		!strings.Contains(h.stderr.String(), "cannot identify the GitLab source project") {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
}

func TestGitLabPackBranchLookup(t *testing.T) {
	ctx := context.Background()
	dir := testFetchRemotes(t,
		[]string{"remote", "add", "origin", "git@mirror.test:me/fork.git"},
		[]string{"remote", "add", "upstream", "https://gitlab.example.test/org/team/project.git"},
	)
	cfg := config.Config{DefaultPlatform: "auto", GitLabHost: "gitlab.example.test", GitLabRemoteHosts: []string{"mirror.test"}}
	if err := config.SaveConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	s := &fakeGitLabPack{mr: review.Change{Platform: review.GitLab, Repo: "org/team/project", Number: 3, ChangedFiles: []string{"a.go"}}}
	h := gitLabPackHarness(s)
	h.app.configDir = func() (string, error) { return dir, nil }
	for _, tc := range []struct {
		name    string
		matches int
		want    string
		code    int
	}{
		{"no MR", 0, "no open GitLab", 1},
		{"one MR", 1, "org/team/project!3", 0},
		{"ambiguous", 2, "multiple merge requests", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h.stdout.Reset()
			h.stderr.Reset()
			s.find = func(target, source, branch string) (gitlab.MRRef, error) {
				if source != "me/fork" || branch != "fix/issue" {
					t.Fatalf("unexpected source %s:%s", source, branch)
				}
				if tc.matches == 0 || tc.matches == 1 && target != "org/team/project" {
					return gitlab.MRRef{}, gitlab.ErrNoMRForBranch
				}
				return gitlab.MRRef{Project: target, IID: 3}, nil
			}
			if code := h.app.run(ctx, []string{"pack"}); code != tc.code || !strings.Contains(h.stdout.String()+h.stderr.String(), tc.want) {
				t.Fatalf("exit %d: %s %s", code, h.stdout, h.stderr)
			}
		})
	}
}
