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
	GeneratedFiles map[string]bool
	Discussion     []triage.HumanEvent
	DisableAnchors bool
	Diagnoses      []triage.JobDiagnosis
	FileWarnings   []string
	Warnings       []string
}

// Feedback selects the same comments for loading anchors and rendering the pack.
func (o Options) Feedback(item *triage.TriagedPR) []triage.HumanEvent {
	if o.Discussion != nil {
		return o.Discussion
	}
	return item.UnaddressedFeedback
}

// RenderMarkdown produces a token-efficient, coding-agent-ready Markdown prompt bundle.
func RenderMarkdown(item triage.TriagedPR, opts Options) string {
	var b strings.Builder
	includeDiff := opts.IncludeDiff && strings.TrimSpace(opts.DiffText) != ""
	sections := splitDiffSections(opts.DiffText)
	anchorDiff := sections
	if opts.DisableAnchors {
		anchorDiff = nil
	}
	if !includeDiff {
		sections = nil
	}
	kind := "PR"
	if item.PR.Platform == review.GitLab {
		kind = "MR"
	}
	writeHeader(&b, item, opts.Role, kind)
	writeWarnings(&b, opts)
	if opts.Role == triage.RoleReviewer {
		writeDescription(&b, kind, item.PR.Body)
	}
	writeChangedFiles(&b, item.PR.ChangedFiles, buildFileStatsMap(item.PR.FileStats, sections), opts.Role)
	writeFeedback(&b, opts.Feedback(&item), &item.PR, anchorDiff, opts.Role)
	writeCIDiagnosis(&b, opts.Diagnoses, item.FailingChecks)
	var diff *filteredDiff
	if includeDiff {
		filtered := filterDiff(sections, opts.MaxDiffLines, opts.FileFilters, opts.GeneratedFiles)
		writeDiff(&b, kind, filtered)
		diff = &filtered
	}
	writeNextSteps(&b, item, opts, kind, diff)
	return b.String()
}

func writeWarnings(b *strings.Builder, opts Options) {
	const maxFileWarnings = 5
	shown := min(len(opts.FileWarnings), maxFileWarnings)
	for _, warning := range opts.FileWarnings[:shown] {
		fmt.Fprintf(b, "> **Warning:** %s\n\n", warning)
	}
	if remaining := len(opts.FileWarnings) - shown; remaining > 0 {
		fmt.Fprintf(b, "> **Warning:** Additional files with omitted diffs: %d\n\n", remaining)
	}
	for _, warning := range opts.Warnings {
		fmt.Fprintf(b, "> **Warning:** %s\n\n", warning)
	}
}

func buildFileStatsMap(prStats []review.ChangedFile, sections []diffSection) map[string]diffFileStats {
	stats := make(map[string]diffFileStats, len(prStats))
	for _, f := range prStats {
		if f.Path != "" {
			stats[f.Path] = diffFileStats{additions: f.Additions, deletions: f.Deletions}
		}
	}
	for _, sec := range sections {
		if sec.path != "" {
			stats[sec.path] = countSectionStats(sec.text)
		}
	}
	if len(stats) == 0 {
		return nil
	}
	return stats
}

func writeHeader(b *strings.Builder, item triage.TriagedPR, role triage.Role, kind string) {
	pr := item.PR
	if role == triage.RoleReviewer {
		fmt.Fprintf(b, "# %s Review Context: %s\n\n", kind, pr.Ref())
		if pr.Author != "" {
			fmt.Fprintf(b, "- **Author**: @%s\n", pr.Author)
		}
	} else {
		fmt.Fprintf(b, "# %s Follow-up Context: %s\n\n", kind, pr.Ref())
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
	if pr.PipelineURL != "" {
		fmt.Fprintf(b, "- **Pipeline**: %s\n", pr.PipelineURL)
	}
	if pr.HeadSHA != "" {
		fmt.Fprintf(b, "- **Head Commit**: `%.8s`", pr.HeadSHA)
		if pr.Platform != review.GitLab || !pr.HeadCommitDate.IsZero() {
			fmt.Fprintf(b, " (%s) — %s", pr.HeadCommitDate.UTC().Format("2006-01-02 15:04 UTC"), pr.HeadCommitTitle)
		}
		b.WriteByte('\n')
	}
	fmt.Fprintf(b, "- **Triage Summary**: %s\n\n", formatTriageSummary(item, closedState, kind))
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

func formatTriageSummary(item triage.TriagedPR, closedState, kind string) string {
	switch closedState {
	case "MERGED":
		if n := len(item.UnaddressedFeedback); n > 0 {
			return fmt.Sprintf("%s is already merged (%d post-commit human comment(s) below for reference)", kind, n)
		}
		return kind + " is already merged; no follow-up action required"
	case "CLOSED":
		if n := len(item.UnaddressedFeedback); n > 0 {
			return fmt.Sprintf("%s is closed without merge (%d human comment(s) below for reference)", kind, n)
		}
		return kind + " is closed without merge; no follow-up action required"
	default:
		return item.Reason
	}
}

func writeDescription(b *strings.Builder, kind, body string) {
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
	fmt.Fprintf(b, "## %s Description\n\n", kind)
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

func writeFeedback(b *strings.Builder, events []triage.HumanEvent, pr *review.Change, anchorDiff []diffSection, role triage.Role) {
	if len(events) == 0 {
		return
	}
	switch {
	case role == triage.RoleReviewer:
		b.WriteString("## Review Discussion & Human Comments (Bot Noise Filtered)\n\n")
	case closedPRState(pr.State) != "":
		b.WriteString("## Recent Human Comments (Bot Noise Filtered)\n\n")
	default:
		b.WriteString("## Unaddressed Human Feedback (Bot Noise Filtered)\n\n")
	}
	seen := make(map[discussionAnchor]bool)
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
		writeEventAnchorSnippets(b, ev, pr, anchorDiff, seen)
	}
}

func formatEventID(ev triage.HumanEvent) string {
	if ev.ID <= 0 {
		return ""
	}
	return fmt.Sprintf(", id=`%d`", ev.ID)
}

type discussionAnchor struct {
	id, path   string
	start, end int
	oldSide    bool
}

func writeEventAnchorSnippets(b *strings.Builder, ev triage.HumanEvent, pr *review.Change, anchorDiff []diffSection, seen map[discussionAnchor]bool) {
	if len(anchorDiff) == 0 {
		return
	}
	for _, anchor := range ExtractEventAnchors(ev, pr) {
		// Plain file references and blob links both use new-side coordinates.
		key := discussionAnchor{ev.DiscussionID, anchor.Path, anchor.StartLine, anchor.EndLine, anchor.diffSide == oldDiffSide}
		if key.id != "" && seen[key] {
			continue
		}
		snippet := anchorSnippet(anchorDiff, anchor)
		if snippet == "" {
			continue
		}
		fmt.Fprintf(b, "> Referenced diff context (`%s`):\n\n```diff\n%s\n```\n\n", anchor.Label(), snippet)
		if key.id != "" {
			seen[key] = true
		}
	}
}

func formatEventLocation(ev triage.HumanEvent) string {
	if ev.Path == "" {
		return ""
	}
	location := ev.Path
	if ev.Line > 0 {
		location = fmt.Sprintf("%s:%d", ev.Path, ev.Line)
	}
	location = " at `" + location + "`"
	if ev.DiffSide == "old" {
		location += " (old side)"
	}
	if ev.Outdated {
		location += " (outdated)"
	}
	return location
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

func writeDiff(b *strings.Builder, kind string, res filteredDiff) {
	fmt.Fprintf(b, "## Current %s Diff\n\n", kind)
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

func writeNextSteps(b *strings.Builder, item triage.TriagedPR, opts Options, kind string, diff *filteredDiff) {
	if closedState := closedPRState(item.PR.State); closedState != "" {
		writeClosedNextSteps(b, closedState, kind, len(item.UnaddressedFeedback))
		return
	}
	if opts.Role == triage.RoleReviewer {
		writeReviewerChecklist(b, kind, diff, &opts)
		return
	}
	pr := item.PR
	b.WriteString("## Recommended Next Steps\n\n")
	if pr.Platform == review.GitLab && (item.Bucket == triage.BucketCIFailed || item.Bucket == triage.BucketApprovedCIFail) {
		if len(opts.Diagnoses) > 0 {
			b.WriteString("1. Review the CI diagnosis above for the current MR commit.\n")
		} else {
			b.WriteString("1. Inspect the failed jobs in the GitLab pipeline for the current commit.\n")
		}
		if item.Bucket == triage.BucketApprovedCIFail {
			b.WriteString("2. This MR is already approved. Check whether the failure is transient before pushing changes.\n")
		}
		return
	}
	switch item.Bucket {
	case triage.BucketActionRequired:
		if pr.Platform == review.GitLab && len(item.UnaddressedFeedback) == 0 {
			b.WriteString("- Check the change request on the MR for details before editing.\n")
			return
		}
		b.WriteString("1. Address every unaddressed human feedback item above with minimal, well-scoped edits.\n")
		b.WriteString("2. Add or update regression tests covering the reviewer's edge case(s) and run the relevant test suite.\n")
		b.WriteString("3. Push the commit(s) and post a concise reply referencing the commit SHA and verification command.\n")
	case triage.BucketConflicting:
		fmt.Fprintf(b, "1. Rebase `%s` onto latest upstream `%s` without dropping upstream changes.\n", pr.HeadRef, pr.BaseRef)
		b.WriteString("2. Verify whether upstream already ported the fix; if so, close politely instead of force-pushing.\n")
		b.WriteString("3. Run affected tests + linters, force-push with `--force-with-lease`, and leave a brief note.\n")
	case triage.BucketApprovedCIFail:
		if len(opts.Diagnoses) > 0 {
			b.WriteString("1. Review the CI diagnosis above carefully — this PR is ALREADY APPROVED.\n")
		} else {
			fmt.Fprintf(b, "1. Run `gh prloop ci %s#%d` before touching this branch — this PR is ALREADY APPROVED.\n", pr.Repo, pr.Number)
		}
		b.WriteString("2. Do NOT force-push blindly if the failure is an external flake (it may dismiss existing approvals).\n")
	case triage.BucketCIFailed:
		if len(opts.Diagnoses) > 0 {
			b.WriteString("1. Inspect the failing CI diagnosis above.\n")
		} else {
			fmt.Fprintf(b, "1. Run `gh prloop ci %s#%d` to diagnose the failing check(s) above.\n", pr.Repo, pr.Number)
		}
		b.WriteString("2. If it is a PR regression, fix and verify locally; if it is a transient external flake, note or re-trigger CI.\n")
	default:
		b.WriteString("- No immediate blocking action detected; monitor for maintainer review or merge.\n")
	}
}

func writeReviewerChecklist(b *strings.Builder, kind string, diff *filteredDiff, opts *Options) {
	b.WriteString("## Review Checklist (Reviewer Perspective)\n\n")
	switch {
	case len(opts.FileWarnings)+len(opts.Warnings) > 0:
		b.WriteString("1. Review the available changes and inspect missing diffs in GitLab before drawing conclusions.\n")
	case kind == "MR" && opts.IncludeDiff && diff == nil:
		b.WriteString("1. GitLab returned no diff. Check the MR in GitLab before reviewing the code.\n")
	case kind == "MR" && diff != nil && diff.content == "":
		b.WriteString("1. Select a changed file with `--file <path>` or inspect the diff in GitLab.\n")
	case diff != nil:
		b.WriteString("1. Verify correctness, edge cases, error handling, and security/concurrency implications in the diff above.\n")
	default:
		fmt.Fprintf(b, "1. Review the %s description and changed files above (omit `--diff=false` to inspect the full diff).\n", kind)
	}
	b.WriteString("2. Check whether tests adequately cover both the primary path and failure/boundary cases.\n")
	b.WriteString("3. Confirm scope hygiene (minimal focused diff, no unintended changes, and docs/changelog updated where needed).\n")
	platform := "GitHub"
	if kind == "MR" {
		platform = "GitLab"
	}
	fmt.Fprintf(b, "4. Group findings by severity (`blocking`, `suggestion`, `nit`) with exact `file:line` references; confirm with the user before posting any %s review.\n", platform)
}

func writeClosedNextSteps(b *strings.Builder, closedState, kind string, commentCount int) {
	b.WriteString("## Recommended Next Steps\n\n")
	if closedState == "MERGED" {
		fmt.Fprintf(b, "- This %s is already merged; no further commits, pushes, or reviews are needed.\n", kind)
		if commentCount > 0 {
			fmt.Fprintf(b, "- Review any post-merge maintainer note(s) above for future %ss.\n", kind)
		}
		return
	}
	fmt.Fprintf(b, "- This %s is closed; confirm whether a follow-up %s is needed before pushing commits or posting a review.\n", kind, kind)
}
