package prloop

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestParseInboxFormat(t *testing.T) {
	cases := []struct {
		name     string
		raw      string
		provided bool
		jsonOut  bool
		want     inboxFormat
		wantErr  bool
	}{
		{"default text", "text", false, false, inboxFormatText, false},
		{"md alias", "md", true, false, inboxFormatMarkdown, false},
		{"markdown alias", "Markdown", true, false, inboxFormatMarkdown, false},
		{"format json", "json", true, false, inboxFormatJSON, false},
		{"json flag", "text", false, true, inboxFormatJSON, false},
		{"json flag with format json", "json", true, true, inboxFormatJSON, false},
		{"json flag conflicts with md", "md", true, true, "", true},
		{"json flag conflicts with explicit text", "text", true, true, "", true},
		{"unknown format", "yaml", true, false, "", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseInboxFormat(tc.raw, tc.provided, tc.jsonOut)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got format=%q", got)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("parseInboxFormat(%q, %v, %v) = (%q, %v), want (%q, nil)", tc.raw, tc.provided, tc.jsonOut, got, err, tc.want)
			}
		})
	}
}

func TestInboxPendingChangeRequests(t *testing.T) {
	authorPR := github.PullRequest{Repo: "org/project", Number: 42, Author: "me", ReviewDecision: "CHANGES_REQUESTED"}
	reviewerPR := authorPR
	reviewerPR.Author = "alice"
	reviewerPR.Reviews = []github.Review{{Author: &github.Author{Login: "me"}, State: "APPROVED", SubmittedAt: time.Unix(1, 0)}}
	svc := &fakeService{viewer: "me", openPRs: []github.PullRequest{authorPR}, reviewPRs: []github.PullRequest{reviewerPR}}
	for _, tc := range []struct{ role, lang, want, stale string }{
		{"author", "en", "changes requested", "clean"},
		{"author", "zh", "要求修改", "状态干净"},
		{"reviewer", "en", "changes requested", "ready to merge"},
		{"reviewer", "zh", "要求修改", "随时可合并"},
	} {
		for _, format := range []string{"table", "md"} {
			h := newTestHarness(svc, nil)
			args := []string{"inbox", "--role", tc.role, "--all", "--no-color", "--lang", tc.lang}
			if format == "md" {
				args = append(args, "--format", "md")
			}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("inbox exit %d: %s", code, h.stderr)
			}
			out := h.stdout.String()
			if !strings.Contains(out, tc.want) || strings.Contains(out, tc.stale) {
				t.Errorf("%s %s %s: want %q without %q in %s", tc.role, tc.lang, format, tc.want, tc.stale, out)
			}
		}
	}
}

func TestAppInboxMarkdownExport(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	dir := t.TempDir()
	st := config.State{}
	st.SetAckWithMeta(config.AckKey("org/acked", 8), t0.Add(2*time.Hour), "wait for weekend", time.Time{})
	if err := config.SaveState(testGitHubDir(t, dir), st); err != nil {
		t.Fatalf("save state: %v", err)
	}

	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/app", Number: 42, Title: "fix(auth): handle\nmultiline title",
				URL: "https://github.com/org/app/pull/42", Author: "me",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "Please add unit tests"},
				},
			},
			{
				Repo: "org/service", Number: 99, Title: "fix: worker pool",
				URL: "https://github.com/org/service/pull/99", Author: "me",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "FAILURE", HeadCommitDate: t0,
				Checks: []github.CheckContext{{Name: "test / windows", Conclusion: "FAILURE"}},
			},
			{
				Repo: "org/acked", Number: 8, Title: "chore: cleanup",
				Author: "me", Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{
					{Author: &github.Author{Login: "maint", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "will merge on weekend"},
				},
			},
			{
				Repo: "org/clean", Number: 7, Title: "feat: ready",
				URL: "https://github.com/org/clean/pull/7", Author: "me",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
		reviewPRs: []github.PullRequest{
			{
				Repo: "org/review", Number: 15, Title: "feat: add metrics",
				URL: "https://github.com/org/review/pull/15", Author: "alice",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }

	// EN Markdown default actionable summary.
	if code := h.app.run(context.Background(), []string{"inbox", "--format", "md"}); code != 0 {
		t.Fatalf("inbox --format md code=%d err=%q", code, h.stderr.String())
	}
	out := h.stdout.String()
	for _, want := range []string{
		"# PR Status Summary (@me)",
		"Updated: 2026-12-21 05:00 UTC · 4 open PRs",
		"## ACTION_REQUIRED (1)",
		"- **[org/app#42](https://github.com/org/app/pull/42)** — fix(auth): handle multiline title",
		`Latest feedback (@maint): "Please add unit tests"`,
		"## APPROVED_CI_FAIL (1)",
		"2 approved / awaiting-review PRs hidden",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("EN markdown missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Fatalf("markdown output must not contain ANSI codes:\n%s", out)
	}

	// ZH Markdown with --all and --verbose includes ack note & verbose event header.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--format", "markdown", "--all", "--verbose", "--lang", "zh"}); code != 0 {
		t.Fatalf("inbox zh markdown code=%d err=%q", code, h.stderr.String())
	}
	zhOut := h.stdout.String()
	for _, want := range []string{
		"# PR 进展摘要（@me）",
		"## 待处理反馈 (1)",
		"[@maint 评论 · 2026-12-20 11:00 UTC]",
		"## 已审批 (1)",
		"## 等待复审 (1)",
		"wait for weekend",
		"`org/acked#8`",
	} {
		if !strings.Contains(zhOut, want) {
			t.Fatalf("ZH markdown missing %q:\n%s", want, zhOut)
		}
	}

	// Reviewer role includes author handle.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--role", "reviewer", "--format", "md"}); code != 0 {
		t.Fatalf("reviewer markdown code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "# PR Review Queue (@me)") || !strings.Contains(h.stdout.String(), "(@alice)") {
		t.Fatalf("unexpected reviewer markdown:\n%s", h.stdout.String())
	}

	// --format json matches --json.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--format", "json"}); code != 0 {
		t.Fatalf("inbox --format json code=%d", code)
	}
	var decoded []triage.TriagedPR
	if err := json.Unmarshal(h.stdout.Bytes(), &decoded); err != nil || len(decoded) != 4 {
		t.Fatalf("decode --format json: len=%d err=%v", len(decoded), err)
	}

	// Invalid & conflicting flags return exit code 2.
	for _, bad := range [][]string{
		{"inbox", "--format", "xml"},
		{"inbox", "--json", "--format", "md"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), bad); code != 2 {
			t.Fatalf("args %v returned code=%d, want 2", bad, code)
		}
	}
}

func TestAppInboxChangesMarkdownExport(t *testing.T) {
	dir := t.TempDir()
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	now := time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC)

	svc := &fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{
				Repo: "org/merged", Number: 10, Title: "feat: merged work",
				URL: "https://github.com/org/merged/pull/10", Author: "me",
				Mergeable: "MERGEABLE", ReviewDecision: "APPROVED", CIState: "SUCCESS", HeadCommitDate: t0,
			},
			{
				Repo: "org/app", Number: 20, Title: "fix: parser",
				URL: "https://github.com/org/app/pull/20", Author: "me",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			},
		},
		prsByRef: map[string]github.PullRequest{
			"org/merged#10": {Repo: "org/merged", Number: 10, State: "MERGED"},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.configDir = func() (string, error) { return dir, nil }
	h.app.now = func() time.Time { return now }

	// First run creates baseline in Markdown.
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--format", "md"}); code != 0 {
		t.Fatalf("baseline changes md code=%d err=%q", code, h.stderr.String())
	}
	if !strings.Contains(h.stdout.String(), "# PR Changes Summary (@me)") || !strings.Contains(h.stdout.String(), "Saved baseline snapshot (2 open PRs).") {
		t.Fatalf("unexpected baseline md:\n%s", h.stdout.String())
	}

	// Second run with no changes.
	now = now.Add(30 * time.Minute)
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--format", "md"}); code != 0 {
		t.Fatalf("no-change md code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "No changes since the previous snapshot.") {
		t.Fatalf("expected no-changes md:\n%s", h.stdout.String())
	}

	// Third run: PR #10 merged, PR #20 received human feedback, PR #30 opened.
	now = now.Add(2 * time.Hour)
	svc.openPRs = []github.PullRequest{
		{
			Repo: "org/app", Number: 20, Title: "fix: parser",
			URL: "https://github.com/org/app/pull/20", Author: "me",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
			Comments: []github.Comment{
				{Author: &github.Author{Login: "reviewer", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "nit: rename var"},
			},
		},
		{
			Repo: "org/new", Number: 30, Title: "feat: new PR",
			URL: "https://github.com/org/new/pull/30", Author: "me",
			Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
		},
	}
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--changes", "--format", "md", "--lang", "zh"}); code != 0 {
		t.Fatalf("delta changes md code=%d err=%q", code, h.stderr.String())
	}
	zhDelta := h.stdout.String()
	for _, want := range []string{
		"# PR 增量进展摘要（@me）",
		"对比窗口: ",
		"变更汇总: 已合并 1 · 新反馈 1",
		"## 已合并 (1)",
		"## 新增评审反馈 (1)",
		"## 新增 PR (1)",
		"- **[org/merged#10](https://github.com/org/merged/pull/10)** — feat: merged work · _已合并（原状态：已审批）_",
	} {
		if !strings.Contains(zhDelta, want) {
			t.Fatalf("ZH delta markdown missing %q:\n%s", want, zhDelta)
		}
	}
	// Merged section leads standup/progress summary ahead of New Feedback.
	if strings.Index(zhDelta, "## 已合并 (1)") > strings.Index(zhDelta, "## 新增评审反馈 (1)") {
		t.Fatalf("expected Merged section before New Feedback in progress summary:\n%s", zhDelta)
	}

	// Empty inbox Markdown renders empty state and tip cleanly.
	hEmpty := newTestHarness(&fakeService{
		viewer: "me",
		openPRs: []github.PullRequest{
			{Repo: "org/clean", Number: 7, Author: "me", Mergeable: "MERGEABLE", CIState: "SUCCESS"},
		},
	}, nil)
	if code := hEmpty.app.run(context.Background(), []string{"inbox", "--format", "md"}); code != 0 {
		t.Fatalf("empty inbox md code=%d", code)
	}
	if !strings.Contains(hEmpty.stdout.String(), "Inbox zero!") || !strings.Contains(hEmpty.stdout.String(), "inbox --all") {
		t.Fatalf("unexpected empty inbox md:\n%s", hEmpty.stdout.String())
	}
}

func TestPackAndInboxMarkdownTTYStylingAndRawBypass(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	svc := &fakeService{
		viewer: "me",
		pr: github.PullRequest{
			Repo: "wader/fq", Number: 1494, Title: "pcapng: fix",
			URL: "https://github.com/wader/fq/pull/1494", HeadRepo: "me/fq", HeadRef: "fix", BaseRef: "master",
			HeadSHA: "539b7012", HeadCommitDate: t0, HeadCommitTitle: "pcapng: map names",
			Mergeable: "MERGEABLE", CIState: "SUCCESS",
			ChangedFiles: []string{"format/pcap/pcapng.go", "format/pcap/testdata/empty_block.pcapng"},
			FileStats: []github.ChangedFile{
				{Path: "format/pcap/pcapng.go", Additions: 43, Deletions: 18},
				{Path: "format/pcap/testdata/empty_block.pcapng", Additions: 0, Deletions: 0},
			},
			ReviewThreads: []github.ReviewThread{
				{
					Path: "format/pcap/pcapng.go",
					Comments: []github.Comment{
						{
							Author: &github.Author{Login: "wader", TypeName: "User"}, CreatedAt: t0.Add(time.Hour),
							Body:     "Use an interfaceDesc struct?",
							DiffHunk: "@@ -1,2 +1,3 @@\n \ta int\n+\tb string",
						},
					},
				},
			},
		},
		openPRs: []github.PullRequest{
			{
				Repo: "wader/fq", Number: 1494, Title: "pcapng: fix",
				URL: "https://github.com/wader/fq/pull/1494", Author: "me",
				Mergeable: "MERGEABLE", CIState: "SUCCESS", HeadCommitDate: t0,
				Comments: []github.Comment{{Author: &github.Author{Login: "wader", TypeName: "User"}, CreatedAt: t0.Add(time.Hour), Body: "Use struct?"}},
			},
		},
	}

	h := newTestHarness(svc, nil)
	h.app.styleFor = func(_ io.Writer, noColor bool) render.Style {
		return render.Style{Color: !noColor}
	}

	// Interactive TTY pack renders framed diff, dividers, and ANSI colors.
	if code := h.app.run(context.Background(), []string{"pack", "wader/fq#1494"}); code != 0 {
		t.Fatalf("tty pack code=%d err=%q", code, h.stderr.String())
	}
	ttyOut := h.stdout.String()
	if !strings.Contains(ttyOut, "\x1b[") || !strings.Contains(render.StripANSI(ttyOut), "╭─ diff ") || !strings.Contains(render.StripANSI(ttyOut), "── ● Changed Files") {
		t.Fatalf("expected styled TTY pack output:\n%s", ttyOut)
	}
	if strings.Contains(render.StripANSI(ttyOut), "(+0/-0)") {
		t.Fatalf("binary file should not render (+0/-0):\n%s", render.StripANSI(ttyOut))
	}

	// --raw and --no-color both force pure raw Markdown even on a TTY.
	for _, flagArg := range []string{"--raw", "--no-color"} {
		h.stdout.Reset()
		if code := h.app.run(context.Background(), []string{"pack", "wader/fq#1494", flagArg}); code != 0 {
			t.Fatalf("pack %s code=%d", flagArg, code)
		}
		rawOut := h.stdout.String()
		if strings.Contains(rawOut, "\x1b[") || !strings.Contains(rawOut, "# PR Follow-up Context: wader/fq#1494") || !strings.Contains(rawOut, "```diff") {
			t.Fatalf("pack %s should output pure raw Markdown:\n%s", flagArg, rawOut)
		}
	}

	// Interactive TTY `inbox --format md` also renders styled terminal Markdown.
	h.stdout.Reset()
	if code := h.app.run(context.Background(), []string{"inbox", "--format", "md"}); code != 0 {
		t.Fatalf("tty inbox --format md code=%d", code)
	}
	if !strings.Contains(h.stdout.String(), "\x1b[") || !strings.Contains(render.StripANSI(h.stdout.String()), "── ● ACTION_REQUIRED (1)") {
		t.Fatalf("expected styled TTY inbox markdown:\n%s", h.stdout.String())
	}
}
