package render

import (
	"strings"
	"unicode/utf8"
)

const (
	minMarkdownWidth = 40
	maxMarkdownWidth = 104
)

func markdownWidth(st Style) int {
	if st.Width <= 0 {
		return DefaultRuleWidth
	}
	return min(max(st.Width, minMarkdownWidth), maxMarkdownWidth)
}

// wrapStyledLines soft-wraps an ANSI-styled line at word boundaries while preserving
// hanging indentation and carrying active SGR color/weight across line breaks.
// Long ASCII tokens (such as clickable URLs and file paths) stay intact on their own line;
// long CJK/wide-rune spans wrap cleanly at rune boundaries.
func wrapStyledLines(text, firstPrefix, contPrefix string, width int) []string {
	firstW := DisplayWidth(firstPrefix)
	if width <= 0 || firstW+DisplayWidth(text) <= width {
		return []string{firstPrefix + text}
	}

	b := styledLineBuilder{
		prefix:     firstPrefix,
		contPrefix: contPrefix,
		width:      width,
		avail:      max(12, width-firstW),
	}
	for _, w := range strings.Split(text, " ") {
		if w != "" {
			b.addWord(w)
		}
	}
	if b.curW > 0 {
		b.flush()
	}
	if len(b.lines) == 0 {
		return []string{firstPrefix + text}
	}
	return b.lines
}

type styledLineBuilder struct {
	lines      []string
	cur        strings.Builder
	curW       int
	curSGR     string
	prefix     string
	contPrefix string
	width      int
	avail      int
}

func (b *styledLineBuilder) flush() {
	line := b.prefix + b.cur.String()
	if b.curSGR != "" {
		line += "\x1b[0m"
	}
	b.lines = append(b.lines, line)
	b.prefix = b.contPrefix
	b.avail = max(12, b.width-DisplayWidth(b.contPrefix))
	b.cur.Reset()
	if b.curSGR != "" {
		b.cur.WriteString(b.curSGR)
	}
	b.curW = 0
}

func (b *styledLineBuilder) addWord(w string) {
	ww := DisplayWidth(w)
	if b.curW > 0 && b.curW+1+ww <= b.avail {
		b.cur.WriteByte(' ')
		b.cur.WriteString(w)
		b.curW += 1 + ww
		b.curSGR = advanceActiveSGR(b.curSGR, w)
		return
	}
	if b.curW > 0 {
		b.flush()
	}
	if ww > b.avail && shouldSplitWideToken(w) {
		b.addWideToken(w)
		return
	}
	b.cur.WriteString(w)
	b.curW = ww
	b.curSGR = advanceActiveSGR(b.curSGR, w)
}

func (b *styledLineBuilder) addWideToken(w string) {
	chunks := splitWideStyledToken(w, b.avail, b.curSGR)
	for i, ch := range chunks {
		b.cur.WriteString(ch.text)
		b.curW = ch.width
		b.curSGR = ch.endSGR
		if i < len(chunks)-1 {
			b.flush()
		}
	}
}

type styledChunk struct {
	text   string
	width  int
	endSGR string
}

func shouldSplitWideToken(token string) bool {
	plain := StripANSI(token)
	if strings.Contains(plain, "://") {
		return false
	}
	for _, r := range plain {
		if isWideRune(r) {
			return true
		}
	}
	return false
}

func splitWideStyledToken(token string, maxCols int, startSGR string) []styledChunk {
	var (
		out    []styledChunk
		buf    strings.Builder
		w      int
		curSGR = startSGR
		i      = 0
	)
	for i < len(token) {
		if token[i] == '\x1b' {
			if end := scanCSISeqEnd(token, i); end > i {
				seq := token[i:end]
				buf.WriteString(seq)
				curSGR = applySGRSeq(curSGR, seq)
				i = end
				continue
			}
		}
		r, size := utf8.DecodeRuneInString(token[i:])
		rw := runeDisplayWidth(r)
		if w > 0 && w+rw > maxCols {
			out = append(out, styledChunk{text: buf.String(), width: w, endSGR: curSGR})
			buf.Reset()
			w = 0
		}
		buf.WriteString(token[i : i+size])
		w += rw
		i += size
	}
	if w > 0 || buf.Len() > 0 {
		out = append(out, styledChunk{text: buf.String(), width: w, endSGR: curSGR})
	}
	return out
}

func advanceActiveSGR(curSGR, s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] != '\x1b' {
			continue
		}
		end := scanCSISeqEnd(s, i)
		if end <= i {
			continue
		}
		curSGR = applySGRSeq(curSGR, s[i:end])
		i = end - 1
	}
	return curSGR
}

func scanCSISeqEnd(s string, start int) int {
	if start+2 >= len(s) || s[start] != '\x1b' || s[start+1] != '[' {
		return start
	}
	i := start + 2
	for i < len(s) && ((s[i] >= '0' && s[i] <= '9') || s[i] == ';') {
		i++
	}
	if i < len(s) && ((s[i] >= 'A' && s[i] <= 'Z') || (s[i] >= 'a' && s[i] <= 'z')) {
		return i + 1
	}
	return start
}

func applySGRSeq(curSGR, seq string) string {
	if !strings.HasSuffix(seq, "m") {
		return curSGR
	}
	if seq == "\x1b[0m" || seq == "\x1b[m" {
		return ""
	}
	return seq
}
