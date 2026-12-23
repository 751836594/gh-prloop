package prloop

import (
	"context"
	"slices"

	"github.com/junwen-lu/gh-prloop/internal/pack"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const (
	maxPackFiles    = 12
	maxPackFeedback = 8
)

type packSummary struct {
	summarySource
	CheckedScope packScope  `json:"checkedScope"`
	Items        []packItem `json:"items"`
	Warnings     []string   `json:"warnings"`
}

type packScope struct {
	Source          string      `json:"source"`
	Role            triage.Role `json:"role"`
	CI              bool        `json:"ci"`
	Diff            bool        `json:"diff"`
	FileFilters     []string    `json:"fileFilters,omitempty"`
	MaxDiffLines    *int        `json:"maxDiffLines,omitempty"`
	IncludeBots     bool        `json:"includeBots,omitempty"`
	CustomBotFilter bool        `json:"customBotFilter,omitempty"`
}

type packItem struct {
	changeSummary
	ChangedFiles      []string              `json:"changedFiles"`
	ChangedFilesTotal int                   `json:"changedFilesTotal"`
	Feedback          []packFeedbackItem    `json:"feedback"`
	Diagnoses         []triage.JobDiagnosis `json:"diagnoses,omitempty"`
	PipelineURL       string                `json:"pipelineUrl,omitempty"`
	Diff              string                `json:"diff,omitempty"`
}

type packFeedbackItem struct {
	triage.ProgressEvent
	Unaddressed bool `json:"unaddressed"`
}

func (a *app) emitCompactPack(ctx context.Context, ref, viewer string, t *triage.TriagedPR, f packFlags) int {
	result := summarizePack(t, viewer, f)
	if f.copyOut {
		return a.copyPackOutput(ctx, ref, "", result, f)
	}
	return a.writeJSONLine(result)
}

func summarizePack(t *triage.TriagedPR, viewer string, f packFlags) packSummary {
	opts := f.opts
	scope := packScope{
		Source: "change", Role: opts.Role, CI: f.includeCI, Diff: opts.IncludeDiff, FileFilters: opts.FileFilters,
		IncludeBots: f.filter.IncludeBots, CustomBotFilter: !f.filter.IncludeBots && len(f.filter.ExtraBots) > 0,
	}
	item := packItem{changeSummary: summarizeContext(t, opts.Role), PipelineURL: t.PR.PipelineURL}
	item.ChangedFiles, item.ChangedFilesTotal = compactPackFiles(&t.PR)
	item.Diagnoses = compactDiagnoses(opts.Diagnoses)
	warnings := packSummaryWarnings(&t.PR, item.ChangedFilesTotal, opts)
	var feedbackWarnings []string
	item.Feedback, feedbackWarnings = compactPackFeedback(t, opts)
	warnings = append(warnings, feedbackWarnings...)
	if opts.IncludeDiff {
		scope.MaxDiffLines = &opts.MaxDiffLines
		var diffWarnings []string
		item.Diff, diffWarnings = pack.FilterDiff(opts)
		warnings = append(warnings, diffWarnings...)
	}
	return packSummary{
		summarySource: newSummarySource(t.PR.Platform, f.cfg.GitLabHost, viewer),
		CheckedScope:  scope, Items: []packItem{item}, Warnings: warnings,
	}
}

func compactPackFiles(pr *review.Change) (paths []string, total int) {
	if n := len(pr.ChangedFiles); n > 0 {
		return pr.ChangedFiles[:min(maxPackFiles, n)], max(pr.ChangedFilesTotal, n)
	}
	total = len(pr.FileStats)
	paths = make([]string, min(maxPackFiles, total))
	for i := range paths {
		paths[i] = pr.FileStats[i].Path
	}
	return paths, max(pr.ChangedFilesTotal, total)
}

func compactPackFeedback(t *triage.TriagedPR, opts pack.Options) (feedback []packFeedbackItem, warnings []string) {
	events := opts.Feedback(t)
	n := min(len(events), maxPackFeedback)
	shown := events[len(events)-n:]
	open := t.PR.TerminalState() == ""
	pending := t.UnaddressedFeedback
	// Discussion and pending replies are chronological. A displaced reply
	// predates the preview, so it can take the oldest slot without sorting.
	if open && opts.Discussion != nil && len(events) > n && len(pending) > 0 {
		latest := pending[len(pending)-1]
		if !slices.Contains(shown, latest) {
			shown = append([]triage.HumanEvent{latest}, shown[1:]...)
		}
	}
	feedback = make([]packFeedbackItem, n)
	excerptsTruncated := false
	for i, ev := range shown {
		evidence := ev.ProgressEvent()
		feedback[i] = packFeedbackItem{
			ProgressEvent: evidence,
			Unaddressed:   open && (opts.Discussion == nil || slices.Contains(pending, ev)),
		}
		excerptsTruncated = excerptsTruncated || evidence.Truncated
	}
	if len(events) > n {
		warnings = append(warnings, "feedback_truncated")
	}
	if excerptsTruncated {
		warnings = append(warnings, "feedback_excerpt_truncated")
	}
	return feedback, warnings
}

func packSummaryWarnings(pr *review.Change, files int, opts pack.Options) []string {
	warnings := append([]string{}, opts.Warnings...)
	if len(opts.FileWarnings) > 0 {
		warnings = append(warnings, "diff_incomplete")
	}
	warnings = appendCoverageWarnings(warnings, pr)
	if files > maxPackFiles {
		warnings = append(warnings, "changed_files_truncated")
	}
	return warnings
}
