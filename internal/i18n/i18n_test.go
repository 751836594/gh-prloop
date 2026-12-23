package i18n

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestNormalizeLang(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want Lang
	}{
		{"", LangEN},
		{"en", LangEN},
		{"en-US", LangEN},
		{"EN_GB", LangEN},
		{"english", LangEN},
		{"zh", LangZH},
		{"zh-CN", LangZH},
		{"zh_Hans", LangZH},
		{"cn", LangZH},
		{"chinese", LangZH},
		{"auto", LangAuto},
	} {
		got, err := NormalizeLang(tc.raw)
		if err != nil || got != tc.want {
			t.Errorf("NormalizeLang(%q) = (%q, %v), want (%q, nil)", tc.raw, got, err, tc.want)
		}
	}

	if _, err := NormalizeLang("fr"); err == nil {
		t.Fatal("expected error for unsupported language")
	}
}

func TestResolveLang(t *testing.T) {
	envZH := func(k string) string {
		if k == "LANG" {
			return "zh_CN.UTF-8"
		}
		return ""
	}
	envEN := func(k string) string {
		if k == "LC_ALL" {
			return "en_US.UTF-8"
		}
		return "zh_CN.UTF-8"
	}

	for _, tc := range []struct {
		name           string
		flag, env, cfg string
		getenv         func(string) string
		want           Lang
	}{
		{"flag wins", "zh", "en", "en", envEN, LangZH},
		{"env wins over config", "", "zh", "en", envEN, LangZH},
		{"config wins over default", "", "", "zh", envEN, LangZH},
		{"default is en", "", "", "", envZH, LangEN},
		{"auto detects zh", "auto", "", "", envZH, LangZH},
		{"auto respects LC_ALL en", "auto", "", "", envEN, LangEN},
	} {
		got, err := ResolveLang(tc.flag, tc.env, tc.cfg, tc.getenv)
		if err != nil || got != tc.want {
			t.Errorf("%s: ResolveLang = (%q, %v), want (%q, nil)", tc.name, got, err, tc.want)
		}
	}

	if got := DetectEnvLang(func(string) string { return "C" }); got != LangEN {
		t.Fatalf("POSIX C locale = %q, want en", got)
	}
}

func TestBilingualMessagesAndFormatters(t *testing.T) {
	en := For(LangEN)
	zh := For(LangZH)

	if en.IsZH() || !zh.IsZH() {
		t.Fatal("unexpected IsZH flags")
	}
	if !strings.Contains(zh.Usage(), "子命令:") || !strings.Contains(en.Usage(), "Commands:") {
		t.Fatal("unexpected Usage strings")
	}

	for _, b := range []Bundle{en, zh} {
		_ = b.FetchingStatus(0)
		_ = b.FetchingStatus(42)
		_ = b.FetchingStatusForRole(triage.RoleReviewer, 0)
		_ = b.FetchingStatusForRole(triage.RoleReviewer, 5)
		_ = b.InboxTitle(triage.RoleAuthor)
		_ = b.InboxTitle(triage.RoleReviewer)
		_ = b.ChangesTitle(triage.RoleAuthor)
		_ = b.ChangesTitle(triage.RoleReviewer)
		_ = b.OpenPRsCount(1)
		_ = b.OpenPRsCount(5)
		_ = b.FormatDuration(-time.Second)
		_ = b.FormatDuration(25 * time.Second)
		_ = b.FormatDuration(5 * time.Minute)
		_ = b.FormatDuration(3 * time.Hour)
		_ = b.FormatDuration(48 * time.Hour)
		_ = b.CacheMeta(15 * time.Second)

		for _, bucket := range []triage.Bucket{
			triage.BucketActionRequired, triage.BucketConflicting, triage.BucketCIFailed,
			triage.BucketApprovedCIFail, triage.BucketApproved, triage.BucketAwaitingReReview,
			triage.BucketWaitingReview,
		} {
			if b.BucketShortLabel(bucket) == "" {
				t.Errorf("empty BucketShortLabel for %s", bucket)
			}
			title, _ := b.BucketHeading(bucket)
			if title == "" {
				t.Errorf("empty BucketHeading for %s", bucket)
			}
			revTitle, _ := b.BucketHeadingForRole(triage.RoleReviewer, bucket)
			if revTitle == "" {
				t.Errorf("empty reviewer BucketHeading for %s", bucket)
			}
		}

		for _, kind := range []triage.DeltaKind{
			triage.DeltaNewFeedback, triage.DeltaMerged, triage.DeltaBucketChanged,
			triage.DeltaCIChanged, triage.DeltaNewPR, triage.DeltaClosed, triage.DeltaRemoved,
		} {
			_ = b.DeltaShortLabel(kind)
			title, _ := b.DeltaHeading(kind)
			if title == "" {
				t.Errorf("empty DeltaHeading for %s", kind)
			}
		}

		for _, cls := range []triage.CIClassification{
			triage.CILikelyPRRegression, triage.CIUnknown, triage.CILikelyExternalFlake,
		} {
			_ = b.CIClassShortLabel(cls)
			title, _ := b.CIClassHeading(cls)
			if title == "" || b.CIClassBadge(cls) == "" {
				t.Errorf("empty CI strings for %s", cls)
			}
		}

		_ = b.InboxHiddenFooter(10, 0)
		_ = b.InboxHiddenFooter(10, 2)
		_ = b.InboxAckedFooter(2)
		_ = b.InboxEmptyMessage(false)
		_ = b.InboxEmptyMessage(true)
		_ = b.InboxEmptyMessageForRole(triage.RoleReviewer, 0, false)
		_ = b.InboxEmptyMessageForRole(triage.RoleAuthor, 0, false)
		_ = b.InboxEmptyTip(5, 0, false, false)
		_ = b.InboxEmptyTip(5, 2, false, false)
		_ = b.InboxEmptyTip(0, 0, true, false)
		_, _ = b.ChangesBaselineSaved(10)
		_ = b.ChangesMeta("me", 5, 6, "5m", "cached 10s ago")
		_ = b.ChangesNone()
		_ = b.CISummaryMeta(1, 1)
		_ = b.CISummaryMeta(3, 5)
		_ = b.CINoFailingPRs()
		_ = b.CINoFailingChecks()
		_ = b.CISingleFlakesTitle(4)
		_ = b.CIGroupCount(1)
		_ = b.CIGroupCount(3)
		_, _ = b.CIFooterLegend(true, "o/r#1", true)
		_, _ = b.CIFooterLegend(true, "o/r#1", false)
		_, _ = b.CIFooterLegend(false, "", true)
		if _, next := b.CIFooterLegend(true, "", false); next != "" {
			t.Errorf("expected empty nextStep when showInspectHint=false and no regression, got %q", next)
		}
		_ = b.CIDetail()
		for _, rev := range []string{"APPROVED", "CHANGES_REQUESTED", "REVIEW_REQUIRED", ""} {
			_ = b.ReviewLabel(rev)
		}
		_ = b.MoreItems(3)
		_ = b.Stats()
		_ = b.AckEmpty()
		_ = b.AckCleared(2)
		_ = b.AckRemoved("o/r#1")
		_ = b.AckMissing("o/r#1")
		_ = b.AckSaved("o/r#1", "2026-12-21T00:00:00Z")
		_ = b.AckSavedWithMeta("o/r#1", "2026-12-21T00:00:00Z", "2026-12-24 00:00 UTC", "merge train")
		_ = b.AckUntilStatus(3*24*time.Hour, false)
		_ = b.AckUntilStatus(0, true)
		_ = b.AckListHeader(2)
		_ = b.AckListSubtitle()
		_ = b.AckListTimestampLabel()
		_ = b.WatchTitle(triage.RoleAuthor)
		_ = b.WatchTitle(triage.RoleReviewer)
		_ = b.WatchMeta(5*time.Minute, "o/r", true)
		_ = b.WatchBaselineWaiting(10)
		_ = b.WatchQuietStart(10)
		_ = b.WatchNotifyTitle()
		_ = b.Markdown()
		_ = b.InboxMarkdownTitle(triage.RoleAuthor, "me")
		_ = b.InboxMarkdownTitle(triage.RoleReviewer, "me")
		_ = b.ChangesMarkdownTitle(triage.RoleAuthor, "me")
		_ = b.ChangesMarkdownTitle(triage.RoleReviewer, "me")
		now := time.Date(2026, 12, 21, 5, 0, 0, 0, time.UTC)
		_ = b.ChangesMarkdownWindow(now.Add(-time.Hour), now, b.FormatDuration(time.Hour))
		_ = b.CIRerun()
		_, _ = b.CIRerunHeading(true)
		_, _ = b.CIRerunHeading(false)
		_ = b.CIRerunNoEligible(0)
		_ = b.CIRerunNoEligible(2)
		_ = b.CIRerunForbiddenHint("ext/repo")
		_ = b.CIRerunDryRunTip(2)
		_ = b.CIRerunUntouchedNote(1)
	}
}

func TestSubcommandHelpSpecs(t *testing.T) {
	wantByCommand := map[string][]string{
		"inbox": {"--platform <github|gitlab|auto>", "gh prloop --platform gitlab", "inbox --platform gitlab --role reviewer", "inbox --platform github --changes", "inbox --platform gitlab --changes", "--no-acks"},
		"pack":  {"--platform <github|gitlab|auto>", "pack --platform gitlab", "pack --role reviewer 'group/subgroup/project!123'"},
		"ack":   {"--platform <github|gitlab|auto>", "ack --platform gitlab 'group/subgroup/project!123'", "--ci", "--all-flakes", "\n  --import-legacy ", "\n  --confirm-account <host/userId>", "ack --platform github --import-legacy --dry-run"},
		"watch": {"--platform <github|gitlab|auto>", "watch --platform gitlab --repo group/subgroup/project"},
	}
	for _, b := range []Bundle{For(LangEN), For(LangZH)} {
		if b.HelpHint("inbox") == "" {
			t.Error("empty HelpHint")
		}
		for _, spec := range Commands() {
			txt, ok := b.SubcommandHelp(spec.Name)
			if !ok || !strings.Contains(txt, "gh prloop "+spec.Name) {
				t.Errorf("SubcommandHelp(%q) missing header (ok=%v)", spec.Name, ok)
			}
			for _, want := range wantByCommand[spec.Name] {
				if !strings.Contains(txt, want) {
					t.Errorf("%s %s help missing %q", b.Lang, spec.Name, want)
				}
			}
		}
		if _, ok := b.SubcommandHelp("nonexistent"); ok {
			t.Error("expected SubcommandHelp(nonexistent) to return false")
		}
		cacheOptIn, githubOnly := "GitLab caching requires an explicit --cache value", "GitHub only"
		matchFlag, jsonOnly := "--match <text>", "Requires --json or --format json"
		if b.IsZH() {
			cacheOptIn, githubOnly = "GitLab 须显式传入 --cache 和时长", "仅 GitHub"
			matchFlag, jsonOnly = "--match <文本>", "需使用 --json 或 --format json"
		}
		inbox, _ := b.SubcommandHelp("inbox")
		for _, want := range []string{cacheOptIn, "\n  --compact ", "\n  " + matchFlag + " ", jsonOnly} {
			if !strings.Contains(inbox, want) {
				t.Errorf("%s inbox help missing %q", b.Lang, want)
			}
		}
		ack, _ := b.SubcommandHelp("ack")
		if strings.Contains(ack, githubOnly) || !strings.Contains(ack, "ack --platform gitlab --ci --all-flakes") {
			t.Errorf("%s ack help must describe GitLab CI snoozing", b.Lang)
		}
		for _, flag := range []string{"--dry-run", "--json"} {
			_, desc, _ := strings.Cut(ack, "\n  "+flag+" ")
			line, _, _ := strings.Cut(desc, "\n")
			if !strings.Contains(line, "--all-flakes") || !strings.Contains(line, "--import-legacy") {
				t.Errorf("%s ack %s help = %q, want --all-flakes and --import-legacy", b.Lang, flag, line)
			}
		}
	}
}

func TestLegacyAckHint(t *testing.T) {
	for _, tc := range []struct {
		lang    Lang
		confirm string
	}{
		{LangEN, "Confirm all records belong to the previewed GitHub account before using --confirm-account"},
		{LangZH, "请先确认旧记录都属于预览中的 GitHub 账号，再用 --confirm-account"},
	} {
		hint := For(tc.lang).LegacyAckHint()
		for _, want := range []string{"state.json", "gh prloop ack --platform github --import-legacy --dry-run", tc.confirm} {
			if !strings.Contains(hint, want) {
				t.Errorf("%s legacy ack hint = %q, missing %q", tc.lang, hint, want)
			}
		}
	}
}

func TestCompactPackCIHelp(t *testing.T) {
	for _, b := range []Bundle{For(LangEN), For(LangZH)} {
		requiresJSON := "Requires --json"
		if b.IsZH() {
			requiresJSON = "需使用 --json"
		}
		for _, tc := range []struct {
			command      string
			incompatible string
			example      string
		}{
			{"pack", "--anchors=true", "pack owner/repo#123 --json --compact"},
			{"ci", "--rerun-flakes", "ci --failed --summary --json --compact"},
		} {
			help, _ := b.SubcommandHelp(tc.command)
			_, compactHelp, _ := strings.Cut(help, "\n  --compact ")
			line, _, _ := strings.Cut(compactHelp, "\n")
			if !strings.Contains(line, requiresJSON) || !strings.Contains(line, tc.incompatible) {
				t.Errorf("%s %s --compact help = %q, want JSON requirement and %s incompatibility", b.Lang, tc.command, line, tc.incompatible)
			}
			if !strings.Contains(help, tc.example) {
				t.Errorf("%s %s help missing %q", b.Lang, tc.command, tc.example)
			}
		}
	}
}

func TestGitLabInboxCopy(t *testing.T) {
	en := Bundle{Lang: LangEN, GitLab: true}
	zh := Bundle{Lang: LangZH, GitLab: true}
	gh := For(LangEN)
	author, reviewer := triage.RoleAuthor, triage.RoleReviewer
	for _, tc := range []struct{ name, got, want string }{
		{"author title", en.InboxTitle(author), "gh-prloop inbox · GitLab"},
		{"reviewer title", zh.InboxTitle(reviewer), "gh-prloop inbox · GitLab · 审稿视图"},
		{"author Markdown", en.InboxMarkdownTitle(author, "PR_user"), "GitLab MR Status Summary (@PR_user)"},
		{"reviewer Markdown", zh.InboxMarkdownTitle(reviewer, "PR_user"), "待评审 GitLab MR 摘要（@PR_user）"},
		{"singular count", en.OpenPRsCount(1), "1 open MR"},
		{"plural count", en.OpenPRsCount(2), "2 open MRs"},
		{"Chinese count", zh.OpenPRsCount(0), "0 个 Open MR"},
		{"loading author", en.FetchingStatusForRole(author, 0), "Fetching open MRs..."},
		{"loading reviewer", zh.FetchingStatusForRole(reviewer, 2), "正在拉取待评审 MR... 已加载 2 个"},
		{"empty author", en.InboxEmptyMessageForRole(author, 0, false), "No open merge requests found."},
		{"empty reviewer", en.InboxEmptyMessageForRole(reviewer, 0, false), "No open merge requests are currently requesting your review."},
		{"empty filtered", zh.InboxEmptyMessageForRole(reviewer, 3, true), "没有符合当前筛选条件的 MR。"},
		{"empty actionable", en.InboxEmptyMessageForRole(author, 3, false), "Inbox zero! No MRs require immediate action."},
		{"hidden footer", en.InboxHiddenFooter(2, 0), "2 open MRs hidden · rerun with `--platform gitlab --all` to view all"},
		{"acked hidden footer", en.InboxHiddenFooter(2, 1), "2 open MRs hidden (including 1 locally acknowledged) · rerun with `--platform gitlab --all` or `--platform gitlab --no-acks`"},
		{"show all tip", zh.InboxEmptyTip(3, 0, false, false), "重新运行时使用 `--platform gitlab --all` 查看全部 MR。"},
		{"ignore ack tip", zh.InboxEmptyTip(3, 2, false, false), "2 个 MR 已在本地确认静默 · 加 `--platform gitlab --no-acks` 查看原始状态"},
		{"no tip with all", zh.InboxEmptyTip(3, 0, true, false), ""},
		{"GitHub default title", gh.InboxMarkdownTitle(reviewer, "PR_user"), "PR Review Queue (@PR_user)"},
		{"GitHub default count", gh.OpenPRsCount(1), "1 open PR"},
		{"GitHub default tip", gh.InboxEmptyTip(3, 0, false, false), "Tip: run `gh prloop inbox --all` to view approved and waiting PRs."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestGitLabChangesCopy(t *testing.T) {
	en := Bundle{Lang: LangEN, GitLab: true}
	zh := Bundle{Lang: LangZH, GitLab: true}
	gh := For(LangEN)
	reviewer := triage.RoleReviewer
	baseline, rerun := en.ChangesBaselineSaved(1)
	newHeading, _ := zh.DeltaHeading(triage.DeltaNewPR)
	removedHeading, _ := en.DeltaHeading(triage.DeltaRemoved)
	newMR := triage.PRDelta{Kind: triage.DeltaNewPR, CurrBucket: triage.BucketWaitingReview}
	reply := triage.PRDelta{
		Kind: triage.DeltaNewFeedback, PrevBucket: triage.BucketApprovedCIFail,
		CurrBucket: triage.BucketCIFailed, Summary: "new comment from @alice",
	}
	for _, tc := range []struct{ name, got, want string }{
		{"reviewer title", zh.ChangesTitle(reviewer), "gh-prloop changes · GitLab · 审稿视图"},
		{"baseline", baseline, "Saved baseline snapshot (1 open MR)."},
		{"baseline tip", rerun, "Run `gh prloop inbox --platform gitlab --changes` again with the same filters to see what changed."},
		{"metadata", en.ChangesMeta("PR_user", 2, 1, "5m", "cached 1m ago"), "@PR_user · 2→1 open MRs · vs 5m ago · cached 1m ago"},
		{"Markdown title", zh.ChangesMarkdownTitle(reviewer, "PR_user"), "待评审 GitLab MR 增量摘要（@PR_user）"},
		{"new short label", en.DeltaShortLabel(triage.DeltaNewPR), "NEW MR"},
		{"new heading", newHeading, "新增 MR"},
		{"new headline", en.FormatDeltaHeadline(newMR), "new open MR (WAITING_REVIEW)"},
		{"new headline zh", zh.FormatDeltaHeadline(newMR), "新增 MR（待评审）"},
		{"reply during failed CI", en.FormatDeltaHeadline(reply), "new comment from @alice (CI_FAILED)"},
		{"reply during failed CI zh", zh.FormatDeltaHeadline(reply), "作者有新回复（CI 失败）"},
		{"GitHub transition", gh.FormatDeltaHeadline(reply), "APPROVED_CI_FAIL -> CI_FAILED"},
		{"removed heading", removedHeading, "REMOVED FROM OPEN QUEUE"},
		{"removed short label", en.DeltaShortLabel(triage.DeltaRemoved), "REMOVED"},
		{"removed short label zh", zh.DeltaShortLabel(triage.DeltaRemoved), "移出队列"},
		{"closed short label", en.DeltaShortLabel(triage.DeltaClosed), "CLOSED"},
		{"closed short label zh", zh.DeltaShortLabel(triage.DeltaClosed), "已关闭"},
		{"GitHub removed short label", gh.DeltaShortLabel(triage.DeltaRemoved), "CLOSED"},
		{"GitHub new headline", gh.FormatDeltaHeadline(newMR), "new open PR (WAITING_REVIEW)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestGitLabWatchAndAckCopy(t *testing.T) {
	en := Bundle{Lang: LangEN, GitLab: true}
	zh := Bundle{Lang: LangZH, GitLab: true}
	gh := For(LangEN)
	reviewer := triage.RoleReviewer
	acked := triage.TriagedPR{Bucket: triage.BucketAwaitingReReview, AckedLocally: true, LastHumanBy: "PR_user"}
	for _, tc := range []struct{ name, got, want string }{
		{"watch title", en.WatchTitle(reviewer), "gh-prloop watch · GitLab (reviewer)"},
		{"watch baseline", en.WatchBaselineWaiting(1), "Saved baseline snapshot (1 open MR). Watching for changes..."},
		{"watch quiet", zh.WatchQuietStart(2), "暂无变化（2 个 Open MR），开始静默守望..."},
		{"watch notification", zh.WatchNotifyTitle(), "gh-prloop MR 动态提醒"},
		{"ack empty", en.AckEmpty(), "No locally acknowledged MRs."},
		{"ack list header", zh.AckListHeader(2), "2 个本地已确认 MR"},
		{"ack list subtitle", en.AckListSubtitle(), "Locally silenced MRs · resurface on new activity or expiry"},
		{"ack saved", en.AckSavedWithMeta("group/PR-tools!12", "now", "", "PR release"), "Acknowledged group/PR-tools!12 locally (at now, will resurface on new activity, note: \"PR release\")."},
		{"acked reason", zh.FormatTriageReason(acked), "已在 @PR_user 之后本地确认，等待新动态"},
		{"GitHub watch baseline", gh.WatchBaselineWaiting(1), "Saved baseline snapshot (1 open PRs); watching quietly for changes..."},
		{"GitHub ack empty", gh.AckEmpty(), "No locally acknowledged PRs."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestGitLabInboxBucketCopy(t *testing.T) {
	en := Bundle{Lang: LangEN, GitLab: true}
	zh := Bundle{Lang: LangZH, GitLab: true}
	reviewer := triage.RoleReviewer
	approvedTitle, approvedSub := en.BucketHeading(triage.BucketApproved)
	failedTitle, failedSub := zh.BucketHeadingForRole(reviewer, triage.BucketApprovedCIFail)
	failed := triage.TriagedPR{Bucket: triage.BucketApprovedCIFail, Reason: "approved by you with a failed pipeline"}
	conflict := triage.TriagedPR{Bucket: triage.BucketConflicting, PR: github.PullRequest{BaseRef: "release/PR"}}
	for _, tc := range []struct{ name, got, want string }{
		{"author approved heading", approvedTitle + " · " + approvedSub, "APPROVED · approval requirements met"},
		{"reviewer failed heading", failedTitle + " · " + failedSub, "你已审批但 CI 失败 · 在 GitLab 查看失败的流水线"},
		{"English failed reason", en.FormatTriageReasonForRole(reviewer, failed), failed.Reason},
		{"Chinese failed reason", zh.FormatTriageReasonForRole(reviewer, failed), "已记录你的审批，但当前提交的流水线失败"},
		{"conflict reason", zh.FormatTriageReasonForRole(reviewer, conflict), "与目标分支 release/PR 存在合并冲突（需作者处理）"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.got != tc.want {
				t.Errorf("got %q, want %q", tc.got, tc.want)
			}
		})
	}
}

func TestAwaitingReasonRequiresAuthorActivity(t *testing.T) {
	zh := For(LangZH)
	at := time.Unix(60, 0)
	waiting := triage.TriagedPR{Bucket: triage.BucketAwaitingReReview, LastHumanBy: "dev", LastHumanAt: &at}
	if got := zh.FormatTriageReason(waiting); got != "等待进一步评审" {
		t.Errorf("no reply recorded, got %q", got)
	}
	waiting.LastSelfActionAt = at.Add(time.Minute)
	if got := zh.FormatTriageReason(waiting); got != "已在 @dev 之后回复或推送，等待维护者" {
		t.Errorf("author followed up, got %q", got)
	}
}

func TestLocalizedReasons(t *testing.T) {
	zh := For(LangZH)
	en := For(LangEN)

	closed := triage.TriagedPR{PR: github.PullRequest{State: "CLOSED"}, Bucket: triage.BucketCIFailed, FailingChecks: []string{"test"}}
	if got := en.FormatTriageReason(closed); got != "CLOSED" {
		t.Errorf("closed PR reason = %q", got)
	}
	if got := zh.FormatTriageReasonForRole(triage.RoleReviewer, closed); got != "已关闭 (CLOSED)" {
		t.Errorf("closed PR reviewer reason = %q", got)
	}
	pending := triage.TriagedPR{PR: github.PullRequest{ReviewDecision: "CHANGES_REQUESTED"}, Bucket: triage.BucketAwaitingReReview}
	if got := zh.FormatTriageReason(pending); got != "修改要求仍有效，等待复审" {
		t.Errorf("pending request reason = %q", got)
	}

	cases := []triage.TriagedPR{
		{
			Bucket:              triage.BucketActionRequired,
			Reason:              "new feedback from @rev on main.go",
			UnaddressedFeedback: []triage.HumanEvent{{Author: "rev", Kind: "thread", Path: "main.go"}},
		},
		{
			Bucket:              triage.BucketActionRequired,
			Reason:              "new review:CHANGES_REQUESTED from @rev",
			UnaddressedFeedback: []triage.HumanEvent{{Author: "rev", Kind: "review:CHANGES_REQUESTED"}},
		},
		{
			Bucket: triage.BucketConflicting,
			PR:     github.PullRequest{BaseRef: "main"},
		},
		{
			Bucket:        triage.BucketApprovedCIFail,
			FailingChecks: []string{"test-a", "test-b", "test-c"},
		},
		{
			Bucket:        triage.BucketCIFailed,
			FailingChecks: []string{"unit"},
		},
		{Bucket: triage.BucketApproved},
		{Bucket: triage.BucketAwaitingReReview, AckedLocally: true, LastHumanBy: "maint"},
		{Bucket: triage.BucketAwaitingReReview, PR: github.PullRequest{ReviewDecision: "CHANGES_REQUESTED"}, LastHumanBy: "maint"},
		{Bucket: triage.BucketAwaitingReReview, LastHumanBy: "maint"},
		{Bucket: triage.BucketWaitingReview},
	}
	for _, tc := range cases {
		if got := zh.FormatTriageReason(tc); got == "" {
			t.Errorf("empty ZH triage reason for %s", tc.Bucket)
		}
		if got := zh.FormatTriageReasonForRole(triage.RoleReviewer, tc); got == "" {
			t.Errorf("empty ZH reviewer triage reason for %s", tc.Bucket)
		}
	}
	if got := en.FormatTriageReason(cases[0]); got != cases[0].Reason {
		t.Fatalf("EN triage reason = %q, want %q", got, cases[0].Reason)
	}

	deltas := []triage.PRDelta{
		{Kind: triage.DeltaMerged, PrevBucket: triage.BucketApproved},
		{Kind: triage.DeltaClosed, PrevBucket: triage.BucketWaitingReview},
		{Kind: triage.DeltaRemoved, PrevBucket: triage.BucketWaitingReview},
		{Kind: triage.DeltaNewPR, CurrBucket: triage.BucketWaitingReview},
		{Kind: triage.DeltaBucketChanged, PrevBucket: triage.BucketCIFailed, CurrBucket: triage.BucketWaitingReview},
		{Kind: triage.DeltaNewFeedback, PrevBucket: triage.BucketActionRequired, CurrBucket: triage.BucketActionRequired, Summary: "new comment"},
		{Kind: triage.DeltaCIChanged, Summary: "CI SUCCESS -> PENDING"},
	}
	for _, d := range deltas {
		if zh.FormatDeltaHeadline(d) == "" || en.FormatDeltaHeadline(d) == "" {
			t.Errorf("empty delta headline for %+v", d)
		}
	}

	if got := zh.FormatCompactCIReason("timeout / context deadline exceeded", "TestA"); got != "超时" {
		t.Fatalf("ZH compact timeout = %q", got)
	}
	if got := en.FormatCompactCIReason("failing test/doc appears outside files modified by this PR", "TestA"); got != "outside PR diff" {
		t.Fatalf("EN compact outside diff = %q", got)
	}
	if got := zh.FormatFullCIReason("failure references modified file pkg/a.go"); !strings.Contains(got, "pkg/a.go") {
		t.Fatalf("ZH modified file reason = %q", got)
	}
	if got := zh.FormatFullCIReason("failure in modified package/directory pkg/a"); !strings.Contains(got, "pkg/a") {
		t.Fatalf("ZH modified dir reason = %q", got)
	}
	if got := zh.FormatFullCIReason("could not download log: 403"); !strings.Contains(got, "403") {
		t.Fatalf("ZH download err = %q", got)
	}
	if got := zh.FormatFullCIReason("canceled: deadline"); !strings.Contains(got, "deadline") {
		t.Fatalf("ZH canceled err = %q", got)
	}
}

func TestVerboseEventHeader(t *testing.T) {
	zh := For(LangZH)
	en := For(LangEN)
	ts := time.Date(2026, 12, 19, 11, 1, 0, 0, time.UTC)

	ev := triage.HumanEvent{Author: "maint", Kind: "thread", Path: "pkg/a.go", Line: 42, Time: ts}
	if got := zh.VerboseEventHeader(ev, 1, 2); got != "[@maint 行内评论 · pkg/a.go:42 · 2026-12-19 11:01 UTC · 2/2 最新]" {
		t.Fatalf("ZH verbose header = %q", got)
	}
	if got := en.VerboseEventHeader(ev, 1, 2); got != "[@maint thread on pkg/a.go:42 · 2026-12-19 11:01 UTC · 2/2 latest]" {
		t.Fatalf("EN verbose header = %q", got)
	}
	single := triage.HumanEvent{Author: "bob", Kind: "comment", Time: ts}
	if got := zh.VerboseEventHeader(single, 0, 1); got != "[@bob 评论 · 2026-12-19 11:01 UTC]" {
		t.Fatalf("ZH single verbose header = %q", got)
	}
	for _, k := range []string{"review:CHANGES_REQUESTED", "review:COMMENTED", "review:APPROVED", "custom"} {
		if zh.localizeEventKind(k) == "" {
			t.Errorf("empty kind for %q", k)
		}
	}

	// Freshly created --until 3d / 1h deadlines round to nearest minute instead of 2d23h / 59m.
	if got := en.AckUntilStatus(72*time.Hour-time.Second, false); got != "expires in 3d" {
		t.Fatalf("EN AckUntilStatus(3d-1s) = %q, want %q", got, "expires in 3d")
	}
	if got := zh.AckUntilStatus(72*time.Hour-time.Second, false); got != "剩余 3天" {
		t.Fatalf("ZH AckUntilStatus(3d-1s) = %q, want %q", got, "剩余 3天")
	}
	if got := en.AckUntilStatus(time.Hour-time.Second, false); got != "expires in 1h" {
		t.Fatalf("EN AckUntilStatus(1h-1s) = %q, want %q", got, "expires in 1h")
	}
	if got := zh.WatchMeta(5*time.Minute, "", false); !strings.Contains(got, "每 5分钟 轮询") {
		t.Fatalf("ZH WatchMeta spacing = %q", got)
	}
}
