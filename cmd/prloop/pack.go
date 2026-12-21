package prloop

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"strings"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/pack"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const defaultMaxDiffLines = 400

type packJSONBundle struct {
	PR                  github.PullRequest    `json:"pr"`
	Role                triage.Role           `json:"role"`
	State               string                `json:"state,omitempty"`
	Bucket              triage.Bucket         `json:"bucket"`
	Reason              string                `json:"reason"`
	EffectiveReview     string                `json:"effectiveReview,omitempty"`
	UnaddressedFeedback []triage.HumanEvent   `json:"unaddressedFeedback,omitempty"`
	FailingChecks       []string              `json:"failingChecks,omitempty"`
	Diagnoses           []triage.JobDiagnosis `json:"diagnoses,omitempty"`
	Markdown            string                `json:"markdown"`
}

func (a *app) runPack(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	roleArg := fs.String("role", "author", "Pack perspective: author (default, follow-up bundle) or reviewer (AI code-review bundle with PR description and diff)")
	includeDiff := fs.Bool("diff", false, "Include the unified PR diff in the prompt bundle (lockfiles filtered; defaults to true with --role reviewer)")
	fileFilterArg := fs.String("file", "", "Comma-separated file paths or basenames to include in diff (implies --diff)")
	maxDiffLines := fs.Int("max-diff-lines", defaultMaxDiffLines, "Max diff lines when --diff is set (0 = unlimited)")
	includeCI := fs.Bool("ci", true, "Include extracted error snippets for failing CI jobs")
	includeAnchors := fs.Bool("anchors", true, "Attach matching diff snippets for file:line references in unaddressed comments")
	includeBots := fs.Bool("include-bots", false, "Include automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	copyOut := fs.Bool("copy", false, "Copy canonical raw Markdown (or JSON with --json) to the system clipboard")
	jsonOut := fs.Bool("json", false, "Output structured JSON context bundle including canonical Markdown")
	rawOut := fs.Bool("raw", false, "Output raw unstyled Markdown even in an interactive terminal")
	noColor := fs.Bool("no-color", false, "Disable ANSI terminal styling (outputs raw Markdown)")
	if handled, code := a.parseSubcommandFlags(fs, "pack", args, true); handled {
		return code
	}
	if *maxDiffLines < 0 {
		a.errln("error: --max-diff-lines must be >= 0")
		return 2
	}
	if *rawOut && *jsonOut {
		a.errln("error: --raw cannot be combined with --json")
		return 2
	}
	role, err := triage.ParseRole(*roleArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	svc, ref, code := a.resolvePRArg(ctx, fs.Args(), "usage: gh prloop pack [owner/repo#number|PR-URL] [--role author|reviewer] [--diff] [--file path] [--max-diff-lines=400] [--ci=true]")
	if code != 0 {
		return code
	}

	viewer, pr, err := svc.GetPullRequest(ctx, ref)
	if err != nil {
		a.errf("error fetching %s: %v\n", ref, err)
		return 1
	}

	cfg := a.loadConfig()
	effectiveMaxDiff := *maxDiffLines
	if !flagProvided(fs, "max-diff-lines") && cfg.MaxDiffLines != nil {
		effectiveMaxDiff = *cfg.MaxDiffLines
	}
	fileFilters := cleanTrimmedCSV(*fileFilterArg)
	wantDiff := *includeDiff || len(fileFilters) > 0 || (role == triage.RoleReviewer && !flagProvided(fs, "diff"))

	botFilter := triage.NewBotFilter(*includeBots, mergeBotLists(cfg.IgnoreBots, splitCSV(*extraBots)))
	item := classifyForPack(role, pr, viewer, botFilter)
	opts := a.buildPackOptions(ctx, svc, ref, item, role, *includeCI, wantDiff, *includeAnchors, effectiveMaxDiff, fileFilters)
	md := pack.RenderMarkdown(item, opts)
	return a.emitPackOutput(ctx, cfg, ref, item, opts, md, *jsonOut, *copyOut, *rawOut, *noColor)
}

func (a *app) emitPackOutput(
	ctx context.Context,
	cfg config.Config,
	ref github.PRRef,
	item triage.TriagedPR,
	opts pack.Options,
	md string,
	jsonOut, copyOut, rawOut, noColor bool,
) int {
	bundle := packJSONBundle{
		PR:                  item.PR,
		Role:                opts.Role,
		State:               strings.ToUpper(strings.TrimSpace(item.PR.State)),
		Bucket:              item.Bucket,
		Reason:              item.Reason,
		EffectiveReview:     item.EffectiveReview,
		UnaddressedFeedback: item.UnaddressedFeedback,
		FailingChecks:       item.FailingChecks,
		Diagnoses:           opts.Diagnoses,
		Markdown:            md,
	}
	if copyOut {
		return a.copyPackOutput(ctx, cfg, ref, bundle, md, jsonOut, noColor)
	}
	if jsonOut {
		return a.writeJSON(bundle)
	}
	if !rawOut {
		md = render.Markdown(md, a.style(noColor))
	}
	a.outstr(md)
	return 0
}

func (a *app) copyPackOutput(
	ctx context.Context,
	cfg config.Config,
	ref github.PRRef,
	bundle packJSONBundle,
	md string,
	jsonOut, noColor bool,
) int {
	payload := md
	kind := "Markdown"
	if jsonOut {
		encoded, err := encodeJSONString(bundle)
		if err != nil {
			a.errf("error encoding JSON: %v\n", err)
			return 1
		}
		payload = encoded
		kind = "JSON"
	}
	copyFn := a.copyClipboard
	if copyFn == nil {
		copyFn = writeSystemClipboard
	}
	if err := copyFn(ctx, payload); err != nil {
		a.errf("error copying to clipboard: %v\n", err)
		return 1
	}
	tr, _ := a.resolveLang("", cfg)
	st := a.style(noColor)
	a.outln(st.Green("✓ " + tr.PackCopied(ref.String(), kind, len(payload), estimateTokens(payload))))
	return 0
}

func encodeJSONString(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func classifyForPack(role triage.Role, pr github.PullRequest, viewer string, botFilter *triage.BotFilter) triage.TriagedPR {
	if role == triage.RoleReviewer {
		return triage.ClassifyReviewer(pr, viewer, botFilter)
	}
	return triage.Classify(pr, viewer, botFilter)
}

func cleanTrimmedCSV(raw string) []string {
	parts := splitCSV(raw)
	if len(parts) == 0 {
		return nil
	}
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if s := strings.TrimSpace(p); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func (a *app) buildPackOptions(
	ctx context.Context,
	svc githubService,
	ref github.PRRef,
	item triage.TriagedPR,
	role triage.Role,
	includeCI, includeDiff, includeAnchors bool,
	maxDiffLines int,
	fileFilters []string,
) pack.Options {
	opts := pack.Options{
		Role:           role,
		IncludeDiff:    includeDiff,
		MaxDiffLines:   maxDiffLines,
		FileFilters:    fileFilters,
		DisableAnchors: !includeAnchors,
	}
	if includeCI && len(item.FailingChecks) > 0 {
		opts.Diagnoses = diagnoseFailingChecks(ctx, svc, ref, item.PR)
	}
	needDiff := includeDiff || (includeAnchors && pack.HasCommentAnchors(item.UnaddressedFeedback, item.PR.ChangedFiles))
	if needDiff {
		diffText, err := svc.FetchPRDiff(ctx, ref.Owner, ref.Repo, ref.Number)
		if err != nil {
			a.errf("warning: could not fetch diff: %v\n", err)
		} else {
			opts.DiffText = diffText
		}
	}
	return opts
}
