package pack

import (
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	maxAnchorSpan         = 40
	maxAnchorsPerEvent    = 4
	anchorContextRadius   = 3
	maxAnchorSnippetLines = 24
	maxAnchorLineNumber   = 100000
)

var (
	blobAnchorRe   = regexp.MustCompile(`https?://github\.com/[^/\s]+/[^/\s]+/blob/[^/\s]+/([^\s#?]+)#L(\d+)(?:-L?(\d+))?`)
	inlineAnchorRe = regexp.MustCompile(`([\w./-]+\.\w+)(?::L?|#L)(\d+)(?:-L?(\d+))?`)
	hunkHeaderRe   = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)
)

var anchorCodeExts = map[string]struct{}{
	".go": {}, ".ts": {}, ".tsx": {}, ".js": {}, ".jsx": {}, ".mjs": {}, ".cjs": {},
	".py": {}, ".rs": {}, ".java": {}, ".kt": {}, ".c": {}, ".cc": {}, ".cpp": {},
	".h": {}, ".hpp": {}, ".cs": {}, ".rb": {}, ".php": {}, ".swift": {}, ".scala": {},
	".sh": {}, ".bash": {}, ".zsh": {}, ".yaml": {}, ".yml": {}, ".json": {}, ".toml": {},
	".sql": {}, ".md": {}, ".css": {}, ".scss": {}, ".html": {}, ".vue": {}, ".svelte": {},
	".proto": {}, ".tf": {}, ".mk": {}, ".xml": {},
}

// CodeAnchor identifies a file and line range referenced in a review or issue comment.
type CodeAnchor struct {
	Path      string
	StartLine int
	EndLine   int
}

// Label returns a compact display label such as "pkg/auth.go:42" or "pkg/auth.go:42-50".
func (a CodeAnchor) Label() string {
	if a.EndLine > a.StartLine {
		return fmt.Sprintf("%s:%d-%d", a.Path, a.StartLine, a.EndLine)
	}
	return fmt.Sprintf("%s:%d", a.Path, a.StartLine)
}

// HasCommentAnchors reports whether any unaddressed feedback comment references a file:line
// anchor that can be resolved against the PR's changed files (or any code file when changedFiles is empty).
func HasCommentAnchors(events []triage.HumanEvent, changedFiles []string) bool {
	for _, ev := range events {
		anchors := ExtractEventAnchors(ev, changedFiles)
		for _, a := range anchors {
			if len(changedFiles) == 0 || matchesAnyChangedFile(a.Path, changedFiles) {
				return true
			}
		}
	}
	return false
}

// ExtractEventAnchors parses file:line(-end) references and GitHub blob line links from a single comment.
func ExtractEventAnchors(ev triage.HumanEvent, changedFiles []string) []CodeAnchor {
	body := ev.Body
	if strings.TrimSpace(body) == "" {
		return nil
	}

	var (
		out  []CodeAnchor
		seen = make(map[string]struct{})
	)
	add := func(rawPath, startStr, endStr string) {
		if len(out) >= maxAnchorsPerEvent {
			return
		}
		anchor, ok := buildCodeAnchor(rawPath, startStr, endStr, changedFiles)
		if !ok || isDuplicateThreadAnchor(ev, anchor) {
			return
		}
		key := strings.ToLower(anchor.Path) + ":" + strconv.Itoa(anchor.StartLine) + "-" + strconv.Itoa(anchor.EndLine)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		out = append(out, anchor)
	}

	for _, m := range blobAnchorRe.FindAllStringSubmatch(body, -1) {
		add(m[1], m[2], m[3])
	}
	stripped := blobAnchorRe.ReplaceAllString(body, " ")
	for _, loc := range inlineAnchorRe.FindAllStringSubmatchIndex(stripped, -1) {
		if loc[0] >= 3 && stripped[loc[0]-3:loc[0]] == "://" {
			continue
		}
		rawPath := stripped[loc[2]:loc[3]]
		startStr := stripped[loc[4]:loc[5]]
		endStr := ""
		if loc[6] >= 0 && loc[7] >= 0 {
			endStr = stripped[loc[6]:loc[7]]
		}
		add(rawPath, startStr, endStr)
	}
	return out
}

func buildCodeAnchor(rawPath, startStr, endStr string, changedFiles []string) (anchor CodeAnchor, ok bool) {
	cleaned := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(rawPath), "./"), "/")
	if cleaned == "" || strings.HasPrefix(cleaned, ".") {
		return CodeAnchor{}, false
	}

	startLine, err := strconv.Atoi(startStr)
	if err != nil || startLine <= 0 || startLine > maxAnchorLineNumber {
		return CodeAnchor{}, false
	}
	endLine := startLine
	if endStr != "" {
		if parsedEnd, err := strconv.Atoi(endStr); err == nil && parsedEnd >= startLine {
			endLine = min(parsedEnd, startLine+maxAnchorSpan)
		}
	}

	resolved, matchedChanged := resolveAnchorPath(cleaned, changedFiles)
	if !matchedChanged && !isLikelyCodePath(resolved) {
		return CodeAnchor{}, false
	}
	return CodeAnchor{Path: resolved, StartLine: startLine, EndLine: endLine}, true
}

func resolveAnchorPath(candidate string, changedFiles []string) (resolved string, matched bool) {
	norm := strings.TrimPrefix(strings.TrimPrefix(path.Clean(candidate), "./"), "/")
	if norm == "" || norm == "." {
		return candidate, false
	}
	for _, f := range changedFiles {
		cf := strings.TrimPrefix(strings.TrimPrefix(path.Clean(strings.TrimSpace(f)), "./"), "/")
		if strings.EqualFold(cf, norm) {
			return cf, true
		}
	}
	var suffixMatch string
	for _, f := range changedFiles {
		cf := strings.TrimPrefix(strings.TrimPrefix(path.Clean(strings.TrimSpace(f)), "./"), "/")
		if strings.HasSuffix(strings.ToLower(cf), "/"+strings.ToLower(norm)) {
			if suffixMatch != "" {
				return norm, false // ambiguous basename/suffix across multiple changed files
			}
			suffixMatch = cf
		}
	}
	if suffixMatch != "" {
		return suffixMatch, true
	}
	return norm, false
}

func matchesAnyChangedFile(p string, changedFiles []string) bool {
	_, ok := resolveAnchorPath(p, changedFiles)
	return ok
}

func isLikelyCodePath(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	_, ok := anchorCodeExts[ext]
	return ok
}

func isDuplicateThreadAnchor(ev triage.HumanEvent, anchor CodeAnchor) bool {
	if strings.TrimSpace(ev.DiffHunk) == "" || ev.Path == "" || ev.Line <= 0 {
		return false
	}
	return strings.EqualFold(strings.TrimPrefix(ev.Path, "./"), anchor.Path) &&
		anchor.StartLine <= ev.Line && ev.Line <= anchor.EndLine
}

// ExtractAnchorDiffSnippet extracts unified diff lines overlapping the given anchor's
// line range (±anchorContextRadius lines) from rawDiff. Returns empty string if no diff hunk overlaps.
func ExtractAnchorDiffSnippet(rawDiff string, anchor CodeAnchor) string {
	if strings.TrimSpace(rawDiff) == "" || anchor.Path == "" || anchor.StartLine <= 0 {
		return ""
	}
	section := findDiffSectionForPath(rawDiff, anchor.Path)
	if section == "" {
		return ""
	}
	windowStart := max(1, anchor.StartLine-anchorContextRadius)
	windowEnd := max(anchor.StartLine, anchor.EndLine) + anchorContextRadius
	return extractOverlappingHunks(section, windowStart, windowEnd)
}

func findDiffSectionForPath(rawDiff, targetPath string) string {
	normTarget := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(path.Clean(targetPath), "./"), "/"))
	for _, sec := range splitDiffSections(rawDiff) {
		fp := strings.ToLower(strings.TrimPrefix(strings.TrimPrefix(path.Clean(extractDiffFilePath(sec)), "./"), "/"))
		if fp == normTarget || strings.HasSuffix(fp, "/"+normTarget) {
			return sec
		}
	}
	return ""
}

func extractOverlappingHunks(section string, windowStart, windowEnd int) string {
	lines := strings.Split(strings.TrimRight(section, "\r\n"), "\n")
	var (
		out      []string
		hunkHdr  string
		inHunk   bool
		newLine  int
		hunkHits []string
	)
	flush := func() {
		if len(hunkHits) == 0 {
			return
		}
		if hunkHdr != "" {
			out = append(out, hunkHdr)
		}
		out = append(out, hunkHits...)
		hunkHits = nil
	}

	for _, line := range lines {
		if m := hunkHeaderRe.FindStringSubmatch(line); len(m) == 3 {
			flush()
			hunkHdr = line
			newLine, _ = strconv.Atoi(m[2])
			inHunk = true
			continue
		}
		if !inHunk {
			continue
		}
		if strings.HasPrefix(line, `\ No newline`) {
			continue
		}
		inWindow := newLine >= windowStart && newLine <= windowEnd
		if inWindow {
			hunkHits = append(hunkHits, line)
		}
		if !strings.HasPrefix(line, "-") {
			newLine++
		}
	}
	flush()

	if len(out) == 0 {
		return ""
	}
	if len(out) > maxAnchorSnippetLines {
		out = append(out[:maxAnchorSnippetLines], "...")
	}
	return strings.Join(out, "\n")
}
