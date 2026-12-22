package prloop

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	verboseFeedbackMaxLines = 10
	verboseFeedbackMaxRunes = 1000
	ackStateUnavailable     = "ack_state_unavailable"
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
	platform     string
	gitlabHost   string
	repoFilter   string
	match        string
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
	customBots   bool
	langFlag     string
	format       inboxFormat
	compact      bool
	noColor      bool
}

func (a *app) parseInboxOptions(args []string) (opts inboxOptions, handled bool, exitCode int) {
	fs := flag.NewFlagSet("inbox", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	var raw inboxRawFlags
	fs.StringVar(&opts.platform, "platform", "", "Inbox platform: github (default), gitlab, or auto")
	fs.StringVar(&opts.repoFilter, "repo", "", "Filter by repository or GitLab project path (comma-separated)")
	fs.StringVar(&opts.match, "match", "", "Match a project path, title, source branch, or reference (case-insensitive)")
	fs.StringVar(&raw.excludeRepo, "exclude-repo", "", "Exclude repositories (comma-separated owner/repo or owner/*; merged with config ignoreRepos)")
	fs.StringVar(&raw.roleArg, "role", "author", "Triage role: author (default) or reviewer")
	fs.StringVar(&raw.sortArg, "sort", "updated", "Sort within each bucket: updated (default), stars, or age")
	fs.StringVar(&raw.groupByArg, "group-by", "bucket", "Group by triage bucket (default) or repository (repo)")
	fs.StringVar(&raw.staleArg, "stale", "", "Only show items untouched for at least this duration (e.g. 14d, 2w, 72h)")
	fs.IntVar(&opts.limit, "limit", 0, "Max open PRs or MRs to fetch (0 = all)")
	fs.BoolVar(&opts.showAll, "all", false, "Show all buckets (default shows actionable + approved-with-CI-fail)")
	fs.StringVar(&raw.bucketArg, "bucket", "", "Comma-separated buckets to show (e.g. ACTION_REQUIRED,CI_FAILED)")
	fs.BoolVar(&opts.noDrafts, "no-drafts", false, "Exclude drafts from inbox results")
	fs.BoolVar(&opts.verbose, "verbose", false, "Show full unaddressed feedback bodies for ACTION_REQUIRED")
	fs.BoolVar(&opts.changes, "changes", false, "Show changes since the previous --changes snapshot and update snapshot")
	fs.StringVar(&raw.formatArg, "format", "text", "Output format: text (default), md/markdown, or json")
	fs.BoolVar(&opts.noAcks, "no-acks", false, "Ignore local acknowledgments saved by gh prloop ack")
	fs.DurationVar(&opts.cacheTTL, "cache", 0, "Reuse cached inbox snapshot newer than this duration (e.g. 60s; 0 disables)")
	fs.BoolVar(&opts.includeBots, "include-bots", false, "Do not filter out automated bot comments/reviews")
	fs.StringVar(&opts.extraBots, "ignore-bots", "", "Comma-separated extra bot logins to ignore")
	fs.StringVar(&opts.langFlag, "lang", "", "Output language (en, zh, auto)")
	fs.BoolVar(&raw.jsonOut, "json", false, "Output machine-readable JSON")
	fs.BoolVar(&opts.compact, "compact", false, "Return concise JSON for visible buckets with counts for all buckets")
	fs.BoolVar(&opts.noColor, "no-color", false, "Disable ANSI color output")
	if h, code := a.parseSubcommandFlags(fs, "inbox", args, false); h {
		return inboxOptions{}, true, code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q (use --repo owner/repo to filter)\n", fs.Arg(0))
		return inboxOptions{}, true, 2
	}
	if err := opts.parseInboxFlags(fs, raw); err != nil {
		a.errf("error: %v\n", err)
		return inboxOptions{}, true, 2
	}
	return opts, false, 0
}

// Only flags that need conversion before use are held separately.
type inboxRawFlags struct {
	excludeRepo string
	roleArg     string
	sortArg     string
	groupByArg  string
	staleArg    string
	bucketArg   string
	formatArg   string
	jsonOut     bool
}

func (opts *inboxOptions) parseInboxFlags(fs *flag.FlagSet, raw inboxRawFlags) error {
	if opts.cacheTTL < 0 {
		return fmt.Errorf("--cache must be >= 0")
	}
	opts.platform = strings.TrimSpace(opts.platform)
	if flagProvided(fs, "platform") && opts.platform == "" {
		return fmt.Errorf("invalid --platform (expected github, gitlab, or auto)")
	}
	var err error
	opts.role, err = triage.ParseRole(raw.roleArg)
	if err != nil {
		return err
	}
	opts.sortBy, err = parseInboxSort(raw.sortArg)
	if err != nil {
		return err
	}
	opts.groupBy, err = parseInboxGroupBy(raw.groupByArg)
	if err != nil {
		return err
	}
	if opts.groupBy == inboxGroupByRepo && opts.changes {
		return fmt.Errorf("--group-by repo cannot be combined with --changes")
	}
	opts.staleAfter, err = config.ParseDuration(raw.staleArg)
	if err != nil {
		return fmt.Errorf("invalid --stale %q (use duration like 14d, 2w, 72h): %w", raw.staleArg, err)
	}
	if opts.staleAfter > 0 && opts.changes {
		return fmt.Errorf("--stale cannot be combined with --changes")
	}
	opts.bucketFilter, err = parseBucketFilter(raw.bucketArg)
	if err != nil {
		return err
	}
	opts.format, err = parseInboxFormat(raw.formatArg, flagProvided(fs, "format"), raw.jsonOut)
	if err != nil {
		return err
	}
	opts.match = strings.TrimSpace(opts.match)
	opts.excludeRepos = splitCSV(raw.excludeRepo)
	opts.sortSet = flagProvided(fs, "sort")
	opts.showAllSet = flagProvided(fs, "all")
	opts.noDraftsSet = flagProvided(fs, "no-drafts")
	opts.cacheSet = flagProvided(fs, "cache")
	return opts.validateSummaryFlags(fs)
}

func (opts inboxOptions) validateSummaryFlags(fs *flag.FlagSet) error {
	switch {
	case opts.changes && (opts.compact || opts.match != ""):
		return errors.New("--changes cannot be combined with --compact or --match")
	case opts.compact && opts.format != inboxFormatJSON:
		return errors.New("--compact requires --json or --format json")
	case opts.match == "" && flagProvided(fs, "match"):
		return errors.New("--match requires a non-empty search term")
	}
	return nil
}

func (a *app) runInbox(ctx context.Context, args []string) int {
	opts, handled, code := a.parseInboxOptions(args)
	if handled {
		return code
	}

	q, tr, code := a.prepareInbox(ctx, opts)
	if code != 0 {
		return code
	}
	fetched, code := a.readInbox(ctx, &q, tr)
	if code != 0 {
		return code
	}
	return a.outputInbox(q.inboxOptions, fetched, tr)
}

// inboxQuery keeps a watch bound to the same credentials and state as its first poll.
type inboxQuery struct {
	inboxOptions
	filter                 *triage.BotFilter
	github                 githubService
	gitlab                 gitlabInboxReader
	userID                 int64
	watch                  bool
	login                  string
	root, dir, snapshotDir string
	cacheKey, scopeKey     string
	warnings               []string
}

func (a *app) prepareInbox(ctx context.Context, opts inboxOptions) (q inboxQuery, tr i18n.Bundle, code int) {
	cfg, configErr := a.readConfig()
	// Falling back to GitHub on a broken config could prune unrelated ACKs.
	if configErr != nil && !strings.EqualFold(opts.platform, platformGitHub) {
		a.errln("error: cannot select a platform without a readable config")
		return q, tr, 1
	}
	var err error
	opts.platform, err = resolvePlatform(ctx, opts.platform, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return q, tr, 2
	}
	tr, code = a.resolveLang(opts.langFlag, cfg)
	if code != 0 {
		return q, tr, code
	}
	tr.GitLab = opts.platform == review.GitLab
	q, code = a.buildInboxQuery(ctx, cfg, opts)
	if configErr != nil {
		q.warnings = append(q.warnings, "config_unavailable")
	}
	return q, tr, code
}

func (a *app) buildInboxQuery(ctx context.Context, cfg config.Config, opts inboxOptions) (q inboxQuery, code int) {
	gitLab := opts.platform == review.GitLab
	if !opts.noDraftsSet {
		opts.noDrafts = cfg.ExcludeDrafts
	}
	opts.excludeRepos = mergeBotLists(cfg.IgnoreRepos, opts.excludeRepos)
	if !gitLab && !opts.changes && !opts.cacheSet {
		opts.cacheTTL = cfg.CacheTTLDuration
	}
	q.inboxOptions = opts
	q.filter = triage.NewBotFilter(opts.includeBots, mergeBotLists(cfg.IgnoreBots, splitCSV(opts.extraBots)))
	q.customBots = !q.includeBots && len(q.filter.ExtraBots) > 0
	var err error
	q.root, err = a.resolveConfigDir()
	if err != nil && (opts.changes || (gitLab && opts.cacheTTL > 0)) {
		a.errf("error: %v\n", err)
		return q, 1
	}
	if err != nil && !opts.noAcks {
		q.warnings = append(q.warnings, ackStateUnavailable)
	}
	q.cacheKey = config.InboxCacheKeyForRole(string(opts.role), opts.repoFilter, opts.limit)
	if gitLab {
		q.gitlabHost = cfg.GitLabHost
		err = a.prepareGitLabInbox(ctx, &q)
	} else {
		err = a.prepareGitHubInbox(ctx, &q)
	}
	if err != nil {
		a.errf("error: %v\n", err)
		return q, 1
	}
	if q.changes || (gitLab && q.cacheTTL > 0) {
		q.setInboxKeys()
	}
	return q, 0
}

func (a *app) prepareGitHubInbox(ctx context.Context, q *inboxQuery) error {
	svc, err := a.service(ctx)
	if err != nil {
		return err
	}
	q.github = svc
	// A live list includes the account ID. Only a possible cache hit needs a separate lookup.
	if q.cacheTTL <= 0 || q.root == "" {
		return nil
	}
	instance, err := stateInstanceDir(q.root, platformGitHub, svc.Host())
	if err != nil {
		return err
	}
	if _, err := os.Stat(instance); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	id, login, err := svc.CurrentUser(ctx)
	if err != nil {
		return err
	}
	return q.bindGitHub(id, login)
}

func (q *inboxQuery) bindGitHub(id int64, login string) error {
	if q.userID != 0 && q.userID != id {
		return errors.New("GitHub account changed during the query")
	}
	if !q.changes && (q.root == "" || (q.noAcks && q.cacheTTL <= 0)) {
		return nil
	}
	dir, err := githubAccountDir(q.root, q.github.Host(), id)
	if err != nil {
		return err
	}
	q.dir, q.userID, q.login = dir, id, login
	return nil
}

func (a *app) prepareGitLabInbox(ctx context.Context, q *inboxQuery) error {
	stars := q.sortBy == inboxSortStars
	svc, err := a.gitlabInbox(ctx, q.gitlabHost, stars, q.filter)
	if err != nil {
		return err
	}
	q.gitlab = svc
	needsState := q.cacheTTL > 0 || q.changes
	if !needsState && (q.noAcks || q.root == "") {
		return nil
	}
	instance, err := gitlabInstanceDir(q.root, q.gitlabHost)
	if err != nil {
		return err
	}
	if !needsState {
		// The first ordinary inbox needs no extra request until there is local state.
		if _, err := os.Stat(instance); errors.Is(err, os.ErrNotExist) {
			return nil
		}
	}
	q.dir, q.login, err = gitlabAccountDir(ctx, svc, instance)
	if err != nil {
		if needsState {
			return err
		}
		a.errf("warning: ignoring GitLab acknowledgments: %v\n", err)
		q.warnings = append(q.warnings, ackStateUnavailable)
	}
	return nil
}

func (q *inboxQuery) setInboxKeys() {
	bots := "all"
	if !q.includeBots {
		bots = fmt.Sprintf("%q", slices.Sorted(maps.Keys(q.filter.ExtraBots)))
	}
	base := q.cacheKey + "|bots=" + bots
	// GitLab skips activity pages for filtered bots and only requests stars on demand.
	if q.gitlab != nil {
		q.cacheKey = fmt.Sprintf("%s|stars=%t", base, q.sortBy == inboxSortStars)
	}
	if !q.changes {
		return
	}
	excluded := make([]string, len(q.excludeRepos))
	for i, repo := range q.excludeRepos {
		excluded[i] = strings.ToLower(strings.TrimSpace(repo))
	}
	slices.Sort(excluded)
	q.scopeKey = fmt.Sprintf("%s|noDrafts=%t|noAcks=%t|exclude=%q", base, q.noDrafts, q.noAcks, slices.Compact(excluded))
}

func (a *app) readInbox(ctx context.Context, q *inboxQuery, tr i18n.Bundle) (result inboxFetchResult, exitCode int) {
	fetched, code := a.fetchInbox(ctx, q, tr)
	if code != 0 {
		return fetched, code
	}
	var prev config.InboxSnapshot
	if q.changes {
		if err := q.prepareSnapshot(); err != nil {
			a.errf("error: could not save inbox snapshot: %v\n", err)
			return fetched, 1
		}
		prev = a.loadSnapshot(*q)
		if fetched.fromCache && fetched.fetchedAt.Before(prev.SavedAt) {
			fetched, code = a.fetchLiveInbox(ctx, q, tr)
			if code != 0 {
				return fetched, code
			}
		}
	}
	fetched.warnings = q.warnings
	prs := a.applyInboxPRFilters(fetched.prs, q.inboxOptions)
	acks := a.inboxAcks(ctx, *q, prs, &fetched, tr)
	fetched.triaged = triage.TriageAllForRoleWithAckInfo(q.role, prs, fetched.viewer, q.filter, acks)
	if q.changes {
		fetched.delta, code = a.computeAndSaveDelta(ctx, *q, prev, fetched)
	}
	return fetched, code
}

func (a *app) outputInbox(opts inboxOptions, fetched inboxFetchResult, tr i18n.Bundle) int {
	triaged, ackState := fetched.triaged, fetched.ackState
	effectiveSort, effectiveShowAll := resolveInboxDisplayModes(opts)
	sortTriagedPRs(triaged, effectiveSort)

	if opts.changes {
		return a.outputInboxChanges(opts, fetched, tr)
	}
	filteredOut := len(triaged) == 0 && len(fetched.prs) > 0
	switch opts.format {
	case inboxFormatJSON:
		if opts.compact {
			return a.writeJSONLine(summarizeInbox(opts, fetched, effectiveShowAll))
		}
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

func (a *app) applyInboxPRFilters(prs []review.Change, opts inboxOptions) []review.Change {
	if opts.noDrafts {
		prs = filterNonDrafts(prs)
	}
	prs = filterExcludedRepos(prs, opts.excludeRepos)
	if opts.staleAfter > 0 {
		prs = filterStalePRs(prs, a.now().UTC(), opts.staleAfter)
	}
	return filterMatchingChanges(prs, opts.match)
}

type inboxFetchResult struct {
	viewer    string
	userID    int64
	prs       []review.Change
	fromCache bool
	cacheAge  time.Duration
	fetchedAt time.Time
	triaged   []triage.TriagedPR
	ackState  config.State
	delta     triage.InboxDelta
	warnings  []string
}

func (r *inboxFetchResult) warn(code string) {
	if !slices.Contains(r.warnings, code) {
		r.warnings = append(r.warnings, code)
	}
}

func (q inboxQuery) cachedInbox(now time.Time) (result inboxFetchResult, hit bool) {
	entry, ok := config.LoadInboxCache(q.dir, q.cacheKey, q.cacheTTL, now)
	// A renamed user keeps their ACKs but must fetch a timeline with the new login.
	if !ok || entry.Viewer != q.login {
		return inboxFetchResult{}, false
	}
	if q.gitlab != nil {
		// Platform is deliberately absent from the serialized review.Change.
		for i := range entry.PRs {
			entry.PRs[i].Platform = review.GitLab
		}
	}
	return inboxFetchResult{viewer: entry.Viewer, userID: q.userID, prs: entry.PRs, fromCache: true, cacheAge: now.Sub(entry.FetchedAt), fetchedAt: entry.FetchedAt}, true
}

func (a *app) fetchInbox(ctx context.Context, q *inboxQuery, tr i18n.Bundle) (result inboxFetchResult, exitCode int) {
	if q.cacheTTL > 0 && q.dir != "" {
		if err := checkStateFile(q.dir, "inbox-cache.json"); err != nil {
			a.errf("error: %v\n", err)
			return inboxFetchResult{}, 1
		}
		if cached, ok := q.cachedInbox(a.now().UTC()); ok {
			return cached, 0
		}
	}
	return a.fetchLiveInbox(ctx, q, tr)
}

func (a *app) fetchLiveInbox(ctx context.Context, q *inboxQuery, tr i18n.Bundle) (result inboxFetchResult, exitCode int) {
	var svc inboxReader = q.github
	if q.gitlab != nil {
		svc = q.gitlab
	}
	fetched, code := a.listInbox(ctx, svc, q.role, q.repoFilter, q.limit, tr)
	if code != 0 {
		return fetched, code
	}
	if q.github != nil {
		if err := q.bindGitHub(fetched.userID, fetched.viewer); err != nil {
			a.errf("error: %v\n", err)
			return inboxFetchResult{}, 1
		}
	}
	if q.cacheTTL > 0 && q.dir != "" {
		fetched.fetchedAt = a.now().UTC()
		entry := config.InboxCacheEntry{Viewer: fetched.viewer, PRs: fetched.prs, FetchedAt: fetched.fetchedAt}
		if err := config.SaveInboxCache(q.dir, q.cacheKey, entry); err != nil {
			a.errf("warning: could not save inbox cache: %v\n", err)
		}
	}
	return fetched, code
}

func (a *app) listInbox(
	ctx context.Context, svc inboxReader, role triage.Role, repoFilter string, limit int, tr i18n.Bundle,
) (res inboxFetchResult, exitCode int) {
	list := svc.ListOpenPRs
	if role == triage.RoleReviewer {
		list = svc.ListReviewRequestedPRs
	}
	status := render.NewStatusLine(a.stderr)
	status.Update(tr.FetchingStatusForRole(role, 0))
	viewer, prs, err := list(ctx, repoFilter, limit, func(loaded int) {
		status.Update(tr.FetchingStatusForRole(role, loaded))
	})
	status.Clear()
	if err != nil {
		if tr.GitLab {
			a.errf("error fetching open MRs: %v\n", err)
		} else {
			a.errf("error fetching open PRs: %v\n", err)
		}
		return inboxFetchResult{}, 1
	}
	return inboxFetchResult{viewer: viewer.Login, userID: viewer.ID, prs: prs}, 0
}

func (a *app) inboxAcks(ctx context.Context, q inboxQuery, prs []review.Change, fetched *inboxFetchResult, tr i18n.Bundle) map[string]triage.AckInfo {
	if q.noAcks || q.dir == "" {
		return nil
	}
	var ok bool
	fetched.ackState, ok = a.loadAckState(q.dir)
	if !ok {
		fetched.warn(ackStateUnavailable)
	}
	if q.gitlab != nil {
		return a.gitlabInboxAcks(ctx, q, prs, fetched)
	}
	if !q.watch && legacyAcksPending(q.root, q.dir) {
		a.errln(tr.LegacyAckHint())
	}
	a.pruneStaleAcks(q, *fetched)
	return activeAckInfoMap(fetched.ackState, a.now().UTC())
}

func (a *app) loadAckState(dir string) (config.State, bool) {
	st, err := loadLocalAckState(dir)
	if err != nil {
		a.errf("warning: could not load local ack state: %v\n", err)
		return config.State{}, false
	}
	return st, true
}

func (a *app) pruneStaleAcks(q inboxQuery, fetched inboxFetchResult) {
	acks := fetched.ackState.Acks
	if len(acks) == 0 || q.role != triage.RoleAuthor || fetched.fromCache {
		return
	}
	if q.compact || q.match != "" || strings.TrimSpace(q.repoFilter) != "" || q.limit != 0 {
		return
	}
	openKeys := make(map[string]struct{}, len(fetched.prs))
	for _, pr := range fetched.prs {
		openKeys[pr.Key()] = struct{}{}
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
	dir := q.dir
	st, err := loadLocalAckState(dir)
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
			a.renderInboxItem(role, item, ackState, verbose, showStars, st, tr)
			if i < len(items)-1 && !compactBucket {
				a.outln()
			}
		}
		a.outln()
	}
	return shown
}

func (a *app) renderInboxItem(role triage.Role, item triage.TriagedPR, ackState config.State, verbose, showStars bool, st render.Style, tr i18n.Bundle) {
	pr := item.PR
	ref := pr.Ref()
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
	a.renderInboxDetails(role, &item, ackState, verbose, render.DefaultRuleWidth, st, tr)
}

func showInboxReason(role triage.Role, item *triage.TriagedPR) bool {
	if role == triage.RoleReviewer || item.AckedLocally || item.HasChangeRequest() {
		return true
	}
	if item.Bucket == triage.BucketApproved {
		return item.Platform == review.GitLab && item.PR.CIState == "PENDING"
	}
	return item.Bucket != triage.BucketWaitingReview
}

func (a *app) renderInboxDetails(
	role triage.Role, item *triage.TriagedPR, ackState config.State, verbose bool, ruleWidth int, st render.Style, tr i18n.Bundle,
) {
	pr, b := &item.PR, item.Bucket
	if !showInboxReason(role, item) {
		if pr.URL != "" {
			a.outf("  %s %s\n", st.Dim("└─"), st.Dim(pr.URL))
		}
		return
	}

	reason := tr.FormatTriageReasonForRole(role, *item)
	if item.AckedLocally {
		if note := ackState.AckNote(pr.Key()); note != "" {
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
			a.outf("  %s  %s\n", st.Dim("│"), st.Dim("\""+render.TruncateWidth(latest.Body, ruleWidth-7)+"\""))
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

func filterNonDrafts(prs []review.Change) []review.Change {
	out := make([]review.Change, 0, len(prs))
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
