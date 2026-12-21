package prloop

import (
	"context"
	"flag"
	"strings"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/pack"
	"github.com/751836594/gh-prloop/internal/triage"
)

const defaultMaxDiffLines = 400

func (a *app) runPack(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	includeDiff := fs.Bool("diff", false, "Include the unified PR diff in the prompt bundle (lockfiles filtered)")
	fileFilterArg := fs.String("file", "", "Comma-separated file paths or basenames to include in diff (implies --diff)")
	maxDiffLines := fs.Int("max-diff-lines", defaultMaxDiffLines, "Max diff lines when --diff is set (0 = unlimited)")
	includeCI := fs.Bool("ci", true, "Include extracted error snippets for failing CI jobs")
	includeAnchors := fs.Bool("anchors", true, "Attach matching diff snippets for file:line references in unaddressed comments")
	includeBots := fs.Bool("include-bots", false, "Include automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}
	if *maxDiffLines < 0 {
		a.errln("error: --max-diff-lines must be >= 0")
		return 2
	}

	svc, ref, code := a.resolvePRArg(ctx, fs.Args(), "usage: gh prloop pack [owner/repo#number|PR-URL] [--diff] [--file path] [--max-diff-lines=400] [--ci=true]")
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
	wantDiff := *includeDiff || len(fileFilters) > 0

	item := triage.Classify(pr, viewer, triage.NewBotFilter(*includeBots, mergeBotLists(cfg.IgnoreBots, splitCSV(*extraBots))))
	opts := a.buildPackOptions(ctx, svc, ref, item, *includeCI, wantDiff, *includeAnchors, effectiveMaxDiff, fileFilters)
	a.outstr(pack.RenderMarkdown(item, opts))
	return 0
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
	includeCI, includeDiff, includeAnchors bool,
	maxDiffLines int,
	fileFilters []string,
) pack.Options {
	opts := pack.Options{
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
