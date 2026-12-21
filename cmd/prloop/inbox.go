package prloop

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	verboseFeedbackMaxLines = 10
	verboseFeedbackMaxRunes = 1000
)

var allBucketsOrdered = []triage.Bucket{
	triage.BucketActionRequired,
	triage.BucketConflicting,
	triage.BucketCIFailed,
	triage.BucketApprovedCIFail,
	triage.BucketApproved,
	triage.BucketAwaitingReReview,
	triage.BucketWaitingReview,
}

func (a *app) runInbox(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	repoFilter := fs.String("repo", "", "Filter to one or more repositories (comma-separated owner/repo)")
	limit := fs.Int("limit", 0, "Max open PRs to fetch (0 = all)")
	showAll := fs.Bool("all", false, "Show all buckets (default shows actionable + approved-with-CI-fail)")
	bucketArg := fs.String("bucket", "", "Comma-separated buckets to show (e.g. ACTION_REQUIRED,CI_FAILED)")
	noDrafts := fs.Bool("no-drafts", false, "Exclude draft PRs from inbox results")
	verbose := fs.Bool("verbose", false, "Show full unaddressed feedback bodies for ACTION_REQUIRED PRs")
	changes := fs.Bool("changes", false, "Show changes since the previous --changes snapshot and update snapshot")
	noAcks := fs.Bool("no-acks", false, "Ignore local acknowledgments saved by `gh prloop ack`")
	cacheTTL := fs.Duration("cache", 0, "Reuse cached inbox snapshot newer than this duration (e.g. 60s; 0 disables)")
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
	if *cacheTTL < 0 {
		a.errln("error: --cache must be >= 0")
		return 2
	}

	bucketFilter, err := parseBucketFilter(*bucketArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	cfg := a.loadConfig()
	effectiveCacheTTL := cfg.CacheTTLDuration
	if flagProvided(fs, "cache") {
		effectiveCacheTTL = *cacheTTL
	}

	fetched, code := a.fetchInboxPRs(ctx, *repoFilter, *limit, effectiveCacheTTL)
	if code != 0 {
		return code
	}

	prs := fetched.prs
	excludeDrafts := cfg.ExcludeDrafts
	if flagProvided(fs, "no-drafts") {
		excludeDrafts = *noDrafts
	}
	if excludeDrafts {
		prs = filterNonDrafts(prs)
	}

	var acks map[string]time.Time
	if !*noAcks {
		acks = a.loadAcks()
	}

	filter := triage.NewBotFilter(*includeBots, mergeBotLists(cfg.IgnoreBots, splitCSV(*extraBots)))
	triaged := triage.TriageAllWithAcks(prs, fetched.viewer, filter, acks)
	if *changes {
		return a.runInboxChanges(ctx, *repoFilter, *limit, fetched, triaged, bucketFilter, *jsonOut, *noColor)
	}
	if *jsonOut {
		if len(bucketFilter) > 0 {
			triaged = filterTriagedByBuckets(triaged, bucketFilter)
		}
		return a.writeJSON(triaged)
	}

	a.renderInbox(fetched.viewer, triaged, *showAll, *verbose, fetched.fromCache, fetched.cacheAge, bucketFilter, render.NewStyleFor(a.stdout, *noColor))
	return 0
}

type inboxFetchResult struct {
	viewer    string
	prs       []github.PullRequest
	fromCache bool
	cacheAge  time.Duration
}

func (a *app) fetchInboxPRs(ctx context.Context, repoFilter string, limit int, cacheTTL time.Duration) (res inboxFetchResult, exitCode int) {
	cacheKey := config.InboxCacheKey(repoFilter, limit)
	if cacheTTL > 0 {
		if entry, ok := a.loadInboxCache(cacheKey, cacheTTL); ok {
			return inboxFetchResult{
				viewer:    entry.Viewer,
				prs:       entry.PRs,
				fromCache: true,
				cacheAge:  a.now().UTC().Sub(entry.FetchedAt.UTC()),
			}, 0
		}
	}

	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return inboxFetchResult{}, 1
	}

	status := render.NewStatusLine(a.stderr)
	status.Update("Fetching open PRs...")
	viewer, prs, err := svc.ListOpenPRs(ctx, repoFilter, limit, func(loaded int) {
		status.Update(fmt.Sprintf("Fetching open PRs... %d loaded", loaded))
	})
	status.Clear()
	if err != nil {
		a.errf("error fetching open PRs: %v\n", err)
		return inboxFetchResult{}, 1
	}

	if cacheTTL > 0 {
		a.saveInboxCache(cacheKey, viewer, prs)
	}
	return inboxFetchResult{viewer: viewer, prs: prs}, 0
}

func (a *app) loadInboxCache(key string, ttl time.Duration) (config.InboxCacheEntry, bool) {
	if a.configDir == nil {
		return config.InboxCacheEntry{}, false
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return config.InboxCacheEntry{}, false
	}
	return config.LoadInboxCache(dir, key, ttl, a.now().UTC())
}

func (a *app) saveInboxCache(key, viewer string, prs []github.PullRequest) {
	if a.configDir == nil {
		return
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return
	}
	entry := config.InboxCacheEntry{
		Viewer:    viewer,
		PRs:       prs,
		FetchedAt: a.now().UTC(),
	}
	if err := config.SaveInboxCache(dir, key, entry); err != nil {
		a.errf("warning: could not save inbox cache: %v\n", err)
	}
}

func (a *app) loadAcks() map[string]time.Time {
	if a.configDir == nil {
		return nil
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return nil
	}
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("warning: could not load local ack state: %v\n", err)
		return nil
	}
	return st.Acks
}

func (a *app) renderInbox(
	viewer string,
	triaged []triage.TriagedPR,
	showAll, verbose, fromCache bool,
	cacheAge time.Duration,
	bucketFilter map[triage.Bucket]struct{},
	st render.Style,
) {
	counts := map[triage.Bucket]int{}
	grouped := map[triage.Bucket][]triage.TriagedPR{}
	ackedCount := 0
	for _, item := range triaged {
		counts[item.Bucket]++
		grouped[item.Bucket] = append(grouped[item.Bucket], item)
		if item.AckedLocally {
			ackedCount++
		}
	}

	cacheNote := ""
	if fromCache {
		cacheNote = " " + st.Dim(fmt.Sprintf("[cached %s ago]", cacheAge.Round(time.Second)))
	}
	a.outf("%s  %s (%d open PRs)%s\n", st.Bold("gh-prloop inbox"), st.Dim("@"+viewer), len(triaged), cacheNote)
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
	for _, b := range inboxBucketsToShow(showAll, bucketFilter) {
		items := grouped[b]
		if len(items) == 0 {
			continue
		}
		a.outf("%s (%d)\n", formatBucketHeader(st, b), len(items))
		for _, item := range items {
			shown++
			a.renderInboxItem(b, item, verbose, st)
		}
		a.outln()
	}

	a.renderInboxFooter(shown, len(triaged), ackedCount, showAll, len(bucketFilter) > 0, st)
}

func (a *app) renderInboxItem(b triage.Bucket, item triage.TriagedPR, verbose bool, st render.Style) {
	pr := item.PR
	a.outf("  %-42s  %s\n",
		st.Bold(fmt.Sprintf("%s#%d", pr.Repo, pr.Number)),
		render.Truncate(pr.Title, 78))
	a.outf("    %s  %s\n", st.Dim("↳ "+item.Reason), st.Dim(pr.URL))
	if b != triage.BucketActionRequired || len(item.UnaddressedFeedback) == 0 {
		return
	}
	if verbose {
		a.renderVerboseFeedback(item.UnaddressedFeedback, st)
		return
	}
	latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
	a.outf("    %s\n", st.Dim("  \""+render.Truncate(latest.Body, 110)+"\""))
}

func (a *app) renderVerboseFeedback(events []triage.HumanEvent, st render.Style) {
	for _, ev := range events {
		loc := ""
		if ev.Path != "" {
			loc = " on " + ev.Path
		}
		a.outf("      %s\n", st.Dim(fmt.Sprintf("[@%s %s%s]", ev.Author, ev.Kind, loc)))
		for _, line := range formatVerboseLines(ev.Body, verboseFeedbackMaxLines, verboseFeedbackMaxRunes) {
			a.outf("        %s\n", line)
		}
	}
}

func formatVerboseLines(body string, maxLines, maxRunes int) []string {
	r := []rune(strings.TrimSpace(body))
	truncated := false
	if maxRunes > 0 && len(r) > maxRunes {
		r = r[:maxRunes]
		truncated = true
	}
	rawLines := strings.Split(string(r), "\n")
	var out []string
	for _, line := range rawLines {
		s := strings.TrimSpace(line)
		if s == "" {
			continue
		}
		if len(out) >= maxLines {
			truncated = true
			break
		}
		out = append(out, s)
	}
	if truncated && len(out) > 0 {
		out[len(out)-1] += "…"
	}
	return out
}

func (a *app) renderInboxFooter(shown, total, ackedCount int, showAll, filtered bool, st render.Style) {
	if shown == 0 {
		a.renderEmptyInboxFooter(total, ackedCount, showAll, filtered, st)
		return
	}
	if !showAll && !filtered && total > shown {
		if ackedCount > 0 {
			a.outln(st.Dim(fmt.Sprintf("(%d approved / awaiting-review PRs hidden, including %d locally acked; pass --all or --no-acks to view)", total-shown, ackedCount)))
			return
		}
		a.outln(st.Dim(fmt.Sprintf("(%d approved / awaiting-review PRs hidden; pass --all to view)", total-shown)))
		return
	}
	if (showAll || filtered) && ackedCount > 0 {
		a.outln(st.Dim(fmt.Sprintf("(%d PR(s) locally acknowledged; pass --no-acks to view unacked state)", ackedCount)))
	}
}

func (a *app) renderEmptyInboxFooter(total, ackedCount int, showAll, filtered bool, st render.Style) {
	if filtered {
		a.outln(st.Dim("No PRs matched the selected --bucket filter."))
	} else {
		a.outln(st.Green("Inbox zero! No PRs require immediate action."))
	}
	if ackedCount > 0 {
		a.outln(st.Dim(fmt.Sprintf("Tip: %d PR(s) locally acknowledged (pass --no-acks to include).", ackedCount)))
		return
	}
	if !filtered && !showAll && total > 0 {
		a.outln(st.Dim("Tip: run `gh prloop inbox --all` to view approved and waiting PRs."))
	}
}

func inboxBucketsToShow(showAll bool, filter map[triage.Bucket]struct{}) []triage.Bucket {
	if len(filter) > 0 {
		out := make([]triage.Bucket, 0, len(filter))
		for _, b := range allBucketsOrdered {
			if _, ok := filter[b]; ok {
				out = append(out, b)
			}
		}
		return out
	}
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

func parseBucketFilter(raw string) (map[triage.Bucket]struct{}, error) {
	parts := splitCSV(raw)
	if len(parts) == 0 {
		return nil, nil
	}
	valid := make(map[triage.Bucket]struct{}, len(allBucketsOrdered))
	for _, b := range allBucketsOrdered {
		valid[b] = struct{}{}
	}
	out := make(map[triage.Bucket]struct{}, len(parts))
	for _, p := range parts {
		b := triage.Bucket(strings.ToUpper(strings.TrimSpace(p)))
		if b == "" {
			continue
		}
		if _, ok := valid[b]; !ok {
			return nil, fmt.Errorf("unknown bucket %q (valid: ACTION_REQUIRED, CONFLICTING, CI_FAILED, APPROVED_CI_FAIL, APPROVED, AWAITING_RE_REVIEW, WAITING_REVIEW)", p)
		}
		out[b] = struct{}{}
	}
	return out, nil
}

func filterNonDrafts(prs []github.PullRequest) []github.PullRequest {
	out := make([]github.PullRequest, 0, len(prs))
	for _, pr := range prs {
		if !pr.IsDraft {
			out = append(out, pr)
		}
	}
	return out
}

func filterTriagedByBuckets(items []triage.TriagedPR, allowed map[triage.Bucket]struct{}) []triage.TriagedPR {
	out := make([]triage.TriagedPR, 0, len(items))
	for _, item := range items {
		if _, ok := allowed[item.Bucket]; ok {
			out = append(out, item)
		}
	}
	return out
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
