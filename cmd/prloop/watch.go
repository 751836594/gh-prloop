package prloop

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	defaultWatchInterval = 5 * time.Minute
	minWatchInterval     = 30 * time.Second
)

type watchOptions struct {
	interval     time.Duration
	count        int
	notify       bool
	role         triage.Role
	repoFilter   string
	limit        int
	bucketFilter map[triage.Bucket]struct{}
	noDrafts     bool
	noAcks       bool
	includeBots  bool
	extraBots    []string
	langFlag     string
	jsonOut      bool
	noColor      bool
}

func (a *app) runWatch(ctx context.Context, args []string) int {
	opts, cfg, handled, code := a.parseWatchOptions(args)
	if handled {
		return code
	}

	tr, langCode := a.resolveLang(opts.langFlag, cfg)
	if langCode != 0 {
		return langCode
	}
	dir, err := a.resolveConfigDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	st := render.NewStyleFor(a.stdout, opts.noColor)
	if !opts.jsonOut {
		meta := tr.WatchMeta(opts.interval, opts.repoFilter, opts.notify)
		a.outstr(render.HeaderCardLines(st, tr.WatchTitle(opts.role), meta, nil))
	}

	sleepFn := a.sleep
	if sleepFn == nil {
		sleepFn = sleepWithContext
	}
	for tick := 1; opts.count == 0 || tick <= opts.count; tick++ {
		if tick > 1 {
			if err := sleepFn(ctx, opts.interval); err != nil {
				return 0
			}
		}
		if code := a.runWatchTick(ctx, dir, tick, opts, cfg, st, tr); code != 0 {
			if ctx.Err() != nil {
				return 0
			}
			if opts.count == 1 {
				return code
			}
			a.errf("[%s] warning: poll failed; will retry next interval\n", a.now().Local().Format("15:04:05"))
		}
	}
	return 0
}

func (a *app) parseWatchOptions(args []string) (opts watchOptions, cfg config.Config, handled bool, exitCode int) {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	interval := fs.Duration("interval", defaultWatchInterval, "Polling interval (minimum 30s, default 5m)")
	count := fs.Int("count", 0, "Number of polling cycles before exiting (0 = run until Ctrl+C)")
	notify := fs.Bool("notify", false, "Send a desktop notification when new PR changes are detected")
	repoFilter := fs.String("repo", "", "Filter to one or more repositories (comma-separated owner/repo)")
	roleArg := fs.String("role", "author", "Triage role: author (default, your open PRs) or reviewer (review-requested:@me)")
	limit := fs.Int("limit", 0, "Max open PRs to fetch (0 = all)")
	bucketArg := fs.String("bucket", "", "Comma-separated buckets to watch (e.g. ACTION_REQUIRED,CI_FAILED)")
	noDrafts := fs.Bool("no-drafts", false, "Exclude draft PRs from watch results")
	noAcks := fs.Bool("no-acks", false, "Ignore local acknowledgments saved by gh prloop ack")
	includeBots := fs.Bool("include-bots", false, "Do not filter out automated bot comments/reviews")
	extraBots := fs.String("ignore-bots", "", "Comma-separated extra bot logins to ignore")
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	jsonOut := fs.Bool("json", false, "Emit one compact JSON delta object per baseline/change event (NDJSON)")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if h, code := a.parseSubcommandFlags(fs, "watch", args, false); h {
		return watchOptions{}, config.Config{}, true, code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q (use --repo owner/repo to filter)\n", fs.Arg(0))
		return watchOptions{}, config.Config{}, true, 2
	}
	if *interval < minWatchInterval {
		a.errf("error: --interval must be >= %s (got %s)\n", minWatchInterval, *interval)
		return watchOptions{}, config.Config{}, true, 2
	}
	if *count < 0 {
		a.errln("error: --count must be >= 0")
		return watchOptions{}, config.Config{}, true, 2
	}
	role, err := triage.ParseRole(*roleArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return watchOptions{}, config.Config{}, true, 2
	}
	bucketFilter, err := parseBucketFilter(*bucketArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return watchOptions{}, config.Config{}, true, 2
	}

	cfg = a.loadConfig()
	excludeDrafts := cfg.ExcludeDrafts
	if flagProvided(fs, "no-drafts") {
		excludeDrafts = *noDrafts
	}
	opts = watchOptions{
		interval:     *interval,
		count:        *count,
		notify:       *notify,
		role:         role,
		repoFilter:   *repoFilter,
		limit:        *limit,
		bucketFilter: bucketFilter,
		noDrafts:     excludeDrafts,
		noAcks:       *noAcks,
		includeBots:  *includeBots,
		extraBots:    splitCSV(*extraBots),
		langFlag:     *langFlag,
		jsonOut:      *jsonOut,
		noColor:      *noColor,
	}
	return opts, cfg, false, 0
}

func (a *app) runWatchTick(
	ctx context.Context,
	dir string,
	tick int,
	opts watchOptions,
	cfg config.Config,
	st render.Style,
	tr i18n.Bundle,
) int {
	fetched, code := a.fetchInboxPRs(ctx, opts.role, opts.repoFilter, opts.limit, 0, tr)
	if code != 0 {
		return code
	}

	prs := fetched.prs
	if opts.noDrafts {
		prs = filterNonDrafts(prs)
	}
	prs = filterExcludedRepos(prs, cfg.IgnoreRepos)
	var acks map[string]triage.AckInfo
	if !opts.noAcks {
		ackState := a.loadAckState()
		a.pruneStaleAcks(ackState.Acks, opts.role, opts.repoFilter, opts.limit, false, fetched.prs)
		acks = activeAckInfoMap(ackState, a.now().UTC())
	}

	filter := triage.NewBotFilter(opts.includeBots, mergeBotLists(cfg.IgnoreBots, opts.extraBots))
	triaged := triage.TriageAllForRoleWithAckInfo(opts.role, prs, fetched.viewer, filter, acks)
	delta := a.computeAndSaveDelta(ctx, dir, opts.role, opts.repoFilter, opts.limit, fetched.viewer, triaged, opts.bucketFilter)

	if opts.jsonOut {
		if delta.Baseline || len(delta.Changes) > 0 {
			return a.writeJSONLine(delta)
		}
		return 0
	}

	ts := a.now().Local().Format("15:04:05")
	if delta.Baseline {
		a.outln("  " + st.Green("✓ "+tr.WatchBaselineWaiting(delta.CurrentOpen)))
		return 0
	}
	if len(delta.Changes) == 0 {
		if tick == 1 {
			a.outln("  " + st.Dim(fmt.Sprintf("[%s] %s", ts, tr.WatchQuietStart(delta.CurrentOpen))))
		}
		return 0
	}

	a.outln()
	a.renderInboxDelta(tr.WatchTitle(opts.role)+" · "+ts, fetched.viewer, delta, false, 0, st, tr)
	if opts.notify {
		a.sendWatchNotification(ctx, delta, tr)
	}
	return 0
}

func (a *app) writeJSONLine(v any) int {
	enc := json.NewEncoder(a.stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		a.errf("error encoding JSON: %v\n", err)
		return 1
	}
	return 0
}

func (a *app) sendWatchNotification(ctx context.Context, delta triage.InboxDelta, tr i18n.Bundle) {
	notifyFn := a.notify
	if notifyFn == nil {
		notifyFn = sendDesktopNotification
	}
	body := formatWatchNotifyBody(delta, tr)
	if err := notifyFn(ctx, tr.WatchNotifyTitle(), body); err != nil {
		a.errf("warning: desktop notification failed: %v\n", err)
	}
}

func formatWatchNotifyBody(delta triage.InboxDelta, tr i18n.Bundle) string {
	counts := map[triage.DeltaKind]int{}
	for _, ch := range delta.Changes {
		if ch.Kind == triage.DeltaRemoved {
			counts[triage.DeltaClosed]++
		} else {
			counts[ch.Kind]++
		}
	}
	order := []triage.DeltaKind{
		triage.DeltaNewFeedback,
		triage.DeltaMerged,
		triage.DeltaBucketChanged,
		triage.DeltaCIChanged,
		triage.DeltaNewPR,
		triage.DeltaClosed,
	}
	var parts []string
	for _, k := range order {
		if n := counts[k]; n > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", tr.DeltaShortLabel(k), n))
		}
	}
	return strings.Join(parts, " · ")
}

func sleepWithContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// sendDesktopNotification delivers a best-effort native notification without shell interpolation.
func sendDesktopNotification(ctx context.Context, title, body string) error {
	switch runtime.GOOS {
	case "darwin":
		if _, err := exec.LookPath("osascript"); err != nil {
			return nil
		}
		script := "on run argv\ndisplay notification (item 2 of argv) with title (item 1 of argv)\nend run"
		return exec.CommandContext(ctx, "osascript", "-e", script, title, body).Run()
	case "linux":
		if _, err := exec.LookPath("notify-send"); err != nil {
			return nil
		}
		return exec.CommandContext(ctx, "notify-send", title, body).Run()
	default:
		return nil
	}
}
