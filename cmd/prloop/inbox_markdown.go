package prloop

import (
	"fmt"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

type inboxFormat string

const (
	inboxFormatText     inboxFormat = "text"
	inboxFormatMarkdown inboxFormat = "md"
	inboxFormatJSON     inboxFormat = "json"
)

const markdownFeedbackPreviewWidth = 140

func parseInboxFormat(raw string, formatProvided, jsonOut bool) (inboxFormat, error) {
	var f inboxFormat
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "text":
		f = inboxFormatText
	case "md", "markdown":
		f = inboxFormatMarkdown
	case "json":
		f = inboxFormatJSON
	default:
		return "", fmt.Errorf("unsupported --format %q (supported: text, md, json)", raw)
	}
	if jsonOut {
		if formatProvided && f != inboxFormatJSON {
			return "", fmt.Errorf("--json cannot be combined with --format %s", f)
		}
		return inboxFormatJSON, nil
	}
	return f, nil
}

func groupTriagedPRs(triaged []triage.TriagedPR) (counts map[triage.Bucket]int, grouped map[triage.Bucket][]triage.TriagedPR, ackedCount int) {
	counts = make(map[triage.Bucket]int, len(allBucketsOrdered))
	grouped = make(map[triage.Bucket][]triage.TriagedPR, len(allBucketsOrdered))
	for _, item := range triaged {
		counts[item.Bucket]++
		grouped[item.Bucket] = append(grouped[item.Bucket], item)
		if item.AckedLocally {
			ackedCount++
		}
	}
	return counts, grouped, ackedCount
}

func formatMarkdownQueueSummary(counts map[triage.Bucket]int, tr i18n.Bundle) string {
	parts := make([]string, 0, len(allBucketsOrdered))
	for _, b := range allBucketsOrdered {
		parts = append(parts, fmt.Sprintf("%s %d", tr.BucketShortLabel(b), counts[b]))
	}
	return strings.Join(parts, " · ")
}

func (a *app) renderInboxMarkdown(
	role triage.Role,
	viewer string,
	triaged []triage.TriagedPR,
	ackState config.State,
	showAll, verbose bool,
	sortBy inboxSort,
	groupBy inboxGroupBy,
	filteredOut, fromCache bool,
	cacheAge time.Duration,
	bucketFilter map[triage.Bucket]struct{},
	st render.Style,
	tr i18n.Bundle,
) {
	counts, grouped, ackedCount := groupTriagedPRs(triaged)
	showStars := sortBy == inboxSortStars
	lbl := tr.Markdown()
	var sb strings.Builder

	fmt.Fprintf(&sb, "# %s\n\n", tr.InboxMarkdownTitle(role, viewer))
	meta := fmt.Sprintf("%s: %s · %s", lbl.Updated, a.now().UTC().Format("2006-01-02 15:04 UTC"), tr.OpenPRsCount(len(triaged)))
	if fromCache {
		meta += " · " + tr.CacheMeta(cacheAge)
	}
	fmt.Fprintf(&sb, "> %s\n", meta)
	fmt.Fprintf(&sb, "> %s: %s\n\n", lbl.Queue, formatMarkdownQueueSummary(counts, tr))

	var shown int
	if groupBy == inboxGroupByRepo {
		shown = writeInboxMarkdownByRepo(&sb, role, triaged, ackState, showAll, verbose, showStars, bucketFilter, sortBy, lbl, tr)
	} else {
		shown = writeInboxMarkdownByBucket(&sb, role, grouped, ackState, showAll, verbose, showStars, bucketFilter, lbl, tr)
	}

	writeInboxMarkdownFooter(&sb, role, shown, len(triaged), ackedCount, showAll, filteredOut || len(bucketFilter) > 0, tr)
	a.outstr(render.Markdown(sb.String(), st))
}

func writeInboxMarkdownByBucket(
	sb *strings.Builder,
	role triage.Role,
	grouped map[triage.Bucket][]triage.TriagedPR,
	ackState config.State,
	showAll, verbose, showStars bool,
	bucketFilter map[triage.Bucket]struct{},
	lbl i18n.MarkdownLabels,
	tr i18n.Bundle,
) int {
	shown := 0
	for _, b := range inboxBucketsToShow(showAll, bucketFilter) {
		items := grouped[b]
		if len(items) == 0 {
			continue
		}
		secTitle, _ := tr.BucketHeadingForRole(role, b)
		fmt.Fprintf(sb, "## %s (%d)\n\n", secTitle, len(items))
		for _, item := range items {
			shown++
			writeInboxMarkdownItem(sb, role, b, item, ackState, verbose, showStars, lbl, tr)
		}
		sb.WriteByte('\n')
	}
	return shown
}

func writeInboxMarkdownItem(
	sb *strings.Builder,
	role triage.Role,
	b triage.Bucket,
	item triage.TriagedPR,
	ackState config.State,
	verbose, showStars bool,
	lbl i18n.MarkdownLabels,
	tr i18n.Bundle,
) {
	pr := item.PR
	line := "- **" + formatMarkdownPRLink(pr.Repo, pr.Number, pr.URL) + "**"
	if showStars && pr.RepoStars > 0 {
		line += " (" + formatCompactStars(pr.RepoStars) + ")"
	}
	if title := cleanMarkdownInline(pr.Title); title != "" {
		line += " — " + title
	}
	if role == triage.RoleReviewer && pr.Author != "" {
		line += " (@" + pr.Author + ")"
	}
	sb.WriteString(line)
	sb.WriteByte('\n')

	if role != triage.RoleReviewer && !item.AckedLocally && (b == triage.BucketWaitingReview || b == triage.BucketApproved) {
		return
	}

	reason := tr.FormatTriageReasonForRole(role, item)
	if item.AckedLocally {
		if note := ackState.AckNote(config.AckKey(pr.Repo, pr.Number)); note != "" {
			reason += " · \"" + cleanMarkdownInline(note) + "\""
		}
	}
	fmt.Fprintf(sb, "  - %s: %s\n", lbl.Reason, cleanMarkdownInline(reason))

	if b != triage.BucketActionRequired || len(item.UnaddressedFeedback) == 0 {
		return
	}
	if verbose {
		for i, ev := range item.UnaddressedFeedback {
			header := tr.VerboseEventHeader(ev, i, len(item.UnaddressedFeedback))
			lines := formatVerboseLines(ev.Body, verboseFeedbackMaxLines, verboseFeedbackMaxRunes)
			fmt.Fprintf(sb, "  - %s %s\n", header, cleanMarkdownInline(strings.Join(lines, " ")))
		}
		return
	}
	latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
	preview := render.TruncateWidth(cleanMarkdownInline(latest.Body), markdownFeedbackPreviewWidth)
	fmt.Fprintf(sb, "  - %s (@%s): %q\n", lbl.LatestComment, latest.Author, preview)
}

func writeInboxMarkdownFooter(sb *strings.Builder, role triage.Role, shown, total, ackedCount int, showAll, filtered bool, tr i18n.Bundle) {
	if shown == 0 {
		sb.WriteString(tr.InboxEmptyMessageForRole(role, total, filtered))
		sb.WriteByte('\n')
		if tip := tr.InboxEmptyTip(total, ackedCount, showAll, filtered); tip != "" {
			fmt.Fprintf(sb, "\n_%s_\n", tip)
		}
		return
	}
	if !showAll && !filtered && total > shown {
		fmt.Fprintf(sb, "_%s_\n", tr.InboxHiddenFooter(total-shown, ackedCount))
		return
	}
	if (showAll || filtered) && ackedCount > 0 {
		fmt.Fprintf(sb, "_%s_\n", tr.InboxAckedFooter(ackedCount))
	}
}

func (a *app) renderInboxDeltaMarkdown(
	role triage.Role,
	viewer string,
	delta triage.InboxDelta,
	triaged []triage.TriagedPR,
	fromCache bool,
	cacheAge time.Duration,
	st render.Style,
	tr i18n.Bundle,
) {
	counts, _, _ := groupTriagedPRs(triaged)
	lbl := tr.Markdown()
	cacheNote := ""
	if fromCache {
		cacheNote = tr.CacheMeta(cacheAge)
	}
	var sb strings.Builder

	fmt.Fprintf(&sb, "# %s\n\n", tr.ChangesMarkdownTitle(role, viewer))
	if delta.Baseline {
		meta := fmt.Sprintf("%s: %s · %s", lbl.Updated, delta.CurrentAt.UTC().Format("2006-01-02 15:04 UTC"), tr.OpenPRsCount(delta.CurrentOpen))
		if cacheNote != "" {
			meta += " · " + cacheNote
		}
		fmt.Fprintf(&sb, "> %s\n", meta)
		fmt.Fprintf(&sb, "> %s: %s\n\n", lbl.Queue, formatMarkdownQueueSummary(counts, tr))
		msg, tip := tr.ChangesBaselineSaved(delta.CurrentOpen)
		sb.WriteString(msg)
		sb.WriteByte('\n')
		fmt.Fprintf(&sb, "\n_%s_\n", tip)
		a.outstr(render.Markdown(sb.String(), st))
		return
	}

	grouped := map[triage.DeltaKind][]triage.PRDelta{}
	for _, ch := range delta.Changes {
		grouped[ch.Kind] = append(grouped[ch.Kind], ch)
	}
	fmt.Fprintf(&sb, "> %s\n", formatDeltaMarkdownWindow(lbl.Window, delta, cacheNote, tr))
	fmt.Fprintf(&sb, "> %s: %s\n", lbl.Changes, formatDeltaMarkdownSummary(grouped, tr))
	fmt.Fprintf(&sb, "> %s: %s\n\n", lbl.Queue, formatMarkdownQueueSummary(counts, tr))

	if len(delta.Changes) == 0 {
		sb.WriteString(tr.ChangesNone())
		sb.WriteByte('\n')
		a.outstr(render.Markdown(sb.String(), st))
		return
	}

	order := []triage.DeltaKind{
		triage.DeltaMerged,
		triage.DeltaNewFeedback,
		triage.DeltaBucketChanged,
		triage.DeltaCIChanged,
		triage.DeltaNewPR,
		triage.DeltaClosed,
		triage.DeltaRemoved,
	}
	for _, kind := range order {
		items := grouped[kind]
		if len(items) == 0 {
			continue
		}
		secTitle, _ := tr.DeltaHeading(kind)
		fmt.Fprintf(&sb, "## %s (%d)\n\n", secTitle, len(items))
		for _, ch := range items {
			sb.WriteString(formatDeltaMarkdownItem(ch, tr))
			sb.WriteByte('\n')
		}
		sb.WriteByte('\n')
	}
	a.outstr(render.Markdown(sb.String(), st))
}

func formatDeltaMarkdownWindow(label string, delta triage.InboxDelta, cacheNote string, tr i18n.Bundle) string {
	since := tr.FormatDuration(delta.CurrentAt.Sub(delta.PreviousAt))
	openUnit := "open PRs"
	if tr.IsZH() {
		openUnit = "Open PR"
	}
	line := fmt.Sprintf("%s: %s · %d→%d %s",
		label,
		tr.ChangesMarkdownWindow(delta.PreviousAt, delta.CurrentAt, since),
		delta.PreviousOpen,
		delta.CurrentOpen,
		openUnit,
	)
	if cacheNote != "" {
		line += " · " + cacheNote
	}
	return line
}

func formatDeltaMarkdownSummary(grouped map[triage.DeltaKind][]triage.PRDelta, tr i18n.Bundle) string {
	closedTotal := len(grouped[triage.DeltaClosed]) + len(grouped[triage.DeltaRemoved])
	return strings.Join([]string{
		fmt.Sprintf("%s %d", tr.DeltaShortLabel(triage.DeltaMerged), len(grouped[triage.DeltaMerged])),
		fmt.Sprintf("%s %d", tr.DeltaShortLabel(triage.DeltaNewFeedback), len(grouped[triage.DeltaNewFeedback])),
		fmt.Sprintf("%s %d", tr.DeltaShortLabel(triage.DeltaBucketChanged), len(grouped[triage.DeltaBucketChanged])),
		fmt.Sprintf("%s %d", tr.DeltaShortLabel(triage.DeltaCIChanged), len(grouped[triage.DeltaCIChanged])),
		fmt.Sprintf("%s %d", tr.DeltaShortLabel(triage.DeltaNewPR), len(grouped[triage.DeltaNewPR])),
		fmt.Sprintf("%s %d", tr.DeltaShortLabel(triage.DeltaClosed), closedTotal),
	}, " · ")
}

func formatDeltaMarkdownItem(ch triage.PRDelta, tr i18n.Bundle) string {
	line := "- **" + formatMarkdownPRLink(ch.Repo, ch.Number, ch.URL) + "**"
	if title := cleanMarkdownInline(ch.Title); title != "" {
		line += " — " + title
	}
	return line + " · _" + cleanMarkdownInline(tr.FormatDeltaHeadline(ch)) + "_"
}

func formatMarkdownPRLink(repo string, number int, rawURL string) string {
	ref := fmt.Sprintf("%s#%d", repo, number)
	if strings.TrimSpace(rawURL) == "" {
		return "`" + ref + "`"
	}
	return fmt.Sprintf("[%s](%s)", ref, strings.TrimSpace(rawURL))
}

func cleanMarkdownInline(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
