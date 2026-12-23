package prloop

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/i18n"
	"github.com/junwen-lu/gh-prloop/internal/render"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

const (
	defaultWatchInterval = 5 * time.Minute
	minWatchInterval     = 30 * time.Second
)

type watchOptions struct {
	interval time.Duration
	count    int
	notify   bool
	inboxOptions
	jsonOut bool
}

func (a *app) runWatch(ctx context.Context, args []string) int {
	opts, handled, code := a.parseWatchOptions(args)
	if handled {
		return code
	}

	q, tr, code := a.prepareInbox(ctx, opts.inboxOptions)
	if code != 0 {
		return code
	}
	q.watch = true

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
		if code := a.runWatchTick(ctx, &q, tick, opts, st, tr); code != 0 {
			if ctx.Err() != nil {
				return 0
			}
			if tick == opts.count {
				return code
			}
			a.errf("[%s] warning: poll failed; will retry next interval\n", a.now().Local().Format("15:04:05"))
		}
	}
	return 0
}

func (q *inboxQuery) prepareSnapshot() error {
	q.snapshotDir = q.dir
	if q.watch {
		// Each watch owns a file so concurrent scopes never rewrite each other's snapshots.
		key := fmt.Sprintf("%s|buckets=%q", q.scopeKey, slices.Sorted(maps.Keys(q.bucketFilter)))
		base := filepath.Join(q.dir, "watch")
		if err := config.CheckStateDirectory(base); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		q.snapshotDir = filepath.Join(base, fmt.Sprintf("%x", sha256.Sum256([]byte(key))))
	}
	return checkStateFile(q.snapshotDir, "snapshot.json")
}

func (a *app) parseWatchOptions(args []string) (opts watchOptions, handled bool, exitCode int) {
	fs := flag.NewFlagSet("watch", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	platform := fs.String("platform", "", "Platform: github, gitlab, or auto")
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
		return watchOptions{}, true, code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q (use --repo owner/repo to filter)\n", fs.Arg(0))
		return watchOptions{}, true, 2
	}
	if *interval < minWatchInterval {
		a.errf("error: --interval must be >= %s (got %s)\n", minWatchInterval, *interval)
		return watchOptions{}, true, 2
	}
	if *count < 0 {
		a.errln("error: --count must be >= 0")
		return watchOptions{}, true, 2
	}
	role, err := triage.ParseRole(*roleArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return watchOptions{}, true, 2
	}
	bucketFilter, err := parseBucketFilter(*bucketArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return watchOptions{}, true, 2
	}

	if flagProvided(fs, "platform") && strings.TrimSpace(*platform) == "" {
		a.errln("error: invalid --platform (expected github, gitlab, or auto)")
		return watchOptions{}, true, 2
	}
	opts = watchOptions{
		interval: *interval, count: *count, notify: *notify, jsonOut: *jsonOut,
		inboxOptions: inboxOptions{
			platform: strings.TrimSpace(*platform), role: role, repoFilter: *repoFilter, limit: *limit,
			bucketFilter: bucketFilter, noDrafts: *noDrafts, noDraftsSet: flagProvided(fs, "no-drafts"),
			noAcks: *noAcks, includeBots: *includeBots, extraBots: *extraBots,
			langFlag: *langFlag, noColor: *noColor, changes: true,
		},
	}
	return opts, false, 0
}

func (a *app) runWatchTick(ctx context.Context, q *inboxQuery, tick int, opts watchOptions, st render.Style, tr i18n.Bundle) int {
	fetched, code := a.readInbox(ctx, q, tr)
	if code != 0 {
		return code
	}
	delta := fetched.delta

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
		if !tr.GitLab && ch.Kind == triage.DeltaRemoved {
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
		triage.DeltaRemoved,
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
