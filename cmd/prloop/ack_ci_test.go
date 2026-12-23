package prloop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

func TestAckCIFlakeSnoozeEndToEnd(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	pr := github.PullRequest{
		Repo:           "projectdiscovery/katana",
		Number:         2350,
		Title:          "fix(engine): preserve RootHostname",
		URL:            "https://github.com/projectdiscovery/katana/pull/2350",
		HeadSHA:        "abc123456789",
		HeadCommitDate: t0,
		Mergeable:      "MERGEABLE",
		ReviewDecision: "APPROVED",
		CIState:        "FAILURE",
		Checks: []github.CheckContext{
			{Name: "Test Builds (macOS-latest)", Conclusion: "FAILURE"},
		},
	}
	svc := &fakeService{viewer: "me", pr: pr, openPRs: []github.PullRequest{pr}}
	cfgDir := t.TempDir()
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return cfgDir, nil }
	h.app.now = func() time.Time { return t0.Add(time.Hour) }

	// 1. Save CI flake ack with note and expiry.
	if code := h.app.run(context.Background(), []string{
		"ack", "projectdiscovery/katana#2350", "--ci",
		"--note", "macOS runner timeout", "--until", "7d", "--no-color",
	}); code != 0 {
		t.Fatalf("ack --ci failed (code=%d): %s", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Snoozed known CI flake") || !strings.Contains(h.stdout.String(), "abc12345") {
		t.Fatalf("unexpected ack --ci output:\n%s", h.stdout.String())
	}

	// 2. Verify ack --list --json and text output show CI fingerprint.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list", "--json"}); code != 0 {
		t.Fatalf("ack --list --json failed (code=%d): %s", code, h.stderr.String())
	}
	var listed map[string]ackListJSONEntry
	if err := json.Unmarshal(h.stdout.Bytes(), &listed); err != nil {
		t.Fatalf("unmarshal ack list: %v\n%s", err, h.stdout.String())
	}
	entry := listed["projectdiscovery/katana#2350"]
	if entry.CIHeadSHA != "abc123456789" || len(entry.CIFailingChecks) != 1 || entry.CIFailingChecks[0] != "Test Builds (macOS-latest)" {
		t.Fatalf("unexpected ack list entry: %+v", entry)
	}

	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--list", "--lang", "zh", "--no-color"}); code != 0 {
		t.Fatalf("ack --list zh failed (code=%d)", code)
	}
	if !strings.Contains(h.stdout.String(), "CI 静默: 1 项 @ abc12345") {
		t.Fatalf("expected ZH CI badge in ack --list:\n%s", h.stdout.String())
	}

	// 3. Default inbox now hides the snoozed APPROVED_CI_FAIL PR (Inbox Zero).
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--no-color"}); code != 0 {
		t.Fatalf("inbox failed (code=%d): %s", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "Inbox zero!") || !strings.Contains(h.stdout.String(), "1 PR(s) locally acknowledged") {
		t.Fatalf("expected inbox zero with 1 locally acked:\n%s", h.stdout.String())
	}

	// 4. inbox --all --format md shows the PR under APPROVED with its local CI flake note.
	assertInboxContains(t, &h, []string{"inbox", "--all", "--format", "md", "--lang", "zh", "--no-color"}, "已知 CI 波动已本地静默", "macOS runner timeout")

	// 5. inbox --no-acks bypasses the CI snooze and surfaces APPROVED_CI_FAIL again.
	assertInboxContains(t, &h, []string{"inbox", "--no-acks", "--no-color"}, "APPROVED_CI_FAIL")

	// A legacy name-only ACK cannot identify this GitHub Actions job.
	svc.openPRs[0].Checks[0].JobID = 101
	assertInboxContains(t, &h, []string{"inbox", "--cache=0", "--no-color"}, "APPROVED_CI_FAIL")
}

func TestAckCIResurfacesSameSHAJobRetry(t *testing.T) {
	const checkName = "unit tests"
	pr := github.PullRequest{
		Repo: "org/repo", Number: 5, HeadSHA: "abc123456789", ReviewDecision: "APPROVED", CIState: "FAILURE",
		Checks: []github.CheckContext{{Name: checkName, Conclusion: "FAILURE", JobID: 101}},
	}
	svc := &fakeService{viewer: "me", pr: pr, openPRs: []github.PullRequest{pr}}
	h := newTestHarness(svc, nil)
	cfgDir := t.TempDir()
	h.app.configDir = func() (string, error) { return cfgDir, nil }

	h.followUp(t, "ack", pr.Ref(), "--ci")
	if original := h.compactInbox(t, "--platform=github"); len(original.Items) != 0 {
		t.Fatalf("acknowledged job should stay hidden: %+v", original.Items)
	}

	svc.openPRs[0].Checks[0].JobID = 102
	items := h.compactInbox(t, "--platform=github").Items
	if len(items) != 1 {
		t.Fatalf("expected the failed retry on the same SHA in the inbox, got %+v", items)
	}
	item := items[0]
	if item.Ref != pr.Ref() || item.Bucket != triage.BucketApprovedCIFail || item.NextAction != "inspect_ci" || item.CIAckedLocally {
		t.Fatalf("unexpected inbox item for failed retry: %+v", item)
	}
	if checks := item.FailingChecks; len(checks) != 1 || checks[0] != checkName {
		t.Fatalf("failing checks = %q, want [%q]", checks, checkName)
	}

	h.followUp(t, "ack", pr.Ref(), "--ci")
	if got := h.compactInbox(t, "--platform=github"); len(got.Items) != 0 {
		t.Fatalf("acknowledging the retry should snooze it: %+v", got.Items)
	}
}

func assertInboxContains(t *testing.T, h *testHarness, args []string, wants ...string) {
	t.Helper()
	h.stdout.Reset()
	if code := h.app.run(context.Background(), args); code != 0 {
		t.Fatalf("%v failed (code=%d): %s", args, code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range wants {
		if !strings.Contains(out, want) {
			t.Fatalf("%v output missing %q:\n%s", args, want, out)
		}
	}
}

func TestAckCIValidationAndCleanPR(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "org/repo", Number: 5, HeadSHA: "deadbeef", CIState: "SUCCESS",
		},
	}
	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return t.TempDir(), nil }
	h.app.now = func() time.Time { return t0 }

	for _, args := range [][]string{
		{"ack", "--ci", "--undo", "org/repo#5"},
		{"ack", "--ci", "--list"},
		{"ack", "--ci", "--clear"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), args); code != 2 || !strings.Contains(h.stderr.String(), "requires GitLab") {
			t.Fatalf("%v: expected exit 2 and a platform error, got %d and %q", args, code, h.stderr.String())
		}
	}
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "--ci", "org/repo#5", "--no-color"}); code != 1 {
		t.Fatalf("expected exit 1 for clean PR under --ci, got %d", code)
	}
	if !strings.Contains(h.stdout.String(), "no failing CI checks to snooze") {
		t.Fatalf("expected clean-PR notice, got stdout=%q stderr=%q", h.stdout.String(), h.stderr.String())
	}
}
