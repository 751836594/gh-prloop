package prloop

import (
	"cmp"
	"context"
	"flag"
	"strconv"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/i18n"
	"github.com/junwen-lu/gh-prloop/internal/render"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const statusUsage = "usage: gh prloop status [owner/repo#123 | 'group/project!123' | URL] [flags]"

type statusResult struct {
	summarySource
	CheckedScope map[string]string `json:"checkedScope"`
	Items        []statusItem      `json:"items"`
	Warnings     []string          `json:"warnings"`
}

type statusItem struct {
	Ref                string                 `json:"ref"`
	Author             string                 `json:"author,omitempty"`
	Title              string                 `json:"title"`
	URL                string                 `json:"url"`
	State              string                 `json:"state"`
	IsDraft            bool                   `json:"isDraft"`
	UpdatedAt          *time.Time             `json:"updatedAt,omitempty"`
	MergedAt           *time.Time             `json:"mergedAt,omitempty"`
	ClosedAt           *time.Time             `json:"closedAt,omitempty"`
	MergedBy           string                 `json:"mergedBy,omitempty"`
	HeadSHA            string                 `json:"headSha"`
	ReviewDecision     string                 `json:"reviewDecision"`
	EffectiveReview    string                 `json:"effectiveReview"`
	ChangesRequestedAt *time.Time             `json:"changesRequestedAt,omitempty"`
	CIState            string                 `json:"ciState"`
	FailingChecks      []string               `json:"failingChecks,omitempty"`
	Mergeable          string                 `json:"mergeable"`
	Bucket             triage.Bucket          `json:"bucket,omitempty"`
	NextAction         string                 `json:"nextAction,omitempty"`
	FeedbackTimeline   []triage.ProgressEvent `json:"feedbackTimeline,omitempty"`
}

func (a *app) runStatus(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	platformFlag := fs.String("platform", "", "Platform: github, gitlab, or auto")
	roleFlag := fs.String("role", "author", "Perspective: author or reviewer")
	lang := fs.String("lang", "", "Output language (en, zh, auto)")
	timeline := fs.Bool("timeline", false, "Include recent review activity")
	jsonOut := fs.Bool("json", false, "Output concise JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := a.parseSubcommandFlags(fs, "status", args, true); handled {
		return code
	}
	if fs.NArg() > 1 {
		a.errln(statusUsage)
		return 2
	}
	explicit, err := parsePlatformFlag(fs, *platformFlag)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	role, err := triage.ParseRole(*roleFlag)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	cfg, configErr := a.readConfig()
	platform, err := selectPlatform(explicit, referencePlatform(fs.Arg(0)), cfg.DefaultPlatform)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	if configErr != nil && platform != platformGitHub {
		a.errln("error: cannot select a platform without a readable config")
		return 1
	}
	tr, code := a.resolveLang(*lang, cfg)
	if code != 0 {
		return code
	}
	filter := triage.NewBotFilter(false, cfg.IgnoreBots)
	viewer, pr, code := a.fetchStatus(ctx, fs.Args(), platform, cfg, filter, *timeline)
	if code != 0 {
		return code
	}
	result := changeStatus(pr, viewer, cfg.GitLabHost, role, filter, *timeline)
	if *jsonOut {
		if configErr != nil {
			result.Warnings = append(result.Warnings, "config_unavailable")
		}
		return a.writeJSONLine(result)
	}
	a.renderStatus(result, tr, a.style(*noColor))
	return 0
}

func (a *app) fetchStatus(ctx context.Context, args []string, platform string, cfg config.Config,
	filter *triage.BotFilter, timeline bool,
) (viewer string, pr review.Change, code int) {
	var projects map[string]string
	if len(args) == 0 && platform != platformGitHub {
		platform, projects, code = a.branchPlatform(ctx, platform, cfg)
		if code != 0 {
			return "", pr, code
		}
	}
	var err error
	if platform == review.GitLab {
		svc, ref, exit := a.resolveMRArg(ctx, args, cfg, filter, projects)
		if exit != 0 {
			return "", pr, exit
		}
		viewer, pr, err = svc.GetMergeRequestStatus(ctx, ref, timeline)
	} else {
		svc, ref, exit := a.resolvePRArg(ctx, args, statusUsage)
		if exit != 0 {
			return "", pr, exit
		}
		viewer, pr, err = svc.GetPullRequestStatus(ctx, ref, timeline)
	}
	if err != nil {
		a.errf("error fetching status: %v\n", err)
		return "", pr, 1
	}
	return viewer, pr, 0
}

func classifyStatus(pr review.Change, viewer string, role triage.Role, filter *triage.BotFilter) triage.TriagedPR {
	if role == triage.RoleReviewer {
		return triage.ClassifyReviewer(pr, viewer, filter)
	}
	// Follow the actual author even when a reviewer is looking up the change in default author mode.
	return triage.Classify(pr, pr.Author, filter)
}

func changeStatus(pr review.Change, viewer, gitlabHost string, role triage.Role, filter *triage.BotFilter, timeline bool) statusResult {
	res := statusResult{
		summarySource: newSummarySource(pr.Platform, gitlabHost, viewer),
		CheckedScope:  map[string]string{"source": "change"}, Warnings: []string{},
	}
	t := classifyStatus(pr, viewer, role, filter)
	item := statusItem{
		Ref: pr.Ref(), Author: pr.Author, Title: pr.Title, URL: pr.URL, State: pr.State, IsDraft: pr.IsDraft, HeadSHA: pr.HeadSHA,
		ReviewDecision: pr.ReviewDecision, EffectiveReview: t.EffectiveReview, CIState: pr.CIState,
		FailingChecks: t.FailingChecks, Mergeable: pr.Mergeable, NextAction: t.StatusAction(role, timeline),
	}
	if !pr.UpdatedAt.IsZero() {
		item.UpdatedAt = &pr.UpdatedAt
	}
	switch pr.TerminalState() {
	case "MERGED":
		item.MergedAt, item.MergedBy = pr.MergedAt, pr.MergedBy
		if item.MergedAt == nil {
			res.Warnings = append(res.Warnings, "merge_time_unavailable")
		}
	case "CLOSED":
		item.ClosedAt = pr.ClosedAt
		if item.ClosedAt == nil {
			res.Warnings = append(res.Warnings, "close_time_unavailable")
		}
	case "":
		if at := t.ChangesRequestedAt; !at.IsZero() {
			item.ChangesRequestedAt = &at
		}
		if timeline {
			item.Bucket = t.Bucket
		}
	}
	incomplete := pr.HistoryTruncated
	if timeline || role == triage.RoleReviewer {
		res.CheckedScope["role"] = string(role)
	}
	if timeline {
		item.FeedbackTimeline, incomplete = triage.FeedbackTimeline(&t, filter)
	}
	if incomplete {
		res.Warnings = append(res.Warnings, "history_incomplete")
	}
	if pr.ChecksTruncated {
		res.Warnings = append(res.Warnings, "checks_incomplete")
	}
	res.Items = []statusItem{item}
	return res
}

func statusActionLabel(tr i18n.Bundle, action string) string {
	if action == "review" {
		return tr.StatusLabel("review_change")
	}
	return tr.StatusLabel(action)
}

func (a *app) renderStatus(res statusResult, tr i18n.Bundle, st render.Style) {
	item := res.Items[0]
	a.outf("%s  %s  %s\n", st.Bold(item.Ref), tr.PRStateLabel(item.State), render.StripANSI(item.Title))
	a.outln(item.URL)
	if item.IsDraft && item.State == "OPEN" {
		a.outln(tr.StatusLabel("draft"))
	}
	if at := cmp.Or(item.MergedAt, item.ClosedAt); at != nil {
		a.outln(strings.TrimSpace(at.UTC().Format(time.RFC3339) + " " + item.MergedBy))
	}
	reviewLabel := tr.ReviewLabel(item.EffectiveReview)
	if item.ReviewDecision == "" && item.ChangesRequestedAt != nil {
		reviewLabel = tr.StatusLabel("individual_request") + " " + item.ChangesRequestedAt.UTC().Format(time.RFC3339)
	}
	a.outf("%s %s · CI %s", tr.StatusLabel("review"), reviewLabel, item.CIState)
	if item.State == "OPEN" {
		a.outf(" · %s", item.Mergeable)
	}
	a.outln()
	if len(item.FailingChecks) > 0 {
		a.outln(render.StripANSI(strings.Join(item.FailingChecks, ", ")))
	}
	if item.NextAction != "" && item.NextAction != "none" {
		a.outln(statusActionLabel(tr, item.NextAction))
	}
	for _, e := range item.FeedbackTimeline {
		a.renderProgressEvent(e, tr, st)
	}
	for _, code := range res.Warnings {
		a.outln(st.Yellow(tr.StatusLabel(code)))
	}
}

func (a *app) renderProgressEvent(e triage.ProgressEvent, tr i18n.Bundle, st render.Style) {
	label := cmp.Or(e.State, tr.StatusLabel(e.Kind))
	if e.Resolved != nil && *e.Resolved {
		label += " · " + tr.StatusLabel("resolved")
	}
	if e.Outdated != nil && *e.Outdated {
		label += " · " + tr.StatusLabel("outdated")
	}
	path := e.Path
	if path != "" && e.Line != nil {
		path += ":" + strconv.Itoa(*e.Line)
	}
	text := render.StripANSI(e.Author + " " + e.SHA + " " + path + " " + e.Excerpt)
	if e.Truncated {
		text += "…"
	}
	a.outf("%s  %s  %s\n", st.Dim(e.At.UTC().Format(time.RFC3339)), label, strings.Join(strings.Fields(text), " "))
}
