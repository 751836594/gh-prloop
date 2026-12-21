package prloop

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	maxConcurrentLogFetches  = 4
	maxConcurrentPRDiagnoses = 4
)

type ciPRResult struct {
	Ref           github.PRRef          `json:"-"`
	PR            string                `json:"pr"`
	State         string                `json:"state,omitempty"`
	Title         string                `json:"title,omitempty"`
	Review        string                `json:"review,omitempty"`
	CIState       string                `json:"ciState,omitempty"`
	Files         int                   `json:"changedFiles,omitempty"`
	Diagnoses     []triage.JobDiagnosis `json:"diagnoses,omitempty"`
	Error         string                `json:"error,omitempty"`
	headSHA       string
	failingChecks []string
	err           error
}

type ciOptions struct {
	failedMode    bool
	repoFilter    string
	bucketArg     string
	limit         int
	cacheTTL      time.Duration
	cacheProvided bool
	summaryOnly   bool
	rerunFlakes   bool
	dryRun        bool
	langFlag      string
	jsonOut       bool
	noColor       bool
}

func (a *app) parseCIOptions(args []string) (opts ciOptions, posArgs []string, handled bool, exitCode int) {
	fs := flag.NewFlagSet("ci", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	failedMode := fs.Bool("failed", false, "Automatically scan open PRs with failing CI checks (CI_FAILED and APPROVED_CI_FAIL)")
	repoFilter := fs.String("repo", "", "Filter repositories when --failed is set (comma-separated owner/repo)")
	bucketArg := fs.String("bucket", "", "Filter failing buckets when --failed is set (CI_FAILED,APPROVED_CI_FAIL)")
	limit := fs.Int("limit", 0, "Max open PRs to scan when --failed is set (0 = all)")
	cacheTTL := fs.Duration("cache", 0, "Reuse cached inbox snapshot when --failed is set (e.g. 60s; 0 disables)")
	summaryOnly := fs.Bool("summary", false, "Show only root-cause summary groups (omit per-PR detail blocks)")
	rerunFlakes := fs.Bool("rerun-flakes", false, "Explicitly re-run GitHub Actions jobs classified as LIKELY_EXTERNAL_OR_FLAKE (write action)")
	dryRun := fs.Bool("dry-run", false, "Preview flaky GitHub Actions jobs that --rerun-flakes would re-run without calling GitHub write APIs")
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if h, code := a.parseSubcommandFlags(fs, "ci", args, true); h {
		return ciOptions{}, nil, true, code
	}
	if *cacheTTL < 0 {
		a.errln("error: --cache must be >= 0")
		return ciOptions{}, nil, true, 2
	}
	if !*failedMode && (*repoFilter != "" || *bucketArg != "" || *limit > 0) {
		a.errln("error: --repo, --bucket, and --limit require --failed")
		return ciOptions{}, nil, true, 2
	}
	if *dryRun && !*rerunFlakes {
		a.errln("error: --dry-run requires --rerun-flakes")
		return ciOptions{}, nil, true, 2
	}
	if *failedMode && fs.NArg() > 0 {
		a.errln("error: --failed cannot be combined with explicit PR arguments")
		return ciOptions{}, nil, true, 2
	}
	return ciOptions{
		failedMode:    *failedMode,
		repoFilter:    *repoFilter,
		bucketArg:     *bucketArg,
		limit:         *limit,
		cacheTTL:      *cacheTTL,
		cacheProvided: flagProvided(fs, "cache"),
		summaryOnly:   *summaryOnly,
		rerunFlakes:   *rerunFlakes,
		dryRun:        *dryRun,
		langFlag:      *langFlag,
		jsonOut:       *jsonOut,
		noColor:       *noColor,
	}, fs.Args(), false, 0
}

func (a *app) runCI(ctx context.Context, args []string) int {
	opts, posArgs, handled, code := a.parseCIOptions(args)
	if handled {
		return code
	}

	cfg := a.loadConfig()
	tr, langCode := a.resolveLang(opts.langFlag, cfg)
	if langCode != 0 {
		return langCode
	}

	if opts.failedMode {
		return a.runCIFailed(ctx, cfg, opts, tr)
	}

	svc, refs, code := a.resolveCIArgs(ctx, posArgs)
	if code != 0 {
		return code
	}

	botFilter := triage.NewBotFilter(false, cfg.IgnoreBots)
	results := diagnosePRs(ctx, svc, refs, botFilter)
	var (
		reruns    []ciRerunResult
		untouched int
	)
	if opts.rerunFlakes {
		reruns, untouched = executeFlakeReruns(ctx, svc, results, opts.dryRun)
	}
	if len(results) == 1 && !opts.summaryOnly {
		return a.renderSingleCIResult(results[0], reruns, untouched, opts, tr)
	}
	return a.renderBatchCIResults(results, reruns, untouched, opts, tr)
}

func (a *app) resolveCIArgs(ctx context.Context, args []string) (svc githubService, refs []github.PRRef, exitCode int) {
	if len(args) > 0 {
		refs, code := a.parseUniquePRRefs(args)
		if code != 0 {
			return nil, nil, code
		}
		svc, err := a.service(ctx)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, nil, 1
		}
		return svc, refs, 0
	}
	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, nil, 1
	}
	ref, err := a.currentPR(ctx, svc)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, nil, 1
	}
	return svc, []github.PRRef{ref}, 0
}

func diagnosePRs(ctx context.Context, svc githubService, refs []github.PRRef, botFilter *triage.BotFilter) []ciPRResult {
	results := make([]ciPRResult, len(refs))
	if len(refs) == 1 {
		results[0] = diagnoseSinglePR(ctx, svc, refs[0], botFilter)
		return results
	}

	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentPRDiagnoses)
	for i, ref := range refs {
		wg.Add(1)
		go func(idx int, target github.PRRef) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = ciPRResult{Ref: target, PR: target.String(), Error: ctx.Err().Error(), err: ctx.Err()}
				return
			}
			results[idx] = diagnoseSinglePR(ctx, svc, target, botFilter)
		}(i, ref)
	}
	wg.Wait()
	return results
}

func diagnoseSinglePR(ctx context.Context, svc githubService, ref github.PRRef, botFilter *triage.BotFilter) ciPRResult {
	viewer, pr, err := svc.GetPullRequest(ctx, ref)
	if err != nil {
		return ciPRResult{Ref: ref, PR: ref.String(), Error: err.Error(), err: err}
	}
	return ciPRResult{
		Ref:           ref,
		PR:            ref.String(),
		State:         strings.ToUpper(strings.TrimSpace(pr.State)),
		Title:         pr.Title,
		Review:        triage.EffectiveReviewDecision(pr, viewer, botFilter),
		CIState:       pr.CIState,
		Files:         len(pr.ChangedFiles),
		Diagnoses:     diagnoseFailingChecks(ctx, svc, ref, pr),
		headSHA:       pr.HeadSHA,
		failingChecks: triage.FailingCheckNames(pr.Checks),
	}
}

func (a *app) renderSingleCIResult(res ciPRResult, reruns []ciRerunResult, untouched int, opts ciOptions, tr i18n.Bundle) int {
	if res.err != nil {
		a.errf("error fetching %s: %v\n", res.Ref, res.err)
		return 1
	}
	if opts.jsonOut {
		return a.writeSingleCIJSON(res, reruns, opts)
	}
	st := render.NewStyleFor(a.stdout, opts.noColor)
	a.renderCIDiagnosis(res, st, tr)
	if opts.rerunFlakes {
		a.renderFlakeReruns(reruns, untouched, opts.dryRun, st, tr)
		if hasRerunErrors(reruns) {
			return 1
		}
	}
	return 0
}

func (a *app) writeSingleCIJSON(res ciPRResult, reruns []ciRerunResult, opts ciOptions) int {
	if !opts.rerunFlakes {
		return a.writeJSON(res.Diagnoses)
	}
	if code := a.writeJSON(ciRerunReport{DryRun: opts.dryRun, Results: []ciPRResult{res}, Reruns: reruns}); code != 0 {
		return code
	}
	if hasRerunErrors(reruns) {
		return 1
	}
	return 0
}

func (a *app) renderBatchCIResults(results []ciPRResult, reruns []ciRerunResult, untouched int, opts ciOptions, tr i18n.Bundle) int {
	hasErr := hasBatchCIErrors(results) || hasRerunErrors(reruns)
	if opts.jsonOut {
		return a.writeBatchCIJSON(results, reruns, opts, hasErr)
	}

	st := render.NewStyleFor(a.stdout, opts.noColor)
	groups := buildCIGroups(results)
	if opts.summaryOnly {
		a.renderCIRootCauseSummary(results, groups, true, st, tr)
		a.logBatchCIErrors(results)
	} else {
		a.renderBatchCIDetails(results, groups, st, tr)
	}
	if opts.rerunFlakes {
		a.renderFlakeReruns(reruns, untouched, opts.dryRun, st, tr)
	}
	if hasErr {
		return 1
	}
	return 0
}

func (a *app) writeBatchCIJSON(results []ciPRResult, reruns []ciRerunResult, opts ciOptions, hasErr bool) int {
	var payload any = results
	if opts.rerunFlakes {
		payload = ciRerunReport{DryRun: opts.dryRun, Results: results, Reruns: reruns}
	}
	if code := a.writeJSON(payload); code != 0 {
		return code
	}
	if hasErr {
		return 1
	}
	return 0
}

func (a *app) renderBatchCIDetails(results []ciPRResult, groups []triage.CIFailureGroup, st render.Style, tr i18n.Bundle) {
	if len(groups) > 0 {
		if a.renderCIRootCauseSummary(results, groups, false, st, tr) {
			a.outln()
		}
	}
	a.renderCIResultList(results, st, tr)
}

func (a *app) renderCIResultList(results []ciPRResult, st render.Style, tr i18n.Bundle) {
	rendered := 0
	for _, r := range results {
		if r.err != nil {
			a.errf("error fetching %s: %v\n", r.Ref, r.err)
			continue
		}
		if rendered > 0 {
			a.outln()
		}
		a.renderCIDiagnosis(r, st, tr)
		rendered++
	}
}

func (a *app) renderCIDiagnosis(res ciPRResult, st render.Style, tr i18n.Bundle) {
	lbl := tr.CIDetail()
	metaLine := fmt.Sprintf("%s: %s  ·  %s: %s  ·  %s: %d",
		lbl.Review, render.Fallback(tr.ReviewLabel(res.Review), "NONE"),
		lbl.CI, render.Fallback(res.CIState, "UNKNOWN"),
		lbl.Files, res.Files,
	)
	if res.State == "MERGED" || res.State == "CLOSED" {
		metaLine = fmt.Sprintf("%s: %s  ·  %s", lbl.State, tr.PRStateLabel(res.State), metaLine)
	}
	cardLines := []string{render.TruncateWidth(res.Title, render.DefaultRuleWidth-3), st.Dim(metaLine)}
	a.outstr(render.HeaderCardLines(st, "gh-prloop ci", res.PR, cardLines))
	a.outln()

	if len(res.Diagnoses) == 0 {
		a.outln("  " + st.Green("✓ "+tr.CINoFailingChecks()))
		return
	}

	for i, d := range res.Diagnoses {
		badge := formatCIClassification(st, d.Classification, tr)
		a.outf("  %s  %s\n", st.Bold("● "+render.CleanCheckLabel(d.CheckName)), st.Dim("[")+badge+st.Dim("]"))

		hasURL := d.DetailsURL != ""
		hasErrLines := len(d.ErrorLines) > 0
		reasonBranch := "├─"
		if !hasURL && !hasErrLines {
			reasonBranch = "└─"
		}
		a.outf("  %s %s: %s\n", st.Dim(reasonBranch), st.Dim(lbl.Reason), tr.FormatFullCIReason(d.Reason))

		if hasURL {
			urlBranch := "├─"
			if !hasErrLines {
				urlBranch = "└─"
			}
			a.outf("  %s %s: %s\n", st.Dim(urlBranch), st.Dim(lbl.URL), st.Dim(d.DetailsURL))
		}
		if hasErrLines {
			a.outf("  %s %s:\n", st.Dim("└─"), st.Dim(lbl.ErrorLines))
			wrapWidth := render.DefaultRuleWidth - 7 // "     │ "
			for _, l := range d.ErrorLines {
				for _, wrapped := range render.WrapText(l, wrapWidth) {
					a.outf("     %s %s\n", st.Dim("│"), wrapped)
				}
			}
		}
		if i < len(res.Diagnoses)-1 {
			a.outln()
		}
	}
}

func formatCIClassification(st render.Style, c triage.CIClassification, tr i18n.Bundle) string {
	label := tr.CIClassBadge(c)
	switch c {
	case triage.CILikelyPRRegression:
		return st.Red(label)
	case triage.CILikelyExternalFlake:
		return st.Cyan(label)
	default:
		return st.Yellow(label)
	}
}

func diagnoseFailingChecks(ctx context.Context, svc githubService, ref github.PRRef, pr github.PullRequest) []triage.JobDiagnosis {
	var failing []github.CheckContext
	for _, ch := range pr.Checks {
		if triage.IsFailingConclusion(ch.Conclusion) || triage.IsFailingConclusion(ch.Status) {
			failing = append(failing, ch)
		}
	}
	if len(failing) == 0 {
		return nil
	}

	results := make([]triage.JobDiagnosis, len(failing))
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentLogFetches)

	for i, ch := range failing {
		wg.Add(1)
		go func(idx int, check github.CheckContext) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				results[idx] = triage.JobDiagnosis{
					CheckName:      check.Name,
					JobID:          check.JobID,
					DetailsURL:     check.DetailsURL,
					Classification: triage.CIUnknown,
					Reason:         "canceled: " + ctx.Err().Error(),
				}
				return
			}
			results[idx] = diagnoseSingleCheck(ctx, svc, ref, pr.ChangedFiles, check)
		}(i, ch)
	}
	wg.Wait()
	return results
}

func diagnoseSingleCheck(ctx context.Context, svc githubService, ref github.PRRef, changedFiles []string, check github.CheckContext) triage.JobDiagnosis {
	if check.JobID == 0 {
		return triage.DiagnoseExternalCheck(check, changedFiles)
	}
	rawLog, err := svc.FetchJobLog(ctx, ref.Owner, ref.Repo, check.JobID)
	if err != nil {
		if triage.HasExternalDetails(check) {
			return triage.DiagnoseExternalCheck(check, changedFiles)
		}
		return triage.JobDiagnosis{
			CheckName:      check.Name,
			JobID:          check.JobID,
			DetailsURL:     check.DetailsURL,
			Classification: triage.CIUnknown,
			Reason:         "could not download log: " + err.Error(),
		}
	}
	diag := triage.DiagnoseJob(check.Name, check.JobID, check.DetailsURL, rawLog, changedFiles)
	if len(diag.ErrorLines) == 0 && triage.HasExternalDetails(check) {
		return triage.DiagnoseExternalCheck(check, changedFiles)
	}
	return diag
}
