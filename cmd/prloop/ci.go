package prloop

import (
	"context"
	"flag"
	"sync"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	maxConcurrentLogFetches  = 4
	maxConcurrentPRDiagnoses = 4
)

type ciPRResult struct {
	Ref       github.PRRef          `json:"-"`
	PR        string                `json:"pr"`
	Title     string                `json:"title,omitempty"`
	Review    string                `json:"review,omitempty"`
	CIState   string                `json:"ciState,omitempty"`
	Files     int                   `json:"changedFiles,omitempty"`
	Diagnoses []triage.JobDiagnosis `json:"diagnoses,omitempty"`
	Error     string                `json:"error,omitempty"`
	err       error
}

func (a *app) runCI(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ci", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}

	svc, refs, code := a.resolveCIArgs(ctx, fs.Args())
	if code != 0 {
		return code
	}

	cfg := a.loadConfig()
	botFilter := triage.NewBotFilter(false, cfg.IgnoreBots)
	results := diagnosePRs(ctx, svc, refs, botFilter)
	if len(results) == 1 {
		return a.renderSingleCIResult(results[0], *jsonOut, *noColor)
	}
	return a.renderBatchCIResults(results, *jsonOut, *noColor)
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
		Ref:       ref,
		PR:        ref.String(),
		Title:     pr.Title,
		Review:    triage.EffectiveReviewDecision(pr, viewer, botFilter),
		CIState:   pr.CIState,
		Files:     len(pr.ChangedFiles),
		Diagnoses: diagnoseFailingChecks(ctx, svc, ref, pr),
	}
}

func (a *app) renderSingleCIResult(res ciPRResult, jsonOut, noColor bool) int {
	if res.err != nil {
		a.errf("error fetching %s: %v\n", res.Ref, res.err)
		return 1
	}
	if jsonOut {
		return a.writeJSON(res.Diagnoses)
	}
	a.renderCIDiagnosis(res, render.NewStyleFor(a.stdout, noColor))
	return 0
}

func (a *app) renderBatchCIResults(results []ciPRResult, jsonOut, noColor bool) int {
	hasErr := false
	for _, r := range results {
		if r.err != nil {
			hasErr = true
		}
	}
	if jsonOut {
		if code := a.writeJSON(results); code != 0 {
			return code
		}
		if hasErr {
			return 1
		}
		return 0
	}

	st := render.NewStyleFor(a.stdout, noColor)
	rendered := 0
	for _, r := range results {
		if r.err != nil {
			a.errf("error fetching %s: %v\n", r.Ref, r.err)
			continue
		}
		if rendered > 0 {
			a.outln(st.Dim("---"))
		}
		a.renderCIDiagnosis(r, st)
		rendered++
	}
	if hasErr {
		return 1
	}
	return 0
}

func (a *app) renderCIDiagnosis(res ciPRResult, st render.Style) {
	a.outf("%s  %s — %s\n", st.Bold("CI Diagnosis"), st.Bold(res.PR), res.Title)
	a.outf("  Review: %s | CI: %s | Changed files: %d\n\n",
		render.Fallback(res.Review, "NONE"), res.CIState, res.Files)

	if len(res.Diagnoses) == 0 {
		a.outln(st.Green("No failing CI checks found on current head."))
		return
	}

	for _, d := range res.Diagnoses {
		badge := formatCIClassification(st, d.Classification)
		a.outf("%s  [%s]\n", st.Bold(d.CheckName), badge)
		a.outf("  Reason: %s\n", d.Reason)
		if d.DetailsURL != "" {
			a.outf("  URL:    %s\n", st.Dim(d.DetailsURL))
		}
		if len(d.ErrorLines) > 0 {
			a.outln("  Key error lines:")
			for _, l := range d.ErrorLines {
				a.outf("    %s\n", l)
			}
		}
		a.outln()
	}
}

func formatCIClassification(st render.Style, c triage.CIClassification) string {
	switch c {
	case triage.CILikelyPRRegression:
		return st.Red(string(c))
	case triage.CILikelyExternalFlake:
		return st.Cyan(string(c))
	default:
		return st.Yellow(string(c))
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
		return triage.JobDiagnosis{
			CheckName:      check.Name,
			DetailsURL:     check.DetailsURL,
			Classification: triage.CIUnknown,
			Reason:         "external status check (no GitHub Actions job log available)",
		}
	}
	rawLog, err := svc.FetchJobLog(ctx, ref.Owner, ref.Repo, check.JobID)
	if err != nil {
		return triage.JobDiagnosis{
			CheckName:      check.Name,
			JobID:          check.JobID,
			DetailsURL:     check.DetailsURL,
			Classification: triage.CIUnknown,
			Reason:         "could not download log: " + err.Error(),
		}
	}
	return triage.DiagnoseJob(check.Name, check.JobID, check.DetailsURL, rawLog, changedFiles)
}
