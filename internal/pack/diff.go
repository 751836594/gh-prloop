package pack

import (
	"path"
	"strconv"
	"strings"
)

const defaultMaxDiffHunkLines = 10

var noisyDiffBasenames = map[string]struct{}{
	"go.sum":            {},
	"package-lock.json": {},
	"yarn.lock":         {},
	"pnpm-lock.yaml":    {},
	"bun.lock":          {},
	"bun.lockb":         {},
	"cargo.lock":        {},
	"poetry.lock":       {},
	"pipfile.lock":      {},
	"uv.lock":           {},
	"composer.lock":     {},
	"gemfile.lock":      {},
	"flake.lock":        {},
	"podfile.lock":      {},
	"package.resolved":  {},
}

var noisyDiffSuffixes = []string{
	".min.js",
	".min.css",
	".pb.go",
	".snap",
	".map",
}

// trimDiffHunk keeps the hunk header (if present) plus the trailing context lines
// that an inline review comment directly refers to.
func trimDiffHunk(raw string, maxLines int) string {
	trimmed := strings.TrimRight(raw, "\r\n")
	if strings.TrimSpace(trimmed) == "" {
		return ""
	}
	if maxLines <= 0 {
		maxLines = defaultMaxDiffHunkLines
	}
	lines := strings.Split(trimmed, "\n")
	if len(lines) <= maxLines {
		return trimmed
	}
	if strings.HasPrefix(lines[0], "@@") && maxLines >= 3 {
		tail := lines[len(lines)-(maxLines-1):]
		out := make([]string, 0, maxLines+1)
		out = append(out, lines[0], "...")
		out = append(out, tail...)
		return strings.Join(out, "\n")
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}

type diffFileStats struct {
	additions int
	deletions int
}

type filteredDiff struct {
	content         string
	skippedNoisy    []string
	unmatchedFilter bool
	truncatedLines  int
	omittedFiles    []string
}

type diffSection struct {
	path string
	text string
}

func countSectionStats(section string) diffFileStats {
	var st diffFileStats
	var inHunk bool
	for _, line := range strings.Split(section, "\n") {
		switch {
		case strings.HasPrefix(line, "@@ "):
			inHunk = true
		case !inHunk && (strings.HasPrefix(line, "+++ ") || strings.HasPrefix(line, "--- ")):
			continue // File headers before the first hunk are not changed lines.
		case strings.HasPrefix(line, "+"):
			st.additions++
		case strings.HasPrefix(line, "-"):
			st.deletions++
		}
	}
	return st
}

// filterAndCapDiff strips noisy lockfile/generated file sections from a unified diff
// and optionally caps the remaining output to maxLines (0 = unlimited).
func filterAndCapDiff(rawDiff string, maxLines int) (filtered string, skippedFiles []string, truncatedLines int) {
	res := filterDiff(splitDiffSections(rawDiff), maxLines, nil, nil)
	return res.content, res.skippedNoisy, res.truncatedLines
}

// FilterDiff applies the pack's file filter and line cap for structured output.
func FilterDiff(opts Options) (content string, warnings []string) {
	if strings.TrimSpace(opts.DiffText) == "" {
		return "", nil
	}
	res := filterDiff(splitDiffSections(opts.DiffText), opts.MaxDiffLines, opts.FileFilters, opts.GeneratedFiles)
	if len(res.skippedNoisy) > 0 {
		warnings = append(warnings, "diff_files_skipped")
	}
	if res.unmatchedFilter {
		warnings = append(warnings, "diff_no_match")
	}
	if res.truncatedLines > 0 {
		warnings = append(warnings, "diff_truncated")
	}
	if len(res.omittedFiles) > 0 {
		warnings = append(warnings, "diff_files_omitted")
	}
	return res.content, warnings
}

// filterDiff filters a unified diff by optional file paths/basenames (or skips noisy
// lockfile/generated files when no file filter is set) and caps remaining lines to maxLines.
func filterDiff(sections []diffSection, maxLines int, fileFilters []string, generatedFiles map[string]bool) filteredDiff {
	filters := normalizeFileFilters(fileFilters)

	var (
		kept    []diffSection
		skipped []string
	)
	for _, sec := range sections {
		filePath := sec.path
		if len(filters) > 0 {
			if filePath != "" && matchesFileFilter(filePath, filters) {
				kept = append(kept, sec)
			}
			continue
		}
		if filePath != "" && (generatedFiles[filePath] || isNoisyDiffFile(filePath)) {
			skipped = append(skipped, filePath)
			continue
		}
		kept = append(kept, sec)
	}

	if len(kept) == 0 {
		return filteredDiff{
			skippedNoisy:    skipped,
			unmatchedFilter: len(filters) > 0,
		}
	}

	var b strings.Builder
	for _, k := range kept {
		b.WriteString(k.text)
	}
	combined := strings.TrimRight(b.String(), "\n")
	if combined == "" || maxLines <= 0 {
		return filteredDiff{content: combined, skippedNoisy: skipped}
	}

	lines := strings.Split(combined, "\n")
	if len(lines) <= maxLines {
		return filteredDiff{content: combined, skippedNoisy: skipped}
	}
	return filteredDiff{
		content:        strings.Join(lines[:maxLines], "\n"),
		skippedNoisy:   skipped,
		truncatedLines: len(lines) - maxLines,
		omittedFiles:   findOmittedFiles(kept, maxLines),
	}
}

func findOmittedFiles(kept []diffSection, maxLines int) []string {
	var omitted []string
	offset := 0
	for _, k := range kept {
		if offset >= maxLines && k.path != "" {
			omitted = append(omitted, k.path)
		}
		offset += strings.Count(k.text, "\n")
	}
	return omitted
}

func normalizeFileFilters(raw []string) []string {
	var out []string
	for _, item := range raw {
		clean := strings.TrimSpace(item)
		clean = strings.TrimPrefix(clean, "./")
		clean = strings.TrimPrefix(clean, "/")
		if clean != "" {
			out = append(out, clean)
		}
	}
	return out
}

func matchesFileFilter(filePath string, filters []string) bool {
	norm := strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(filePath), "./"), "/")
	for _, f := range filters {
		if norm == f || strings.HasSuffix(norm, "/"+f) {
			return true
		}
	}
	return false
}

// Each section shares the original diff text. A pack reuses these slices for
// file stats, every comment anchor and the filtered diff.
func splitDiffSections(raw string) []diffSection {
	var sections []diffSection
	for raw != "" {
		end := len(raw)
		if i := strings.Index(raw, "\ndiff --git "); i >= 0 {
			end = i + 1
		}
		text := raw[:end]
		sections = append(sections, diffSection{path: extractDiffFilePath(text), text: text})
		raw = raw[end:]
	}
	return sections
}

func extractDiffFilePath(section string) string {
	firstLine, _, _ := strings.Cut(section, "\n")
	if !strings.HasPrefix(firstLine, "diff --git ") {
		return ""
	}
	rest := strings.TrimPrefix(firstLine, "diff --git ")
	if oldPath, err := strconv.QuotedPrefix(rest); err == nil {
		return decodeDiffHeaderPath(strings.TrimSpace(rest[len(oldPath):]))
	}
	if _, afterB, ok := strings.Cut(rest, ` "b/`); ok {
		return decodeDiffHeaderPath(`"b/` + strings.TrimSpace(afterB))
	}
	if _, afterB, ok := strings.Cut(rest, " b/"); ok {
		return strings.Trim(strings.TrimSpace(afterB), `"`)
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimPrefix(strings.Trim(fields[len(fields)-1], `"`), "b/")
}

func decodeDiffHeaderPath(p string) string {
	if unquoted, err := strconv.Unquote(p); err == nil {
		p = unquoted
	}
	return strings.TrimPrefix(p, "b/")
}

func isNoisyDiffFile(filePath string) bool {
	base := strings.ToLower(path.Base(filePath))
	if _, ok := noisyDiffBasenames[base]; ok {
		return true
	}
	for _, suf := range noisyDiffSuffixes {
		if strings.HasSuffix(base, suf) {
			return true
		}
	}
	return false
}
