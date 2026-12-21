package render

import (
	"regexp"
	"strings"
)

var diffStatInlineRe = regexp.MustCompile(`\(\+(\d+)/-(\d+)\)`)

// Markdown renders structured Markdown for comfortable reading in an interactive
// color-enabled terminal (headings, hairline dividers, framed diff/code blocks with
// 4-space tab alignment, word-wrapped prose/lists/blockquotes with hanging indents,
// links, and semantic status badges). When st.Color is false (non-TTY, pipes,
// NO_COLOR, or --no-color), md is returned verbatim so piped agent/clipboard output
// stays 100% pure canonical Markdown.
func Markdown(md string, st Style) string {
	if !st.Color || md == "" {
		return md
	}

	width := markdownWidth(st)
	hasTrailingNewline := strings.HasSuffix(md, "\n")
	lines := strings.Split(strings.TrimSuffix(md, "\n"), "\n")
	out := make([]string, 0, len(lines)+8)

	var fenceChar byte
	var fenceLang string
	for _, raw := range lines {
		if fenceChar != 0 {
			if isClosingFence(raw, fenceChar) {
				out = append(out, renderCodeFooter(st, width))
				fenceChar = 0
				fenceLang = ""
				continue
			}
			out = append(out, renderCodeLine(raw, fenceLang, st))
			continue
		}
		if ch, lang, ok := parseOpeningFence(raw); ok {
			fenceChar = ch
			fenceLang = lang
			out = append(out, renderCodeHeader(lang, st, width))
			continue
		}
		out = append(out, renderMarkdownLine(raw, st, width)...)
	}
	if fenceChar != 0 {
		out = append(out, renderCodeFooter(st, width))
	}

	res := strings.Join(out, "\n")
	if hasTrailingNewline {
		res += "\n"
	}
	return res
}

func parseOpeningFence(line string) (fence byte, lang string, ok bool) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "```") {
		return '`', strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "`"))), true
	}
	if strings.HasPrefix(trimmed, "~~~") {
		return '~', strings.ToLower(strings.TrimSpace(strings.TrimLeft(trimmed, "~"))), true
	}
	return 0, "", false
}

func isClosingFence(line string, fence byte) bool {
	trimmed := strings.TrimSpace(line)
	if len(trimmed) < 3 {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != fence {
			return false
		}
	}
	return true
}

func renderCodeHeader(lang string, st Style, width int) string {
	if lang == "" {
		return "  " + st.Dim("╭"+strings.Repeat("─", max(3, width-3)))
	}
	label := st.Cyan(lang)
	fill := max(3, width-5-DisplayWidth(lang)-1)
	return "  " + st.Dim("╭─ ") + label + " " + st.Dim(strings.Repeat("─", fill))
}

func renderCodeFooter(st Style, width int) string {
	return "  " + st.Dim("╰"+strings.Repeat("─", max(3, width-3)))
}

func renderCodeLine(raw, lang string, st Style) string {
	gutter := "  " + st.Dim("│ ")
	if lang != "diff" {
		return gutter + strings.ReplaceAll(raw, "\t", "    ")
	}
	if strings.HasPrefix(raw, "@@") {
		return gutter + st.Cyan(strings.ReplaceAll(raw, "\t", "    "))
	}
	if strings.HasPrefix(raw, "diff --git ") || strings.HasPrefix(raw, "--- ") || strings.HasPrefix(raw, "+++ ") {
		return gutter + st.Bold(raw)
	}
	if strings.HasPrefix(raw, "+") {
		return gutter + st.Green("+"+strings.ReplaceAll(raw[1:], "\t", "    "))
	}
	if strings.HasPrefix(raw, "-") {
		return gutter + st.Red("-"+strings.ReplaceAll(raw[1:], "\t", "    "))
	}
	if strings.HasPrefix(raw, " ") {
		return gutter + st.Dim(" "+strings.ReplaceAll(raw[1:], "\t", "    "))
	}
	return gutter + st.Dim(strings.ReplaceAll(raw, "\t", "    "))
}

func renderMarkdownLine(line string, st Style, width int) []string {
	if strings.TrimSpace(line) == "" {
		return []string{""}
	}
	if title, ok := strings.CutPrefix(line, "# "); ok {
		return renderH1(title, st, width)
	}
	if title, ok := strings.CutPrefix(line, "## "); ok {
		return []string{renderSectionRule(st, st.Cyan("● "+renderInlineMarkdown(title, st)), width)}
	}
	if title, ok := strings.CutPrefix(line, "### "); ok {
		return wrapStyledLines(renderBoldInline(strings.TrimSpace(title), st), "  "+st.Cyan("▸ "), "    ", width)
	}
	if strings.HasPrefix(line, "#### ") || strings.HasPrefix(line, "##### ") || strings.HasPrefix(line, "###### ") {
		title := strings.TrimSpace(strings.TrimLeft(line, "#"))
		return wrapStyledLines(renderBoldInline(title, st), "  ", "  ", width)
	}
	if isHorizontalRule(line) {
		return []string{"  " + st.Dim(strings.Repeat("─", max(3, width-2)))}
	}
	if rest, ok := strings.CutPrefix(line, "> "); ok {
		quotePrefix := "  " + st.Cyan("│ ")
		return wrapStyledLines(renderInlineMarkdown(rest, st), quotePrefix, quotePrefix, width)
	}
	if strings.TrimSpace(line) == ">" {
		return []string{"  " + st.Cyan("│")}
	}
	if rendered, ok := renderListLines(line, st, width); ok {
		return rendered
	}
	return wrapStyledLines(renderInlineMarkdown(line, st), "  ", "  ", width)
}

func renderH1(title string, st Style, width int) []string {
	title = strings.TrimSpace(title)
	var head string
	if left, right, ok := strings.Cut(title, ": "); ok && left != "" && right != "" {
		head = "  " + st.Bold(left) + "  " + st.Cyan(right)
	} else {
		head = "  " + st.Bold(title)
	}
	rule := "  " + st.Dim(strings.Repeat("━", max(3, width-2)))
	return []string{head, rule}
}

func renderSectionRule(st Style, badge string, width int) string {
	used := 3 + DisplayWidth(badge)
	fill := max(3, width-used-1)
	return st.Dim("── ") + badge + " " + st.Dim(strings.Repeat("─", fill))
}

func isHorizontalRule(line string) bool {
	s := strings.TrimSpace(line)
	if len(s) < 3 {
		return false
	}
	ch := s[0]
	if ch != '-' && ch != '*' && ch != '_' {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != ch && s[i] != ' ' {
			return false
		}
	}
	return true
}

func renderListLines(line string, st Style, width int) ([]string, bool) {
	indent := len(line) - len(strings.TrimLeft(line, " "))
	trimmed := line[indent:]

	if rest, ok := cutBullet(trimmed); ok {
		body := renderInlineMarkdown(rest, st)
		if indent >= 2 {
			return wrapStyledLines(body, "    "+st.Dim("◦ "), "      ", width), true
		}
		return wrapStyledLines(body, "  "+st.Dim("• "), "    ", width), true
	}
	if num, rest, ok := cutOrderedItem(trimmed); ok {
		prefix := "  "
		if indent >= 2 {
			prefix = "    "
		}
		first := prefix + st.Cyan(num+". ")
		cont := prefix + strings.Repeat(" ", len(num)+2)
		return wrapStyledLines(renderInlineMarkdown(rest, st), first, cont, width), true
	}
	return nil, false
}

func cutBullet(s string) (string, bool) {
	if rest, ok := strings.CutPrefix(s, "- "); ok {
		return rest, true
	}
	if rest, ok := strings.CutPrefix(s, "* "); ok {
		return rest, true
	}
	return "", false
}

func cutOrderedItem(s string) (num, rest string, ok bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 || i+1 >= len(s) || s[i] != '.' || s[i+1] != ' ' {
		return "", "", false
	}
	return s[:i], s[i+2:], true
}

func renderInlineMarkdown(s string, st Style) string {
	s = strings.ReplaceAll(s, " -> ", " → ")
	s = colorizeDiffStats(s, st)

	var b strings.Builder
	for i := 0; i < len(s); {
		if next, chunk, ok := scanInlineToken(s, i, st); ok {
			b.WriteString(chunk)
			i = next
			continue
		}
		b.WriteByte(s[i])
		i++
	}
	return b.String()
}

func scanInlineToken(s string, i int, st Style) (next int, out string, ok bool) {
	switch s[i] {
	case '`':
		return scanInlineCode(s, i, st)
	case '*':
		if strings.HasPrefix(s[i:], "**") {
			return scanInlineBold(s, i, st)
		}
		return scanInlineItalic(s, i, '*', st)
	case '_':
		return scanInlineItalic(s, i, '_', st)
	case '[':
		return scanInlineLink(s, i, st)
	default:
		return 0, "", false
	}
}

func scanInlineCode(s string, i int, st Style) (next int, out string, ok bool) {
	end := strings.IndexByte(s[i+1:], '`')
	if end <= 0 {
		return 0, "", false
	}
	code := s[i+1 : i+1+end]
	return i + end + 2, styleCodeToken(code, st), true
}

func scanInlineBold(s string, i int, st Style) (next int, out string, ok bool) {
	end := strings.Index(s[i+2:], "**")
	if end <= 0 {
		return 0, "", false
	}
	inner := s[i+2 : i+2+end]
	return i + end + 4, renderBoldInline(inner, st), true
}

// renderBoldInline styles bold text while preserving nested inline code and links
// without leaking raw backticks or dropping bold weight after color resets.
func renderBoldInline(inner string, st Style) string {
	if !strings.ContainsAny(inner, "`[") {
		return st.Bold(inner)
	}
	var b strings.Builder
	plainStart := 0
	for i := 0; i < len(inner); {
		if next, chunk, ok := scanNestedBoldToken(inner, i, st); ok {
			if i > plainStart {
				b.WriteString(st.Bold(inner[plainStart:i]))
			}
			b.WriteString(chunk)
			i = next
			plainStart = i
			continue
		}
		i++
	}
	if plainStart < len(inner) {
		b.WriteString(st.Bold(inner[plainStart:]))
	}
	return b.String()
}

func scanNestedBoldToken(s string, i int, st Style) (next int, out string, ok bool) {
	switch s[i] {
	case '`':
		return scanInlineCode(s, i, st)
	case '[':
		return scanInlineLink(s, i, st)
	default:
		return 0, "", false
	}
}

func scanInlineItalic(s string, i int, delim byte, st Style) (next int, out string, ok bool) {
	if i > 0 && isWordByte(s[i-1]) {
		return 0, "", false
	}
	end := strings.IndexByte(s[i+1:], delim)
	if end <= 0 {
		return 0, "", false
	}
	closeIdx := i + 1 + end
	if closeIdx+1 < len(s) && isWordByte(s[closeIdx+1]) {
		return 0, "", false
	}
	inner := s[i+1 : closeIdx]
	if strings.HasPrefix(inner, " ") || strings.HasSuffix(inner, " ") {
		return 0, "", false
	}
	return closeIdx + 1, st.Dim(strings.ReplaceAll(inner, "`", "")), true
}

func scanInlineLink(s string, i int, st Style) (next int, out string, ok bool) {
	labelEnd := strings.Index(s[i+1:], "](")
	if labelEnd <= 0 {
		return 0, "", false
	}
	urlStart := i + 1 + labelEnd + 2
	urlEnd := strings.IndexByte(s[urlStart:], ')')
	if urlEnd <= 0 {
		return 0, "", false
	}
	label := strings.ReplaceAll(s[i+1:i+1+labelEnd], "`", "")
	rawURL := s[urlStart : urlStart+urlEnd]
	if strings.ContainsAny(rawURL, " \t\n") {
		return 0, "", false
	}
	if label == rawURL {
		return urlStart + urlEnd + 1, st.Cyan(label), true
	}
	return urlStart + urlEnd + 1, st.Bold(label) + " " + st.Dim("("+rawURL+")"), true
}

func styleCodeToken(code string, st Style) string {
	switch code {
	case "ACTION_REQUIRED", "CI_FAILED", "LIKELY_PR_REGRESSION", "FAILURE", "ERROR", "CONFLICTING", "CLOSED":
		return st.Red(code)
	case "APPROVED_CI_FAIL", "UNKNOWN", "PENDING", "CHANGES_REQUESTED":
		return st.Yellow(code)
	case "APPROVED", "SUCCESS", "MERGEABLE":
		return st.Green(code)
	case "MERGED":
		return st.Magenta(code)
	default:
		return st.Cyan(code)
	}
}

func colorizeDiffStats(s string, st Style) string {
	return diffStatInlineRe.ReplaceAllStringFunc(s, func(match string) string {
		m := diffStatInlineRe.FindStringSubmatch(match)
		if len(m) != 3 {
			return match
		}
		return st.Dim("(") + st.Green("+"+m[1]) + st.Dim("/") + st.Red("-"+m[2]) + st.Dim(")")
	})
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_'
}
