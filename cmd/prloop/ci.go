package prloop

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/i18n"
	"github.com/junwen-lu/gh-prloop/internal/render"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const (
	maxConcurrentLogFetches  = 4
	maxConcurrentPRDiagnoses = 4
)

type ciPRResult struct {
	Platform      string                `json:"platform,omitempty"`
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
	partialChecks bool
	pipelineURL   *string
	viewer        string
	compactItem   *changeSummary
	warnings      []string
}

func (r ciPRResult) missingCheckDetails() bool {
	return len(r.Diagnoses) == 0 && triage.IsCIFailed(r.CIState, r.failingChecks)
}

type ciOptions struct {
	platform      string
	failedMode    bool
	repoFilter    string
	buckets       map[triage.Bucket]struct{}
	noDrafts      bool
	limit         int
	cacheTTL      time.Duration
	cacheProvided bool
	summaryOnly   bool
	rerunFlakes   bool
	dryRun        bool
	langFlag      string
	jsonOut       bool
	compact       bool
	warnings      []string
	noColor       bool
}

func (a *app) parseCIOptions(args []string) (opts ciOptions, posArgs []string, handled bool, exitCode int) {
	fs := flag.NewFlagSet("ci", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.StringVar(&opts.platform, "platform", "", "Platform: github, gitlab, or auto")
	fs.BoolVar(&opts.failedMode, "failed", false, "Scan open PRs or MRs you authored for failing CI checks")
	fs.StringVar(&opts.repoFilter, "repo", "", "Filter repositories when --failed is set (comma-separated repository paths)")
	bucketArg := fs.String("bucket", "", "Filter failing buckets when --failed is set (CI_FAILED,APPROVED_CI_FAIL)")
	fs.IntVar(&opts.limit, "limit", 0, "Max open PRs or MRs to scan when --failed is set (0 = all)")
	fs.DurationVar(&opts.cacheTTL, "cache", 0, "Reuse cached inbox snapshot when --failed is set (e.g. 60s; 0 disables)")
	fs.BoolVar(&opts.summaryOnly, "summary", false, "Show only root-cause summary groups (omit individual detail blocks)")
	fs.BoolVar(&opts.rerunFlakes, "rerun-flakes", false, "Explicitly re-run GitHub Actions jobs classified as LIKELY_EXTERNAL_OR_FLAKE (write action)")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "Preview flaky GitHub Actions jobs that --rerun-flakes would re-run without calling GitHub write APIs")
	fs.StringVar(&opts.langFlag, "lang", "", "Output language (en, zh, auto)")
	fs.BoolVar(&opts.jsonOut, "json", false, "Output machine-readable JSON")
	fs.BoolVar(&opts.compact, "compact", false, "Output compact single-line JSON (requires --json)")
	fs.BoolVar(&opts.noColor, "no-color", false, "Disable ANSI color output")
	if h, code := a.parseSubcommandFlags(fs, "ci", args, true); h {
		return ciOptions{}, nil, true, code
	}
	explicit, err := parsePlatformFlag(fs, opts.platform)
	if err != nil {
		a.errf("error: %v\n", err)
		return ciOptions{}, nil, true, 2
	}
	opts.platform = explicit
	opts.cacheProvided = flagProvided(fs, "cache")
	if flagProvided(fs, "bucket") {
		opts.buckets, err = parseFailingBuckets(*bucketArg)
		if err != nil {
			a.errf("error: %v\n", err)
			return ciOptions{}, nil, true, 2
		}
	} else if opts.failedMode && opts.rerunFlakes {
		opts.buckets = ciOnlyBuckets()
	}
	if err := opts.validate(fs.Args()); err != nil {
		a.errf("error: %v\n", err)
		return ciOptions{}, nil, true, 2
	}
	return opts, fs.Args(), false, 0
}

func (opts ciOptions) validate(args []string) error {
	switch {
	case opts.cacheTTL < 0:
		return errors.New("--cache must be >= 0")
	case !opts.failedMode && (opts.repoFilter != "" || opts.buckets != nil || opts.limit > 0):
		return errors.New("--repo, --bucket, and --limit require --failed")
	case opts.compact && !opts.jsonOut:
		return errors.New("--compact requires --json")
	case opts.compact && opts.rerunFlakes:
		return errors.New("--compact cannot be combined with --rerun-flakes")
	case opts.dryRun && !opts.rerunFlakes:
		return errors.New("--dry-run requires --rerun-flakes")
	case opts.failedMode && len(args) > 0:
		return errors.New("--failed cannot be combined with explicit PR or MR arguments")
	}
	return nil
}

func (a *app) runCI(ctx context.Context, args []string) int {
	opts, posArgs, handled, code := a.parseCIOptions(args)
	if handled {
		return code
	}

	inferred, err := referencesPlatform(posArgs)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	cfg, cfgErr := a.readConfig()
	if cfgErr != nil && inferred != platformGitHub && opts.platform != platformGitHub {
		a.errln("error: cannot select a platform without a readable config")
		return 1
	}
	if opts.compact && cfgErr != nil {
		opts.warnings = append(opts.warnings, "config_unavailable")
	}
	platform, err := selectPlatform(opts.platform, inferred, cfg.DefaultPlatform)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	var projects map[string]string
	if platform == platformAuto || (platform == review.GitLab && len(posArgs) == 0 && !opts.failedMode && !opts.rerunFlakes) {
		platform, projects, code = a.branchPlatform(ctx, platform, cfg)
		if code != 0 {
			return code
		}
	}
	tr, langCode := a.resolveLang(opts.langFlag, cfg)
	if langCode != 0 {
		return langCode
	}

	if platform == review.GitLab {
		tr.GitLab = true
		return a.runGitLabCI(ctx, cfg, opts, posArgs, projects, tr)
	}
	if opts.failedMode {
		return a.runCIFailed(ctx, cfg, opts, tr)
	}
	return a.runGitHubCI(ctx, posArgs, opts, triage.NewBotFilter(false, cfg.IgnoreBots), tr)
}

func (a *app) runGitHubCI(ctx context.Context, posArgs []string, opts ciOptions, botFilter *triage.BotFilter, tr i18n.Bundle) int {
	svc, refs, code := a.resolveGitHubRefs(ctx, posArgs, len(posArgs) == 0)
	if code != 0 {
		return code
	}

	results := diagnosePRs(ctx, svc, refs, botFilter, opts)
	if opts.compact {
		return a.writeCompactCI(newSummarySource(platformGitHub, "", ""), ciChangeScope(results), results, opts.warnings...)
	}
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

// forEachCI bounds work across changes or jobs. Callers store results by index.
func forEachCI(count, limit int, run func(int)) {
	if count <= 1 || limit == 1 {
		for i := range count {
			run(i)
		}
		return
	}
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range min(count, limit) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				run(i)
			}
		}()
	}
	for i := range count {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
}

func diagnosePRs(ctx context.Context, svc githubService, refs []github.PRRef, botFilter *triage.BotFilter, opts ciOptions) []ciPRResult {
	results := make([]ciPRResult, len(refs))
	forEachCI(len(refs), maxConcurrentPRDiagnoses, func(i int) {
		ref := refs[i]
		if err := ctx.Err(); err != nil {
			results[i] = ciPRResult{Ref: ref, PR: ref.String(), Error: err.Error()}
			return
		}
		results[i] = diagnoseSinglePR(ctx, svc, ref, botFilter, opts)
	})
	return results
}

func diagnoseSinglePR(ctx context.Context, svc githubService, ref github.PRRef, botFilter *triage.BotFilter, opts ciOptions) ciPRResult {
	viewer, pr, err := fetchPRContext(ctx, svc, ref, opts.compact)
	if err != nil {
		return ciPRResult{Ref: ref, PR: ref.String(), Error: err.Error(), viewer: viewer}
	}
	item := classifyAuthor(pr, viewer, botFilter, opts.compact)
	// Recheck read-only scan candidates before downloading logs. Keep the
	// viewer even for excluded PRs so a cached scan can detect account changes.
	if opts.failedMode && !opts.rerunFlakes && !opts.matchesCurrentFailure(&item) {
		return ciPRResult{viewer: viewer}
	}
	jobs, incomplete := diagnoseFailingChecks(ctx, svc, ref, pr)
	result := ciPRResult{
		Ref:           ref,
		PR:            ref.String(),
		State:         strings.ToUpper(strings.TrimSpace(pr.State)),
		Title:         pr.Title,
		Review:        item.EffectiveReview,
		CIState:       pr.CIState,
		Files:         len(pr.ChangedFiles),
		Diagnoses:     jobs,
		headSHA:       pr.HeadSHA,
		failingChecks: triage.FailingCheckKeys(pr.Checks),
		partialChecks: pr.ChecksTruncated,
		viewer:        viewer,
	}
	if opts.compact {
		result.setCompactItem(viewer, &item)
		if incomplete {
			result.warnings = append(result.warnings, ciDiagnosisIncomplete)
		}
	}
	return result
}

func (a *app) renderSingleCIResult(res ciPRResult, reruns []ciRerunResult, untouched int, opts ciOptions, tr i18n.Bundle) int {
	code := 0
	if res.Error != "" {
		a.errf("error fetching %s: %s\n", res.PR, res.Error)
		if len(res.Diagnoses) == 0 {
			return 1
		}
		code = 1
	}
	if opts.jsonOut {
		return max(code, a.writeSingleCIJSON(res, reruns, opts))
	}
	st := render.NewStyleFor(a.stdout, opts.noColor)
	a.renderCIDiagnosis(res, st, tr)
	if opts.rerunFlakes {
		a.renderFlakeReruns(reruns, untouched, opts.dryRun, st, tr)
		if hasRerunErrors(reruns) {
			return 1
		}
	}
	return code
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
		return a.writeBatchCIJSON(results, reruns, opts, tr, hasErr)
	}

	st := render.NewStyleFor(a.stdout, opts.noColor)
	groups := buildCIGroups(results)
	if opts.summaryOnly {
		a.renderCISummary(results, groups, st, tr)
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

func (a *app) writeBatchCIJSON(results []ciPRResult, reruns []ciRerunResult, opts ciOptions, tr i18n.Bundle, hasErr bool) int {
	var payload any = results
	switch {
	case opts.failedMode:
		payload = failedCIReport(results, reruns, opts, tr)
	case opts.rerunFlakes:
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
	if len(groups) > 0 && a.renderCIRootCauseSummary(results, groups, false, st, tr) {
		a.outln()
	}
	a.renderCIResultList(results, st, tr)
}

func (a *app) renderCIResultList(results []ciPRResult, st render.Style, tr i18n.Bundle) {
	rendered := 0
	for _, r := range results {
		if r.Error != "" {
			a.errf("error fetching %s: %s\n", r.PR, r.Error)
			if len(r.Diagnoses) == 0 {
				continue
			}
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

	if res.missingCheckDetails() {
		a.outln("  " + st.Yellow("! "+tr.CIMissingCheckDetails()))
		return
	}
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

func diagnoseFailingChecks(ctx context.Context, svc githubService, ref github.PRRef, pr github.PullRequest) (jobs []triage.JobDiagnosis, incomplete bool) {
	var failing []github.CheckContext
	for _, ch := range pr.Checks {
		if triage.IsFailingConclusion(ch.Conclusion) || triage.IsFailingConclusion(ch.Status) {
			failing = append(failing, ch)
		}
	}
	if len(failing) == 0 {
		return nil, triage.IsCIFailed(pr.CIState, nil)
	}

	filesIncomplete := pr.ChangedFilesIncomplete()
	var logsUnavailable atomic.Bool
	jobs = make([]triage.JobDiagnosis, len(failing))
	forEachCI(len(failing), maxConcurrentLogFetches, func(i int) {
		check := failing[i]
		if err := ctx.Err(); err != nil {
			logsUnavailable.Store(true)
			jobs[i] = triage.JobDiagnosis{CheckName: check.Name, JobID: check.JobID, DetailsURL: check.DetailsURL,
				Classification: triage.CIUnknown, Reason: "canceled: " + err.Error()}
			return
		}
		var logUnavailable bool
		jobs[i], logUnavailable = diagnoseSingleCheck(ctx, svc, ref, pr.ChangedFiles, filesIncomplete, check)
		if logUnavailable {
			logsUnavailable.Store(true)
		}
	})
	return jobs, logsUnavailable.Load()
}

func diagnoseSingleCheck(ctx context.Context, svc githubService, ref github.PRRef, changedFiles []string, filesIncomplete bool, check github.CheckContext) (job triage.JobDiagnosis, logUnavailable bool) {
	if check.JobID == 0 {
		return triage.DiagnoseExternalCheck(check, changedFiles, filesIncomplete), false
	}
	rawLog, err := svc.FetchJobLog(ctx, ref.Owner, ref.Repo, check.JobID)
	if err != nil {
		if triage.HasExternalDetails(check) {
			return triage.DiagnoseExternalCheck(check, changedFiles, filesIncomplete), true
		}
		return triage.JobDiagnosis{
			CheckName:      check.Name,
			JobID:          check.JobID,
			DetailsURL:     check.DetailsURL,
			Classification: triage.CIUnknown,
			Reason:         "could not download log: " + err.Error(),
		}, true
	}
	diag := triage.DiagnoseJob(check, rawLog, changedFiles, filesIncomplete)
	if len(diag.ErrorLines) == 0 && triage.HasExternalDetails(check) {
		return triage.DiagnoseExternalCheck(check, changedFiles, filesIncomplete), false
	}
	return diag, false
}
