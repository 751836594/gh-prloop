package prloop

import (
	"context"
	"flag"
	"fmt"

	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
)

const (
	statsProgressBarWidth = 24
	statsTopReposLimit    = 10
)

func (a *app) runStats(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("stats", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := parseSubcommandFlags(fs, args, false); handled {
		return code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	stats, err := svc.GetUserStats(ctx)
	if err != nil {
		a.errf("error fetching stats: %v\n", err)
		return 1
	}
	if *jsonOut {
		return a.writeJSON(stats)
	}

	a.renderStats(stats, render.NewStyleFor(a.stdout, *noColor))
	return 0
}

func (a *app) renderStats(stats github.UserStats, st render.Style) {
	name := stats.Login
	if stats.Name != "" {
		name = fmt.Sprintf("%s (%s)", stats.Login, stats.Name)
	}
	a.outf("%s  %s\n\n", st.Bold("gh-prloop stats"), st.Cyan(name))

	finished := stats.MergedPRs + stats.ClosedPRs
	mergeRate := 0.0
	if finished > 0 {
		mergeRate = float64(stats.MergedPRs) * 100 / float64(finished)
	}
	a.outf("  Total PRs:  %d\n", stats.TotalPRs)
	a.outf("  Merged:     %s (%.1f%% of finalized PRs)\n", st.Green(fmt.Sprintf("%d", stats.MergedPRs)), mergeRate)
	a.outf("  Open:       %s\n", st.Yellow(fmt.Sprintf("%d", stats.OpenPRs)))
	a.outf("  Closed:     %d\n\n", stats.ClosedPRs)

	tier, nextTarget, nextLabel := pullSharkProgress(stats.MergedPRs)
	a.outf("  Pull Shark: %s\n", st.Bold(tier))
	if nextTarget > 0 {
		a.outf("  Next (%s): %s  (%d remaining)\n\n",
			nextLabel, render.ProgressBar(stats.MergedPRs, nextTarget, statsProgressBarWidth), nextTarget-stats.MergedPRs)
	} else {
		a.outf("  %s\n\n", st.Green("Max tier unlocked (x4 Gold)!"))
	}

	if len(stats.RecentRepos) == 0 {
		return
	}
	a.outln(st.Bold("Top Repositories (last 100 merged PRs):"))
	limit := min(statsTopReposLimit, len(stats.RecentRepos))
	for _, r := range stats.RecentRepos[:limit] {
		a.outf("  %-38s  %3d merged  (%d ★)\n", r.Repo, r.Count, r.Stars)
	}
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
