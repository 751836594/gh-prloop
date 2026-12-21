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
	for _, b := range []Bundle{For(LangEN), For(LangZH)} {
		if b.HelpHint("inbox") == "" {
			t.Error("empty HelpHint")
		}
		for _, spec := range Commands() {
			txt, ok := b.SubcommandHelp(spec.Name)
			if !ok || !strings.Contains(txt, "gh prloop "+spec.Name) {
				t.Errorf("SubcommandHelp(%q) missing header (ok=%v)", spec.Name, ok)
			}
		}
		if _, ok := b.SubcommandHelp("nonexistent"); ok {
			t.Error("expected SubcommandHelp(nonexistent) to return false")
		}
	}
}

func TestLocalizedReasons(t *testing.T) {
	zh := For(LangZH)
	en := For(LangEN)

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
