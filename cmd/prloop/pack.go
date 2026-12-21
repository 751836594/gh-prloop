package prloop

import (
	"context"
	"flag"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/pack"
	"github.com/751836594/gh-prloop/internal/triage"
)

const defaultMaxDiffLines = 400

func (a *app) runPack(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	includeDiff := fs.Bool("diff", false, "Include the unified PR diff in the prompt bundle (lockfiles filtered)")
	maxDiffLines := fs.Int("max-diff-lines", defaultMaxDiffLines, "Max diff lines when --diff is set (0 = unlimited)")
	includeCI := fs.Bool("ci", true, "Include extracted error snippets for failing CI jobs")
	includeBots := fs.Bool("include-bots", false, "Include automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}
	if *maxDiffLines < 0 {
		a.errln("error: --max-diff-lines must be >= 0")
		return 2
	}

	svc, ref, code := a.resolvePRArg(ctx, fs.Args(), "usage: gh prloop pack [owner/repo#number|PR-URL] [--diff] [--max-diff-lines=400] [--ci=true]")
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

	item := triage.Classify(pr, viewer, triage.NewBotFilter(*includeBots, mergeBotLists(cfg.IgnoreBots, splitCSV(*extraBots))))
	opts := a.buildPackOptions(ctx, svc, ref, item, *includeCI, *includeDiff, effectiveMaxDiff)
	a.outstr(pack.RenderMarkdown(item, opts))
	return 0
}

func (a *app) buildPackOptions(
	ctx context.Context,
	svc githubService,
	ref github.PRRef,
	item triage.TriagedPR,
	includeCI, includeDiff bool,
	maxDiffLines int,
) pack.Options {
	opts := pack.Options{
		IncludeDiff:  includeDiff,
		MaxDiffLines: maxDiffLines,
	}
	if includeCI && len(item.FailingChecks) > 0 {
		opts.Diagnoses = diagnoseFailingChecks(ctx, svc, ref, item.PR)
	}
	if includeDiff {
		diffText, err := svc.FetchPRDiff(ctx, ref.Owner, ref.Repo, ref.Number)
		if err != nil {
			a.errf("warning: could not fetch diff: %v\n", err)
		} else {
			opts.DiffText = diffText
		}
	}
	return opts
}
