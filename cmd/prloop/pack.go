package prloop

import (
	"context"
	"flag"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/pack"
	"github.com/751836594/gh-prloop/internal/triage"
)

func (a *app) runPack(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	includeDiff := fs.Bool("diff", false, "Include the full unified PR diff in the prompt bundle")
	includeCI := fs.Bool("ci", true, "Include extracted error snippets for failing CI jobs")
	includeBots := fs.Bool("include-bots", false, "Include automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}
	if fs.NArg() != 1 {
		a.errln("usage: gh prloop pack <owner/repo#number|PR-URL> [--diff] [--ci=true]")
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

	viewer, pr, err := svc.GetPullRequest(ctx, ref)
	if err != nil {
		a.errf("error fetching %s: %v\n", ref, err)
		return 1
	}

	item := triage.Classify(pr, viewer, triage.NewBotFilter(*includeBots, splitCSV(*extraBots)))
	opts := a.buildPackOptions(ctx, svc, ref, item, *includeCI, *includeDiff)
	a.outstr(pack.RenderMarkdown(item, opts))
	return 0
}

func (a *app) buildPackOptions(
	ctx context.Context,
	svc githubService,
	ref github.PRRef,
	item triage.TriagedPR,
	includeCI, includeDiff bool,
) pack.Options {
	opts := pack.Options{IncludeDiff: includeDiff}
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
