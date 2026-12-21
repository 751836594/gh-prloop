package render

import (
	"strings"
	"testing"
)

func TestDisplayWidthAndPadding(t *testing.T) {
	if got := StripANSI("\x1b[31;1mhello\x1b[0m"); got != "hello" {
		t.Fatalf("StripANSI = %q", got)
	}
	for _, tc := range []struct {
		in   string
		want int
	}{
		{"hello", 5},
		{"中文", 4},
		{"PR 状态", 7}, // P(1) R(1) space(1) 状(2) 态(2)
		{"\x1b[36;1m偶发波动\x1b[0m", 8},
		{"e\u0301", 1}, // combining acute accent
		{"\t\n", 0},
		{"🚀", 2},
		{"（全角）", 8},
	} {
		if got := DisplayWidth(tc.in); got != tc.want {
			t.Errorf("DisplayWidth(%q) = %d, want %d", tc.in, got, tc.want)
		}
	}

	padded := PadRight("中文", 6)
	if padded != "中文  " || DisplayWidth(padded) != 6 {
		t.Fatalf("PadRight CJK = %q (width %d)", padded, DisplayWidth(padded))
	}
	if got := PadRight("abcdef", 4); got != "abcdef" {
		t.Fatalf("PadRight wider = %q", got)
	}

	if got := TruncateWidth("  中文标题测试字符串  ", 9); got != "中文标题…" {
		t.Fatalf("TruncateWidth CJK = %q, want 中文标题…", got)
	}
	if got := TruncateWidth("short", 10); got != "short" {
		t.Fatalf("TruncateWidth short = %q", got)
	}
}

func TestHeaderCardAndSectionDivider(t *testing.T) {
	plain := Style{Color: false}
	card := HeaderCard(plain, "gh-prloop ci", "11 PR · 11 项失败检查", []Metric{
		{Label: "回归", Count: 0, Color: plain.Red},
		{Label: "偶发波动", Count: 11, Color: plain.Cyan},
	})
	lines := strings.Split(strings.TrimSuffix(card, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 card lines, got %d:\n%s", len(lines), card)
	}
	if DisplayWidth(lines[0]) != DefaultRuleWidth || DisplayWidth(lines[2]) != DefaultRuleWidth {
		t.Fatalf("card top/bottom widths = %d/%d, want %d:\n%s", DisplayWidth(lines[0]), DisplayWidth(lines[2]), DefaultRuleWidth, card)
	}

	noMeta := HeaderCardLines(plain, "title", "", nil)
	if !strings.Contains(noMeta, "╭─ title") || !strings.Contains(noMeta, "╰─") {
		t.Fatalf("unexpected no-meta card:\n%s", noMeta)
	}

	div := SectionDivider(plain, "● 偶发波动 (11)", "外部环境问题")
	if DisplayWidth(div) != DefaultRuleWidth {
		t.Fatalf("SectionDivider width = %d, want %d (%q)", DisplayWidth(div), DefaultRuleWidth, div)
	}

	colored := Style{Color: true}
	strip := FormatMetricStrip(colored, []Metric{
		{Label: "REGRESSION", Count: 1, Color: colored.Red},
		{Label: "FLAKE", Count: 0, Color: colored.Cyan},
	})
	if !strings.Contains(strip, "\x1b[31;1mREGRESSION 1\x1b[0m") || !strings.Contains(strip, "\x1b[2mFLAKE 0\x1b[0m") {
		t.Fatalf("unexpected colored metric strip: %q", strip)
	}
	if got := colored.Magenta("m"); !strings.Contains(got, "\x1b[35;1m") {
		t.Fatalf("unexpected Magenta: %q", got)
	}
}

func TestInlineBarAndCleanCheckLabel(t *testing.T) {
	plain := Style{Color: false}
	if got := InlineBar(5, 10, 10, plain); got != "█████░░░░░" {
		t.Fatalf("InlineBar 50%% = %q", got)
	}
	if got := InlineBar(0, 10, 4, plain); got != "░░░░" {
		t.Fatalf("InlineBar 0 = %q", got)
	}
	if got := InlineBar(1, 100, 0, plain); len([]rune(got)) != 16 {
		t.Fatalf("InlineBar default width = %q", got)
	}

	for _, tc := range []struct {
		in, want string
	}{
		{"Test Builds (windows-latest)", "Test Builds / windows-latest"},
		{"Integration tests (ubuntu-latest)", "Integration tests / ubuntu-latest"},
		{"test-embedded-feed", "test-embedded-feed"},
		{"(only-parens)", "(only-parens)"},
		{"Build (a (b))", "Build (a (b))"},
		{"Build ()", "Build ()"},
	} {
		if got := CleanCheckLabel(tc.in); got != tc.want {
			t.Errorf("CleanCheckLabel(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}
