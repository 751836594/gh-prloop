package triage

import (
	"path"
	"regexp"
	"slices"
	"strings"

	"github.com/751836594/gh-prloop/internal/review"
)

const (
	defaultMaxErrorLines = 18
	maxLogLineLen        = 240
	failPreContextLines  = 3
	failPostContextLines = 2
)

type CIClassification string

const (
	CILikelyPRRegression  CIClassification = "LIKELY_PR_REGRESSION"
	CILikelyExternalFlake CIClassification = "LIKELY_EXTERNAL_OR_FLAKE"
	CIUnknown             CIClassification = "UNKNOWN"
)

type JobDiagnosis struct {
	CheckName      string           `json:"checkName"`
	JobID          int64            `json:"jobId,omitempty"`
	DetailsURL     string           `json:"detailsUrl,omitempty"`
	Classification CIClassification `json:"classification"`
	Reason         string           `json:"reason"`
	Signature      string           `json:"signature,omitempty"`
	ErrorLines     []string         `json:"errorLines"`
}

// Compact keeps the original classification and signature, even when the
// signature came from a line outside the excerpt.
func (d JobDiagnosis) Compact() JobDiagnosis {
	const maxLines = 3
	if d.Signature == "" {
		d.Signature = FailureSignature(d)
	}
	d.Signature = CompactCIText(d.Signature)
	d.Reason = CompactCIText(d.Reason)
	if ciCredentialRe.MatchString(d.DetailsURL) {
		d.DetailsURL = ""
	}
	lines := d.ErrorLines
	if len(lines) > maxLines {
		// Go test failures may have several lines of context before the signal.
		start := min(max(0, slices.IndexFunc(lines, isErrorSignal)-1), len(lines)-maxLines)
		lines = lines[start : start+maxLines]
	}
	d.ErrorLines = make([]string, len(lines))
	for i, line := range lines {
		d.ErrorLines[i] = CompactCIText(line)
	}
	return d
}

// CompactCIText bounds log-derived text in job, group and error summaries.
func CompactCIText(s string) string {
	return clipRunes(redactCredential(s), maxLogLineLen)
}

var (
	ansiRe         = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	timestampRe    = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z\s+`)
	goTestSourceRe = regexp.MustCompile(`_test\.go:\d+:`)
)

const gitLabKeyField = `(?:access[_-]?key(?:[_-]?id)?|(?:api|private|secret)[_-]?key|client[_-]?secret)`

var (
	gitLabCSIRe    = regexp.MustCompile(`\x1b\[[\x30-\x3f]*[\x20-\x2f]*[\x40-\x7e]`)
	gitLabFooterRe = regexp.MustCompile(`(?i)^error:[ \t]*job failed(?:: (?:command terminated with )?exit (?:code|status) [0-9]+)?\.?$`)
	ciCredentialRe = regexp.MustCompile(
		`(?i)\b(?:authorization|[a-z0-9_-]+[_-]token|(?:[a-z0-9_-]+[_-])?(?:password|passwd|pwd))["']?[ \t]*[:=]|` +
			`(?:^|[ \t"'?&,;{])(?:[a-z0-9_-]+[_-])?` + gitLabKeyField + `["']?[ \t]*[:=]|` +
			`(?:^|["'])token["']?[ \t]*:|\b(?:token["']?[ \t]*=|bearer[ \t]+)|--(?:password|token|` + gitLabKeyField + `)[ \t]+|` +
			`\b(?:glpat-[\w-]+|gh[pousr]_[a-z0-9]+|github_pat_[a-z0-9_]+|https?://[^/?#\s<>"]+@)`,
	)
)

var nonErrorLinePrefixes = []string{
	"--- PASS:",
	"--- SKIP:",
	"=== RUN",
	"=== PAUSE",
	"=== CONT",
	"=== NAME",
	"##[group]",
	"##[endgroup]",
	"[command]",
	"ok  \t",
	"?   \t",
	"go: downloading ",
}

var testBoundaryPrefixes = []string{
	"--- PASS:",
	"--- SKIP:",
	"--- FAIL:",
	"=== RUN",
	"=== PAUSE",
	"=== CONT",
	"##[group]",
	"##[endgroup]",
	"ok  \t",
	"?   \t",
	"go: downloading ",
}

var errorLinePrefixes = []string{
	"--- FAIL:",
	"FAIL\t",
	"FAIL ",
	"FAILED ",
}

var errorLineSubstrings = []string{
	"##[error]",
	"assertionerror",
	"panic:",
	"error trace:",
	"error:",
	"error[e",
	"error ts",
	"make: ***",
	"status code 429",
	"crashed while running",
	"not accessible",
	"staticcheck",
	"(golangci-lint)",
	"syntaxerror",
	"undefined:",
	"out of memory",
	"exit code 137",
	"signal: killed",
}

var goTestFailureKeywords = []string{
	"fail",
	"error",
	"fatal",
	"panic",
	"expected",
	"want ",
	"mismatch",
	"timeout",
	"exit status",
}

var externalFlakeSignals = []struct {
	needle string
	reason string
}{
	{"status code 429", "external HTTP 429 rate-limit"},
	{"too many requests", "external HTTP 429 rate-limit"},
	{"worker 'gw", "pytest-xdist worker crash"},
	{"crashed while running", "test runner worker crash"},
	{"context deadline exceeded", "timeout / context deadline exceeded"},
	{"i/o timeout", "network i/o timeout"},
	{"econnreset", "transient network connection reset"},
	{"connection reset by peer", "transient network connection reset"},
	{"econnrefused", "transient connection refused"},
	{"etimedout", "transient network timeout"},
	{"socket hang up", "transient socket hang up"},
	{"temporary failure in name resolution", "transient DNS resolution failure"},
	{"tls handshake timeout", "transient TLS handshake timeout"},
	{"502 bad gateway", "transient upstream HTTP 502"},
	{"503 service unavailable", "transient upstream HTTP 503"},
	{"504 gateway timeout", "transient upstream HTTP 504"},
	{"wait for an upstream update", "upstream stale data dependency"},
	{"the operation was canceled", "CI job cancelled / fail-fast"},
}

var genericDirs = map[string]struct{}{
	"": {}, ".": {}, "/": {},
	"test": {}, "tests": {}, "src": {}, "pkg": {},
	"cmd": {}, "internal": {}, "lib": {}, "docs": {}, "scripts": {},
}

// CleanLogLine strips ANSI escape codes and GitHub Actions RFC3339 timestamps.
func CleanLogLine(line string) string {
	s := ansiRe.ReplaceAllString(line, "")
	s = strings.TrimRight(s, "\r")
	s = timestampRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func hasAnyPrefix(line string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	return false
}

func isNonErrorLine(line string) bool {
	return line == "PASS" || hasAnyPrefix(line, nonErrorLinePrefixes)
}

func isTestBoundary(line string) bool {
	return line == "PASS" || hasAnyPrefix(line, testBoundaryPrefixes)
}

func isErrorSignal(line string) bool {
	if isNonErrorLine(line) {
		return false
	}
	if hasAnyPrefix(line, errorLinePrefixes) {
		return true
	}
	low := strings.ToLower(line)
	for _, sub := range errorLineSubstrings {
		if strings.Contains(low, sub) {
			return true
		}
	}
	return isGoTestFailureLine(line, low)
}

func isGoTestFailureLine(line, low string) bool {
	if !goTestSourceRe.MatchString(line) {
		return false
	}
	for _, kw := range goTestFailureKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

// ExtractErrorLines pulls high-signal failure lines from a raw Actions log.
func ExtractErrorLines(rawLog string, maxLines int) []string {
	if maxLines <= 0 {
		maxLines = defaultMaxErrorLines
	}
	lines := strings.Split(rawLog, "\n")
	var hits []string
	seen := make(map[string]struct{})

	add := func(l string) {
		if l == "" {
			return
		}
		if len(l) > maxLogLineLen {
			l = l[:maxLogLineLen] + "..."
		}
		if _, ok := seen[l]; ok {
			return
		}
		seen[l] = struct{}{}
		hits = append(hits, l)
	}

	for i, raw := range lines {
		l := CleanLogLine(raw)
		if l == "" || !isErrorSignal(l) {
			continue
		}
		if strings.HasPrefix(l, "--- FAIL:") {
			prependFailContext(lines, i, add)
		}
		add(l)
		if strings.HasPrefix(l, "--- FAIL:") || strings.Contains(l, "Error:") {
			appendContextLines(lines, i, add)
		}
	}

	if len(hits) > maxLines {
		hits = hits[len(hits)-maxLines:]
	}
	return hits
}

func prependFailContext(lines []string, idx int, add func(string)) {
	var pre []string
	for j := 1; j <= failPreContextLines && idx-j >= 0; j++ {
		prev := CleanLogLine(lines[idx-j])
		if prev == "" {
			continue
		}
		if isTestBoundary(prev) {
			break
		}
		if isNonErrorLine(prev) {
			continue
		}
		pre = append(pre, prev)
	}
	for i := len(pre) - 1; i >= 0; i-- {
		add(pre[i])
	}
}

func appendContextLines(lines []string, idx int, add func(string)) {
	for j := 1; j <= failPostContextLines && idx+j < len(lines); j++ {
		next := CleanLogLine(lines[idx+j])
		if next == "" {
			continue
		}
		if isTestBoundary(next) {
			break
		}
		if isNonErrorLine(next) {
			continue
		}
		add(next)
	}
}

// DiagnoseJob extracts error snippets and classifies whether the failure is likely
// caused by the PR diff or an external/flaky CI environment issue.
func DiagnoseJob(check review.Check, rawLog string, changedFiles []string, filesIncomplete bool) JobDiagnosis {
	diag := diagnoseJobLog(check, rawLog, changedFiles, filesIncomplete)
	diag.Signature = FailureSignature(diag)
	return diag
}

// DiagnoseGitLabJob removes runner metadata and credential lines before diagnosing a job trace.
func DiagnoseGitLabJob(check review.Check, rawLog string, changedFiles []string) JobDiagnosis {
	diag := diagnoseJobLog(check, cleanGitLabLog(rawLog), changedFiles, false)
	signatureInput := diag
	if diag.Classification != CILikelyExternalFlake {
		for _, line := range diag.ErrorLines {
			if !isErrorSignal(line) {
				continue
			}
			// Use the error text as the fallback after structured signatures.
			signatureInput.Reason = line
			break
		}
	}
	diag.Signature = FailureSignature(signatureInput)
	return diag
}

func diagnoseJobLog(check review.Check, rawLog string, changedFiles []string, filesIncomplete bool) JobDiagnosis {
	errLines := ExtractErrorLines(rawLog, defaultMaxErrorLines)
	joined := strings.ToLower(strings.Join(errLines, "\n"))
	classification, reason := classifyFailure(joined, nil, changedFiles, filesIncomplete)
	if classification == CIUnknown {
		reason = "inspect extracted failure lines"
	}
	return JobDiagnosis{
		CheckName:      check.Name,
		JobID:          check.JobID,
		DetailsURL:     check.DetailsURL,
		Classification: classification,
		Reason:         reason,
		ErrorLines:     errLines,
	}
}

func redactCredential(s string) string {
	if ciCredentialRe.MatchString(s) {
		return "[redacted credential]"
	}
	return s
}

func cleanGitLabLog(rawLog string) string {
	var cleaned strings.Builder
	cleaned.Grow(len(rawLog))
	for rawLog != "" {
		var line string
		line, rawLog, _ = strings.Cut(rawLog, "\n")
		if strings.Contains(line, "\x1b[") {
			line = gitLabCSIRe.ReplaceAllString(line, "")
		}
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "section_start:") || strings.HasPrefix(line, "section_end:") {
			// The carriage return separates the marker from any visible text.
			_, line, _ = strings.Cut(line, "\r")
			line = strings.TrimSpace(line)
			if line == "" {
				continue
			}
		}
		line = strings.ReplaceAll(line, "\r", " ")
		if gitLabFooterRe.MatchString(line) {
			continue
		}
		cleaned.WriteString(redactCredential(line))
		cleaned.WriteByte('\n')
	}
	return cleaned.String()
}

func classifyFailure(joined string, annotations []review.Annotation, changedFiles []string, filesIncomplete bool) (class CIClassification, reason string) {
	if matchedPath, ok := matchAnnotationModifiedFile(annotations, changedFiles); ok {
		return CILikelyPRRegression, "failure annotation in modified file " + matchedPath
	}
	if r, ok := matchModifiedFile(joined, changedFiles); ok {
		return CILikelyPRRegression, r
	}
	if r, ok := matchExternalFlake(joined); ok {
		return CILikelyExternalFlake, r
	}
	if r, ok := matchModifiedDir(joined, changedFiles); ok {
		return CILikelyPRRegression, r
	}
	// Inferring that a file is outside the PR requires a complete file list.
	if filesIncomplete || len(changedFiles) == 0 {
		return CIUnknown, ""
	}
	if slices.ContainsFunc(annotations, func(a review.Annotation) bool { return strings.TrimSpace(a.Path) != "" }) {
		return CILikelyExternalFlake, "check annotation appears outside files modified by this PR"
	}
	if looksLikeExternalTestFile(joined) {
		return CILikelyExternalFlake, "failing test/doc appears outside files modified by this PR"
	}
	return CIUnknown, ""
}

func matchModifiedFile(joined string, changedFiles []string) (string, bool) {
	if strings.Contains(joined, "wait for an upstream update") {
		return "", false
	}
	for _, f := range changedFiles {
		fLow := strings.ToLower(f)
		if fLow != "" && strings.Contains(joined, fLow) {
			return "failure references modified file " + f, true
		}
		base := strings.ToLower(path.Base(f))
		if base != "" && base != "." && strings.Contains(joined, base) {
			return "failure references modified file " + base, true
		}
	}
	return "", false
}

func matchExternalFlake(joined string) (string, bool) {
	for _, sig := range externalFlakeSignals {
		if strings.Contains(joined, sig.needle) {
			return sig.reason, true
		}
	}
	return "", false
}

func matchModifiedDir(joined string, changedFiles []string) (string, bool) {
	for _, f := range changedFiles {
		dir := strings.ToLower(path.Dir(f))
		if _, generic := genericDirs[dir]; generic {
			continue
		}
		if strings.Contains(joined, dir+"/") || strings.Contains(joined, dir+"\t") || strings.Contains(joined, "/"+dir) {
			return "failure in modified package/directory " + dir, true
		}
	}
	return "", false
}

func looksLikeExternalTestFile(joined string) bool {
	return strings.Contains(joined, "_test.go:") ||
		strings.Contains(joined, "tests/test_") ||
		strings.Contains(joined, "documentation/") ||
		strings.Contains(joined, ".test.ts:") ||
		strings.Contains(joined, ".test.js:") ||
		strings.Contains(joined, ".spec.ts:") ||
		strings.Contains(joined, ".spec.js:")
}
