package prloop

import (
	"context"
	"flag"
	"slices"
	"strings"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/pack"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	defaultMaxDiffLines = 400
	packUsage           = "usage: gh prloop pack [owner/repo#number|group/project!number|URL] [flags]"
)

type packJSONBundle struct {
	Platform            string                `json:"platform,omitempty"`
	Warnings            []string              `json:"warnings,omitempty"`
	PR                  review.Change         `json:"pr"`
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

type packFlags struct {
	args                              []string
	platform                          string
	cfg                               config.Config
	filter                            *triage.BotFilter
	opts                              pack.Options
	includeCI                         bool
	jsonOut, copyOut, rawOut, noColor bool
	compact                           bool
}

func (a *app) runPack(ctx context.Context, args []string) int {
	flags, handled, code := a.parsePackFlags(args)
	if handled {
		return code
	}
	var projects map[string]string
	if len(flags.args) == 0 && flags.platform != platformGitHub {
		flags.platform, projects, code = a.branchPlatform(ctx, flags.platform, flags.cfg)
		if code != 0 {
			return code
		}
	}
	if flags.platform == review.GitLab {
		return a.packGitLab(ctx, flags, projects)
	}
	return a.packGitHub(ctx, flags)
}

func (a *app) parsePackFlags(args []string) (f packFlags, handled bool, exitCode int) {
	fs := flag.NewFlagSet("pack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	platform := fs.String("platform", "", "Platform: github, gitlab, or auto")
	roleArg := fs.String("role", "author", "Pack perspective: author (default) or reviewer")
	includeDiff := fs.Bool("diff", false, "Include the unified diff (defaults to true with --role reviewer)")
	fileFilterArg := fs.String("file", "", "Comma-separated file paths or basenames to include in diff (implies --diff)")
	fs.IntVar(&f.opts.MaxDiffLines, "max-diff-lines", defaultMaxDiffLines, "Max diff lines when --diff is set (0 = unlimited)")
	fs.BoolVar(&f.includeCI, "ci", true, "Include CI diagnostics and available pipeline links")
	includeAnchors := fs.Bool("anchors", true, "Attach matching diff snippets to unaddressed comments")
	includeBots := fs.Bool("include-bots", false, "Include automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	fs.BoolVar(&f.copyOut, "copy", false, "Copy canonical raw Markdown (or JSON with --json) to the system clipboard")
	fs.BoolVar(&f.jsonOut, "json", false, "Output structured JSON context bundle including canonical Markdown")
	fs.BoolVar(&f.compact, "compact", false, "Output a single-line JSON summary (requires --json)")
	fs.BoolVar(&f.rawOut, "raw", false, "Output raw unstyled Markdown even in an interactive terminal")
	fs.BoolVar(&f.noColor, "no-color", false, "Disable ANSI terminal styling (outputs raw Markdown)")
	if h, code := a.parseSubcommandFlags(fs, "pack", args, true); h {
		return f, true, code
	}
	if msg := packFlagError(fs, f, *platform, *includeAnchors); msg != "" {
		a.errln(msg)
		return f, true, 2
	}
	role, err := triage.ParseRole(*roleArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return f, true, 2
	}
	f.args = fs.Args()
	var configErr error
	f.cfg, configErr = a.readConfig()
	f.platform, err = selectPlatform(*platform, referencePlatform(fs.Arg(0)), f.cfg.DefaultPlatform)
	if err != nil {
		a.errf("error: %v\n", err)
		return f, true, 2
	}
	if configErr != nil && f.platform != platformGitHub {
		a.errln("error: cannot select a platform without a readable config")
		return f, true, 1
	}
	if f.compact && configErr != nil {
		f.opts.Warnings = append(f.opts.Warnings, "config_unavailable")
	}
	if !flagProvided(fs, "max-diff-lines") && f.cfg.MaxDiffLines != nil {
		f.opts.MaxDiffLines = *f.cfg.MaxDiffLines
	}
	f.opts.Role = role
	f.opts.DisableAnchors = f.compact || !*includeAnchors
	f.opts.FileFilters = cleanTrimmedCSV(*fileFilterArg)
	defaultDiff := !f.compact && role == triage.RoleReviewer && !flagProvided(fs, "diff")
	f.opts.IncludeDiff = *includeDiff || len(f.opts.FileFilters) > 0 || defaultDiff
	f.filter = triage.NewBotFilter(*includeBots, mergeBotLists(f.cfg.IgnoreBots, splitCSV(*extraBots)))
	return f, false, 0
}

func packFlagError(fs *flag.FlagSet, f packFlags, platform string, anchors bool) string {
	switch {
	case fs.NArg() > 1:
		return packUsage
	case f.opts.MaxDiffLines < 0:
		return "error: --max-diff-lines must be >= 0"
	case f.rawOut && f.jsonOut:
		return "error: --raw cannot be combined with --json"
	case f.compact && !f.jsonOut:
		return "error: --compact requires --json"
	case f.compact && anchors && flagProvided(fs, "anchors"):
		return "error: --anchors=true cannot be combined with --compact"
	case flagProvided(fs, "platform") && strings.TrimSpace(platform) == "":
		return "error: invalid --platform (expected github, gitlab, or auto)"
	}
	return ""
}

func (f *packFlags) needsDiff(item *triage.TriagedPR) bool {
	return f.opts.IncludeDiff || (!f.opts.DisableAnchors && pack.HasCommentAnchors(f.opts.Feedback(item), &item.PR))
}

func (a *app) packGitHub(ctx context.Context, f packFlags) int {
	svc, ref, code := a.resolvePRArg(ctx, f.args, packUsage)
	if code != 0 {
		return code
	}
	viewer, pr, err := fetchPRContext(ctx, svc, ref, f.compact)
	if err != nil {
		a.errf("error fetching %s: %v\n", ref, err)
		return 1
	}
	item := f.classifyForPack(pr, viewer)
	if f.includeCI {
		var incomplete bool
		f.opts.Diagnoses, incomplete = diagnoseFailingChecks(ctx, svc, ref, pr)
		if f.compact && incomplete {
			f.opts.Warnings = append(f.opts.Warnings, ciDiagnosisIncomplete)
		}
	}
	if f.needsDiff(&item) {
		diffText, err := svc.FetchPRDiff(ctx, ref.Owner, ref.Repo, ref.Number)
		switch {
		case err == nil:
			f.opts.DiffText = diffText
		case f.compact:
			f.opts.Warnings = append(f.opts.Warnings, "diff_unavailable")
		default:
			a.errf("warning: could not fetch diff: %v\n", err)
		}
	}
	return a.emitPackOutput(ctx, ref.String(), viewer, item, f)
}

func (a *app) emitPackOutput(ctx context.Context, ref, viewer string, item triage.TriagedPR, f packFlags) int {
	if f.compact {
		return a.emitCompactPack(ctx, ref, viewer, &item, f)
	}
	md := pack.RenderMarkdown(item, f.opts)
	bundle := packJSONBundle{
		Platform:            item.Platform,
		Warnings:            slices.Concat(f.opts.FileWarnings, f.opts.Warnings),
		PR:                  item.PR,
		Role:                f.opts.Role,
		State:               strings.ToUpper(strings.TrimSpace(item.PR.State)),
		Bucket:              item.Bucket,
		Reason:              item.Reason,
		EffectiveReview:     item.EffectiveReview,
		UnaddressedFeedback: item.UnaddressedFeedback,
		FailingChecks:       item.FailingChecks,
		Diagnoses:           f.opts.Diagnoses,
		Markdown:            md,
	}
	if f.copyOut {
		return a.copyPackOutput(ctx, ref, md, bundle, f)
	}
	if f.jsonOut {
		return a.writeJSON(bundle)
	}
	if !f.rawOut {
		md = render.Markdown(md, a.style(f.noColor))
	}
	a.outstr(md)
	return 0
}

func (a *app) copyPackOutput(ctx context.Context, ref, payload string, bundle any, f packFlags) int {
	kind := "Markdown"
	if f.jsonOut {
		indent := "  "
		if f.compact {
			indent = ""
		}
		var buf strings.Builder
		if err := encodeJSONTo(&buf, bundle, indent); err != nil {
			a.errf("error encoding JSON: %v\n", err)
			return 1
		}
		payload = buf.String()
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
	tr, _ := a.resolveLang("", f.cfg)
	st := a.style(f.noColor)
	a.outln(st.Green("✓ " + tr.PackCopied(ref, kind, len(payload), estimateTokens(payload))))
	return 0
}

func (f *packFlags) classifyForPack(pr review.Change, viewer string) triage.TriagedPR {
	if f.opts.Role != triage.RoleReviewer {
		return classifyAuthor(pr, viewer, f.filter, f.compact)
	}
	if pr.Platform == review.GitLab {
		item, discussion := triage.ClassifyReviewerWithDiscussion(pr, viewer, f.filter)
		f.opts.Discussion = discussion
		return item
	}
	return triage.ClassifyReviewer(pr, viewer, f.filter)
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
