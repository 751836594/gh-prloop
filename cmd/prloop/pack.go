package prloop

import (
	"context"
	"flag"
	"strings"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/pack"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const defaultMaxDiffLines = 400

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
	rawOut := fs.Bool("raw", false, "Output raw unstyled Markdown even in an interactive terminal")
	noColor := fs.Bool("no-color", false, "Disable ANSI terminal styling (outputs raw Markdown)")
	if handled, code := a.parseSubcommandFlags(fs, "pack", args, true); handled {
		return code
	}
	if *maxDiffLines < 0 {
		a.errln("error: --max-diff-lines must be >= 0")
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
	if !*rawOut {
		md = render.Markdown(md, a.style(*noColor))
	}
	a.outstr(md)
	return 0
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
