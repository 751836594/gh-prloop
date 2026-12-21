package prloop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

type ciFailedReport struct {
	TotalPRs int                     `json:"totalPRs"`
	Results  []ciPRResult            `json:"results"`
	Groups   []triage.CIFailureGroup `json:"groups"`
}

func parseFailingBucketFilter(raw string) (map[triage.Bucket]struct{}, error) {
	parts := splitCSV(raw)
	if len(parts) == 0 {
		return map[triage.Bucket]struct{}{
			triage.BucketCIFailed:       {},
			triage.BucketApprovedCIFail: {},
		}, nil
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

func (a *app) runCIFailed(
	ctx context.Context,
	repoFilter, bucketArg string,
	limit int,
	cacheTTL time.Duration,
	cacheProvided, jsonOut, noColor, summaryOnly bool,
) int {
	buckets, err := parseFailingBucketFilter(bucketArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	cfg := a.loadConfig()
	effectiveCacheTTL := cfg.CacheTTLDuration
	if cacheProvided {
		effectiveCacheTTL = cacheTTL
	}

	fetched, code := a.fetchInboxPRs(ctx, repoFilter, limit, effectiveCacheTTL)
	if code != 0 {
		return code
	}

	prs := fetched.prs
	if cfg.ExcludeDrafts {
		prs = filterNonDrafts(prs)
	}
	botFilter := triage.NewBotFilter(false, cfg.IgnoreBots)
	triaged := triage.TriageAll(prs, fetched.viewer, botFilter)
	refs := failingPRRefs(triaged, buckets)
	if len(refs) == 0 {
		if jsonOut {
			return a.writeJSON(ciFailedReport{Results: []ciPRResult{}, Groups: []triage.CIFailureGroup{}})
		}
		st := render.NewStyleFor(a.stdout, noColor)
		a.outln(st.Green("No open PRs with failing CI checks found."))
		return 0
	}

	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	results := diagnosePRs(ctx, svc, refs, botFilter)
	groups := buildCIGroups(results)
	hasErr := hasBatchCIErrors(results)

	if jsonOut {
		if code := a.writeJSON(ciFailedReport{TotalPRs: len(results), Results: results, Groups: groups}); code != 0 {
			return code
		}
		if hasErr {
			return 1
		}
		return 0
	}

	st := render.NewStyleFor(a.stdout, noColor)
	a.renderCIRootCauseSummary(results, groups, st)
	if !summaryOnly {
		a.outln(st.Dim("---"))
		a.renderCIResultList(results, st)
	} else {
		a.logBatchCIErrors(results)
	}
	if hasErr {
		return 1
	}
	return 0
}

func failingPRRefs(triaged []triage.TriagedPR, buckets map[triage.Bucket]struct{}) []github.PRRef {
	var refs []github.PRRef
	for _, item := range triaged {
		if _, ok := buckets[item.Bucket]; !ok {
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
		if r.err != nil {
			continue
		}
		for _, d := range r.Diagnoses {
			entries = append(entries, triage.CIFailureEntry{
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
		if r.err != nil {
			return true
		}
	}
	return false
}

func (a *app) logBatchCIErrors(results []ciPRResult) {
	for _, r := range results {
		if r.err != nil {
			a.errf("error fetching %s: %v\n", r.Ref, r.err)
		}
	}
}

func (a *app) renderCIRootCauseSummary(results []ciPRResult, groups []triage.CIFailureGroup, st render.Style) {
	counts := map[triage.CIClassification]int{}
	byClass := map[triage.CIClassification][]triage.CIFailureGroup{}
	totalChecks := 0
	for _, g := range groups {
		counts[g.Classification] += g.Count
		byClass[g.Classification] = append(byClass[g.Classification], g)
		totalChecks += g.Count
	}

	a.outf("%s  (%d PRs, %d failing checks)\n", st.Bold("gh-prloop ci"), len(results), totalChecks)
	a.outf("  %s %d  |  %s %d  |  %s %d\n\n",
		st.Red("REGRESSION:"), counts[triage.CILikelyPRRegression],
		st.Yellow("UNKNOWN:"), counts[triage.CIUnknown],
		st.Cyan("FLAKE:"), counts[triage.CILikelyExternalFlake],
	)
	if len(groups) == 0 {
		a.outln(st.Green("No failing CI checks found."))
		return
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
		a.outf("%s (%d)\n", formatCISectionHeader(st, class), counts[class])
		for _, g := range sectionGroups {
			a.renderCIGroup(g, st)
		}
		a.outln()
	}
}

func (a *app) renderCIGroup(g triage.CIFailureGroup, st render.Style) {
	reasonNote := ""
	if short := compactCIReason(g.Reason, g.Signature); short != "" {
		reasonNote = "  " + st.Dim("— "+short)
	}
	a.outf("  %s %s%s\n", st.Bold(g.Signature), st.Dim(fmt.Sprintf("(%d)", g.Count)), reasonNote)
	for _, line := range formatGroupedRepoChecks(g.Items) {
		a.outf("    %s\n", st.Dim(line))
	}
}

func formatCISectionHeader(st render.Style, class triage.CIClassification) string {
	switch class {
	case triage.CILikelyPRRegression:
		return st.Red("● REGRESSION — likely caused by your PR diff")
	case triage.CIUnknown:
		return st.Yellow("● UNKNOWN — needs manual inspection")
	default:
		return st.Cyan("● FLAKE — external/transient (do not force-push approved PRs)")
	}
}

func compactCIReason(reason, signature string) string {
	r := strings.TrimSpace(reason)
	if r == "" || strings.EqualFold(r, signature) || r == "inspect extracted failure lines" {
		return ""
	}
	replacements := map[string]string{
		"failing test/doc appears outside files modified by this PR":  "outside PR diff",
		"timeout / context deadline exceeded":                         "timeout",
		"upstream stale data dependency":                              "upstream stale data",
		"external HTTP 429 rate-limit":                                "HTTP 429 rate-limit",
		"external status check (no GitHub Actions job log available)": "external check (no Actions log)",
	}
	if short, ok := replacements[r]; ok {
		return short
	}
	return r
}

type repoCheckCluster struct {
	repo      string
	checkName string
	nums      []string
}

func formatGroupedRepoChecks(items []triage.CIFailureItem) []string {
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
		c.nums = append(c.nums, num)
	}

	const maxNumsPerLine = 8
	lines := make([]string, 0, len(clusters))
	for _, c := range clusters {
		nums := c.nums
		extra := ""
		if len(nums) > maxNumsPerLine {
			extra = fmt.Sprintf(" (+%d more)", len(nums)-maxNumsPerLine)
			nums = nums[:maxNumsPerLine]
		}
		numList := strings.Join(nums, ", ") + extra
		if c.checkName != "" {
			lines = append(lines, fmt.Sprintf("%-26s  %s  (%s)", c.repo, numList, c.checkName))
		} else {
			lines = append(lines, fmt.Sprintf("%-26s  %s", c.repo, numList))
		}
	}
	return lines
}

func splitPRKey(prKey string) (repo, num string) {
	if r, n, ok := strings.Cut(prKey, "#"); ok {
		return r, "#" + n
	}
	return prKey, ""
}
