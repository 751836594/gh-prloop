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
	if got := PadLeft("42", 5); got != "   42" {
		t.Fatalf("PadLeft = %q", got)
	}
	if got := PadLeft("abcdef", 4); got != "abcdef" {
		t.Fatalf("PadLeft wider = %q", got)
	}

	if got := TruncateWidth("  中文标题测试字符串  ", 9); got != "中文标题…" {
		t.Fatalf("TruncateWidth CJK = %q, want 中文标题…", got)
	}
	if got := TruncateWidth("synchronize HTTPServer Start and Stop access to process and logWriter", 55); got != "synchronize HTTPServer Start and Stop access to…" {
		t.Fatalf("TruncateWidth word boundary = %q", got)
	}
	if got := TruncateWidth("short", 10); got != "short" {
		t.Fatalf("TruncateWidth short = %q", got)
	}
}

func TestWrapTextAndFormatIntCommas(t *testing.T) {
	lines := WrapText("alpha beta gamma delta epsilon zeta", 16)
	if len(lines) < 2 {
		t.Fatalf("expected wrapped lines, got %v", lines)
	}
	for _, l := range lines {
		if DisplayWidth(l) > 16 {
			t.Errorf("wrapped line %q exceeds width 16", l)
		}
	}

	hard := WrapText("aaaaaaaaaaaaaaaaaaaaaaaaa", 12)
	if len(hard) != 3 {
		t.Fatalf("expected unbreakable token split into 3 lines, got %v", hard)
	}
	tabbed := WrapText("Error Trace:\t/home/runner/work/repo/pkg/index_test.go:163", 50)
	if len(tabbed) != 2 || tabbed[0] != "Error Trace:" || tabbed[1] != "/home/runner/work/repo/pkg/index_test.go:163" {
		t.Fatalf("expected tab break to keep path intact, got %q", tabbed)
	}
	if WrapText("   ", 20) != nil {
		t.Fatal("blank WrapText should return nil")
	}

	for _, tc := range []struct {
		in   int
		want string
	}{
		{0, "0"},
		{1, "1"},
		{999, "999"},
		{1000, "1,000"},
		{4880, "4,880"},
		{41235, "41,235"},
		{1234567, "1,234,567"},
		{-12345, "-12,345"},
		{-42, "-42"},
	} {
		if got := FormatIntCommas(tc.in); got != tc.want {
			t.Errorf("FormatIntCommas(%d) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHeaderCardMetricGridAndSectionDivider(t *testing.T) {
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

	grid := FormatMetricGrid(plain, [][]Metric{
		{
			{Label: "待处理", Count: 1, Color: plain.Red},
			{Label: "有冲突", Count: 0, Color: plain.Yellow},
		},
		{
			{Label: "已审批", Count: 14, Color: plain.Green},
			{Label: "待评审", Count: 144, Color: plain.Dim, Passive: true},
		},
	})
	if len(grid) != 2 || !strings.Contains(grid[0], "● 待处理 1") || !strings.Contains(grid[0], "○ 有冲突 0") || !strings.Contains(grid[1], "○ 待评审 144") {
		t.Fatalf("unexpected metric grid: %q", grid)
	}

	noMeta := HeaderCardLines(plain, "title", "", nil)
	if !strings.Contains(noMeta, "╭─ title") || !strings.Contains(noMeta, "╰─") {
		t.Fatalf("unexpected no-meta card:\n%s", noMeta)
	}

	div := SectionDivider(plain, "● 偶发波动 (11)", "外部环境问题")
	if DisplayWidth(div) != DefaultRuleWidth {
		t.Fatalf("SectionDivider width = %d, want %d (%q)", DisplayWidth(div), DefaultRuleWidth, div)
	}
	wide := CardWidth("gh-prloop inbox", "@me · 20 open PRs", []string{strings.Repeat("x", 90)})
	if wide != 93 {
		t.Fatalf("CardWidth = %d, want 93", wide)
	}
	wideDiv := SectionDividerWidth(plain, "● CI_FAILED (1)", "failing checks", wide)
	if DisplayWidth(wideDiv) != wide {
		t.Fatalf("SectionDividerWidth = %d, want %d (%q)", DisplayWidth(wideDiv), wide, wideDiv)
	}

	colored := Style{Color: true}
	strip := FormatMetricStrip(colored, []Metric{
		{Label: "REGRESSION", Count: 1, Color: colored.Red},
		{Label: "FLAKE", Count: 0, Color: colored.Cyan},
	})
	if !strings.Contains(strip, "\x1b[31;1m● REGRESSION 1\x1b[0m") || !strings.Contains(strip, "\x1b[2m○ FLAKE 0\x1b[0m") {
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

func TestHeaderCardAdaptsToNarrowTerminalWidth(t *testing.T) {
	st := Style{Color: true, Width: 76}
	card := StripANSI(HeaderCard(st, "gh-prloop doctor", "@me · v0.7.0", []Metric{
		{Label: "Pass", Count: 7, Color: st.Green},
	}))
	for _, line := range strings.Split(strings.TrimSpace(card), "\n") {
		if DisplayWidth(line) > 76 {
			t.Fatalf("narrow HeaderCard exceeded width 76 (got %d): %q", DisplayWidth(line), line)
		}
	}
}
