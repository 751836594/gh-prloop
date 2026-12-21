package render

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// DefaultRuleWidth is the target visual width for header cards and section dividers.
const DefaultRuleWidth = 84

var ansiSeqRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// Metric represents a single labeled count inside a dashboard summary strip.
type Metric struct {
	Label string
	Count int
	Color func(string) string
}

// StripANSI removes ANSI CSI escape sequences from s.
func StripANSI(s string) string {
	return ansiSeqRe.ReplaceAllString(s, "")
}

// DisplayWidth estimates the terminal column width of s, ignoring ANSI escapes
// and counting wide East Asian / emoji runes as 2 columns.
func DisplayWidth(s string) int {
	w := 0
	for _, r := range StripANSI(s) {
		w += runeDisplayWidth(r)
	}
	return w
}

func runeDisplayWidth(r rune) int {
	if r < 0x20 || r == 0x7f {
		return 0
	}
	if unicode.Is(unicode.Mn, r) || unicode.Is(unicode.Me, r) || unicode.Is(unicode.Cf, r) {
		return 0
	}
	if isWideRune(r) {
		return 2
	}
	return 1
}

var wideRuneRanges = [][2]rune{
	{0x1100, 0x115F},
	{0x2E80, 0x303E},
	{0x3040, 0xA4CF},
	{0xAC00, 0xD7A3},
	{0xF900, 0xFAFF},
	{0xFE10, 0xFE19},
	{0xFE30, 0xFE6F},
	{0xFF00, 0xFF60},
	{0xFFE0, 0xFFE6},
	{0x1F300, 0x1FAFF},
	{0x20000, 0x3FFFD},
}

func isWideRune(r rune) bool {
	for _, rg := range wideRuneRanges {
		if r >= rg[0] && r <= rg[1] {
			return true
		}
	}
	return false
}

// PadRight pads s on the right with ASCII spaces until its display width reaches width.
func PadRight(s string, width int) string {
	w := DisplayWidth(s)
	if w >= width {
		return s
	}
	return s + strings.Repeat(" ", width-w)
}

// TruncateWidth collapses whitespace and truncates s to fit within maxCols terminal columns.
func TruncateWidth(s string, maxCols int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxCols <= 3 || DisplayWidth(s) <= maxCols {
		return s
	}
	var b strings.Builder
	cols := 0
	limit := maxCols - 1 // reserve 1 column for "…"
	for _, r := range s {
		rw := runeDisplayWidth(r)
		if cols+rw > limit {
			break
		}
		b.WriteRune(r)
		cols += rw
	}
	b.WriteRune('…')
	return b.String()
}

// FormatMetricStrip renders a compact horizontal strip of labeled counters.
// Active (non-zero) counts use their accent color; zero counts render dimmed.
func FormatMetricStrip(st Style, metrics []Metric) string {
	parts := make([]string, 0, len(metrics))
	for _, m := range metrics {
		txt := fmt.Sprintf("%s %d", m.Label, m.Count)
		if m.Count > 0 && m.Color != nil {
			parts = append(parts, m.Color(txt))
			continue
		}
		parts = append(parts, st.Dim(txt))
	}
	return strings.Join(parts, st.Dim("  ·  "))
}

// HeaderCard renders an open-right rounded header card with a single metric strip line.
func HeaderCard(st Style, title, meta string, metrics []Metric) string {
	var lines []string
	if len(metrics) > 0 {
		lines = []string{FormatMetricStrip(st, metrics)}
	}
	return HeaderCardLines(st, title, meta, lines)
}

// HeaderCardLines renders an open-right rounded header card with arbitrary content rows.
// Open-right framing avoids ragged right borders across CJK fonts and narrow terminals.
func HeaderCardLines(st Style, title, meta string, lines []string) string {
	width := DefaultRuleWidth
	topBase := 3 + DisplayWidth(title) + 1 // "╭─ " + title + " "
	metaWidth := DisplayWidth(meta)
	minTop := topBase + 3
	if meta != "" {
		minTop += 1 + metaWidth
	}
	width = max(width, minTop)
	for _, l := range lines {
		width = max(width, 3+DisplayWidth(l))
	}

	var b strings.Builder
	b.WriteString(st.Dim("╭─ "))
	b.WriteString(st.Bold(title))
	b.WriteByte(' ')
	if meta != "" {
		fill := max(3, width-topBase-metaWidth-1)
		b.WriteString(st.Dim(strings.Repeat("─", fill)))
		b.WriteByte(' ')
		b.WriteString(st.Dim(meta))
	} else {
		fill := max(3, width-topBase)
		b.WriteString(st.Dim(strings.Repeat("─", fill)))
	}
	b.WriteByte('\n')

	for _, l := range lines {
		b.WriteString(st.Dim("│  "))
		b.WriteString(l)
		b.WriteByte('\n')
	}

	b.WriteString(st.Dim("╰" + strings.Repeat("─", max(3, width-1))))
	b.WriteByte('\n')
	return b.String()
}

// SectionDivider renders a hairline-extended section heading matching DefaultRuleWidth.
func SectionDivider(st Style, badge, subtitle string) string {
	var b strings.Builder
	b.WriteString(st.Dim("── "))
	b.WriteString(badge)
	used := 3 + DisplayWidth(badge)
	if subtitle != "" {
		b.WriteString("  ")
		b.WriteString(st.Dim(subtitle))
		used += 2 + DisplayWidth(subtitle)
	}
	fill := max(3, DefaultRuleWidth-used-1)
	b.WriteByte(' ')
	b.WriteString(st.Dim(strings.Repeat("─", fill)))
	return b.String()
}

// InlineBar renders a compact proportional horizontal bar for rankings and stats.
func InlineBar(value, maxVal, width int, st Style) string {
	if width <= 0 {
		width = 16
	}
	if maxVal <= 0 || value <= 0 {
		return st.Dim(strings.Repeat("░", width))
	}
	filled := min(max((value*width+maxVal/2)/maxVal, 1), width)
	return st.Cyan(strings.Repeat("█", filled)) + st.Dim(strings.Repeat("░", width-filled))
}

// CleanCheckLabel formats matrix-style check names like "Test Builds (windows-latest)"
// into "Test Builds / windows-latest" to avoid nested parentheses in terminal summaries.
func CleanCheckLabel(name string) string {
	s := strings.TrimSpace(name)
	if !strings.HasSuffix(s, ")") {
		return s
	}
	idx := strings.LastIndex(s, " (")
	if idx <= 0 {
		return s
	}
	prefix := strings.TrimSpace(s[:idx])
	inner := strings.TrimSpace(s[idx+2 : len(s)-1])
	if prefix == "" || inner == "" || strings.ContainsAny(inner, "()") || strings.Count(prefix, "(") != strings.Count(prefix, ")") {
		return s
	}
	return prefix + " / " + inner
}
