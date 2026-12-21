package triage

import (
	"path"
	"regexp"
	"strings"
)

const (
	defaultMaxErrorLines = 18
	maxLogLineLen        = 240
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
	ErrorLines     []string         `json:"errorLines"`
}

var (
	ansiRe      = regexp.MustCompile(`\x1b\[[0-9;]*[A-Za-z]`)
	timestampRe = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d+)?Z\s+`)
)

var errorLinePrefixes = []string{
	"--- FAIL:",
	"FAIL\t",
	"FAILED ",
}

var errorLineSubstrings = []string{
	"##[error]",
	"assertionerror",
	"panic:",
	"error trace:",
	"error:",
	"make: ***",
	"status code 429",
	"crashed while running",
	"not accessible",
	"staticcheck",
	"golangci-lint",
	"syntaxerror",
	"undefined:",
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
	{"tls handshake timeout", "transient TLS handshake timeout"},
	{"testembeddedfeedfreshness", "upstream embedded CVE feed freshness staleness"},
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

func isErrorSignal(line string) bool {
	for _, p := range errorLinePrefixes {
		if strings.HasPrefix(line, p) {
			return true
		}
	}
	low := strings.ToLower(line)
	for _, sub := range errorLineSubstrings {
		if strings.Contains(low, sub) {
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

func appendContextLines(lines []string, idx int, add func(string)) {
	for j := 1; j <= 2 && idx+j < len(lines); j++ {
		next := CleanLogLine(lines[idx+j])
		if next != "" && !strings.HasPrefix(next, "[command]") {
			add(next)
		}
	}
}

// DiagnoseJob extracts error snippets and classifies whether the failure is likely
// caused by the PR diff or an external/flaky CI environment issue.
func DiagnoseJob(checkName string, jobID int64, detailsURL, rawLog string, changedFiles []string) JobDiagnosis {
	errLines := ExtractErrorLines(rawLog, defaultMaxErrorLines)
	joined := strings.ToLower(strings.Join(errLines, "\n"))

	diag := JobDiagnosis{
		CheckName:      checkName,
		JobID:          jobID,
		DetailsURL:     detailsURL,
		Classification: CIUnknown,
		Reason:         "inspect extracted failure lines",
		ErrorLines:     errLines,
	}

	if reason, ok := matchModifiedFile(joined, changedFiles); ok {
		diag.Classification = CILikelyPRRegression
		diag.Reason = reason
		return diag
	}
	if reason, ok := matchExternalFlake(joined); ok {
		diag.Classification = CILikelyExternalFlake
		diag.Reason = reason
		return diag
	}
	if reason, ok := matchModifiedDir(joined, changedFiles); ok {
		diag.Classification = CILikelyPRRegression
		diag.Reason = reason
		return diag
	}
	if len(changedFiles) > 0 && looksLikeExternalTestFile(joined) {
		diag.Classification = CILikelyExternalFlake
		diag.Reason = "failing test/doc appears outside files modified by this PR"
	}
	return diag
}

func matchModifiedFile(joined string, changedFiles []string) (string, bool) {
	if strings.Contains(joined, "testembeddedfeedfreshness") {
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
		strings.Contains(joined, "documentation/")
}
