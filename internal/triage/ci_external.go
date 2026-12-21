package triage

import (
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/751836594/gh-prloop/internal/github"
)

const (
	maxExternalSummaryLines = 8
	maxExternalReasonRunes  = 120
)

var (
	htmlTagRe       = regexp.MustCompile(`<[^>]+>`)
	mdLinkRe        = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	mdNoiseLineRe   = regexp.MustCompile(`^[-=*_|: ]+$`)
	mdHeadingPrefix = regexp.MustCompile(`^#{1,6}\s+`)
)

// HasExternalDetails reports whether a CheckContext carries CheckRun output
// metadata (title, summary, annotations) or a StatusContext description.
func HasExternalDetails(check github.CheckContext) bool {
	return strings.TrimSpace(check.Title) != "" ||
		strings.TrimSpace(check.Summary) != "" ||
		strings.TrimSpace(check.Description) != "" ||
		len(check.Annotations) > 0
}

// DiagnoseExternalCheck extracts structured diagnostics from CheckRun output
// (title, summary, annotations) and StatusContext descriptions when a GitHub
// Actions job log is unavailable or empty.
func DiagnoseExternalCheck(check github.CheckContext, changedFiles []string) JobDiagnosis {
	lines := extractExternalLines(check)
	diag := JobDiagnosis{
		CheckName:      check.Name,
		JobID:          check.JobID,
		DetailsURL:     check.DetailsURL,
		Classification: CIUnknown,
		Reason:         "external status check (no GitHub Actions job log available)",
		ErrorLines:     lines,
	}
	if len(lines) == 0 {
		diag.Signature = FailureSignature(diag)
		return diag
	}

	diag.Classification, diag.Reason = classifyExternalCheck(check, lines, changedFiles)
	diag.Signature = FailureSignature(diag)
	return diag
}

func extractExternalLines(check github.CheckContext) []string {
	var hits []string
	seen := make(map[string]struct{})
	add := func(raw string) {
		s := strings.TrimSpace(raw)
		if s == "" || len(hits) >= defaultMaxErrorLines {
			return
		}
		if len(s) > maxLogLineLen {
			s = s[:maxLogLineLen] + "..."
		}
		key := strings.ToLower(s)
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		hits = append(hits, s)
	}

	for _, a := range prioritizeAnnotations(check.Annotations) {
		add(formatAnnotationLine(a))
	}
	if desc := collapseSpaces(check.Description); desc != "" {
		add(desc)
	}
	if title := collapseSpaces(check.Title); title != "" && !strings.EqualFold(title, strings.TrimSpace(check.Name)) {
		add(title)
	}
	for _, l := range cleanSummaryLines(check.Summary, maxExternalSummaryLines) {
		add(l)
	}
	return hits
}

func prioritizeAnnotations(annotations []github.CheckAnnotation) []github.CheckAnnotation {
	if len(annotations) <= 1 {
		return annotations
	}
	var failures, warnings, others []github.CheckAnnotation
	for _, a := range annotations {
		switch strings.ToUpper(strings.TrimSpace(a.Level)) {
		case "FAILURE":
			failures = append(failures, a)
		case "WARNING":
			warnings = append(warnings, a)
		default:
			others = append(others, a)
		}
	}
	out := make([]github.CheckAnnotation, 0, len(annotations))
	out = append(out, failures...)
	out = append(out, warnings...)
	out = append(out, others...)
	return out
}

func formatAnnotationLine(a github.CheckAnnotation) string {
	body := collapseSpaces(a.Message)
	title := collapseSpaces(a.Title)
	if title != "" && !strings.Contains(strings.ToLower(body), strings.ToLower(title)) {
		if body != "" {
			body = title + ": " + body
		} else {
			body = title
		}
	}
	if body == "" {
		return ""
	}
	loc := strings.TrimSpace(a.Path)
	if loc != "" && a.Line > 0 {
		return fmt.Sprintf("%s:%d: %s", loc, a.Line, body)
	}
	if loc != "" {
		return fmt.Sprintf("%s: %s", loc, body)
	}
	return body
}

func cleanSummaryLines(summary string, maxLines int) []string {
	if strings.TrimSpace(summary) == "" || maxLines <= 0 {
		return nil
	}
	var out []string
	for _, raw := range strings.Split(summary, "\n") {
		line := cleanMarkdownLine(raw)
		if line == "" {
			continue
		}
		out = append(out, line)
		if len(out) >= maxLines {
			break
		}
	}
	return out
}

func cleanMarkdownLine(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" || strings.HasPrefix(s, "![") || strings.HasPrefix(s, "[![") {
		return ""
	}
	s = htmlTagRe.ReplaceAllString(s, " ")
	s = mdLinkRe.ReplaceAllString(s, "$1")
	s = strings.TrimLeft(s, ">-*• ")
	s = mdHeadingPrefix.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.ReplaceAll(s, "`", "")
	s = collapseSpaces(s)
	if s == "" || mdNoiseLineRe.MatchString(s) {
		return ""
	}
	return s
}

func collapseSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func classifyExternalCheck(check github.CheckContext, lines, changedFiles []string) (class CIClassification, reason string) {
	if matchedPath, ok := matchAnnotationModifiedFile(check.Annotations, changedFiles); ok {
		return CILikelyPRRegression, "failure annotation in modified file " + matchedPath
	}

	joined := strings.ToLower(strings.Join(lines, "\n"))
	if r, ok := matchModifiedFile(joined, changedFiles); ok {
		return CILikelyPRRegression, r
	}
	if r, ok := matchExternalFlake(joined); ok {
		return CILikelyExternalFlake, r
	}
	if r, ok := matchModifiedDir(joined, changedFiles); ok {
		return CILikelyPRRegression, r
	}
	if len(changedFiles) > 0 && hasOnlyOutsideAnnotationPaths(check.Annotations, changedFiles) {
		return CILikelyExternalFlake, "check annotation appears outside files modified by this PR"
	}
	if len(changedFiles) > 0 && looksLikeExternalTestFile(joined) {
		return CILikelyExternalFlake, "failing test/doc appears outside files modified by this PR"
	}

	return CIUnknown, externalFallbackReason(check, lines)
}

func matchAnnotationModifiedFile(annotations []github.CheckAnnotation, changedFiles []string) (matchedPath string, ok bool) {
	if len(annotations) == 0 || len(changedFiles) == 0 {
		return "", false
	}
	changedSet := make(map[string]struct{}, len(changedFiles))
	baseSet := make(map[string]string, len(changedFiles))
	for _, f := range changedFiles {
		clean := strings.ToLower(strings.TrimPrefix(path.Clean(strings.TrimSpace(f)), "./"))
		if clean == "" || clean == "." {
			continue
		}
		changedSet[clean] = struct{}{}
		base := path.Base(clean)
		if base != "" && base != "." {
			baseSet[base] = f
		}
	}
	for _, a := range prioritizeAnnotations(annotations) {
		p := strings.ToLower(strings.TrimPrefix(path.Clean(strings.TrimSpace(a.Path)), "./"))
		if p == "" || p == "." {
			continue
		}
		if _, match := changedSet[p]; match {
			return a.Path, true
		}
		if orig, match := baseSet[path.Base(p)]; match {
			return orig, true
		}
	}
	return "", false
}

func hasOnlyOutsideAnnotationPaths(annotations []github.CheckAnnotation, changedFiles []string) bool {
	hasPath := false
	for _, a := range annotations {
		if strings.TrimSpace(a.Path) != "" {
			hasPath = true
			break
		}
	}
	if !hasPath {
		return false
	}
	_, matched := matchAnnotationModifiedFile(annotations, changedFiles)
	return !matched
}

func externalFallbackReason(check github.CheckContext, lines []string) string {
	if desc := collapseSpaces(check.Description); desc != "" {
		return clipRunes(desc, maxExternalReasonRunes)
	}
	if title := collapseSpaces(check.Title); title != "" && !strings.EqualFold(title, strings.TrimSpace(check.Name)) {
		return clipRunes(title, maxExternalReasonRunes)
	}
	if len(lines) > 0 {
		return clipRunes(lines[0], maxExternalReasonRunes)
	}
	return "external status check (no GitHub Actions job log available)"
}

func clipRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen-1]) + "…"
}
