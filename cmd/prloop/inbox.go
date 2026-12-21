package prloop

import (
	"context"
	"flag"
	"fmt"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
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

type inboxOptions struct {
	repoFilter   string
	excludeRepos []string
	role         triage.Role
	sortBy       inboxSort
	sortSet      bool
	groupBy      inboxGroupBy
	staleAfter   time.Duration
	limit        int
	showAll      bool
	showAllSet   bool
	bucketFilter map[triage.Bucket]struct{}
	noDrafts     bool
	noDraftsSet  bool
	verbose      bool
	changes      bool
	noAcks       bool
	cacheTTL     time.Duration
	cacheSet     bool
	includeBots  bool
	extraBots    string
	langFlag     string
	format       inboxFormat
	noColor      bool
}

func (a *app) parseInboxOptions(args []string) (opts inboxOptions, handled bool, exitCode int) {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	repoFilter := fs.String("repo", "", "Filter to one or more repositories (comma-separated owner/repo)")
	excludeRepo := fs.String("exclude-repo", "", "Exclude repositories (comma-separated owner/repo or owner/*; merged with config ignoreRepos)")
	roleArg := fs.String("role", "author", "Triage role: author (default, your open PRs) or reviewer (review-requested:@me)")
	sortArg := fs.String("sort", "updated", "Sort PRs within each bucket: updated (default), stars, or age")
	groupByArg := fs.String("group-by", "bucket", "Group PRs by triage bucket (default) or repository (repo)")
	staleArg := fs.String("stale", "", "Only show PRs untouched for at least this duration (e.g. 14d, 2w, 72h)")
	limit := fs.Int("limit", 0, "Max open PRs to fetch (0 = all)")
	showAll := fs.Bool("all", false, "Show all buckets (default shows actionable + approved-with-CI-fail)")
	bucketArg := fs.String("bucket", "", "Comma-separated buckets to show (e.g. ACTION_REQUIRED,CI_FAILED)")
	noDrafts := fs.Bool("no-drafts", false, "Exclude draft PRs from inbox results")
	verbose := fs.Bool("verbose", false, "Show full unaddressed feedback bodies for ACTION_REQUIRED PRs")
	changes := fs.Bool("changes", false, "Show changes since the previous --changes snapshot and update snapshot")
	formatArg := fs.String("format", "text", "Output format: text (default), md/markdown, or json")
	noAcks := fs.Bool("no-acks", false, "Ignore local acknowledgments saved by gh prloop ack")
	cacheTTL := fs.Duration("cache", 0, "Reuse cached inbox snapshot newer than this duration (e.g. 60s; 0 disables)")
	includeBots := fs.Bool("include-bots", false, "Do not filter out automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if h, code := a.parseSubcommandFlags(fs, "inbox", args, false); h {
		return inboxOptions{}, true, code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q (use --repo owner/repo to filter)\n", fs.Arg(0))
		return inboxOptions{}, true, 2
	}
	if *cacheTTL < 0 {
		a.errln("error: --cache must be >= 0")
		return inboxOptions{}, true, 2
	}
	opts, err := buildValidatedInboxOptions(fs, inboxRawFlags{
		repoFilter:  *repoFilter,
		excludeRepo: *excludeRepo,
		roleArg:     *roleArg,
		sortArg:     *sortArg,
		groupByArg:  *groupByArg,
		staleArg:    *staleArg,
		limit:       *limit,
		showAll:     *showAll,
		bucketArg:   *bucketArg,
		noDrafts:    *noDrafts,
		verbose:     *verbose,
		changes:     *changes,
		formatArg:   *formatArg,
		noAcks:      *noAcks,
		cacheTTL:    *cacheTTL,
		includeBots: *includeBots,
		extraBots:   *extraBots,
		langFlag:    *langFlag,
		jsonOut:     *jsonOut,
		noColor:     *noColor,
	})
	if err != nil {
		a.errf("error: %v\n", err)
		return inboxOptions{}, true, 2
	}
	return opts, false, 0
}

type inboxRawFlags struct {
	repoFilter  string
	excludeRepo string
	roleArg     string
	sortArg     string
	groupByArg  string
	staleArg    string
	limit       int
	showAll     bool
	bucketArg   string
	noDrafts    bool
	verbose     bool
	changes     bool
	formatArg   string
	noAcks      bool
	cacheTTL    time.Duration
	includeBots bool
	extraBots   string
	langFlag    string
	jsonOut     bool
	noColor     bool
}

func buildValidatedInboxOptions(fs *flag.FlagSet, raw inboxRawFlags) (inboxOptions, error) {
	role, err := triage.ParseRole(raw.roleArg)
	if err != nil {
		return inboxOptions{}, err
	}
	sortBy, err := parseInboxSort(raw.sortArg)
	if err != nil {
		return inboxOptions{}, err
	}
	groupBy, err := parseInboxGroupBy(raw.groupByArg)
	if err != nil {
		return inboxOptions{}, err
	}
	if groupBy == inboxGroupByRepo && raw.changes {
		return inboxOptions{}, fmt.Errorf("--group-by repo cannot be combined with --changes")
	}
	staleAfter, err := config.ParseDuration(raw.staleArg)
	if err != nil {
		return inboxOptions{}, fmt.Errorf("invalid --stale %q (use duration like 14d, 2w, 72h): %w", raw.staleArg, err)
	}
	if staleAfter > 0 && raw.changes {
		return inboxOptions{}, fmt.Errorf("--stale cannot be combined with --changes")
	}
	bucketFilter, err := parseBucketFilter(raw.bucketArg)
	if err != nil {
		return inboxOptions{}, err
	}
	format, err := parseInboxFormat(raw.formatArg, flagProvided(fs, "format"), raw.jsonOut)
	if err != nil {
		return inboxOptions{}, err
	}
	return inboxOptions{
		repoFilter:   raw.repoFilter,
		excludeRepos: splitCSV(raw.excludeRepo),
		role:         role,
		sortBy:       sortBy,
		sortSet:      flagProvided(fs, "sort"),
		groupBy:      groupBy,
		staleAfter:   staleAfter,
		limit:        raw.limit,
		showAll:      raw.showAll,
		showAllSet:   flagProvided(fs, "all"),
		bucketFilter: bucketFilter,
		noDrafts:     raw.noDrafts,
		noDraftsSet:  flagProvided(fs, "no-drafts"),
		verbose:      raw.verbose,
		changes:      raw.changes,
		noAcks:       raw.noAcks,
		cacheTTL:     raw.cacheTTL,
		cacheSet:     flagProvided(fs, "cache"),
		includeBots:  raw.includeBots,
		extraBots:    raw.extraBots,
		langFlag:     raw.langFlag,
		format:       format,
		noColor:      raw.noColor,
	}, nil
}

func (a *app) runInbox(ctx context.Context, args []string) int {
	opts, handled, code := a.parseInboxOptions(args)
	if handled {
		return code
	}

	cfg := a.loadConfig()
	tr, langCode := a.resolveLang(opts.langFlag, cfg)
	if langCode != 0 {
		return langCode
	}

	effectiveCacheTTL := cfg.CacheTTLDuration
	if opts.changes {
		effectiveCacheTTL = 0
	}
	if opts.cacheSet {
		effectiveCacheTTL = opts.cacheTTL
	}

	fetched, code := a.fetchInboxPRs(ctx, opts.role, opts.repoFilter, opts.limit, effectiveCacheTTL, tr)
	if code != 0 {
		return code
	}

	prs := a.applyInboxPRFilters(fetched.prs, cfg, opts)

	var (
		ackState config.State
		acks     map[string]triage.AckInfo
	)
	if !opts.noAcks {
		ackState = a.loadAckState()
		a.pruneStaleAcks(ackState.Acks, opts.role, opts.repoFilter, opts.limit, fetched.fromCache, fetched.prs)
		acks = activeAckInfoMap(ackState, a.now().UTC())
	}

	filter := triage.NewBotFilter(opts.includeBots, mergeBotLists(cfg.IgnoreBots, splitCSV(opts.extraBots)))
	triaged := triage.TriageAllForRoleWithAckInfo(opts.role, prs, fetched.viewer, filter, acks)

	effectiveSort, effectiveShowAll := resolveInboxDisplayModes(opts)
	sortTriagedPRs(triaged, effectiveSort)

	if opts.changes {
		return a.runInboxChanges(ctx, opts.role, opts.repoFilter, opts.limit, fetched, triaged, opts.bucketFilter, opts.format, opts.noColor, tr)
	}
	filteredOut := len(triaged) == 0 && len(fetched.prs) > 0
	switch opts.format {
	case inboxFormatJSON:
		if len(opts.bucketFilter) > 0 {
			triaged = filterTriagedByBuckets(triaged, opts.bucketFilter)
		}
		return a.writeJSON(triaged)
	case inboxFormatMarkdown:
		a.renderInboxMarkdown(opts.role, fetched.viewer, triaged, ackState, effectiveShowAll, opts.verbose, effectiveSort, opts.groupBy, filteredOut, fetched.fromCache, fetched.cacheAge, opts.bucketFilter, a.style(opts.noColor), tr)
		return 0
	default:
		a.renderInbox(opts.role, fetched.viewer, triaged, ackState, effectiveShowAll, opts.verbose, effectiveSort, opts.groupBy, filteredOut, fetched.fromCache, fetched.cacheAge, opts.bucketFilter, render.NewStyleFor(a.stdout, opts.noColor), tr)
		return 0
	}
}

func (a *app) applyInboxPRFilters(prs []github.PullRequest, cfg config.Config, opts inboxOptions) []github.PullRequest {
	excludeDrafts := cfg.ExcludeDrafts
	if opts.noDraftsSet {
		excludeDrafts = opts.noDrafts
	}
	if excludeDrafts {
		prs = filterNonDrafts(prs)
	}
	prs = filterExcludedRepos(prs, mergeBotLists(cfg.IgnoreRepos, opts.excludeRepos))
	if opts.staleAfter > 0 {
		prs = filterStalePRs(prs, a.now().UTC(), opts.staleAfter)
	}
	return prs
}

type inboxFetchResult struct {
	viewer    string
	prs       []github.PullRequest
	fromCache bool
	cacheAge  time.Duration
}

func (a *app) fetchInboxPRs(ctx context.Context, role triage.Role, repoFilter string, limit int, cacheTTL time.Duration, tr i18n.Bundle) (res inboxFetchResult, exitCode int) {
	cacheKey := config.InboxCacheKeyForRole(string(role), repoFilter, limit)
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
	status.Update(tr.FetchingStatusForRole(role, 0))
	onProgress := func(loaded int) {
		status.Update(tr.FetchingStatusForRole(role, loaded))
	}
	var (
		viewer string
		prs    []github.PullRequest
	)
	if role == triage.RoleReviewer {
		viewer, prs, err = svc.ListReviewRequestedPRs(ctx, repoFilter, limit, onProgress)
	} else {
		viewer, prs, err = svc.ListOpenPRs(ctx, repoFilter, limit, onProgress)
	}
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

func (a *app) loadAckState() config.State {
	if a.configDir == nil {
		return config.State{}
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return config.State{}
	}
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("warning: could not load local ack state: %v\n", err)
		return config.State{}
	}
	return st
}

func (a *app) pruneStaleAcks(
	acks map[string]time.Time,
	role triage.Role,
	repoFilter string,
	limit int,
	fromCache bool,
	openPRs []github.PullRequest,
) {
	if len(acks) == 0 || role != triage.RoleAuthor || strings.TrimSpace(repoFilter) != "" || limit != 0 || fromCache || a.configDir == nil {
		return
	}
	openKeys := make(map[string]struct{}, len(openPRs))
	for _, pr := range openPRs {
		openKeys[config.AckKey(pr.Repo, pr.Number)] = struct{}{}
	}
	hasStale := false
	for k := range acks {
		if _, ok := openKeys[k]; !ok {
			hasStale = true
			break
		}
	}
	if !hasStale {
		return
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return
	}
	st, err := config.LoadState(dir)
	if err != nil || st.PruneAcks(openKeys) == 0 {
		return
	}
	if err := config.SaveState(dir, st); err != nil {
		a.errf("warning: could not prune stale acks: %v\n", err)
		return
	}
	for k := range acks {
		if _, ok := openKeys[k]; !ok {
			delete(acks, k)
		}
	}
}

func (a *app) renderInbox(
	role triage.Role,
	viewer string,
	triaged []triage.TriagedPR,
	ackState config.State,
	showAll, verbose bool,
	sortBy inboxSort,
	groupBy inboxGroupBy,
	filteredOut, fromCache bool,
	cacheAge time.Duration,
	bucketFilter map[triage.Bucket]struct{},
	st render.Style,
	tr i18n.Bundle,
) {
	counts, grouped, ackedCount := groupTriagedPRs(triaged)
	showStars := sortBy == inboxSortStars

	meta := fmt.Sprintf("@%s · %s", viewer, tr.OpenPRsCount(len(triaged)))
	if fromCache {
		meta += " · " + tr.CacheMeta(cacheAge)
	}
	gridRows := render.FormatMetricGrid(st, [][]render.Metric{
		{
			{Label: tr.BucketShortLabel(triage.BucketActionRequired), Count: counts[triage.BucketActionRequired], Color: st.Red},
			{Label: tr.BucketShortLabel(triage.BucketConflicting), Count: counts[triage.BucketConflicting], Color: st.Yellow},
			{Label: tr.BucketShortLabel(triage.BucketCIFailed), Count: counts[triage.BucketCIFailed], Color: st.Red},
			{Label: tr.BucketShortLabel(triage.BucketApprovedCIFail), Count: counts[triage.BucketApprovedCIFail], Color: st.Yellow},
		},
		{
			{Label: tr.BucketShortLabel(triage.BucketApproved), Count: counts[triage.BucketApproved], Color: st.Green},
			{Label: tr.BucketShortLabel(triage.BucketAwaitingReReview), Count: counts[triage.BucketAwaitingReReview], Color: st.Cyan},
			{Label: tr.BucketShortLabel(triage.BucketWaitingReview), Count: counts[triage.BucketWaitingReview], Color: st.Dim, Passive: true},
		},
	})
	cardTitle := tr.InboxTitle(role)
	ruleWidth := render.CardWidthFor(st, cardTitle, meta, gridRows)
	a.outstr(render.HeaderCardLines(st, cardTitle, meta, gridRows))
	a.outln()

	var shown int
	if groupBy == inboxGroupByRepo {
		shown = a.renderInboxByRepo(role, triaged, ackState, showAll, verbose, showStars, bucketFilter, sortBy, ruleWidth, st, tr)
	} else {
		shown = a.renderInboxByBucket(role, grouped, ackState, showAll, verbose, showStars, bucketFilter, ruleWidth, st, tr)
	}

	a.renderInboxFooter(role, shown, len(triaged), ackedCount, showAll, filteredOut || len(bucketFilter) > 0, st, tr)
}

func (a *app) renderInboxByBucket(
	role triage.Role,
	grouped map[triage.Bucket][]triage.TriagedPR,
	ackState config.State,
	showAll, verbose, showStars bool,
	bucketFilter map[triage.Bucket]struct{},
	ruleWidth int,
	st render.Style,
	tr i18n.Bundle,
) int {
	shown := 0
	for _, b := range inboxBucketsToShow(showAll, bucketFilter) {
		items := grouped[b]
		if len(items) == 0 {
			continue
		}
		title, sub := tr.BucketHeadingForRole(role, b)
		badge := colorBucketBadge(st, b, fmt.Sprintf("● %s (%d)", title, len(items)))
		a.outln(render.SectionDividerWidth(st, badge, sub, ruleWidth))
		a.outln()
		compactBucket := role != triage.RoleReviewer && (b == triage.BucketWaitingReview || b == triage.BucketApproved)
		for i, item := range items {
			shown++
			a.renderInboxItem(role, b, item, ackState, verbose, showStars, st, tr)
			if i < len(items)-1 && !compactBucket {
				a.outln()
			}
		}
		a.outln()
	}
	return shown
}

func (a *app) renderInboxItem(role triage.Role, b triage.Bucket, item triage.TriagedPR, ackState config.State, verbose, showStars bool, st render.Style, tr i18n.Bundle) {
	pr := item.PR
	ref := fmt.Sprintf("%s#%d", pr.Repo, pr.Number)
	metaPlain := ""
	metaTag := ""
	if showStars && pr.RepoStars > 0 {
		stars := formatCompactStars(pr.RepoStars)
		metaPlain += "  " + stars
		metaTag += "  " + st.Dim(stars)
	}
	if role == triage.RoleReviewer && pr.Author != "" {
		metaPlain += "  (@" + pr.Author + ")"
		metaTag += "  " + st.Dim("(@"+pr.Author+")")
	}
	titleBudget := max(24, render.DefaultRuleWidth-4-render.DisplayWidth(ref)-render.DisplayWidth(metaPlain))
	a.outf("  %s  %s%s\n", st.Bold(ref), render.TruncateWidth(pr.Title, titleBudget), metaTag)

	if role != triage.RoleReviewer && !item.AckedLocally && (b == triage.BucketWaitingReview || b == triage.BucketApproved) {
		if pr.URL != "" {
			a.outf("  %s %s\n", st.Dim("└─"), st.Dim(pr.URL))
		}
		return
	}

	reason := tr.FormatTriageReasonForRole(role, item)
	if item.AckedLocally {
		if note := ackState.AckNote(config.AckKey(pr.Repo, pr.Number)); note != "" {
			reason += " · \"" + render.TruncateWidth(note, 48) + "\""
		}
	}
	hasFeedback := b == triage.BucketActionRequired && len(item.UnaddressedFeedback) > 0
	if pr.URL != "" || hasFeedback {
		a.outf("  %s %s\n", st.Dim("├─"), colorBucketAccent(st, b, reason))
	} else {
		a.outf("  %s %s\n", st.Dim("└─"), colorBucketAccent(st, b, reason))
	}

	if hasFeedback {
		if verbose {
			a.renderVerboseFeedback(item.UnaddressedFeedback, st, tr)
		} else {
			latest := item.UnaddressedFeedback[len(item.UnaddressedFeedback)-1]
			a.outf("  %s  %s\n", st.Dim("│"), st.Dim("\""+render.TruncateWidth(latest.Body, render.DefaultRuleWidth-7)+"\""))
		}
	}
	if pr.URL != "" {
		a.outf("  %s %s\n", st.Dim("└─"), st.Dim(pr.URL))
	}
}

func (a *app) renderVerboseFeedback(events []triage.HumanEvent, st render.Style, tr i18n.Bundle) {
	wrapWidth := render.DefaultRuleWidth - 7 // "  │    "
	for i, ev := range events {
		a.outf("  %s  %s\n", st.Dim("│"), st.Cyan(tr.VerboseEventHeader(ev, i, len(events))))
		for _, line := range formatVerboseLines(ev.Body, verboseFeedbackMaxLines, verboseFeedbackMaxRunes) {
			for _, wrapped := range render.WrapText(line, wrapWidth) {
				a.outf("  %s    %s\n", st.Dim("│"), wrapped)
			}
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

func (a *app) renderInboxFooter(role triage.Role, shown, total, ackedCount int, showAll, filtered bool, st render.Style, tr i18n.Bundle) {
	if shown == 0 {
		a.renderEmptyInboxFooter(role, total, ackedCount, showAll, filtered, st, tr)
		return
	}
	if !showAll && !filtered && total > shown {
		a.outln("  " + st.Dim(tr.InboxHiddenFooter(total-shown, ackedCount)))
		return
	}
	if (showAll || filtered) && ackedCount > 0 {
		a.outln("  " + st.Dim(tr.InboxAckedFooter(ackedCount)))
	}
}

func (a *app) renderEmptyInboxFooter(role triage.Role, total, ackedCount int, showAll, filtered bool, st render.Style, tr i18n.Bundle) {
	if filtered {
		a.outln("  " + st.Dim(tr.InboxEmptyMessageForRole(role, total, true)))
	} else {
		a.outln("  " + st.Green("✓ "+tr.InboxEmptyMessageForRole(role, total, false)))
	}
	if tip := tr.InboxEmptyTip(total, ackedCount, showAll, filtered); tip != "" {
		a.outln("  " + st.Dim(tip))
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

func colorBucketBadge(st render.Style, b triage.Bucket, text string) string {
	switch b {
	case triage.BucketActionRequired, triage.BucketCIFailed:
		return st.Red(text)
	case triage.BucketConflicting, triage.BucketApprovedCIFail:
		return st.Yellow(text)
	case triage.BucketApproved:
		return st.Green(text)
	case triage.BucketAwaitingReReview:
		return st.Cyan(text)
	default:
		return st.Dim(text)
	}
}

func colorBucketAccent(st render.Style, b triage.Bucket, text string) string {
	switch b {
	case triage.BucketActionRequired:
		return st.Red(text)
	case triage.BucketApproved:
		return st.Green(text)
	default:
		return st.Dim(text)
	}
}
