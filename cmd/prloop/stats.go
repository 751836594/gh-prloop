package prloop

import (
	"context"
	"flag"
	"fmt"

	"github.com/junwen-lu/gh-prloop/internal/i18n"
	"github.com/junwen-lu/gh-prloop/internal/render"
	"github.com/junwen-lu/gh-prloop/internal/review"
)

const (
	statsProgressBarWidth = 24
	statsTopReposLimit    = 10
	statsRepoBarWidth     = 16
)

func (a *app) runStats(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	platformFlag := fs.String("platform", "", "Stats platform: github (default), gitlab, or auto")
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := a.parseSubcommandFlags(fs, "stats", args, false); handled {
		return code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q\n", fs.Arg(0))
		return 2
	}
	explicit, err := parsePlatformFlag(fs, *platformFlag)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	cfg, err := a.readConfig()
	if err != nil && explicit != platformGitHub {
		a.errln("error: cannot select a platform without a readable config")
		return 1
	}
	platform, err := resolvePlatform(ctx, explicit, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	tr, code := a.resolveLang(*langFlag, cfg)
	if code != 0 {
		return code
	}
	tr.GitLab = platform == review.GitLab

	stats, code := a.fetchStats(ctx, platform, cfg.GitLabHost)
	if code != 0 {
		return code
	}
	if *jsonOut {
		if tr.GitLab {
			return a.writeJSON(struct {
				review.UserStats
				Platform string `json:"platform"`
			}{UserStats: stats, Platform: review.GitLab})
		}
		return a.writeJSON(stats)
	}

	a.renderStats(stats, render.NewStyleFor(a.stdout, *noColor), tr)
	return 0
}

func (a *app) fetchStats(ctx context.Context, platform, host string) (stats review.UserStats, code int) {
	var err error
	if platform == review.GitLab {
		stats, err = a.gitlabStats(ctx, host)
	} else {
		var svc githubService
		svc, err = a.service(ctx)
		if err != nil {
			a.errf("error: %v\n", err)
			return review.UserStats{}, 1
		}
		stats, err = svc.GetUserStats(ctx)
	}
	if err != nil {
		a.errf("error fetching stats: %v\n", err)
		return review.UserStats{}, 1
	}
	return stats, 0
}

func (a *app) renderStats(stats review.UserStats, st render.Style, tr i18n.Bundle) {
	lbl := tr.Stats()
	name := stats.Login
	if stats.Name != "" {
		name = fmt.Sprintf("%s (%s)", stats.Login, stats.Name)
	}

	finished := stats.MergedPRs + stats.ClosedPRs
	mergeRate := 0.0
	if finished > 0 {
		mergeRate = float64(stats.MergedPRs) * 100 / float64(finished)
	}
	summaryLine := fmt.Sprintf("%s %s  ·  %s %s %s  ·  %s %s  ·  %s %d",
		st.Dim(lbl.Total), st.Bold(fmt.Sprintf("%d", stats.TotalPRs)),
		st.Dim(lbl.Merged), st.Green(fmt.Sprintf("%d", stats.MergedPRs)),
		st.Dim("("+fmt.Sprintf(lbl.MergedRateFmt, mergeRate)+")"),
		st.Dim(lbl.Open), st.Yellow(fmt.Sprintf("%d", stats.OpenPRs)),
		st.Dim(lbl.Closed), stats.ClosedPRs,
	)
	ruleWidth := render.CardWidth("gh-prloop stats", name, []string{summaryLine})
	a.outstr(render.HeaderCardLines(st, "gh-prloop stats", name, []string{summaryLine}))
	a.outln()

	if !tr.GitLab {
		a.renderPullShark(stats.MergedPRs, st, lbl, ruleWidth)
	}
	if len(stats.RecentRepos) == 0 {
		return
	}
	a.outln(render.SectionDividerWidth(st, st.Bold("● "+lbl.TopReposHeader), lbl.TopReposSub, ruleWidth))
	a.outln()
	limit := min(statsTopReposLimit, len(stats.RecentRepos))
	top := stats.RecentRepos[:limit]
	repoW, maxCount, starW := 0, 0, 0
	for _, r := range top {
		repoW = max(repoW, render.DisplayWidth(r.Repo))
		maxCount = max(maxCount, r.Count)
		starW = max(starW, len(render.FormatIntCommas(r.Stars)))
	}
	for _, r := range top {
		bar := render.InlineBar(r.Count, maxCount, statsRepoBarWidth, st)
		stars := render.PadLeft(render.FormatIntCommas(r.Stars), starW)
		a.outf("  %s  %3d %s  %s  %s\n",
			render.PadRight(r.Repo, repoW),
			r.Count,
			st.Dim(lbl.MergedUnit),
			bar,
			st.Dim(stars+" ★"),
		)
	}
}

func (a *app) renderPullShark(merged int, st render.Style, lbl i18n.StatsLabels, ruleWidth int) {
	a.outln(render.SectionDividerWidth(st, st.Cyan("● "+lbl.PullSharkHeader), "", ruleWidth))
	a.outln()
	tier, nextTarget, nextLabel := pullSharkProgress(merged)
	labelW := max(render.DisplayWidth(lbl.CurrentTier), render.DisplayWidth(lbl.NextTier))
	a.outf("  %s  %s\n", st.Dim(render.PadRight(lbl.CurrentTier, labelW)), st.Bold(tier))
	if nextTarget == 0 {
		a.outf("  %s\n\n", st.Green("✓ "+lbl.MaxTierUnlocked))
		return
	}
	rem := fmt.Sprintf(lbl.RemainingFmt, nextTarget-merged)
	a.outf("  %s  %s  %s  %s\n\n",
		st.Dim(render.PadRight(lbl.NextTier, labelW)),
		st.Bold(nextLabel),
		render.ProgressBar(merged, nextTarget, statsProgressBarWidth),
		st.Dim("("+rem+")"),
	)
}

func pullSharkProgress(merged int) (current string, nextTarget int, nextLabel string) {
	switch {
	case merged >= 1024:
		return "x4 Gold (1024+)", 0, ""
	case merged >= 128:
		return "x3 Silver (128+)", 1024, "x4 Gold"
	case merged >= 16:
		return "x2 Bronze (16+)", 128, "x3 Silver"
	case merged >= 2:
		return "x1 Base (2+)", 16, "x2 Bronze"
	default:
		return "Locked", 2, "x1 Base"
	}
}
