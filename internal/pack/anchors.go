package pack

import (
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const (
	maxAnchorSpan         = 40
	maxAnchorsPerEvent    = 4
	anchorContextRadius   = 3
	maxAnchorSnippetLines = 24
	maxAnchorLineNumber   = 100000
	oldDiffSide           = "old"
	newDiffSide           = "new"

	gitLabBlobLineRange = `L(\d+)(?:-L?(\d+))?`
	// Labels can span lines and contain escaped brackets or a simple nested label.
	markdownLabelChar  = `(?:[^][\\]|\\[\s\S])`
	markdownLinkLabel  = `\[((?:` + markdownLabelChar + `|\[` + markdownLabelChar + `*\])*)\]`
	markdownLinkTitle  = `(?:"[^"\r\n]*"|'[^'\r\n]*'|\([^()\r\n]*\))`
	markdownLinkTarget = `(<[^<>\r\n]*>|(?:[^\s()<>]|\([^\s()<>]*\))+)(?:\s+` + markdownLinkTitle + `)?`
)

var (
	blobAnchorRe       = regexp.MustCompile(`https?://github\.com/[^/\s]+/[^/\s]+/blob/[^/\s]+/([^\s#?]+)#L(\d+)(?:-L?(\d+))?`)
	gitLabBlobAnchorRe = regexp.MustCompile(`(?i:https?)://[^/\s?#]+/[^?#\s]+?/-/blob/[^#\s]*#` + gitLabBlobLineRange)
	gitLabBlobLinesRe  = regexp.MustCompile(`^` + gitLabBlobLineRange + `$`)
	inlineAnchorRe     = regexp.MustCompile(`([\w./-]+\.\w+)(?::L?|#L)(\d+)(?:-L?(\d+))?`)
	hunkHeaderRe       = regexp.MustCompile(`^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@`)

	// Match inline links, references, and finally unreadable inline destinations.
	// A link label must never become an independent file:line anchor.
	markdownLinkRe = regexp.MustCompile(markdownLinkLabel +
		`(?:\(\s*` + markdownLinkTarget + `\s*\)|\[(` + markdownLabelChar + `*)\]|\([^)\r\n]*\))?`)
	markdownLinkDefinitionRe = regexp.MustCompile(`(?m)^ {0,3}` + markdownLinkLabel +
		`:[ \t]*(?:\r?\n[ \t]*)?` + markdownLinkTarget + `[ \t]*\r?$`)
	markdownBlankLineRe = regexp.MustCompile(`\n[ \t]*\r?\n`)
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
	Path           string
	StartLine      int
	EndLine        int
	diffSide       string // GitLab positions and blob links specify the side.
	matchExactPath bool   // true for a diff position or a resolved changed file
}

// Label returns a compact display label such as "pkg/auth.go:42" or "pkg/auth.go:42-50".
func (a CodeAnchor) Label() string {
	if a.EndLine > a.StartLine {
		return fmt.Sprintf("%s:%d-%d", a.Path, a.StartLine, a.EndLine)
	}
	return fmt.Sprintf("%s:%d", a.Path, a.StartLine)
}

func (a CodeAnchor) sameLocation(b CodeAnchor) bool {
	if a.StartLine != b.StartLine || a.EndLine != b.EndLine {
		return false
	}
	if !a.matchExactPath && !b.matchExactPath {
		return strings.EqualFold(a.Path, b.Path)
	}
	return a.Path == b.Path
}

// HasCommentAnchors reports whether feedback has a current diff position or references a
// changed file (or any code file when the list of changes is unavailable).
func HasCommentAnchors(events []triage.HumanEvent, pr *review.Change) bool {
	for _, ev := range events {
		for _, a := range ExtractEventAnchors(ev, pr) {
			if a.matchExactPath || len(pr.ChangedFiles) == 0 {
				return true
			}
		}
	}
	return false
}

// ExtractEventAnchors reads the diff position and file:line or blob links from a comment.
func ExtractEventAnchors(ev triage.HumanEvent, pr *review.Change) []CodeAnchor {
	if ev.Outdated {
		return nil
	}
	out := extractPositionAnchor(ev)
	bodyFiles := pr.ChangedFiles
	if ev.DiffSide == oldDiffSide && ev.Path != "" {
		// Renamed-from paths may be missing from the list of changed files.
		bodyFiles = slices.Concat(bodyFiles, []string{ev.Path})
	}

	add := func(rawPath, startStr, endStr, diffSide string, files []string) {
		if len(out) >= maxAnchorsPerEvent {
			return
		}
		anchor, ok := buildCodeAnchor(rawPath, startStr, endStr, diffSide, files)
		if !ok || isDuplicateThreadAnchor(ev, anchor) || slices.ContainsFunc(out, anchor.sameLocation) {
			return
		}
		if anchor.diffSide == "" && anchor.Path == ev.Path {
			anchor.diffSide = ev.DiffSide
		}
		out = append(out, anchor)
	}

	stripped := ev.Body
	if pr.Platform == review.GitLab {
		stripped = extractGitLabLinkAnchors(stripped, pr, func(file, start, end string) {
			add(file, start, end, newDiffSide, pr.ChangedFiles)
		})
	} else {
		for _, m := range blobAnchorRe.FindAllStringSubmatch(stripped, -1) {
			add(m[1], m[2], m[3], "", bodyFiles)
		}
	}
	stripped = blobAnchorRe.ReplaceAllString(stripped, " ")
	for _, loc := range inlineAnchorRe.FindAllStringSubmatchIndex(stripped, -1) {
		if loc[0] >= 3 && stripped[loc[0]-3:loc[0]] == "://" {
			continue
		}
		rawPath := stripped[loc[2]:loc[3]]
		startStr := stripped[loc[4]:loc[5]]
		endStr := ""
		if loc[6] >= 0 {
			endStr = stripped[loc[6]:loc[7]]
		}
		add(rawPath, startStr, endStr, "", bodyFiles)
	}
	return out
}

// extractGitLabLinkAnchors visits links in comment order and leaves only prose
// for the file:line scanner. A rejected link must not turn its label into code.
func extractGitLabLinkAnchors(body string, pr *review.Change, add func(file, start, end string)) string {
	hasLabels := strings.Contains(body, "[")
	if !hasLabels && !strings.Contains(body, "/-/blob/") {
		return body
	}
	page, pageErr := url.Parse(pr.URL)
	visit := func(target string) string {
		if pageErr != nil || target == "" {
			return " "
		}
		link, err := page.Parse(strings.Trim(target, "<>"))
		if err != nil {
			return " "
		}
		lines := gitLabBlobLinesRe.FindStringSubmatch(link.EscapedFragment())
		if lines == nil {
			return " "
		}
		if file := gitLabBlobPath(link, page, pr); file != "" {
			add(file, lines[1], lines[2])
		}
		return " "
	}
	if !hasLabels {
		return gitLabBlobAnchorRe.ReplaceAllStringFunc(body, visit)
	}

	body, references := stripMarkdownLinkDefinitions(body)
	var prose strings.Builder
	end := 0
	for _, match := range markdownLinkRe.FindAllStringSubmatchIndex(body, -1) {
		target, isLink := markdownLinkDestination(body, match, references)
		if !isLink {
			continue
		}
		prose.WriteString(gitLabBlobAnchorRe.ReplaceAllStringFunc(body[end:match[0]], visit))
		prose.WriteString(visit(target))
		end = match[1]
	}
	prose.WriteString(gitLabBlobAnchorRe.ReplaceAllStringFunc(body[end:], visit))
	return prose.String()
}

func stripMarkdownLinkDefinitions(body string) (text string, references map[string]string) {
	matches := markdownLinkDefinitionRe.FindAllStringSubmatchIndex(body, -1)
	if len(matches) == 0 {
		return body, nil
	}
	references = make(map[string]string, len(matches))
	var prose strings.Builder
	end := 0
	for _, match := range matches {
		if markdownBlankLineRe.MatchString(body[match[0]:match[1]]) {
			continue
		}
		key := markdownReferenceKey(body[match[2]:match[3]])
		if _, found := references[key]; !found {
			references[key] = body[match[4]:match[5]]
		}
		prose.WriteString(body[end:match[0]])
		end = match[1]
	}
	prose.WriteString(body[end:])
	return prose.String(), references
}

// The captures are the label, inline destination, and explicit reference label.
func markdownLinkDestination(body string, match []int, references map[string]string) (string, bool) {
	if markdownBlankLineRe.MatchString(body[match[0]:match[1]]) {
		return "", false
	}
	if match[4] >= 0 {
		return body[match[4]:match[5]], true
	}
	if body[match[1]-1] == ')' {
		return "", true // Unreadable inline destination.
	}
	label := body[match[2]:match[3]]
	explicit := match[6] >= 0
	if explicit && match[6] != match[7] {
		label = body[match[6]:match[7]]
	}
	target, found := references[markdownReferenceKey(label)]
	return target, found || explicit
}

func markdownReferenceKey(label string) string {
	return strings.ToLower(strings.Join(strings.Fields(label), " "))
}

// gitLabBlobPath resolves a blob link only if it refers to the MR's new side.
func gitLabBlobPath(link, mrURL *url.URL, pr *review.Change) string {
	if link.User != nil || !review.SameWebOrigin(link, mrURL) {
		return ""
	}

	_, refPath, found := strings.Cut(link.EscapedPath(), "/-/blob/")
	if !found {
		return ""
	}
	project, _, _ := strings.Cut(strings.TrimPrefix(link.Path, "/"), "/-/blob/")
	refType := link.Query().Get("ref_type")
	fromSource := strings.EqualFold(project, pr.HeadRepo)
	if !fromSource && !strings.EqualFold(project, pr.Repo) {
		return ""
	}
	// A target branch may have moved since the merge base. Only trust the
	// source branch in its own project or an exact head SHA in either project.
	if refType == "" {
		if file := gitLabFileAtRef(refPath, pr.HeadSHA); file != "" {
			return file
		}
	}
	if fromSource && (refType == "" || refType == "heads") {
		return gitLabFileAtRef(refPath, pr.HeadRef)
	}
	return ""
}

// Split on literal separators before unescaping to preserve encoded slashes in refs.
func gitLabFileAtRef(refPath, ref string) string {
	for ref != "" {
		part, rest, ok := strings.Cut(refPath, "/")
		if !ok {
			return ""
		}
		part, err := url.PathUnescape(part)
		if err != nil {
			return ""
		}
		if part == ref {
			file, err := url.PathUnescape(rest)
			if err != nil {
				return ""
			}
			return file
		}
		ref, ok = strings.CutPrefix(ref, part+"/")
		if !ok {
			return ""
		}
		refPath = rest
	}
	return ""
}

func extractPositionAnchor(ev triage.HumanEvent) []CodeAnchor {
	if ev.DiffSide == "" || ev.Path == "" || ev.Line <= 0 || strings.TrimSpace(ev.DiffHunk) != "" {
		return nil
	}
	return []CodeAnchor{{Path: ev.Path, StartLine: ev.Line, EndLine: ev.Line, diffSide: ev.DiffSide, matchExactPath: true}}
}

func buildCodeAnchor(rawPath, startStr, endStr, diffSide string, changedFiles []string) (CodeAnchor, bool) {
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

	var matchedChanged bool
	if diffSide == "" {
		cleaned := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(rawPath), "./"), "/")
		if cleaned == "" || strings.HasPrefix(cleaned, ".") {
			return CodeAnchor{}, false
		}
		rawPath, matchedChanged = resolveAnchorPath(cleaned, changedFiles)
	} else {
		matchedChanged = slices.Contains(changedFiles, rawPath)
		if !matchedChanged && len(changedFiles) > 0 {
			return CodeAnchor{}, false
		}
	}
	if !matchedChanged && !isLikelyCodePath(rawPath) {
		return CodeAnchor{}, false
	}
	return CodeAnchor{
		Path: rawPath, StartLine: startLine, EndLine: endLine, diffSide: diffSide,
		matchExactPath: matchedChanged || diffSide != "",
	}, true
}

func resolveAnchorPath(candidate string, changedFiles []string) (string, bool) {
	norm := normalizeAnchorPath(candidate)
	if norm == "" || norm == "." {
		return candidate, false
	}
	var match string
	best := 0
	for _, f := range changedFiles {
		cf := normalizeAnchorPath(strings.TrimSpace(f))
		rank := anchorPathRank(cf, norm)
		switch {
		case rank == exactAnchorPathMatch:
			return cf, true
		case rank > best:
			match, best = cf, rank
		case rank > 0 && rank == best && match != cf:
			match = "" // ambiguous matches at this rank
		}
	}
	if best > 0 {
		return match, match != ""
	}
	return norm, false
}

func normalizeAnchorPath(p string) string {
	return strings.TrimPrefix(strings.TrimPrefix(path.Clean(p), "./"), "/")
}

const (
	suffixAnchorPathMatch = iota + 1
	foldedAnchorPathMatch
	exactAnchorPathMatch
)

func anchorPathRank(candidate, target string) int {
	switch {
	case candidate == target:
		return exactAnchorPathMatch
	case strings.EqualFold(candidate, target):
		return foldedAnchorPathMatch
	case strings.HasSuffix(strings.ToLower(candidate), "/"+strings.ToLower(target)):
		return suffixAnchorPathMatch
	}
	return 0
}

func isLikelyCodePath(p string) bool {
	ext := strings.ToLower(path.Ext(p))
	_, ok := anchorCodeExts[ext]
	return ok
}

func isDuplicateThreadAnchor(ev triage.HumanEvent, anchor CodeAnchor) bool {
	if ev.Line < anchor.StartLine || ev.Line > anchor.EndLine {
		return false
	}
	if ev.DiffSide != "" {
		return ev.Path == anchor.Path
	}
	return strings.TrimSpace(ev.DiffHunk) != "" && strings.EqualFold(strings.TrimPrefix(ev.Path, "./"), anchor.Path)
}

// ExtractAnchorDiffSnippet extracts unified diff lines overlapping the given anchor's
// line range from rawDiff, with surrounding context. GitLab anchors require a line
// from the referenced range on the selected side.
func ExtractAnchorDiffSnippet(rawDiff string, anchor CodeAnchor) string {
	return anchorSnippet(splitDiffSections(rawDiff), anchor)
}

func anchorSnippet(sections []diffSection, anchor CodeAnchor) string {
	if anchor.Path == "" || anchor.StartLine <= 0 {
		return ""
	}
	target := normalizeAnchorPath(anchor.Path)
	var match string
	best := 0
	for _, sec := range sections {
		rank := 0
		if anchor.diffSide == "" {
			rank = anchorPathRank(normalizeAnchorPath(sec.path), target)
		} else if diffHeaderPath(sec.text, anchor.diffSide) == anchor.Path {
			rank = exactAnchorPathMatch
		}
		if anchor.matchExactPath && rank != exactAnchorPathMatch {
			continue
		}
		switch {
		case rank > best:
			match, best = sec.text, rank
		case rank > 0 && rank == best:
			match = ""
		}
	}
	if match == "" {
		return ""
	}
	return extractOverlappingHunks(match, anchor)
}

// Read the side's file header before the first hunk. Unlike the diff --git line,
// it contains just one path and can be matched even when a path has spaces.
func diffHeaderPath(section, diffSide string) string {
	marker, prefix := "\n+++ ", "b/"
	if diffSide == oldDiffSide {
		marker, prefix = "\n--- ", "a/"
	}
	header, _, _ := strings.Cut(section, "\n@@")
	_, rest, ok := strings.Cut(header, marker)
	if !ok {
		return ""
	}
	line, _, _ := strings.Cut(rest, "\n")
	filePath, _, _ := strings.Cut(strings.TrimSuffix(line, "\r"), "\t")
	if strings.HasPrefix(filePath, `"`) {
		unquoted, err := strconv.Unquote(filePath)
		if err != nil {
			return ""
		}
		filePath = unquoted
	}
	file, ok := strings.CutPrefix(filePath, prefix)
	if !ok {
		return "" // missing path on this side, e.g. /dev/null
	}
	return file
}

func extractOverlappingHunks(section string, anchor CodeAnchor) string {
	lines := strings.Split(strings.TrimRight(section, "\r\n"), "\n")
	endLine := max(anchor.StartLine, anchor.EndLine)
	windowStart := max(1, anchor.StartLine-anchorContextRadius)
	windowEnd := endLine + anchorContextRadius
	lineGroup, oppositePrefix := 2, "-"
	if anchor.diffSide == oldDiffSide {
		lineGroup, oppositePrefix = 1, "+"
	}
	var (
		out        []string
		hunkHdr    string
		lineNumber int
		hunkHits   []string
		firstHit   = -1
	)
	flush := func() {
		out = appendAnchorHunk(out, hunkHdr, hunkHits, firstHit, anchor.diffSide != "")
		hunkHits = nil
		firstHit = -1
	}

	for _, line := range lines {
		if m := hunkHeaderRe.FindStringSubmatch(line); len(m) == 3 {
			flush()
			hunkHdr = line
			lineNumber, _ = strconv.Atoi(m[lineGroup])
			continue
		}
		if hunkHdr == "" || strings.HasPrefix(line, `\ No newline`) {
			continue
		}
		onSide := !strings.HasPrefix(line, oppositePrefix)
		if lineNumber >= windowStart && lineNumber <= windowEnd {
			if onSide && firstHit < 0 && lineNumber >= anchor.StartLine && lineNumber <= endLine {
				firstHit = len(hunkHits)
			}
			hunkHits = append(hunkHits, line)
		}
		if onSide {
			lineNumber++
		}
	}
	flush()

	if len(out) > maxAnchorSnippetLines {
		out = append(out[:maxAnchorSnippetLines], "...")
	}
	return strings.Join(out, "\n")
}

func appendAnchorHunk(out []string, header string, hits []string, firstHit int, requireSideLine bool) []string {
	if len(hits) == 0 || (requireSideLine && firstHit < 0) {
		return out
	}
	out = append(out, header)
	// A long run on the opposite side can push the referenced line past the cap.
	if requireSideLine && len(out) == 1 && firstHit >= maxAnchorSnippetLines-1 {
		out = append(out, "...")
		hits = hits[firstHit-maxAnchorSnippetLines/2:]
	}
	return append(out, hits...)
}
