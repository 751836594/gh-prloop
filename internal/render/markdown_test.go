package render

import (
	"strings"
	"testing"
)

func TestRenderMarkdownTTYAndPlain(t *testing.T) {
	sample := strings.Join([]string{
		"# PR Follow-up Context: wader/fq#1494",
		"",
		"- **Title**: pcapng: Fix section_length and empty_block",
		"- **Branches**: `junwen-lu/fq:fix/pcapng` -> `master`",
		"- **Status**: `ACTION_REQUIRED` (mergeable=`MERGEABLE`, review=`NONE`, ci=`SUCCESS`)",
		"",
		"## Changed Files",
		"",
		"- `format/pcap/pcapng.go` (+43/-18)",
		"- `format/pcap/testdata/empty_block.pcapng`",
		"",
		"## Unaddressed Human Feedback (Bot Noise Filtered)",
		"",
		"### 1. @wader (thread at `format/pcap/pcapng.go:379`, 2026-12-21 10:30 UTC)",
		"",
		"```diff",
		"@@ -353,6 +376,7 @@ type decodeContext struct {",
		" \tsectionLength      int64",
		"+\tinterfaceNames     scalar.UintMapSymStr",
		"-\toldField           int",
		"```",
		"",
		"> Referenced diff context (`format/pcap/pcapng.go:379`)",
		"",
		"- **[owner/repo#12](https://github.com/owner/repo/pull/12)** — feat _italic note_",
		"  - sub-item",
		"",
		"---",
		"",
		"1. First step",
		"",
		"```text",
		"error:\tbad token",
		"```",
		"",
	}, "\n")

	// Plain style (pipes, NO_COLOR, non-TTY) returns raw Markdown byte-for-byte.
	if got := Markdown(sample, Style{Color: false}); got != sample {
		t.Fatalf("plain Markdown modified input:\ngot:\n%s\nwant:\n%s", got, sample)
	}

	// Color TTY style formats headings, diff frames, 4-space tab alignment, badges, and strips raw syntax.
	styled := Markdown(sample, Style{Color: true})
	if !strings.Contains(styled, "\x1b[") {
		t.Fatal("expected ANSI escapes in colored Markdown output")
	}
	plain := StripANSI(styled)
	for _, want := range []string{
		"PR Follow-up Context  wader/fq#1494",
		"━━━",
		"• Title: pcapng: Fix section_length and empty_block",
		"junwen-lu/fq:fix/pcapng → master",
		"── ● Changed Files",
		"• format/pcap/pcapng.go (+43/-18)",
		"▸ 1. @wader (thread at format/pcap/pcapng.go:379, 2026-12-21 10:30 UTC)",
		"╭─ diff ",
		"│      sectionLength      int64",
		"│ +    interfaceNames     scalar.UintMapSymStr",
		"│ -    oldField           int",
		"╰───",
		"│ Referenced diff context (format/pcap/pcapng.go:379)",
		"• owner/repo#12 (https://github.com/owner/repo/pull/12) — feat italic note",
		"◦ sub-item",
		"1. First step",
		"╭─ text ",
		"│ error:    bad token",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("styled Markdown missing %q:\n%s", want, plain)
		}
	}
	// Raw fences, raw **bold**, and raw backticks should not remain.
	for _, unwanted := range []string{"```diff", "**Title**", "`ACTION_REQUIRED`", "_italic note_"} {
		if strings.Contains(plain, unwanted) {
			t.Fatalf("styled Markdown leaked raw token %q:\n%s", unwanted, plain)
		}
	}
	// Snake-case identifiers must keep underscores intact.
	if !strings.Contains(plain, "section_length and empty_block") {
		t.Fatalf("underscores inside identifiers were mangled:\n%s", plain)
	}
	// Semantic colors applied to status tokens and diff lines.
	if !strings.Contains(styled, "\x1b[31;1mACTION_REQUIRED\x1b[0m") {
		t.Fatalf("expected red ACTION_REQUIRED badge:\n%s", styled)
	}
	if !strings.Contains(styled, "\x1b[32;1m+43\x1b[0m") || !strings.Contains(styled, "\x1b[31;1m-18\x1b[0m") {
		t.Fatalf("expected green/red diff stats:\n%s", styled)
	}
}

func TestRenderMarkdownWrapAndNestedInline(t *testing.T) {
	md := strings.Join([]string{
		"- **Status**: `MERGED` (review=`NONE`, ci=`SUCCESS`)",
		"- **Closed**: `CLOSED`",
		"",
		"1. **Explicit `section_length` measurement (PCAPNG 4.1)**: `decodeSection` recorded `sectionStart` before decoding the Section Header Block instead of after it.",
		"",
		"> Current queue: ACTION_REQUIRED 0 · CONFLICTING 0 · CI_FAILED 0 · APPROVED_CI_FAIL 0 · APPROVED 0 · WAITING_REVIEW 5",
		"",
		"Thanks! for future PRs if possible your very welcome to also include a comment in the fqtest files how to re-create the test files",
		"",
		"这是一个非常长的中文评论段落用于测试宽字符在终端中的自动按列换行与缩进对齐表现",
		"",
		"See https://github.com/wader/fq/pull/1494/files/very-long-anchor-segment-that-must-stay-clickable",
	}, "\n")

	styled := Markdown(md, Style{Color: true, Width: 64})
	plain := StripANSI(styled)

	// Nested backticks inside **bold** must be rendered without leaking raw backticks.
	if strings.Contains(plain, "`") {
		t.Fatalf("expected no leaked backticks in rendered output:\n%s", plain)
	}
	if !strings.Contains(styled, "\x1b[35;1mMERGED\x1b[0m") || !strings.Contains(styled, "\x1b[31;1mCLOSED\x1b[0m") {
		t.Fatalf("expected magenta MERGED and red CLOSED badges:\n%s", styled)
	}

	// Prose paragraph must wrap cleanly on word boundaries with 2-space hanging indent.
	for _, line := range strings.Split(plain, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if strings.Contains(line, "https://") {
			if !strings.Contains(line, "https://github.com/wader/fq/pull/1494/files/very-long-anchor-segment-that-must-stay-clickable") {
				t.Fatalf("URL should never be split across lines:\n%s", plain)
			}
			continue
		}
		if !strings.HasPrefix(line, "  ") {
			t.Fatalf("wrapped line lost left margin: %q\nfull:\n%s", line, plain)
		}
		if DisplayWidth(line) > 64 {
			t.Fatalf("line exceeded target width 64 (got %d): %q", DisplayWidth(line), line)
		}
	}

	// Wrapped blockquote continuation lines must keep the cyan │ gutter.
	quoteLines := 0
	for _, line := range strings.Split(plain, "\n") {
		if strings.HasPrefix(line, "  │ ") {
			quoteLines++
		}
	}
	if quoteLines < 2 {
		t.Fatalf("expected blockquote to wrap with preserved │ gutter, got %d lines:\n%s", quoteLines, plain)
	}

	// Narrow terminal width must also shrink rules so dividers never overflow.
	narrow := StripANSI(Markdown("# Title: repo#1\n\n## Section\n\n```diff\n+a\n```\n", Style{Color: true, Width: 50}))
	for _, line := range strings.Split(narrow, "\n") {
		if DisplayWidth(line) > 50 {
			t.Fatalf("narrow layout exceeded width 50 (got %d): %q", DisplayWidth(line), line)
		}
	}
}

func TestDetectTerminalWidthColumnsEnv(t *testing.T) {
	t.Setenv("COLUMNS", "96")
	if got := detectTerminalWidth(&strings.Builder{}); got != 96 {
		t.Fatalf("detectTerminalWidth with COLUMNS=96 = %d, want 96", got)
	}
	t.Setenv("COLUMNS", "invalid")
	if got := detectTerminalWidth(&strings.Builder{}); got != 0 {
		t.Fatalf("detectTerminalWidth with invalid COLUMNS = %d, want 0", got)
	}
}
