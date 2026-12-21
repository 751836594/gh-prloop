package prloop

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

type inboxGroupBy string

const (
	inboxGroupByBucket inboxGroupBy = "bucket"
	inboxGroupByRepo   inboxGroupBy = "repo"
)

func parseInboxGroupBy(raw string) (inboxGroupBy, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "bucket":
		return inboxGroupByBucket, nil
	case "repo":
		return inboxGroupByRepo, nil
	default:
		return "", fmt.Errorf("unsupported --group-by %q (supported: bucket, repo)", raw)
	}
}

type repoPRGroup struct {
	repo           string
	stars          int
	topBucket      triage.Bucket
	minBucketOrder int
	minUpdated     time.Time
	maxUpdated     time.Time
	counts         map[triage.Bucket]int
	items          []triage.TriagedPR
}

func groupVisiblePRsByRepo(triaged []triage.TriagedPR, visibleBuckets []triage.Bucket, sortBy inboxSort) []repoPRGroup {
	allowed := make(map[triage.Bucket]struct{}, len(visibleBuckets))
	for _, b := range visibleBuckets {
		allowed[b] = struct{}{}
	}
	byKey := make(map[string]*repoPRGroup)
	var orderKeys []string
	for _, item := range triaged {
		if _, ok := allowed[item.Bucket]; !ok {
			continue
		}
		key := strings.ToLower(item.PR.Repo)
		g, ok := byKey[key]
		if !ok {
			g = &repoPRGroup{
				repo:           item.PR.Repo,
				stars:          item.PR.RepoStars,
				topBucket:      item.Bucket,
				minBucketOrder: triage.BucketOrder(item.Bucket),
				minUpdated:     item.PR.UpdatedAt,
				maxUpdated:     item.PR.UpdatedAt,
				counts:         make(map[triage.Bucket]int),
			}
			byKey[key] = g
			orderKeys = append(orderKeys, key)
		}
		updateRepoGroup(g, item)
	}

	groups := make([]repoPRGroup, 0, len(orderKeys))
	for _, k := range orderKeys {
		groups = append(groups, *byKey[k])
	}
	sortRepoGroups(groups, sortBy)
	return groups
}

func updateRepoGroup(g *repoPRGroup, item triage.TriagedPR) {
	g.items = append(g.items, item)
	g.counts[item.Bucket]++
	if item.PR.RepoStars > g.stars {
		g.stars = item.PR.RepoStars
	}
	if ord := triage.BucketOrder(item.Bucket); ord < g.minBucketOrder {
		g.minBucketOrder = ord
		g.topBucket = item.Bucket
	}
	if !item.PR.UpdatedAt.IsZero() {
		if g.minUpdated.IsZero() || item.PR.UpdatedAt.Before(g.minUpdated) {
			g.minUpdated = item.PR.UpdatedAt
		}
		if g.maxUpdated.IsZero() || item.PR.UpdatedAt.After(g.maxUpdated) {
			g.maxUpdated = item.PR.UpdatedAt
		}
	}
}

func sortRepoGroups(groups []repoPRGroup, sortBy inboxSort) {
	sort.SliceStable(groups, func(i, j int) bool {
		a, b := groups[i], groups[j]
		switch sortBy {
		case inboxSortStars:
			if a.stars != b.stars {
				return a.stars > b.stars
			}
		case inboxSortAge:
			if !a.minUpdated.Equal(b.minUpdated) {
				return a.minUpdated.Before(b.minUpdated)
			}
		}
		if a.minBucketOrder != b.minBucketOrder {
			return a.minBucketOrder < b.minBucketOrder
		}
		if len(a.items) != len(b.items) {
			return len(a.items) > len(b.items)
		}
		if !a.maxUpdated.Equal(b.maxUpdated) {
			return a.maxUpdated.After(b.maxUpdated)
		}
		return strings.ToLower(a.repo) < strings.ToLower(b.repo)
	})
}

func formatRepoGroupSubtitle(g repoPRGroup, showStars bool, tr i18n.Bundle) string {
	var parts []string
	if showStars && g.stars > 0 {
		parts = append(parts, formatCompactStars(g.stars))
	}
	for _, b := range allBucketsOrdered {
		if c := g.counts[b]; c > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", tr.BucketShortLabel(b), c))
		}
	}
	return strings.Join(parts, " · ")
}

func (a *app) renderInboxByRepo(
	role triage.Role,
	triaged []triage.TriagedPR,
	ackState config.State,
	showAll, verbose, showStars bool,
	bucketFilter map[triage.Bucket]struct{},
	sortBy inboxSort,
	ruleWidth int,
	st render.Style,
	tr i18n.Bundle,
) int {
	groups := groupVisiblePRsByRepo(triaged, inboxBucketsToShow(showAll, bucketFilter), sortBy)
	shown := 0
	for _, g := range groups {
		badge := colorBucketBadge(st, g.topBucket, fmt.Sprintf("● %s (%d)", g.repo, len(g.items)))
		sub := formatRepoGroupSubtitle(g, showStars, tr)
		a.outln(render.SectionDividerWidth(st, badge, sub, ruleWidth))
		a.outln()
		for i, item := range g.items {
			shown++
			a.renderRepoGroupedItem(role, item, ackState, verbose, ruleWidth, st, tr)
			if i < len(g.items)-1 {
				a.outln()
			}
		}
		a.outln()
	}
	return shown
}

func (a *app) renderRepoGroupedItem(
	role triage.Role,
	item triage.TriagedPR,
	ackState config.State,
	verbose bool,
	ruleWidth int,
	st render.Style,
	tr i18n.Bundle,
) {
	pr := item.PR
	b := item.Bucket
	numRef := fmt.Sprintf("#%d", pr.Number)
	bucketTagPlain := "[" + tr.BucketShortLabel(b) + "]"
	bucketTag := colorBucketBadge(st, b, bucketTagPlain)

	metaPlain := ""
	metaTag := ""
	if role == triage.RoleReviewer && pr.Author != "" {
		metaPlain = "  (@" + pr.Author + ")"
		metaTag = "  " + st.Dim("(@"+pr.Author+")")
	}
	titleBudget := max(24, ruleWidth-6-render.DisplayWidth(numRef)-render.DisplayWidth(bucketTagPlain)-render.DisplayWidth(metaPlain))
	a.outf("  %s  %s  %s%s\n", st.Bold(numRef), bucketTag, render.TruncateWidth(pr.Title, titleBudget), metaTag)

	if role != triage.RoleReviewer && !item.AckedLocally && (b == triage.BucketWaitingReview || b == triage.BucketApproved) {
		if pr.URL != "" {
			a.outf("  %s %s\n", st.Dim("└─"), st.Dim(pr.URL))
		}
		return
	}

	reason := tr.FormatTriageReasonForRole(role, item)
	if item.AckedLocally {
		if note := ackState.AckNote(config.AckKey(pr.Repo, pr.Number)); note != "" {
			reason += " · \"" + render.TruncateWidth(note, 48) + "\""
		}
	}
	hasFeedback := b == triage.BucketActionRequired && len(item.UnaddressedFeedback) > 0
	if pr.URL != "" || hasFeedback {
		a.outf("  %s %s\n", st.Dim("├─"), colorBucketAccent(st, b, reason))
	} else {
		a.outf("  %s %s\n", st.Dim("└─"), colorBucketAccent(st, b, reason))
	}
	if hasFeedback {
		if verbose {
			a.renderVerboseFeedback(item.UnaddressedFeedback, st, tr)
		} else {
			latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
			a.outf("  %s  %s\n", st.Dim("│"), st.Dim("\""+render.TruncateWidth(latest.Body, ruleWidth-7)+"\""))
		}
	}
	if pr.URL != "" {
		a.outf("  %s %s\n", st.Dim("└─"), st.Dim(pr.URL))
	}
}

func writeInboxMarkdownByRepo(
	sb *strings.Builder,
	role triage.Role,
	triaged []triage.TriagedPR,
	ackState config.State,
	showAll, verbose, showStars bool,
	bucketFilter map[triage.Bucket]struct{},
	sortBy inboxSort,
	lbl i18n.MarkdownLabels,
	tr i18n.Bundle,
) int {
	groups := groupVisiblePRsByRepo(triaged, inboxBucketsToShow(showAll, bucketFilter), sortBy)
	shown := 0
	for _, g := range groups {
		sub := formatRepoGroupSubtitle(g, showStars, tr)
		if sub != "" {
			fmt.Fprintf(sb, "## %s (%d) — %s\n\n", g.repo, len(g.items), sub)
		} else {
			fmt.Fprintf(sb, "## %s (%d)\n\n", g.repo, len(g.items))
		}
		for _, item := range g.items {
			shown++
			writeRepoGroupedMarkdownItem(sb, role, item, ackState, verbose, lbl, tr)
		}
		sb.WriteByte('\n')
	}
	return shown
}

func writeRepoGroupedMarkdownItem(
	sb *strings.Builder,
	role triage.Role,
	item triage.TriagedPR,
	ackState config.State,
	verbose bool,
	lbl i18n.MarkdownLabels,
	tr i18n.Bundle,
) {
	pr := item.PR
	b := item.Bucket
	line := "- **" + formatMarkdownPRLink(pr.Repo, pr.Number, pr.URL) + "** · `" + string(b) + "`"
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
