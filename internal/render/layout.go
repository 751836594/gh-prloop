package render

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// DefaultRuleWidth is the target visual width for header cards and section dividers.
const DefaultRuleWidth = 84

var ansiSeqRe = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)

// Metric represents a single labeled count inside a dashboard summary strip or grid.
type Metric struct {
	Label   string
	Count   int
	Color   func(string) string
	Passive bool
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

// PadLeft pads s on the left with ASCII spaces until its display width reaches width.
func PadLeft(s string, width int) string {
	w := DisplayWidth(s)
	if w >= width {
		return s
	}
	return strings.Repeat(" ", width-w) + s
}

// TruncateWidth collapses whitespace and truncates s to fit within maxCols terminal columns,
// backtracking to the nearest word boundary for ASCII prose when doing so keeps at least half the budget.
func TruncateWidth(s string, maxCols int) string {
	s = strings.Join(strings.Fields(s), " ")
	if maxCols <= 3 || DisplayWidth(s) <= maxCols {
		return s
	}
	limit := maxCols - 1 // reserve 1 column for "…"
	runes := []rune(s)
	cols := 0
	cutIdx := 0
	lastSpaceIdx := -1
	lastSpaceCols := 0

	for i, r := range runes {
		rw := runeDisplayWidth(r)
		if cols+rw > limit {
			cutIdx = i
			break
		}
		if r == ' ' {
			lastSpaceIdx = i
			lastSpaceCols = cols
		}
		cols += rw
		cutIdx = i + 1
	}

	if cutIdx < len(runes) && isASCIIWordRune(runes[cutIdx]) && lastSpaceIdx > 0 && lastSpaceCols >= limit/2 {
		cutIdx = lastSpaceIdx
	}
	trimmed := strings.TrimRight(string(runes[:cutIdx]), " ,;:-(")
	return trimmed + "…"
}

func isASCIIWordRune(r rune) bool {
	return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '_'
}

// WrapText soft-wraps s into lines fitting within maxCols terminal columns,
// normalizing tabs to two spaces, breaking on spaces when possible, and cleanly splitting unbreakable tokens.
func WrapText(s string, maxCols int) []string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\t", "  "))
	if s == "" {
		return nil
	}
	if maxCols < 12 || DisplayWidth(s) <= maxCols {
		return []string{s}
	}
	runes := []rune(s)
	var lines []string
	for len(runes) > 0 {
		chunk, rest := takeWrappedLine(runes, maxCols)
		lines = append(lines, chunk)
		runes = trimLeadingSpaces(rest)
	}
	return lines
}

func takeWrappedLine(runes []rune, maxCols int) (line string, rest []rune) {
	cols := 0
	lastSpace := -1
	for i, r := range runes {
		rw := runeDisplayWidth(r)
		if cols+rw > maxCols {
			if lastSpace > 0 {
				return strings.TrimRight(string(runes[:lastSpace]), " "), runes[lastSpace+1:]
			}
			if i == 0 {
				return string(runes[:1]), runes[1:]
			}
			return string(runes[:i]), runes[i:]
		}
		if r == ' ' {
			lastSpace = i
		}
		cols += rw
	}
	return strings.TrimRight(string(runes), " "), nil
}

func trimLeadingSpaces(runes []rune) []rune {
	i := 0
	for i < len(runes) && runes[i] == ' ' {
		i++
	}
	return runes[i:]
}

// FormatIntCommas formats an integer with ASCII comma thousands separators (e.g. 41235 -> "41,235").
func FormatIntCommas(n int) string {
	neg := n < 0
	raw := strconv.Itoa(n)
	if neg {
		raw = raw[1:]
	}
	if len(raw) <= 3 {
		if neg {
			return "-" + raw
		}
		return raw
	}
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	lead := len(raw) % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(raw[:lead])
	for i := lead; i < len(raw); i += 3 {
		b.WriteByte(',')
		b.WriteString(raw[i : i+3])
	}
	return b.String()
}

// FormatMetricStrip renders a compact horizontal strip of labeled counters with ●/○ status dots.
// Active (non-zero, non-passive) counts use their accent color; zero/passive counts render dimmed.
func FormatMetricStrip(st Style, metrics []Metric) string {
	parts := make([]string, 0, len(metrics))
	for _, m := range metrics {
		parts = append(parts, formatMetricCell(st, m))
	}
	return strings.Join(parts, st.Dim("  ·  "))
}

// FormatMetricGrid renders multi-row labeled metrics aligned in vertical columns with ●/○ status dots.
func FormatMetricGrid(st Style, rows [][]Metric) []string {
	if len(rows) == 0 {
		return nil
	}
	maxCols := 0
	for _, row := range rows {
		maxCols = max(maxCols, len(row))
	}
	rendered := make([][]string, len(rows))
	colW := make([]int, maxCols)
	for r, row := range rows {
		rendered[r] = make([]string, len(row))
		for c, m := range row {
			cell := formatMetricCell(st, m)
			rendered[r][c] = cell
			colW[c] = max(colW[c], DisplayWidth(cell))
		}
	}

	gap := 3
	totalWidth := 3 + (maxCols-1)*gap
	for _, w := range colW {
		totalWidth += w
	}
	if totalWidth > DefaultRuleWidth {
		gap = 2
	}

	out := make([]string, 0, len(rows))
	for _, row := range rendered {
		var b strings.Builder
		for c, cell := range row {
			if c < len(row)-1 {
				b.WriteString(PadRight(cell, colW[c]+gap))
			} else {
				b.WriteString(cell)
			}
		}
		out = append(out, b.String())
	}
	return out
}

func formatMetricCell(st Style, m Metric) string {
	txt := fmt.Sprintf("%s %d", m.Label, m.Count)
	if m.Count > 0 && !m.Passive && m.Color != nil {
		return m.Color("● " + txt)
	}
	return st.Dim("○ " + txt)
}

// CardWidth computes the visual column width of a HeaderCardLines card so downstream
// section dividers can align seamlessly with widened headers.
func CardWidth(title, meta string, lines []string) int {
	return CardWidthFor(Style{}, title, meta, lines)
}

// CardWidthFor computes the visual column width of a HeaderCardLines card, adapting the
// base rule width downward on narrow terminals (e.g. 80 cols) so borders do not wrap.
func CardWidthFor(st Style, title, meta string, lines []string) int {
	width := DefaultRuleWidth
	if st.Width > 0 && st.Width < width {
		width = max(40, st.Width)
	}
	topBase := 3 + DisplayWidth(title) + 1 // "╭─ " + title + " "
	minTop := topBase + 3
	if meta != "" {
		minTop += 1 + DisplayWidth(meta)
	}
	width = max(width, minTop)
	for _, l := range lines {
		width = max(width, 3+DisplayWidth(l))
	}
	return width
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
	width := CardWidthFor(st, title, meta, lines)
	topBase := 3 + DisplayWidth(title) + 1 // "╭─ " + title + " "
	metaWidth := DisplayWidth(meta)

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
	return SectionDividerWidth(st, badge, subtitle, DefaultRuleWidth)
}

// SectionDividerWidth renders a hairline-extended section heading padded to ruleWidth columns.
func SectionDividerWidth(st Style, badge, subtitle string, ruleWidth int) string {
	if ruleWidth <= 0 {
		ruleWidth = DefaultRuleWidth
	}
	var b strings.Builder
	b.WriteString(st.Dim("── "))
	b.WriteString(badge)
	used := 3 + DisplayWidth(badge)
	if subtitle != "" {
		b.WriteString("  ")
		b.WriteString(st.Dim(subtitle))
		used += 2 + DisplayWidth(subtitle)
	}
	fill := max(3, ruleWidth-used-1)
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
