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
	totalChecks := 0
	for _, g := range groups {
		totalChecks += g.Count
	}
	a.outf("%s (%d failing check(s) across %d PR(s), %d distinct root cause(s))\n",
		st.Bold("Root-Cause Summary"), totalChecks, len(results), len(groups))
	if len(groups) == 0 {
		a.outln(st.Green("  No failing CI checks found."))
		return
	}
	for _, g := range groups {
		badge := formatCIClassification(st, g.Classification)
		a.outf("  [%s]  %s (%d check(s))\n", badge, st.Bold(g.Signature), g.Count)
		if g.Reason != "" && !strings.EqualFold(g.Reason, g.Signature) {
			a.outf("    %s\n", st.Dim("↳ reason: "+g.Reason))
		}
		a.outf("    %s\n", st.Dim("↳ "+formatGroupItems(g.Items)))
	}
	a.outln()
}

func formatGroupItems(items []triage.CIFailureItem) string {
	const maxItems = 4
	limit := min(len(items), maxItems)
	parts := make([]string, 0, limit)
	for _, it := range items[:limit] {
		parts = append(parts, fmt.Sprintf("%s (%s)", it.PR, it.CheckName))
	}
	out := strings.Join(parts, ", ")
	if len(items) > maxItems {
		out += fmt.Sprintf(" (+%d more)", len(items)-maxItems)
	}
	return out
}
