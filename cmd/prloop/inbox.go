package prloop

import (
	"context"
	"flag"
	"fmt"
	"strings"

	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

func (a *app) runInbox(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	repoFilter := fs.String("repo", "", "Filter to a single repository (owner/repo)")
	limit := fs.Int("limit", 0, "Max open PRs to fetch (0 = all)")
	showAll := fs.Bool("all", false, "Show all buckets (default shows actionable + approved-with-CI-fail)")
	includeBots := fs.Bool("include-bots", false, "Do not filter out automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := parseSubcommandFlags(fs, args, false); handled {
		return code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q (use --repo owner/repo to filter)\n", fs.Arg(0))
		return 2
	}

	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	status := render.NewStatusLine(a.stderr)
	status.Update("Fetching open PRs...")
	viewer, prs, err := svc.ListOpenPRs(ctx, *repoFilter, *limit, func(loaded int) {
		status.Update(fmt.Sprintf("Fetching open PRs... %d loaded", loaded))
	})
	status.Clear()
	if err != nil {
		a.errf("error fetching open PRs: %v\n", err)
		return 1
	}

	filter := triage.NewBotFilter(*includeBots, splitCSV(*extraBots))
	triaged := triage.TriageAll(prs, viewer, filter)
	if *jsonOut {
		return a.writeJSON(triaged)
	}

	a.renderInbox(viewer, triaged, *showAll, render.NewStyleFor(a.stdout, *noColor))
	return 0
}

func (a *app) renderInbox(viewer string, triaged []triage.TriagedPR, showAll bool, st render.Style) {
	counts := map[triage.Bucket]int{}
	grouped := map[triage.Bucket][]triage.TriagedPR{}
	for _, item := range triaged {
		counts[item.Bucket]++
		grouped[item.Bucket] = append(grouped[item.Bucket], item)
	}

	a.outf("%s  %s (%d open PRs)\n", st.Bold("gh-prloop inbox"), st.Dim("@"+viewer), len(triaged))
	a.outf("  %s %d  |  %s %d  |  %s %d  |  %s %d  |  %s %d  |  %s %d  |  %s %d\n\n",
		st.Red("ACTION_REQUIRED:"), counts[triage.BucketActionRequired],
		st.Yellow("CONFLICTING:"), counts[triage.BucketConflicting],
		st.Red("CI_FAILED:"), counts[triage.BucketCIFailed],
		st.Yellow("APPROVED_CI_FAIL:"), counts[triage.BucketApprovedCIFail],
		st.Green("APPROVED:"), counts[triage.BucketApproved],
		st.Cyan("AWAITING_RE_REVIEW:"), counts[triage.BucketAwaitingReReview],
		st.Dim("WAITING_REVIEW:"), counts[triage.BucketWaitingReview],
	)

	shown := 0
	for _, b := range inboxBucketsToShow(showAll) {
		items := grouped[b]
		if len(items) == 0 {
			continue
		}
		a.outf("%s (%d)\n", formatBucketHeader(st, b), len(items))
		for _, item := range items {
			shown++
			a.renderInboxItem(b, item, st)
		}
		a.outln()
	}

	a.renderInboxFooter(shown, len(triaged), showAll, st)
}

func (a *app) renderInboxItem(b triage.Bucket, item triage.TriagedPR, st render.Style) {
	pr := item.PR
	a.outf("  %-42s  %s\n",
		st.Bold(fmt.Sprintf("%s#%d", pr.Repo, pr.Number)),
		render.Truncate(pr.Title, 78))
	a.outf("    %s  %s\n", st.Dim("↳ "+item.Reason), st.Dim(pr.URL))
	if b == triage.BucketActionRequired && len(item.UnaddressedFeedback) > 0 {
		latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
		a.outf("    %s\n", st.Dim("  \""+render.Truncate(latest.Body, 110)+"\""))
	}
}

func (a *app) renderInboxFooter(shown, total int, showAll bool, st render.Style) {
	if shown == 0 {
		a.outln(st.Green("Inbox zero! No PRs require immediate action."))
		if !showAll && total > 0 {
			a.outln(st.Dim("Tip: run `gh prloop inbox --all` to view approved and waiting PRs."))
		}
		return
	}
	if !showAll && total > shown {
		a.outln(st.Dim(fmt.Sprintf("(%d approved / awaiting-review PRs hidden; pass --all to view)", total-shown)))
	}
}

func inboxBucketsToShow(showAll bool) []triage.Bucket {
	buckets := []triage.Bucket{
		triage.BucketActionRequired,
		triage.BucketConflicting,
		triage.BucketCIFailed,
		triage.BucketApprovedCIFail,
	}
	if showAll {
		buckets = append(buckets, triage.BucketApproved, triage.BucketAwaitingReReview, triage.BucketWaitingReview)
	}
	return buckets
}

func splitCSV(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	return strings.Split(raw, ",")
}

func formatBucketHeader(st render.Style, b triage.Bucket) string {
	switch b {
	case triage.BucketActionRequired:
		return st.Red("● ACTION_REQUIRED — unaddressed human feedback")
	case triage.BucketConflicting:
		return st.Yellow("● CONFLICTING — rebase needed")
	case triage.BucketCIFailed:
		return st.Red("● CI_FAILED — failing checks")
	case triage.BucketApprovedCIFail:
		return st.Yellow("● APPROVED_CI_FAIL — approved with failing CI (check before pushing)")
	case triage.BucketApproved:
		return st.Green("● APPROVED — ready to merge")
	case triage.BucketAwaitingReReview:
		return st.Cyan("● AWAITING_RE_REVIEW — already replied/pushed")
	default:
		return st.Dim("● WAITING_REVIEW — clean queue")
	}
}
