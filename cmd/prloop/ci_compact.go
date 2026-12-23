package prloop

import (
	"slices"

	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const ciDiagnosisIncomplete = "ci_diagnostics_incomplete"

type ciCompactReport struct {
	summarySource
	CheckedScope inboxScope              `json:"checkedScope"`
	Items        []ciCompactItem         `json:"items"`
	Groups       []triage.CIFailureGroup `json:"groups"`
	Warnings     []string                `json:"warnings"`
}

type ciCompactItem struct {
	changeSummary
	Diagnoses []triage.JobDiagnosis `json:"diagnoses"`
	Error     string                `json:"error,omitempty"`
}

func ciChangeScope(results []ciPRResult) inboxScope {
	fetched := 0
	for i := range results {
		if results[i].compactItem != nil {
			fetched++
		}
	}
	return inboxScope{
		Source: "change", Role: triage.RoleAuthor, Buckets: []triage.Bucket{},
		Fetched: fetched, Matched: fetched,
	}
}

func (r *ciPRResult) setCompactItem(viewer string, t *triage.TriagedPR) {
	item := summarizeContext(t, triage.RoleAuthor)
	if item.FeedbackCount > 0 {
		item.LatestFeedback = t.LatestFeedback()
	}
	// Group members and items use the same reference, including for fetch errors.
	item.Ref = r.PR
	r.viewer, r.compactItem = viewer, &item
	r.warnings = appendCoverageWarnings(r.warnings, &t.PR)
}

func (a *app) writeCompactCI(source summarySource, scope inboxScope, results []ciPRResult, warnings ...string) int {
	scope.Returned = len(results)
	report := ciCompactReport{
		summarySource: source, CheckedScope: scope, Items: make([]ciCompactItem, len(results)),
		Groups: compactCIGroups(results), Warnings: append([]string{}, warnings...),
	}
	for i := range results {
		r := &results[i]
		if report.Viewer == "" {
			report.Viewer = r.viewer
		}
		item := ciCompactItem{changeSummary: changeSummary{Ref: r.PR}, Diagnoses: compactDiagnoses(r.Diagnoses)}
		if r.compactItem != nil {
			item.changeSummary = *r.compactItem
		}
		if r.Error != "" {
			item.Error = triage.CompactCIText(r.Error)
			report.warn(ciDiagnosisIncomplete)
		}
		for _, warning := range r.warnings {
			report.warn(warning)
		}
		report.Items[i] = item
	}
	if code := a.writeJSONLine(report); code != 0 {
		return code
	}
	if hasBatchCIErrors(results) {
		return 1
	}
	return 0
}

func (report *ciCompactReport) warn(code string) {
	if !slices.Contains(report.Warnings, code) {
		report.Warnings = append(report.Warnings, code)
	}
}

func compactCIGroups(results []ciPRResult) []triage.CIFailureGroup {
	groups := buildCIGroups(results)
	if groups == nil {
		return []triage.CIFailureGroup{}
	}
	// Group the full diagnoses before shortening visible log evidence.
	for i := range groups {
		group := &groups[i]
		group.Signature = triage.CompactCIText(group.Signature)
		group.Reason = triage.CompactCIText(group.Reason)
		for j := range group.Items {
			group.Items[j].Review = ""
		}
	}
	return groups
}
