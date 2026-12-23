package prloop

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

type ciFailedReport struct {
	Platform string                  `json:"platform,omitempty"`
	TotalPRs int                     `json:"totalPRs"`
	DryRun   bool                    `json:"dryRun,omitempty"`
	Results  []ciPRResult            `json:"results"`
	Groups   []triage.CIFailureGroup `json:"groups"`
	Reruns   *[]ciRerunResult        `json:"reruns,omitempty"`
}

// Batch reruns and acknowledgments stay limited to the two CI buckets.
func ciOnlyBuckets() map[triage.Bucket]struct{} {
	return map[triage.Bucket]struct{}{
		triage.BucketCIFailed:       {},
		triage.BucketApprovedCIFail: {},
	}
}

func (opts ciOptions) failingBuckets() (map[triage.Bucket]struct{}, error) {
	parts := splitCSV(opts.bucketArg)
	if len(parts) == 0 {
		if opts.rerunFlakes {
			return ciOnlyBuckets(), nil
		}
		return nil, nil
	}
	out := make(map[triage.Bucket]struct{}, len(parts))
	for _, p := range parts {
		b := triage.Bucket(strings.ToUpper(strings.TrimSpace(p)))
		if b == "" {
			continue
		}
		if b != triage.BucketCIFailed && b != triage.BucketApprovedCIFail {
			return nil, fmt.Errorf("bucket %q is not a failing CI bucket (valid for --failed: CI_FAILED, APPROVED_CI_FAIL)", p)
		}
		out[b] = struct{}{}
	}
	return out, nil
}

func (a *app) runCIFailed(ctx context.Context, cfg config.Config, opts ciOptions, tr i18n.Bundle) int {
	buckets, err := opts.failingBuckets()
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	q, code := a.buildInboxQuery(ctx, cfg, inboxOptions{
		platform: platformGitHub, role: triage.RoleAuthor, repoFilter: opts.repoFilter, limit: opts.limit,
		cacheTTL: opts.cacheTTL, cacheSet: opts.cacheProvided, noAcks: true,
	})
	if code != 0 {
		return code
	}
	fetched, code := a.fetchInbox(ctx, &q, tr)
	if code != 0 {
		return code
	}

	prs := fetched.prs
	if cfg.ExcludeDrafts {
		prs = filterNonDrafts(prs)
	}
	botFilter := q.filter
	fetched.triaged = triage.TriageAll(prs, fetched.viewer, botFilter)
	refs := failingPRRefs(fetched.triaged, buckets)
	if len(refs) == 0 && !opts.compact {
		return a.renderCIFailedEmpty(opts, tr)
	}

	var (
		results   []ciPRResult
		reruns    []ciRerunResult
		untouched int
	)
	if len(refs) > 0 {
		svc := q.github
		results = diagnosePRs(ctx, svc, refs, botFilter, opts.compact)
		if opts.rerunFlakes {
			reruns, untouched = executeFlakeReruns(ctx, svc, results, opts.dryRun)
		}
	}
	if opts.compact {
		return a.writeGitHubFailures(fetched, results, inboxOptions{
			role: triage.RoleAuthor, bucketFilter: buckets, noAcks: true, customBots: len(botFilter.ExtraBots) > 0,
			repoFilter: opts.repoFilter, limit: opts.limit, noDrafts: cfg.ExcludeDrafts,
		}, opts.warnings)
	}
	return a.renderCIFailedOutput(results, buildCIGroups(results), reruns, untouched, opts, tr)
}

func (a *app) writeGitHubFailures(fetched inboxFetchResult, results []ciPRResult, opts inboxOptions, warnings []string) int {
	if fetched.fromCache && slices.ContainsFunc(results, func(r ciPRResult) bool {
		return r.viewer != "" && !strings.EqualFold(r.viewer, fetched.viewer)
	}) {
		a.errln("error: GitHub account differs from the cached inbox. Retry with --cache=0")
		return 1
	}

	// Recheck the latest CI state and any explicit bucket filter before grouping.
	// Failed lookups have no summary and must still be reported.
	results = slices.DeleteFunc(results, func(r ciPRResult) bool {
		item := r.compactItem
		if item == nil {
			return false
		}
		return item.Bucket == "" || (opts.noDrafts && item.IsDraft) ||
			!matchesFailedCI(opts.bucketFilter, item.Bucket, item.CIState, item.FailingChecks)
	})
	source := newSummarySource(platformGitHub, "", fetched.viewer)
	return a.writeCompactCI(source, summarizeScope(opts, fetched, false), results, warnings...)
}

func (a *app) renderCIFailedEmpty(opts ciOptions, tr i18n.Bundle) int {
	if opts.jsonOut {
		rep := ciFailedReport{Results: []ciPRResult{}, Groups: []triage.CIFailureGroup{}}
		if tr.GitLab {
			rep.Platform = review.GitLab
		}
		if opts.rerunFlakes {
			empty := []ciRerunResult{}
			rep.DryRun = opts.dryRun
			rep.Reruns = &empty
		}
		return a.writeJSON(rep)
	}
	st := render.NewStyleFor(a.stdout, opts.noColor)
	a.outln("  " + st.Green("✓ "+tr.CINoFailingPRs()))
	return 0
}

func (a *app) renderCIFailedOutput(
	results []ciPRResult,
	groups []triage.CIFailureGroup,
	reruns []ciRerunResult,
	untouched int,
	opts ciOptions,
	tr i18n.Bundle,
) int {
	hasErr := hasBatchCIErrors(results) || hasRerunErrors(reruns)
	if opts.jsonOut {
		// Only compact JSON exposes job IDs on group members.
		for _, group := range groups {
			for i := range group.Items {
				group.Items[i].JobID = 0
			}
		}
		rep := ciFailedReport{TotalPRs: len(results), Results: results, Groups: groups}
		if tr.GitLab {
			rep.Platform = review.GitLab
		}
		if opts.rerunFlakes {
			rep.DryRun = opts.dryRun
			rep.Reruns = &reruns
		}
		if code := a.writeJSON(rep); code != 0 {
			return code
		}
		if hasErr {
			return 1
		}
		return 0
	}

	st := render.NewStyleFor(a.stdout, opts.noColor)
	printedFooter := a.renderCIRootCauseSummary(results, groups, opts.summaryOnly, st, tr)
	if opts.summaryOnly {
		a.logBatchCIErrors(results)
	} else {
		if printedFooter || len(groups) == 0 {
			a.outln()
		}
		a.renderCIResultList(results, st, tr)
	}
	if opts.rerunFlakes {
		a.renderFlakeReruns(reruns, untouched, opts.dryRun, st, tr)
	}
	if hasErr {
		return 1
	}
	return 0
}

// Feedback and conflicts take priority over failing CI in the inbox.
func matchesFailedCI(buckets map[triage.Bucket]struct{}, bucket triage.Bucket, state string, checks []string) bool {
	if buckets == nil {
		return triage.IsCIFailed(state, checks)
	}
	_, ok := buckets[bucket]
	return ok
}

func failingPRRefs(triaged []triage.TriagedPR, buckets map[triage.Bucket]struct{}) []github.PRRef {
	var refs []github.PRRef
	for i := range triaged {
		item := &triaged[i]
		if !matchesFailedCI(buckets, item.Bucket, item.PR.CIState, item.FailingChecks) {
			continue
		}
		owner, repo, ok := strings.Cut(item.PR.Repo, "/")
		if !ok || owner == "" || repo == "" {
			continue
		}
		refs = append(refs, github.PRRef{Owner: owner, Repo: repo, Number: item.PR.Number})
	}
	return refs
}

func buildCIGroups(results []ciPRResult) []triage.CIFailureGroup {
	var entries []triage.CIFailureEntry
	for _, r := range results {
		for _, d := range r.Diagnoses {
			entries = append(entries, triage.CIFailureEntry{
				Platform:  r.Platform,
				PR:        r.PR,
				Review:    r.Review,
				Diagnosis: d,
			})
		}
	}
	return triage.GroupCIDiagnoses(entries)
}

func hasBatchCIErrors(results []ciPRResult) bool {
	for _, r := range results {
		if r.Error != "" {
			return true
		}
	}
	return false
}

func (a *app) logBatchCIErrors(results []ciPRResult) {
	for _, r := range results {
		if r.Error != "" {
			a.errf("error fetching %s: %s\n", r.PR, r.Error)
		}
	}
}

func (a *app) renderCIRootCauseSummary(results []ciPRResult, groups []triage.CIFailureGroup, summaryOnly bool, st render.Style, tr i18n.Bundle) bool {
	counts := map[triage.CIClassification]int{}
	byClass := map[triage.CIClassification][]triage.CIFailureGroup{}
	totalChecks := 0
	hasApproved := false
	firstRegressionPR := ""

	for _, g := range groups {
		counts[g.Classification] += g.Count
		byClass[g.Classification] = append(byClass[g.Classification], g)
		totalChecks += g.Count
		for _, it := range g.Items {
			if it.Review == "APPROVED" {
				hasApproved = true
			}
			if g.Classification == triage.CILikelyPRRegression && firstRegressionPR == "" {
				firstRegressionPR = it.PR
			}
		}
	}

	metrics := []render.Metric{
		{Label: tr.CIClassShortLabel(triage.CILikelyPRRegression), Count: counts[triage.CILikelyPRRegression], Color: st.Red},
		{Label: tr.CIClassShortLabel(triage.CIUnknown), Count: counts[triage.CIUnknown], Color: st.Yellow},
		{Label: tr.CIClassShortLabel(triage.CILikelyExternalFlake), Count: counts[triage.CILikelyExternalFlake], Color: st.Cyan},
	}
	meta := tr.CISummaryMeta(len(results), totalChecks)
	strip := render.FormatMetricStrip(st, metrics)
	ruleWidth := render.CardWidthFor(st, "gh-prloop ci", meta, []string{strip})
	a.outstr(render.HeaderCardLines(st, "gh-prloop ci", meta, []string{strip}))
	a.outln()

	if len(groups) == 0 {
		a.outln("  " + st.Green("✓ "+tr.CINoFailingChecks()))
		return false
	}

	order := []triage.CIClassification{
		triage.CILikelyPRRegression,
		triage.CIUnknown,
		triage.CILikelyExternalFlake,
	}
	for _, class := range order {
		sectionGroups := byClass[class]
		if len(sectionGroups) == 0 {
			continue
		}
		a.renderCISection(class, counts[class], sectionGroups, ruleWidth, st, tr)
	}

	legend, nextStep := tr.CIFooterLegend(hasApproved, firstRegressionPR, summaryOnly)
	switch {
	case legend != "" && nextStep != "":
		combined := legend + "  ·  " + nextStep
		if render.DisplayWidth(combined) <= ruleWidth-2 {
			a.outln("  " + st.Dim(combined))
		} else {
			a.outln("  " + st.Dim(legend))
			a.outln("  " + st.Dim(nextStep))
		}
		return true
	case legend != "":
		a.outln("  " + st.Dim(legend))
		return true
	case nextStep != "":
		a.outln("  " + st.Dim(nextStep))
		return true
	default:
		return false
	}
}

func (a *app) renderCISection(
	class triage.CIClassification,
	total int,
	groups []triage.CIFailureGroup,
	ruleWidth int,
	st render.Style,
	tr i18n.Bundle,
) {
	title, sub := tr.CIClassHeading(class)
	badge := colorCIClassBadge(st, class, fmt.Sprintf("● %s (%d)", title, total))
	a.outln(render.SectionDividerWidth(st, badge, sub, ruleWidth))
	a.outln()

	if class == triage.CILikelyExternalFlake {
		multi, singles := splitMultiAndSingleGroups(groups)
		if len(singles) >= 2 {
			for _, g := range multi {
				a.renderCIGroup(g, st, tr)
				a.outln()
			}
			a.renderSingleFlakeBlock(singles, st, tr)
			a.outln()
			return
		}
	}

	for _, g := range groups {
		a.renderCIGroup(g, st, tr)
		a.outln()
	}
}

func splitMultiAndSingleGroups(groups []triage.CIFailureGroup) (multi, singles []triage.CIFailureGroup) {
	for _, g := range groups {
		if g.Count == 1 && len(g.Items) == 1 {
			singles = append(singles, g)
		} else {
			multi = append(multi, g)
		}
	}
	return multi, singles
}

func (a *app) renderCIGroup(g triage.CIFailureGroup, st render.Style, tr i18n.Bundle) {
	metaParts := []string{tr.CIGroupCount(g.Count)}
	if short := tr.FormatCompactCIReason(g.Reason, g.Signature); short != "" {
		metaParts = append(metaParts, short)
	}
	tag := "[" + strings.Join(metaParts, " · ") + "]"
	a.outf("  %s %s  %s\n", colorCIClassGlyph(st, g.Classification), st.Bold(g.Signature), st.Dim(tag))

	clusters := clusterRepoChecks(g.Items, st, tr)
	repoWidth, numsWidth := measureClusterColumns(clusters)
	prevRepo := ""
	for i, c := range clusters {
		branch := "├─"
		if i == len(clusters)-1 {
			branch = "└─"
		}
		repoCell := c.repo
		if strings.EqualFold(c.repo, prevRepo) {
			repoCell = ""
		} else {
			prevRepo = c.repo
		}
		row := render.PadRight(repoCell, repoWidth) + "  " + render.PadRight(c.numList, numsWidth)
		if c.checkLabel != "" {
			row += "  " + st.Dim("· "+c.checkLabel)
		}
		a.outf("    %s %s\n", st.Dim(branch), row)
	}
}

func (a *app) renderSingleFlakeBlock(singles []triage.CIFailureGroup, st render.Style, tr i18n.Bundle) {
	a.outf("  %s %s\n", st.Cyan("▸"), st.Bold(tr.CISingleFlakesTitle(len(singles))))

	type singleRow struct {
		repo   string
		num    string
		sig    string
		detail string
	}
	rows := make([]singleRow, 0, len(singles))
	repoW, numW, sigW := 0, 0, 0
	for _, g := range singles {
		it := g.Items[0]
		repo, num := splitPRKey(it.PR)
		numStr := formatPRNum(num, it.Review == "APPROVED", st)
		detail := tr.FormatCompactCIReason(g.Reason, g.Signature)
		if detail == "" {
			detail = render.CleanCheckLabel(it.CheckName)
		}
		sig := render.TruncateWidth(g.Signature, 32)
		rows = append(rows, singleRow{repo: repo, num: numStr, sig: sig, detail: detail})
		repoW = max(repoW, render.DisplayWidth(repo))
		numW = max(numW, render.DisplayWidth(numStr))
		sigW = max(sigW, render.DisplayWidth(sig))
	}

	for i, r := range rows {
		branch := "├─"
		if i == len(rows)-1 {
			branch = "└─"
		}
		line := render.PadRight(r.repo, repoW) + "  " +
			render.PadRight(r.num, numW) + "  " +
			render.PadRight(r.sig, sigW)
		if r.detail != "" {
			line += "  " + st.Dim("· "+r.detail)
		}
		a.outf("    %s %s\n", st.Dim(branch), line)
	}
}

func colorCIClassBadge(st render.Style, class triage.CIClassification, text string) string {
	switch class {
	case triage.CILikelyPRRegression:
		return st.Red(text)
	case triage.CIUnknown:
		return st.Yellow(text)
	default:
		return st.Cyan(text)
	}
}

func colorCIClassGlyph(st render.Style, class triage.CIClassification) string {
	switch class {
	case triage.CILikelyPRRegression:
		return st.Red("▸")
	case triage.CIUnknown:
		return st.Yellow("▸")
	default:
		return st.Cyan("▸")
	}
}

type formattedRepoCheckCluster struct {
	repo       string
	numList    string
	checkLabel string
}

type repoCheckCluster struct {
	repo      string
	checkName string
	nums      []string
}

func clusterRepoChecks(items []triage.CIFailureItem, st render.Style, tr i18n.Bundle) []formattedRepoCheckCluster {
	var clusters []*repoCheckCluster
	byKey := make(map[string]*repoCheckCluster)
	for _, it := range items {
		repo, num := splitPRKey(it.PR)
		key := strings.ToLower(repo) + "|" + strings.ToLower(it.CheckName)
		c, ok := byKey[key]
		if !ok {
			c = &repoCheckCluster{repo: repo, checkName: it.CheckName}
			byKey[key] = c
			clusters = append(clusters, c)
		}
		label := formatPRNum(num, it.Review == "APPROVED", st)
		// A GitLab MR can have several distinct jobs under the same check name.
		if tr.GitLab && len(c.nums) > 0 && c.nums[len(c.nums)-1] == label {
			continue
		}
		c.nums = append(c.nums, label)
	}

	const maxNumsPerLine = 8
	out := make([]formattedRepoCheckCluster, 0, len(clusters))
	for _, c := range clusters {
		nums := c.nums
		extra := ""
		if len(nums) > maxNumsPerLine {
			extra = tr.MoreItems(len(nums) - maxNumsPerLine)
			nums = nums[:maxNumsPerLine]
		}
		out = append(out, formattedRepoCheckCluster{
			repo:       c.repo,
			numList:    strings.Join(nums, ", ") + extra,
			checkLabel: render.CleanCheckLabel(c.checkName),
		})
	}
	return out
}

func measureClusterColumns(clusters []formattedRepoCheckCluster) (repoWidth, numsWidth int) {
	for _, c := range clusters {
		repoWidth = max(repoWidth, render.DisplayWidth(c.repo))
		numsWidth = max(numsWidth, render.DisplayWidth(c.numList))
	}
	return repoWidth, numsWidth
}

func formatPRNum(num string, approved bool, st render.Style) string {
	if !approved {
		return num
	}
	return num + st.Green("*")
}

func splitPRKey(prKey string) (repo, num string) {
	if i := strings.LastIndexAny(prKey, "#!"); i >= 0 {
		return prKey[:i], prKey[i:]
	}
	return prKey, ""
}
