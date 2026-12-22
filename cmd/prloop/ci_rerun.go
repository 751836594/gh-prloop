package prloop

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	maxConcurrentJobReruns = 4
	closedPRSkipMessage    = "PR is already merged or closed"
)

type rerunStatus string

const (
	rerunStatusDryRun    rerunStatus = "DRY_RUN"
	rerunStatusTriggered rerunStatus = "TRIGGERED"
	rerunStatusForbidden rerunStatus = "FORBIDDEN"
	rerunStatusSkipped   rerunStatus = "SKIPPED"
	rerunStatusError     rerunStatus = "ERROR"
)

type ciRerunResult struct {
	PR         string      `json:"pr"`
	Repo       string      `json:"-"`
	CheckName  string      `json:"checkName"`
	JobID      int64       `json:"jobId,omitempty"`
	DetailsURL string      `json:"detailsUrl,omitempty"`
	Status     rerunStatus `json:"status"`
	HTTPStatus int         `json:"httpStatus,omitempty"`
	Message    string      `json:"message,omitempty"`
	ManualURL  string      `json:"manualUrl,omitempty"`
}

type ciRerunReport struct {
	DryRun  bool            `json:"dryRun,omitempty"`
	Results []ciPRResult    `json:"results"`
	Reruns  []ciRerunResult `json:"reruns"`
}

type rerunTarget struct {
	idx   int
	ref   github.PRRef
	jobID int64
}

func executeFlakeReruns(
	ctx context.Context,
	svc githubService,
	results []ciPRResult,
	dryRun bool,
) (reruns []ciRerunResult, untouched int) {
	reruns = []ciRerunResult{}
	seenJobs := make(map[string]struct{})
	var liveTargets []rerunTarget

	for _, r := range results {
		if r.Error != "" {
			continue
		}
		repo := r.Ref.Owner + "/" + r.Ref.Repo
		closedPR := r.State == "MERGED" || r.State == "CLOSED"
		for _, d := range r.Diagnoses {
			if d.Classification != triage.CILikelyExternalFlake {
				untouched++
				continue
			}
			manualURL := rerunManualURL(r.Ref, d.DetailsURL)
			if closedPR {
				reruns = append(reruns, ciRerunResult{
					PR:         r.PR,
					Repo:       repo,
					CheckName:  d.CheckName,
					JobID:      d.JobID,
					DetailsURL: d.DetailsURL,
					Status:     rerunStatusSkipped,
					Message:    closedPRSkipMessage,
					ManualURL:  manualURL,
				})
				continue
			}
			if d.JobID <= 0 {
				reruns = append(reruns, ciRerunResult{
					PR:         r.PR,
					Repo:       repo,
					CheckName:  d.CheckName,
					DetailsURL: d.DetailsURL,
					Status:     rerunStatusSkipped,
					Message:    "external check (no GitHub Actions job ID)",
					ManualURL:  manualURL,
				})
				continue
			}
			jobKey := fmt.Sprintf("%s#%d", strings.ToLower(repo), d.JobID)
			if _, dup := seenJobs[jobKey]; dup {
				continue
			}
			seenJobs[jobKey] = struct{}{}

			entry := ciRerunResult{
				PR:         r.PR,
				Repo:       repo,
				CheckName:  d.CheckName,
				JobID:      d.JobID,
				DetailsURL: d.DetailsURL,
				ManualURL:  manualURL,
			}
			if dryRun {
				entry.Status = rerunStatusDryRun
				reruns = append(reruns, entry)
				continue
			}
			idx := len(reruns)
			reruns = append(reruns, entry)
			liveTargets = append(liveTargets, rerunTarget{idx: idx, ref: r.Ref, jobID: d.JobID})
		}
	}

	runLiveJobReruns(ctx, svc, reruns, liveTargets)
	return reruns, untouched
}

func runLiveJobReruns(ctx context.Context, svc githubService, reruns []ciRerunResult, targets []rerunTarget) {
	if len(targets) == 0 {
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentJobReruns)
	for _, target := range targets {
		wg.Add(1)
		go func(t rerunTarget) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				reruns[t.idx].Status = rerunStatusError
				reruns[t.idx].Message = ctx.Err().Error()
				return
			}
			applyRerunOutcome(&reruns[t.idx], svc.RerunJob(ctx, t.ref.Owner, t.ref.Repo, t.jobID))
		}(target)
	}
	wg.Wait()
}

func applyRerunOutcome(entry *ciRerunResult, err error) {
	if err == nil {
		entry.Status = rerunStatusTriggered
		return
	}
	var httpErr *github.HTTPError
	if errors.As(err, &httpErr) {
		entry.HTTPStatus = httpErr.StatusCode
		entry.Message = httpErr.Message
		if httpErr.StatusCode == http.StatusForbidden {
			entry.Status = rerunStatusForbidden
			return
		}
		entry.Status = rerunStatusError
		return
	}
	entry.Status = rerunStatusError
	entry.Message = err.Error()
}

func rerunManualURL(ref github.PRRef, detailsURL string) string {
	if strings.TrimSpace(detailsURL) != "" {
		return strings.TrimSpace(detailsURL)
	}
	return fmt.Sprintf("https://github.com/%s/%s/pull/%d/checks", ref.Owner, ref.Repo, ref.Number)
}

func hasRerunErrors(reruns []ciRerunResult) bool {
	for _, r := range reruns {
		if r.Status == rerunStatusError {
			return true
		}
	}
	return false
}

func (a *app) renderFlakeReruns(reruns []ciRerunResult, untouched int, dryRun bool, st render.Style, tr i18n.Bundle) {
	title, sub := tr.CIRerunHeading(dryRun)
	badge := st.Cyan(fmt.Sprintf("● %s (%d)", title, len(reruns)))
	a.outln()
	a.outln(render.SectionDividerWidth(st, badge, sub, render.DefaultRuleWidth))
	a.outln()

	if len(reruns) == 0 {
		a.outln("  " + st.Dim("○ "+tr.CIRerunNoEligible(untouched)))
		return
	}

	lbl := tr.CIRerun()
	dryRunEligible := 0
	for i, item := range reruns {
		if item.Status == rerunStatusDryRun {
			dryRunEligible++
		}
		a.renderFlakeRerunItem(item, lbl, st, tr)
		if i < len(reruns)-1 {
			a.outln()
		}
	}

	if dryRun && dryRunEligible > 0 {
		a.outln()
		a.outln("  " + st.Dim(tr.CIRerunDryRunTip(dryRunEligible)))
	}
	if untouched > 0 {
		if !dryRun || dryRunEligible == 0 {
			a.outln()
		}
		a.outln("  " + st.Dim(tr.CIRerunUntouchedNote(untouched)))
	}
}

func (a *app) renderFlakeRerunItem(item ciRerunResult, lbl i18n.CIRerunLabels, st render.Style, tr i18n.Bundle) {
	check := render.CleanCheckLabel(item.CheckName)
	glyph, tag := formatRerunStatus(item, lbl, st)
	a.outf("  %s %s  %s  %s\n", glyph, st.Bold(item.PR), check, st.Dim("[")+tag+st.Dim("]"))

	switch item.Status {
	case rerunStatusForbidden:
		a.outf("    %s %s\n", st.Dim("├─"), st.Yellow(tr.CIRerunForbiddenHint(item.Repo)))
		a.outf("    %s %s\n", st.Dim("└─"), st.Dim(item.ManualURL))
	case rerunStatusSkipped:
		skipReason := lbl.ExternalSkip
		if item.Message == closedPRSkipMessage {
			skipReason = lbl.ClosedPRSkip
		}
		a.outf("    %s %s\n", st.Dim("├─"), st.Dim(skipReason))
		a.outf("    %s %s\n", st.Dim("└─"), st.Dim(item.ManualURL))
	case rerunStatusError:
		detail := item.Message
		if item.HTTPStatus > 0 {
			detail = fmt.Sprintf("HTTP %d: %s", item.HTTPStatus, detail)
		}
		a.outf("    %s %s\n", st.Dim("├─"), st.Red(detail))
		a.outf("    %s %s\n", st.Dim("└─"), st.Dim(item.ManualURL))
	default:
		if item.ManualURL != "" {
			a.outf("    %s %s\n", st.Dim("└─"), st.Dim(item.ManualURL))
		}
	}
}

func formatRerunStatus(item ciRerunResult, lbl i18n.CIRerunLabels, st render.Style) (glyph, tag string) {
	jobSuffix := ""
	if item.JobID > 0 {
		jobSuffix = fmt.Sprintf(" · job %d", item.JobID)
	}
	switch item.Status {
	case rerunStatusTriggered:
		return st.Green("✓"), st.Green(lbl.Triggered + jobSuffix)
	case rerunStatusDryRun:
		return st.Cyan("○"), st.Cyan(lbl.DryRun + jobSuffix)
	case rerunStatusForbidden:
		return st.Yellow("!"), st.Yellow(lbl.Forbidden)
	case rerunStatusError:
		return st.Red("✗"), st.Red(lbl.Failed)
	default:
		return st.Dim("○"), st.Dim(lbl.Skipped)
	}
}
