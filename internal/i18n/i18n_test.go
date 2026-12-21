package i18n

import (
	"strings"
	"testing"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/triage"
)

func TestNormalizeAndResolveLang(t *testing.T) {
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

	// Flag > env > config > default.
	if got, err := ResolveLang("zh", "en", "en", envEN); err != nil || got != LangZH {
		t.Fatalf("flag precedence = (%q, %v)", got, err)
	}
	if got, err := ResolveLang("", "zh", "en", envEN); err != nil || got != LangZH {
		t.Fatalf("env precedence = (%q, %v)", got, err)
	}
	if got, err := ResolveLang("", "", "zh", envEN); err != nil || got != LangZH {
		t.Fatalf("cfg precedence = (%q, %v)", got, err)
	}
	if got, err := ResolveLang("", "", "", envZH); err != nil || got != LangEN {
		t.Fatalf("default without auto = (%q, %v), want en", got, err)
	}
	if got, err := ResolveLang("auto", "", "", envZH); err != nil || got != LangZH {
		t.Fatalf("auto zh = (%q, %v)", got, err)
	}
	if got, err := ResolveLang("auto", "", "", envEN); err != nil || got != LangEN {
		t.Fatalf("auto LC_ALL en = (%q, %v)", got, err)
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
		_, _ = b.CIFooterLegend(true, "o/r#1")
		_, _ = b.CIFooterLegend(false, "")
		_, _, _, _, _, _ = b.CIDetailLabels()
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
		_ = b.AckListHeader(2)
		_ = b.AckListTimestampLabel()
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
