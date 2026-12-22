package prloop

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

type ackFlakeEntry struct {
	PR            string   `json:"pr"`
	HeadSHA       string   `json:"headSha"`
	FailingChecks []string `json:"failingChecks"`
	Review        string   `json:"review,omitempty"`
}

type ackFlakeSkipped struct {
	PR     string `json:"pr"`
	Kind   string `json:"kind"`
	Detail string `json:"detail,omitempty"`
}

type ackAllFlakesReport struct {
	DryRun  bool              `json:"dryRun"`
	Scanned int               `json:"scanned"`
	Snoozed []ackFlakeEntry   `json:"snoozed"`
	Skipped []ackFlakeSkipped `json:"skipped"`
}

func (a *app) runAckAllFlakes(ctx context.Context, svc githubService, root string, cfg config.Config, opts ackOptions, style render.Style, tr i18n.Bundle) int {
	fetched, code := a.listInbox(ctx, svc, triage.RoleAuthor, opts.repoFilter, opts.limit, tr)
	if code != 0 {
		return code
	}

	dir, err := githubAccountDir(root, svc.Host(), fetched.userID)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	prs := fetched.prs
	if cfg.ExcludeDrafts {
		prs = filterNonDrafts(prs)
	}
	prs = filterExcludedRepos(prs, cfg.IgnoreRepos)

	st, err := loadLocalAckState(dir)
	if err != nil {
		a.errf("error loading state: %v\n", err)
		return 1
	}
	acks := activeAckInfoMap(st, opts.now)
	botFilter := triage.NewBotFilter(false, cfg.IgnoreBots)
	triaged := triage.TriageAllForRoleWithAckInfo(triage.RoleAuthor, prs, fetched.viewer, botFilter, acks)
	refs := failingPRRefs(triaged, map[triage.Bucket]struct{}{
		triage.BucketCIFailed:       {},
		triage.BucketApprovedCIFail: {},
	})
	if len(refs) == 0 {
		return a.renderAckFlakesEmpty(opts.dryRun, opts.jsonOut, style, tr)
	}

	results := diagnosePRs(ctx, svc, refs, botFilter, false)
	return a.finishAckAllFlakes(dir, results, opts, style, tr)
}

func (a *app) finishAckAllFlakes(dir string, results []ciPRResult, opts ackOptions, style render.Style, tr i18n.Bundle) int {
	if len(results) == 0 {
		return a.renderAckFlakesEmpty(opts.dryRun, opts.jsonOut, style, tr)
	}
	eligible, skipped, hasFetchErr := classifyFlakeAckCandidates(results)

	if !opts.dryRun && len(eligible) > 0 {
		if err := persistFlakeAcks(dir, eligible, opts); err != nil {
			a.errf("error saving state: %v\n", err)
			return 1
		}
	}

	report := ackAllFlakesReport{
		DryRun:  opts.dryRun,
		Scanned: len(results),
		Snoozed: eligible,
		Skipped: skipped,
	}
	if opts.jsonOut {
		if code := a.writeJSON(report); code != 0 {
			return code
		}
	} else {
		a.renderAckAllFlakes(report, opts.note, opts.until, style, tr)
	}
	if hasFetchErr {
		return 1
	}
	return 0
}

func classifyFlakeAckCandidates(results []ciPRResult) (eligible []ackFlakeEntry, skipped []ackFlakeSkipped, hasFetchErr bool) {
	eligible = make([]ackFlakeEntry, 0)
	skipped = make([]ackFlakeSkipped, 0)
	for _, r := range results {
		if r.Error != "" {
			hasFetchErr = true
			skipped = append(skipped, ackFlakeSkipped{PR: r.PR, Kind: "error", Detail: r.Error})
			continue
		}
		if strings.TrimSpace(r.headSHA) == "" {
			skipped = append(skipped, ackFlakeSkipped{PR: r.PR, Kind: "no_sha"})
			continue
		}
		if len(r.Diagnoses) == 0 {
			skipped = append(skipped, ackFlakeSkipped{PR: r.PR, Kind: "no_checks"})
			continue
		}
		if reason := nonFlakeReason(r.Diagnoses); reason != "" {
			skipped = append(skipped, ackFlakeSkipped{PR: r.PR, Kind: reason})
			continue
		}
		checks := r.failingChecks
		if len(checks) == 0 {
			for _, d := range r.Diagnoses {
				checks = append(checks, d.CheckName)
			}
		}
		eligible = append(eligible, ackFlakeEntry{
			PR:            r.PR,
			HeadSHA:       r.headSHA,
			FailingChecks: checks,
			Review:        r.Review,
		})
	}
	return eligible, skipped, hasFetchErr
}

func nonFlakeReason(diags []triage.JobDiagnosis) string {
	hasUnknown := false
	for _, d := range diags {
		switch d.Classification {
		case triage.CILikelyPRRegression:
			return "regression"
		case triage.CILikelyExternalFlake:
			continue
		default:
			hasUnknown = true
		}
	}
	if hasUnknown {
		return "unknown"
	}
	return ""
}

// Reload after network calls so an intervening acknowledgment is retained.
func persistFlakeAcks(dir string, entries []ackFlakeEntry, opts ackOptions) error {
	st, err := loadLocalAckState(dir)
	if err != nil {
		return err
	}
	var untilPtr *time.Time
	if !opts.until.IsZero() {
		u := opts.until.UTC()
		untilPtr = &u
	}
	for _, e := range entries {
		key := strings.ToLower(strings.TrimSpace(e.PR))
		st.SetAckWithMetaEntry(key, opts.now, config.AckMeta{
			Note:            opts.note,
			Until:           untilPtr,
			CIHeadSHA:       e.HeadSHA,
			CIFailingChecks: e.FailingChecks,
		})
	}
	return config.SaveState(dir, st)
}

func (a *app) renderAckFlakesEmpty(dryRun, jsonOut bool, style render.Style, tr i18n.Bundle) int {
	if jsonOut {
		return a.writeJSON(ackAllFlakesReport{
			DryRun:  dryRun,
			Snoozed: []ackFlakeEntry{},
			Skipped: []ackFlakeSkipped{},
		})
	}
	a.outln("  " + style.Green("✓ "+tr.AckFlakesNoFailing()))
	return 0
}

func (a *app) renderAckAllFlakes(rep ackAllFlakesReport, note string, until time.Time, style render.Style, tr i18n.Bundle) {
	heading, sub := tr.AckFlakesHeading(rep.DryRun)
	meta := tr.AckFlakesMeta(rep.Scanned, len(rep.Snoozed), len(rep.Skipped))
	a.outstr(render.HeaderCardLines(style, "gh-prloop ack", meta, []string{style.Dim(heading + " · " + sub)}))
	a.outln()

	a.renderAckFlakesSnoozed(rep, note, until, style, tr)
	a.renderAckFlakesSkipped(rep.Skipped, style, tr)

	if rep.DryRun && len(rep.Snoozed) > 0 {
		a.outln()
		a.outln("  " + style.Dim(tr.AckFlakesDryRunTip(len(rep.Snoozed))))
	}
}

func (a *app) renderAckFlakesSnoozed(rep ackAllFlakesReport, note string, until time.Time, style render.Style, tr i18n.Bundle) {
	if len(rep.Snoozed) == 0 {
		a.outln("  " + style.Yellow("! "+tr.AckFlakesNoneEligible(len(rep.Skipped))))
		return
	}
	untilStr := ""
	if !until.IsZero() {
		untilStr = until.UTC().Format("2006-01-02 15:04 UTC")
	}
	for _, e := range rep.Snoozed {
		if rep.DryRun {
			shortSHA := e.HeadSHA
			if len(shortSHA) > 8 {
				shortSHA = shortSHA[:8]
			}
			a.outf("  %s %s  %s\n",
				style.Cyan("~"),
				style.Bold(e.PR),
				style.Dim(fmt.Sprintf("@ %s · %s", shortSHA, strings.Join(e.FailingChecks, ", "))),
			)
			continue
		}
		a.outln("  " + style.Green("✓ "+tr.AckCISaved(e.PR, e.HeadSHA, len(e.FailingChecks), untilStr, note)))
	}
}

func (a *app) renderAckFlakesSkipped(skipped []ackFlakeSkipped, style render.Style, tr i18n.Bundle) {
	if len(skipped) == 0 {
		return
	}
	a.outln()
	a.outln("  " + style.Dim(tr.AckFlakesSkippedHeader(len(skipped))))
	for i, sk := range skipped {
		branch := "├─"
		if i == len(skipped)-1 {
			branch = "└─"
		}
		reason := tr.AckFlakesSkipReason(sk.Kind)
		if sk.Detail != "" {
			reason += ": " + sk.Detail
		}
		a.outf("  %s %s  %s\n", style.Dim(branch), style.Bold(sk.PR), style.Yellow(reason))
	}
}
