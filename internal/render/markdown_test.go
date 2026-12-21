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
		"- **Branches**: `751836594/fq:fix/pcapng` -> `master`",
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
		"751836594/fq:fix/pcapng → master",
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
