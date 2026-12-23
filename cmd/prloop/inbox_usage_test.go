package prloop

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

type inboxUsageTask struct {
	platform, host, ref, role, bucket, action string
}

func TestInboxUsageBenchmark(t *testing.T) {
	h := newInboxUsageHarness(t)
	want := []inboxUsageTask{
		{platform: "github", host: "github.com", ref: "example/app#11", role: "author", bucket: "APPROVED_CI_FAIL", action: "inspect_ci"},
		{platform: "github", host: "github.com", ref: "example/app#12", role: "reviewer", bucket: "ACTION_REQUIRED", action: "review"},
		{platform: "gitlab", host: "lab.test", ref: "example/app!21", role: "author", bucket: "CONFLICTING", action: "resolve_conflicts"},
		{platform: "gitlab", host: "lab.test", ref: "example/app!22", role: "reviewer", bucket: "CI_FAILED", action: "inspect_ci"},
	}
	waiting := inboxUsageTask{"github", "github.com", "example/app#13", "author", "WAITING_REVIEW", "wait_for_review"}
	for _, tc := range []struct {
		name  string
		roles []string
		flags []string
		want  []inboxUsageTask
	}{
		{"attention", []string{"author", "reviewer"}, nil, want},
		{"review_requests", []string{"reviewer"}, nil, []inboxUsageTask{want[1], want[3]}},
		{"all", []string{"author", "reviewer"}, []string{"--all"}, append(want, waiting)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var separate, unified []inboxUsageTask
			var calls, size int
			for _, platform := range []string{"github", "gitlab"} {
				for _, role := range tc.roles {
					flags := append([]string{"--platform", platform, "--role", role}, tc.flags...)
					res := h.compactInbox(t, flags...)
					calls++
					size += h.stdout.Len()
					for _, item := range res.Items {
						separate = append(separate, inboxUsageTask{res.Platform, res.Host, item.Ref, string(res.CheckedScope.Role), string(item.Bucket), item.NextAction})
					}
				}
			}
			checkInboxUsageTasks(t, separate, tc.want)
			t.Logf("separate CLI calls=%d stdout_bytes=%d correct_tasks=%d/%d", calls, size, len(separate), len(tc.want))
			flags := append([]string{"--compact"}, tc.flags...)
			if len(tc.roles) == 1 {
				flags = append(flags, "--role", tc.roles[0])
			}
			report := h.unifiedJSON(t, 0, flags...)
			for _, item := range report.Items {
				for _, role := range item.Roles {
					unified = append(unified, inboxUsageTask{item.Platform, item.Host, item.Ref, string(role.Role), string(role.Bucket), role.NextAction})
				}
			}
			checkInboxUsageTasks(t, unified, tc.want)
			t.Logf("unified CLI calls=1 stdout_bytes=%d correct_tasks=%d/%d", h.stdout.Len(), len(unified), len(tc.want))
		})
	}
}

func newInboxUsageHarness(t *testing.T) testHarness {
	t.Helper()
	const repo = "example/app"
	const gitLabHost = "lab.test"
	at := time.Date(2026, 12, 21, 4, 0, 0, 0, time.UTC)
	github := &fakeService{
		viewer: "me",
		openPRs: []review.Change{
			{Repo: repo, Number: 11, Title: "Retry uploads", Author: "me", State: "OPEN", UpdatedAt: at,
				URL: "https://github.com/example/app/pull/11", ReviewDecision: "APPROVED", CIState: "FAILURE"},
			{Repo: repo, Number: 13, Title: "Add usage examples", Author: "me", State: "OPEN", UpdatedAt: at,
				URL: "https://github.com/example/app/pull/13", CIState: "SUCCESS"},
		},
		reviewPRs: []review.Change{
			{Repo: repo, Number: 12, Title: "Add pagination", Author: "dev", State: "OPEN", UpdatedAt: at,
				URL: "https://github.com/example/app/pull/12", CIState: "SUCCESS"},
		},
	}
	gitLab := &fakeGitLabInbox{id: 42, fakeService: &fakeService{
		viewer: "me", host: gitLabHost,
		openPRs: []review.Change{
			{Platform: review.GitLab, Repo: repo, Number: 21, Title: "Update the installer", Author: "me", State: "OPEN", UpdatedAt: at,
				URL: "https://lab.test/example/app/-/merge_requests/21", Mergeable: "CONFLICTING"},
		},
		reviewPRs: []review.Change{
			{Platform: review.GitLab, Repo: repo, Number: 22, Title: "Validate the release manifest", Author: "dev", State: "OPEN", UpdatedAt: at,
				URL: "https://lab.test/example/app/-/merge_requests/22", CIState: "FAILURE"},
		},
	}}
	h := newTestHarness(github, nil)
	dir := t.TempDir()
	if err := config.SaveConfig(dir, config.Config{GitLabHost: gitLabHost}); err != nil {
		t.Fatal(err)
	}
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.gitlabInbox = func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error) {
		return gitLab, nil
	}
	return h
}

func checkInboxUsageTasks(t *testing.T, got, want []inboxUsageTask) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d tasks, want %d: %+v", len(got), len(want), got)
	}
	for _, task := range want {
		if !slices.Contains(got, task) {
			t.Errorf("missing task %+v in %+v", task, got)
		}
	}
}
