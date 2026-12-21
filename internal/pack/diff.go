package pack

import (
	"path"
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

// filterAndCapDiff strips noisy lockfile/generated file sections from a unified diff
// and optionally caps the remaining output to maxLines (0 = unlimited).
func filterAndCapDiff(rawDiff string, maxLines int) (filtered string, skippedFiles []string, truncatedLines int) {
	sections := splitDiffSections(rawDiff)
	var kept []string
	for _, sec := range sections {
		filePath := extractDiffFilePath(sec)
		if filePath != "" && isNoisyDiffFile(filePath) {
			skippedFiles = append(skippedFiles, filePath)
			continue
		}
		kept = append(kept, sec)
	}

	combined := strings.TrimRight(strings.Join(kept, ""), "\n")
	if combined == "" || maxLines <= 0 {
		return combined, skippedFiles, 0
	}

	lines := strings.Split(combined, "\n")
	if len(lines) <= maxLines {
		return combined, skippedFiles, 0
	}
	return strings.Join(lines[:maxLines], "\n"), skippedFiles, len(lines) - maxLines
}

func splitDiffSections(rawDiff string) []string {
	lines := strings.SplitAfter(rawDiff, "\n")
	var (
		sections []string
		cur      strings.Builder
	)
	for _, line := range lines {
		if strings.HasPrefix(line, "diff --git ") && cur.Len() > 0 {
			sections = append(sections, cur.String())
			cur.Reset()
		}
		cur.WriteString(line)
	}
	if cur.Len() > 0 {
		sections = append(sections, cur.String())
	}
	return sections
}

func extractDiffFilePath(section string) string {
	firstLine, _, _ := strings.Cut(section, "\n")
	if !strings.HasPrefix(firstLine, "diff --git ") {
		return ""
	}
	rest := strings.TrimPrefix(firstLine, "diff --git ")
	if _, afterB, ok := strings.Cut(rest, " b/"); ok {
		return strings.Trim(strings.TrimSpace(afterB), `"`)
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return ""
	}
	return strings.TrimPrefix(strings.Trim(fields[len(fields)-1], `"`), "b/")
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
