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

type fakeGitLabInbox struct {
	*fakeService
	fakeGitLabPack
	id            int64
	identityCalls int
	identityErr   error
}

func (f *fakeGitLabInbox) CurrentUser(context.Context) (id int64, username string, err error) {
	f.identityCalls++
	return f.id, f.viewer, f.identityErr
}

func (f *fakeGitLabInbox) MergeRequestState(_ context.Context, ref gitlab.MRRef) (string, error) {
	return f.prsByRef[ref.String()].State, f.prErrByRef[ref.String()]
}

func TestGitLabInboxIsolatesGitHubState(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"config.json":      `{"defaultPlatform":"gitlab","gitlabHost":"gitlab.example.test:8443","cacheTTL":"1h"}`,
		"state.json":       `{"acks":{"group/project#42":"2026-12-21T04:00:00Z","old/project#1":"2026-12-21T03:00:00Z"}}`,
		"inbox-cache.json": `{"entries":{"repos=|limit=0":{"viewer":"cached","fetchedAt":"2026-12-21T04:55:00Z","prs":[]}}}`,
		"snapshot.json":    `{"scopes":{}}`,
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	svc := &fakeService{viewer: "me", openPRs: []review.Change{{
		Platform: review.GitLab, Repo: "group/project", Number: 42, Author: "me",
		Comments: []review.Comment{{Author: &review.Author{Login: "dev"}, Body: "Please update", CreatedAt: time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)}},
	}}}
	h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.gitlabInbox = func(_ context.Context, host string, stars bool, _ *triage.BotFilter) (gitlabInboxReader, error) {
		if host != "gitlab.example.test:8443" || stars {
			t.Errorf("unexpected GitLab options: %q, stars %v", host, stars)
		}
		return &fakeGitLabInbox{fakeService: svc, id: 1}, nil
	}
	if code := h.app.run(context.Background(), nil); code != 0 {
		t.Fatalf("default inbox exit %d: %s", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "group/project!42", "Please update")
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--json"}); code != 0 {
		t.Fatalf("JSON inbox exit %d: %s", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), `"platform": "gitlab"`, `"pr": {`, `"bucket": "ACTION_REQUIRED"`)
	if svc.listCalls != 2 || h.stderr.Len() != 0 {
		t.Fatalf("GitLab list calls %d, stderr %s", svc.listCalls, h.stderr)
	}
	for _, args := range [][]string{
		{"ack", "group/project!42"}, {"inbox", "--cache", "1m"},
		{"inbox", "--changes"}, {"watch", "--count", "1"},
		{"ack", "--undo", "group/project!42"}, {"ack", "--clear"},
	} {
		h.followUp(t, args...)
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(got) != want {
			t.Errorf("%s was changed: %v", name, err)
		}
	}
}

func TestGitLabInboxUsesSharedFilters(t *testing.T) {
	svc := &fakeService{viewer: "me"}
	for i, repo := range []string{"g/sub/one", "g/sub/two", "g/hidden/three", "g/draft", "g/new"} {
		svc.openPRs = append(svc.openPRs, review.Change{
			Platform: review.GitLab, Repo: repo, Number: i + 1, RepoStars: 100 + i, IsDraft: i == 3,
			UpdatedAt: time.Date(2026, 12, 17+i, 0, 0, 0, 0, time.UTC),
			Comments:  []review.Comment{{Author: &review.Author{Login: "automation"}, CreatedAt: time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)}},
		})
	}
	h := newTestHarness(nil, errors.New("unexpected GitHub request"))
	h.app.gitlabInbox = func(_ context.Context, _ string, stars bool, filter *triage.BotFilter) (gitlabInboxReader, error) {
		if !stars {
			t.Error("expected project stars for --sort stars")
		}
		if !filter.IsGitLabBot(&review.Author{Login: "automation"}) {
			t.Error("expected --ignore-bots to apply to activity pagination")
		}
		return &fakeGitLabInbox{fakeService: svc, id: 1}, nil
	}
	args := []string{"--platform", "gitlab", "--json", "--no-drafts", "--exclude-repo", "g/hidden/*",
		"--stale", "1d", "--ignore-bots", "automation", "--sort", "stars", "--bucket", "WAITING_REVIEW"}
	if code := h.app.run(context.Background(), args); code != 0 {
		t.Fatalf("exit %d: %s", code, h.stderr)
	}
	var items []triage.TriagedPR
	if err := json.Unmarshal(h.stdout.Bytes(), &items); err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].PR.Number != 2 || items[1].PR.Number != 1 {
		t.Fatalf("unexpected results: %s", h.stdout)
	}
}

func TestGitLabReviewerInboxRendering(t *testing.T) {
	const url = "https://gitlab.example.test/group/sub/project/-/merge_requests/7"
	svc := &fakeService{viewer: "dev", reviewPRs: []review.Change{{
		Platform: review.GitLab, Repo: "group/sub/project", Number: 7, URL: url,
		Title: "Preserve PR #5", Author: "alice",
	}}}
	for _, tc := range []struct{ format, group, lang, ref string }{
		{"text", "bucket", "en", "group/sub/project!7"},
		{"text", "repo", "zh", "!7"},
		{"md", "bucket", "zh", "[group/sub/project!7](" + url + ")"},
		{"md", "repo", "en", "[group/sub/project!7](" + url + ")"},
	} {
		t.Run(tc.format+"/"+tc.group, func(t *testing.T) {
			h := newTestHarness(nil, errors.New("unexpected GitHub request"))
			h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
				return &fakeGitLabInbox{fakeService: svc, id: 1}, nil
			}
			args := []string{"inbox", "--platform=gitlab", "--role", "reviewer", "--format", tc.format, "--lang", tc.lang, "--group-by", tc.group, "--no-color"}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("exit %d: %s", code, h.stderr)
			}
			assertContainsAll(t, h.stdout.String(), tc.ref, "@alice", "Preserve PR #5", "MR")
			if strings.Contains(h.stdout.String(), "#7") {
				t.Errorf("GitHub reference in MR output: %s", h.stdout)
			}
		})
	}
	if svc.reviewCalls != 4 || svc.listCalls != 0 {
		t.Fatalf("unexpected reviewer/author queries: %d/%d", svc.reviewCalls, svc.listCalls)
	}
}

func TestGitLabInboxReviewStates(t *testing.T) {
	svc := &fakeService{viewer: "me", openPRs: []review.Change{
		{Platform: review.GitLab, Repo: "group/project", Number: 1, ReviewDecision: "APPROVED", CIState: "PENDING"},
		{Platform: review.GitLab, Repo: "group/project", Number: 2, ReviewDecision: "CHANGES_REQUESTED",
			Reviews: []review.Review{{Author: &review.Author{Login: "dev"}, State: "CHANGES_REQUESTED"}}},
	}}
	for _, tc := range []struct{ format, group, lang, pending, requested string }{
		{"text", "bucket", "en", "waiting for pipeline", "changes requested on this MR"},
		{"md", "repo", "zh", "等待流水线完成", "有人要求修改此 MR"},
	} {
		h := newTestHarness(nil, errors.New("unexpected GitHub request"))
		h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
			return &fakeGitLabInbox{fakeService: svc, id: 1}, nil
		}
		args := []string{"inbox", "--platform=gitlab", "--all", "--verbose", "--format", tc.format, "--group-by", tc.group, "--lang", tc.lang}
		if code := h.app.run(context.Background(), args); code != 0 {
			t.Fatalf("exit %d: %s", code, h.stderr)
		}
		assertContainsAll(t, h.stdout.String(), tc.pending, tc.requested)
		if strings.Contains(h.stdout.String(), "0001-01-01") {
			t.Fatalf("unexpected timestamp for an undated review: %s", h.stdout)
		}
	}
}

func TestGitLabInboxInvalidOptionsSkipAuthentication(t *testing.T) {
	h := newTestHarness(nil, errors.New("unexpected GitHub authentication"))
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		t.Fatal("invalid options triggered authentication")
		return nil, nil
	}
	for _, flag := range []string{"--cache=-1s", "--role=invalid"} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), []string{"inbox", "--platform=gitlab", flag}); code != 2 {
			t.Fatalf("%s: exit %d: %s", flag, code, h.stderr)
		}
	}
	dir := t.TempDir()
	h.app.configDir = func() (string, error) { return dir, nil }
	if code := h.app.run(context.Background(), []string{"inbox", "--platform="}); code != 2 {
		t.Fatalf("expected empty --platform to fail, got exit %d", code)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"gitlabHost":`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := h.app.run(context.Background(), []string{"inbox", "--platform=gitlab"}); code != 1 {
		t.Fatalf("expected invalid config to prevent fallback to gitlab.com, got exit %d", code)
	}
}

func TestGitHubOverridesGitLabDefault(t *testing.T) {
	dir := t.TempDir()
	if err := config.SaveConfig(dir, config.Config{DefaultPlatform: "gitlab"}); err != nil {
		t.Fatal(err)
	}
	svc := &fakeService{viewer: "me", openPRs: []review.Change{{Repo: "org/project", Number: 7}}}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	if code := h.app.run(context.Background(), []string{"inbox", "--platform=github", "--all"}); code != 0 || svc.listCalls != 1 {
		t.Fatalf("GitHub exit %d: %s", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "org/project#7")
	h.stdout.Reset()
	svc.pr = svc.openPRs[0]
	if code := h.app.run(context.Background(), []string{"pack", "org/project#7"}); code != 0 {
		t.Fatalf("GitHub pack exit %d: %s", code, h.stderr)
	}
	assertContainsAll(t, h.stdout.String(), "org/project#7")
}
