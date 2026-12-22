package pack

import (
	"fmt"
	"strings"

	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

const maxPRBodyRunes = 2500

type Options struct {
	Role           triage.Role
	IncludeDiff    bool
	DiffText       string
	MaxDiffLines   int
	FileFilters    []string
	DisableAnchors bool
	Diagnoses      []triage.JobDiagnosis
}

// RenderMarkdown produces a token-efficient, coding-agent-ready Markdown prompt bundle.
func RenderMarkdown(item triage.TriagedPR, opts Options) string {
	var b strings.Builder
	hasDiff := opts.IncludeDiff && strings.TrimSpace(opts.DiffText) != ""
	diffStats := buildFileStatsMap(item.PR.FileStats, opts.DiffText, hasDiff)
	anchorDiff := ""
	if !opts.DisableAnchors {
		anchorDiff = opts.DiffText
	}
	writeHeader(&b, item, opts.Role)
	if opts.Role == triage.RoleReviewer {
		writePRDescription(&b, item.PR.Body)
	}
	writeChangedFiles(&b, item.PR.ChangedFiles, diffStats, opts.Role)
	writeFeedback(&b, item.UnaddressedFeedback, item.PR.ChangedFiles, anchorDiff, item.PR.State, opts.Role)
	writeCIDiagnosis(&b, opts.Diagnoses, item.FailingChecks)
	if hasDiff {
		writeDiff(&b, opts.DiffText, opts.MaxDiffLines, opts.FileFilters)
	}
	writeNextSteps(&b, item, opts.Role, hasDiff, len(opts.Diagnoses) > 0)
	return b.String()
}

func buildFileStatsMap(prStats []review.ChangedFile, diffText string, hasDiff bool) map[string]diffFileStats {
	stats := make(map[string]diffFileStats, len(prStats))
	for _, f := range prStats {
		if f.Path != "" {
			stats[f.Path] = diffFileStats{additions: f.Additions, deletions: f.Deletions}
		}
	}
	if hasDiff {
		for path, st := range parseDiffFileStats(diffText) {
			stats[path] = st
		}
	}
	if len(stats) == 0 {
		return nil
	}
	return stats
}

func writeHeader(b *strings.Builder, item triage.TriagedPR, role triage.Role) {
	pr := item.PR
	if role == triage.RoleReviewer {
		fmt.Fprintf(b, "# PR Review Context: %s#%d\n\n", pr.Repo, pr.Number)
		if pr.Author != "" {
			fmt.Fprintf(b, "- **Author**: @%s\n", pr.Author)
		}
	} else {
		fmt.Fprintf(b, "# PR Follow-up Context: %s#%d\n\n", pr.Repo, pr.Number)
	}
	fmt.Fprintf(b, "- **Title**: %s\n", pr.Title)
	fmt.Fprintf(b, "- **URL**: %s\n", pr.URL)
	fmt.Fprintf(b, "- **Branches**: `%s:%s` -> `%s`\n", pr.HeadRepo, pr.HeadRef, pr.BaseRef)
	decision := item.EffectiveReview
	if decision == "" {
		decision = render.Fallback(pr.ReviewDecision, "NONE")
	}
	closedState := closedPRState(pr.State)
	if closedState != "" {
		fmt.Fprintf(b, "- **Status**: `%s` (review=`%s`, ci=`%s`)\n", closedState, decision, pr.CIState)
	} else {
		fmt.Fprintf(b, "- **Status**: `%s` (mergeable=`%s`, review=`%s`, ci=`%s`)\n",
			item.Bucket, pr.Mergeable, decision, pr.CIState)
	}
	if pr.HeadSHA != "" {
		short := pr.HeadSHA
		if len(short) > 8 {
			short = short[:8]
		}
		fmt.Fprintf(b, "- **Head Commit**: `%s` (%s) — %s\n",
			short, pr.HeadCommitDate.UTC().Format("2006-01-02 15:04 UTC"), pr.HeadCommitTitle)
	}
	fmt.Fprintf(b, "- **Triage Summary**: %s\n\n", formatTriageSummary(item, closedState))
}

func closedPRState(state string) string {
	switch strings.ToUpper(strings.TrimSpace(state)) {
	case "MERGED":
		return "MERGED"
	case "CLOSED":
		return "CLOSED"
	default:
		return ""
	}
}

func formatTriageSummary(item triage.TriagedPR, closedState string) string {
	switch closedState {
	case "MERGED":
		if n := len(item.UnaddressedFeedback); n > 0 {
			return fmt.Sprintf("PR is already merged (%d post-commit human comment(s) below for reference)", n)
		}
		return "PR is already merged; no follow-up action required"
	case "CLOSED":
		if n := len(item.UnaddressedFeedback); n > 0 {
			return fmt.Sprintf("PR is closed without merge (%d human comment(s) below for reference)", n)
		}
		return "PR is closed without merge; no follow-up action required"
	default:
		return item.Reason
	}
}

func writePRDescription(b *strings.Builder, body string) {
	cleaned := strings.TrimSpace(body)
	if cleaned == "" {
		return
	}
	runes := []rune(cleaned)
	truncated := false
	if len(runes) > maxPRBodyRunes {
		cleaned = strings.TrimSpace(string(runes[:maxPRBodyRunes]))
		truncated = true
	}
	cleaned = demoteMarkdownHeadings(cleaned, 3)
	b.WriteString("## PR Description\n\n")
	b.WriteString(cleaned)
	if truncated {
		b.WriteString("\n\n*... description truncated*")
	}
	b.WriteString("\n\n")
}

// demoteMarkdownHeadings shifts ATX headings outside fenced code blocks so embedded
// PR descriptions never collide with the outer `##` document outline.
func demoteMarkdownHeadings(md string, minLevel int) string {
	lines := strings.Split(md, "\n")
	lowest := findMinHeadingLevel(lines)
	if lowest == 0 || lowest >= minLevel {
		return md
	}
	shift := minLevel - lowest
	var fence byte
	for i, line := range lines {
		if ch, toggled := toggleFence(line, fence); toggled {
			fence = ch
			continue
		}
		if fence != 0 {
			continue
		}
		if level := atxHeadingLevel(line); level > 0 {
			target := min(level+shift, 6)
			lines[i] = strings.Repeat("#", target) + line[level:]
		}
	}
	return strings.Join(lines, "\n")
}

func findMinHeadingLevel(lines []string) int {
	lowest := 0
	var fence byte
	for _, line := range lines {
		if ch, toggled := toggleFence(line, fence); toggled {
			fence = ch
			continue
		}
		if fence != 0 {
			continue
		}
		if level := atxHeadingLevel(line); level > 0 && (lowest == 0 || level < lowest) {
			lowest = level
		}
	}
	return lowest
}

func toggleFence(line string, current byte) (next byte, toggled bool) {
	trimmed := strings.TrimSpace(line)
	if strings.HasPrefix(trimmed, "```") {
		if current == 0 {
			return '`', true
		}
		if current == '`' {
			return 0, true
		}
	}
	if strings.HasPrefix(trimmed, "~~~") {
		if current == 0 {
			return '~', true
		}
		if current == '~' {
			return 0, true
		}
	}
	return current, false
}

func atxHeadingLevel(line string) int {
	n := 0
	for n < len(line) && n < 6 && line[n] == '#' {
		n++
	}
	if n == 0 || n >= len(line) || line[n] != ' ' {
		return 0
	}
	return n
}

func writeChangedFiles(b *strings.Builder, files []string, stats map[string]diffFileStats, role triage.Role) {
	if len(files) == 0 {
		return
	}
	b.WriteString("## Changed Files\n\n")
	totalAdd, totalDel, counted := 0, 0, 0
	for _, f := range files {
		if st, ok := stats[f]; ok && (st.additions > 0 || st.deletions > 0) {
			fmt.Fprintf(b, "- `%s` (+%d/-%d)\n", f, st.additions, st.deletions)
			totalAdd += st.additions
			totalDel += st.deletions
			counted++
			continue
		}
		fmt.Fprintf(b, "- `%s`\n", f)
	}
	if role == triage.RoleReviewer && counted > 0 {
		fmt.Fprintf(b, "\n*Total diff volume: +%d/-%d across %d file(s)*\n", totalAdd, totalDel, len(files))
	}
	b.WriteString("\n")
}

func writeFeedback(b *strings.Builder, events []triage.HumanEvent, changedFiles []string, anchorDiff, prState string, role triage.Role) {
	if len(events) == 0 {
		return
	}
	switch {
	case role == triage.RoleReviewer:
		b.WriteString("## Review Discussion & Human Comments (Bot Noise Filtered)\n\n")
	case closedPRState(prState) != "":
		b.WriteString("## Recent Human Comments (Bot Noise Filtered)\n\n")
	default:
		b.WriteString("## Unaddressed Human Feedback (Bot Noise Filtered)\n\n")
	}
	for i, ev := range events {
		fmt.Fprintf(b, "### %d. @%s (%s%s%s, %s)\n\n",
			i+1, ev.Author, ev.Kind, formatEventLocation(ev), formatEventID(ev), ev.Time.UTC().Format("2006-01-02 15:04 UTC"))
		if ev.URL != "" {
			fmt.Fprintf(b, "- URL: %s\n\n", ev.URL)
		}
		if hunk := trimDiffHunk(ev.DiffHunk, defaultMaxDiffHunkLines); hunk != "" {
			b.WriteString("```diff\n")
			b.WriteString(hunk)
			b.WriteString("\n```\n\n")
		}
		fmt.Fprintf(b, "%s\n\n", ev.Body)
		writeEventAnchorSnippets(b, ev, changedFiles, anchorDiff)
	}
}

func formatEventID(ev triage.HumanEvent) string {
	if ev.ID <= 0 {
		return ""
	}
	return fmt.Sprintf(", id=`%d`", ev.ID)
}

func writeEventAnchorSnippets(b *strings.Builder, ev triage.HumanEvent, changedFiles []string, anchorDiff string) {
	if strings.TrimSpace(anchorDiff) == "" {
		return
	}
	for _, anchor := range ExtractEventAnchors(ev, changedFiles) {
		snippet := ExtractAnchorDiffSnippet(anchorDiff, anchor)
		if snippet == "" {
			continue
		}
		fmt.Fprintf(b, "> Referenced diff context (`%s`):\n\n```diff\n%s\n```\n\n", anchor.Label(), snippet)
	}
}

func formatEventLocation(ev triage.HumanEvent) string {
	if ev.Path == "" {
		return ""
	}
	if ev.Line > 0 {
		return fmt.Sprintf(" at `%s:%d`", ev.Path, ev.Line)
	}
	return " at `" + ev.Path + "`"
}

func writeCIDiagnosis(b *strings.Builder, diagnoses []triage.JobDiagnosis, failingChecks []string) {
	if len(diagnoses) > 0 {
		b.WriteString("## Failing CI Diagnosis\n\n")
		for _, d := range diagnoses {
			fmt.Fprintf(b, "### %s — `%s` (%s)\n", d.CheckName, d.Classification, d.Reason)
			if d.DetailsURL != "" {
				fmt.Fprintf(b, "- URL: %s\n", d.DetailsURL)
			}
			if len(d.ErrorLines) > 0 {
				b.WriteString("\n```text\n")
				for _, l := range d.ErrorLines {
					b.WriteString(l)
					b.WriteByte('\n')
				}
				b.WriteString("```\n\n")
			} else {
				b.WriteByte('\n')
			}
		}
		return
	}
	if len(failingChecks) == 0 {
		return
	}
	b.WriteString("## Failing CI Checks\n\n")
	for _, name := range failingChecks {
		fmt.Fprintf(b, "- `%s`\n", name)
	}
	b.WriteString("\n")
}

func writeDiff(b *strings.Builder, diffText string, maxDiffLines int, fileFilters []string) {
	res := filterDiff(diffText, maxDiffLines, fileFilters)
	b.WriteString("## Current PR Diff\n\n")
	if len(res.skippedNoisy) > 0 {
		fmt.Fprintf(b, "- *Skipped lockfile/generated diff(s)*: %s\n\n", quoteFileList(res.skippedNoisy))
	}
	if res.content == "" {
		if res.unmatchedFilter {
			b.WriteString("_No diff sections matched `--file` filter._\n\n")
			return
		}
		b.WriteString("_No non-generated diff lines remaining._\n\n")
		return
	}
	b.WriteString("```diff\n")
	b.WriteString(res.content)
	b.WriteString("\n```\n\n")
	if res.truncatedLines > 0 {
		fmt.Fprintf(b, "*... diff truncated (%d more lines omitted; pass `--max-diff-lines=0` for full diff)*\n\n", res.truncatedLines)
		if len(res.omittedFiles) > 0 {
			fmt.Fprintf(b, "*Omitted file(s) after line cap*: %s (pass `--file <path>` to inspect individually)\n\n", quoteFileList(res.omittedFiles))
		}
	}
}

func quoteFileList(files []string) string {
	quoted := make([]string, len(files))
	for i, f := range files {
		quoted[i] = "`" + f + "`"
	}
	return strings.Join(quoted, ", ")
}

func writeNextSteps(b *strings.Builder, item triage.TriagedPR, role triage.Role, hasDiff, hasDiagnoses bool) {
	if closedState := closedPRState(item.PR.State); closedState != "" {
		writeClosedNextSteps(b, closedState, len(item.UnaddressedFeedback))
		return
	}
	if role == triage.RoleReviewer {
		writeReviewerChecklist(b, hasDiff)
		return
	}
	pr := item.PR
	b.WriteString("## Recommended Next Steps\n\n")
	switch item.Bucket {
	case triage.BucketActionRequired:
		b.WriteString("1. Address every unaddressed human feedback item above with minimal, well-scoped edits.\n")
		b.WriteString("2. Add or update regression tests covering the reviewer's edge case(s) and run the relevant test suite.\n")
		b.WriteString("3. Push the commit(s) and post a concise reply referencing the commit SHA and verification command.\n")
	case triage.BucketConflicting:
		fmt.Fprintf(b, "1. Rebase `%s` onto latest upstream `%s` without dropping upstream changes.\n", pr.HeadRef, pr.BaseRef)
		b.WriteString("2. Verify whether upstream already ported the fix; if so, close politely instead of force-pushing.\n")
		b.WriteString("3. Run affected tests + linters, force-push with `--force-with-lease`, and leave a brief note.\n")
	case triage.BucketApprovedCIFail:
		if hasDiagnoses {
			b.WriteString("1. Review the CI diagnosis above carefully — this PR is ALREADY APPROVED.\n")
		} else {
			fmt.Fprintf(b, "1. Run `gh prloop ci %s#%d` before touching this branch — this PR is ALREADY APPROVED.\n", pr.Repo, pr.Number)
		}
		b.WriteString("2. Do NOT force-push blindly if the failure is an external flake (it may dismiss existing approvals).\n")
	case triage.BucketCIFailed:
		if hasDiagnoses {
			b.WriteString("1. Inspect the failing CI diagnosis above.\n")
		} else {
			fmt.Fprintf(b, "1. Run `gh prloop ci %s#%d` to diagnose the failing check(s) above.\n", pr.Repo, pr.Number)
		}
		b.WriteString("2. If it is a PR regression, fix and verify locally; if it is a transient external flake, note or re-trigger CI.\n")
	default:
		b.WriteString("- No immediate blocking action detected; monitor for maintainer review or merge.\n")
	}
}

func writeReviewerChecklist(b *strings.Builder, hasDiff bool) {
	b.WriteString("## Review Checklist (Reviewer Perspective)\n\n")
	if hasDiff {
		b.WriteString("1. Verify correctness, edge cases, error handling, and security/concurrency implications in the diff above.\n")
	} else {
		b.WriteString("1. Review the PR description and changed files above (omit `--diff=false` to inspect the full diff).\n")
	}
	b.WriteString("2. Check whether tests adequately cover both the primary path and failure/boundary cases.\n")
	b.WriteString("3. Confirm scope hygiene (minimal focused diff, no unintended changes, and docs/changelog updated where needed).\n")
	b.WriteString("4. Group findings by severity (`blocking`, `suggestion`, `nit`) with exact `file:line` references; confirm with the user before posting any GitHub review.\n")
}

func writeClosedNextSteps(b *strings.Builder, closedState string, commentCount int) {
	b.WriteString("## Recommended Next Steps\n\n")
	if closedState == "MERGED" {
		b.WriteString("- This PR is already merged; no further commits, pushes, or reviews are needed.\n")
		if commentCount > 0 {
			b.WriteString("- Review any post-merge maintainer note(s) above for future PRs.\n")
		}
		return
	}
	b.WriteString("- This PR is closed; confirm whether a follow-up PR is needed before pushing commits or posting a review.\n")
}
