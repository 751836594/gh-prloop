package prloop

import (
	"context"
	"flag"
	"sync"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const maxConcurrentLogFetches = 4

func (a *app) runCI(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ci", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}
	if fs.NArg() != 1 {
		a.errln("usage: gh prloop ci <owner/repo#number|PR-URL> [--json] [--no-color]")
		return 2
	}

	ref, err := github.ParsePRRef(fs.Arg(0))
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	_, pr, err := svc.GetPullRequest(ctx, ref)
	if err != nil {
		a.errf("error fetching %s: %v\n", ref, err)
		return 1
	}

	diags := diagnoseFailingChecks(ctx, svc, ref, pr)
	if *jsonOut {
		return a.writeJSON(diags)
	}

	a.renderCIDiagnosis(ref, pr, diags, render.NewStyleFor(a.stdout, *noColor))
	return 0
}

func (a *app) renderCIDiagnosis(ref github.PRRef, pr github.PullRequest, diags []triage.JobDiagnosis, st render.Style) {
	a.outf("%s  %s — %s\n", st.Bold("CI Diagnosis"), st.Bold(ref.String()), pr.Title)
	a.outf("  Review: %s | CI: %s | Changed files: %d\n\n",
		render.Fallback(pr.ReviewDecision, "NONE"), pr.CIState, len(pr.ChangedFiles))

	if len(diags) == 0 {
		a.outln(st.Green("No failing CI checks found on current head."))
		return
	}

	for _, d := range diags {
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
