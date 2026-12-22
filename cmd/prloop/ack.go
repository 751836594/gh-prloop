package prloop

import (
	"context"
	"errors"
	"flag"
	"sort"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

type ackListJSONEntry struct {
	AckedAt         time.Time  `json:"ackedAt"`
	Note            string     `json:"note,omitempty"`
	Until           *time.Time `json:"until,omitempty"`
	CIHeadSHA       string     `json:"ciHeadSha,omitempty"`
	CIFailingChecks []string   `json:"ciFailingChecks,omitempty"`
	Expired         bool       `json:"expired,omitempty"`
}

func activeAckInfoMap(st config.State, now time.Time) map[string]triage.AckInfo {
	active := st.ActiveAcks(now)
	if len(active) == 0 {
		return nil
	}
	out := make(map[string]triage.AckInfo, len(active))
	for k, ts := range active {
		meta := st.AckMeta[k]
		out[k] = triage.AckInfo{
			At:              ts,
			CIHeadSHA:       meta.CIHeadSHA,
			CIFailingChecks: meta.CIFailingChecks,
		}
	}
	return out
}

type ackOptions struct {
	platform, langFlag, note, repoFilter   string
	confirmAccount                         string
	undo, list, clearAll, ackCI, allFlakes bool
	dryRun, jsonOut, noColor, importLegacy bool
	limit                                  int
	now, until                             time.Time
	args                                   []string
}

func (a *app) parseAckOptions(args []string) (o ackOptions, handled bool, code int) {
	fs := flag.NewFlagSet("ack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	fs.StringVar(&o.platform, "platform", "", "Platform: github, gitlab, or auto")
	fs.BoolVar(&o.undo, "undo", false, "Remove the local acknowledgment for a PR or MR")
	fs.BoolVar(&o.list, "list", false, "List local acknowledgments")
	fs.BoolVar(&o.clearAll, "clear", false, "Clear local acknowledgments")
	fs.BoolVar(&o.ackCI, "ci", false, "Snooze failing checks on this head commit")
	fs.BoolVar(&o.allFlakes, "all-flakes", false, "Batch-snooze likely CI flakes (requires --ci)")
	fs.BoolVar(&o.importLegacy, "import-legacy", false, "Copy legacy GitHub acknowledgments to the current account")
	fs.StringVar(&o.confirmAccount, "confirm-account", "", "Confirm the host/userId shown by --import-legacy --dry-run")
	fs.BoolVar(&o.dryRun, "dry-run", false, "Preview --all-flakes or --import-legacy without writing state.json")
	fs.StringVar(&o.repoFilter, "repo", "", "Filter repositories when --all-flakes is set")
	fs.IntVar(&o.limit, "limit", 0, "Max open PRs or MRs to scan with --all-flakes (0 = all)")
	fs.StringVar(&o.note, "note", "", "Optional local note explaining the acknowledgment")
	until := fs.String("until", "", "Automatically resurface after a duration or date")
	fs.StringVar(&o.langFlag, "lang", "", "Output language (en, zh, auto)")
	fs.BoolVar(&o.jsonOut, "json", false, "Output JSON with --list, --all-flakes, or --import-legacy")
	fs.BoolVar(&o.noColor, "no-color", false, "Disable ANSI color output")
	if h, c := a.parseSubcommandFlags(fs, "ack", args, true); h {
		return o, true, c
	}
	if flagProvided(fs, "confirm-account") && (!o.importLegacy || o.dryRun) {
		a.errln("error: --confirm-account requires --import-legacy without --dry-run")
		return o, true, 2
	}
	if flagProvided(fs, "platform") && strings.TrimSpace(o.platform) == "" {
		a.errln("error: invalid --platform (expected github, gitlab, or auto)")
		return o, true, 2
	}
	o.args, o.note, o.now = fs.Args(), strings.TrimSpace(o.note), a.now().UTC()
	if err := o.validate(*until); err != nil {
		a.errf("error: %v\n", err)
		return o, true, 2
	}
	var err error
	o.until, err = config.ParseUntil(*until, o.now)
	if err != nil {
		a.errf("error: %v\n", err)
		return o, true, 2
	}
	return o, false, 0
}

func (c ackOptions) validate(until string) error {
	if c.importLegacy {
		return c.validateLegacyImport(until)
	}
	modes := 0
	for _, on := range []bool{c.undo, c.list, c.clearAll} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("--list, --clear, and --undo are mutually exclusive")
	}
	if (c.note != "" || strings.TrimSpace(until) != "" || c.allFlakes) && modes > 0 {
		return errors.New("--all-flakes, --note, and --until cannot be combined with --undo, --list, or --clear")
	}
	if c.jsonOut && !c.list && !c.allFlakes {
		return errors.New("--json can only be used with --list, --all-flakes, or --import-legacy")
	}
	if (c.list || c.clearAll) && len(c.args) > 0 {
		return errors.New("--list and --clear do not accept references")
	}
	return c.validateFlakeOptions()
}

func (c ackOptions) validateFlakeOptions() error {
	if c.allFlakes && !c.ackCI {
		return errors.New("--all-flakes requires --ci")
	}
	if c.allFlakes && len(c.args) > 0 {
		return errors.New("--all-flakes cannot be combined with explicit PR or MR references")
	}
	if c.dryRun && !c.allFlakes {
		return errors.New("--dry-run requires --all-flakes or --import-legacy")
	}
	if (strings.TrimSpace(c.repoFilter) != "" || c.limit > 0) && !c.allFlakes {
		return errors.New("--repo and --limit require --all-flakes")
	}
	return nil
}

func (o ackOptions) usesCurrentBranch() bool {
	return len(o.args) == 0 && !o.list && !o.clearAll && !o.allFlakes && !o.importLegacy
}

func (o ackOptions) managesAcks() bool {
	return o.undo || o.list || o.clearAll
}

func (a *app) runAck(ctx context.Context, args []string) int {
	o, handled, code := a.parseAckOptions(args)
	if handled {
		return code
	}
	inferred, err := referencesPlatform(o.args)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	cfg, cfgErr := a.readConfig()
	platform, err := selectPlatform(o.platform, inferred, cfg.DefaultPlatform)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	if cfgErr != nil && !strings.EqualFold(o.platform, platformGitHub) && inferred != platformGitHub {
		a.errln("error: cannot select a platform without a readable config")
		return 1
	}
	var projects map[string]string
	if platform == platformAuto || (platform == review.GitLab && o.usesCurrentBranch()) {
		platform, projects, code = a.branchPlatform(ctx, platform, cfg)
		if code != 0 {
			return code
		}
	}
	if o.importLegacy && platform != platformGitHub {
		a.errln("error: --import-legacy requires GitHub")
		return 2
	}
	tr, code := a.resolveLang(o.langFlag, cfg)
	if code != 0 {
		return code
	}
	dir, err := a.resolveConfigDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	st := render.NewStyleFor(a.stdout, o.noColor)
	if platform == review.GitLab {
		tr.GitLab = true
		return a.runGitLabAck(ctx, dir, cfg, projects, o, st, tr)
	}
	return a.runGitHubAck(ctx, dir, cfg, o, st, tr)
}

func (a *app) runGitHubAck(ctx context.Context, root string, cfg config.Config, o ackOptions, st render.Style, tr i18n.Bundle) int {
	if o.ackCI && o.managesAcks() {
		a.errln("error: --ci with --undo, --list, or --clear requires GitLab")
		return 2
	}
	svc, refs, code := a.resolveGitHubRefs(ctx, o.args, o.usesCurrentBranch())
	if code != 0 {
		return code
	}
	if o.allFlakes {
		return a.runAckAllFlakes(ctx, svc, root, cfg, o, st, tr)
	}
	id, login, err := svc.CurrentUser(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	dir, err := githubAccountDir(root, svc.Host(), id)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	if o.importLegacy {
		return a.importLegacyAcks(root, dir, svc.Host(), id, login, o, tr)
	}
	if legacyAcksPending(root, dir) {
		a.errln(tr.LegacyAckHint())
	}
	if o.ackCI {
		snaps := fetchCIAckSnapshots(ctx, svc, refs)
		return a.saveCIAckSnapshots(dir, snaps, o, st, tr)
	}
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = ref.String()
	}
	return a.runLocalAck(dir, o, names, st, tr)
}

func (a *app) runLocalAck(dir string, o ackOptions, refs []string, style render.Style, tr i18n.Bundle) int {
	switch {
	case o.list:
		st, err := config.LoadState(dir)
		if err != nil {
			a.errf("error loading state: %v\n", err)
			return 1
		}
		return a.runAckList(st, o.jsonOut, style, tr)
	case o.clearAll:
		return a.runAckClear(dir, style, tr)
	case o.undo:
		return a.applyAckUndo(dir, refs, style, tr)
	default:
		return a.applyAckSet(dir, refs, o, style, tr)
	}
}

func (a *app) runAckList(st config.State, jsonOut bool, style render.Style, tr i18n.Bundle) int {
	now := a.now().UTC()
	if jsonOut {
		return a.writeJSON(buildAckJSONMap(st, now))
	}
	if len(st.Acks) == 0 {
		a.outln("  " + style.Dim(tr.AckEmpty()))
		return 0
	}
	keys := make([]string, 0, len(st.Acks))
	keyW := 0
	for k := range st.Acks {
		keys = append(keys, k)
		keyW = max(keyW, render.DisplayWidth(k))
	}
	sort.Strings(keys)
	a.outstr(render.HeaderCardLines(style, "gh-prloop ack", tr.AckListHeader(len(keys)), []string{style.Dim(tr.AckListSubtitle())}))
	a.outln()
	tsLabel := tr.AckListTimestampLabel()
	for i, k := range keys {
		branch := "├─"
		cont := "│ "
		if i == len(keys)-1 {
			branch = "└─"
			cont = "  "
		}
		meta := st.AckMeta[k]
		a.outf("  %s %s  %s\n",
			style.Dim(branch),
			style.Bold(render.PadRight(k, keyW)),
			formatAckListMeta(style, tr, tsLabel, st.Acks[k], meta, now),
		)
		if meta.Note != "" {
			a.outf("  %s   %s\n",
				style.Dim(cont),
				style.Dim("\""+render.TruncateWidth(meta.Note, render.DefaultRuleWidth-9)+"\""),
			)
		}
	}
	return 0
}

func buildAckJSONMap(st config.State, now time.Time) map[string]ackListJSONEntry {
	out := make(map[string]ackListJSONEntry, len(st.Acks))
	for k, ts := range st.Acks {
		meta := st.AckMeta[k]
		out[k] = ackListJSONEntry{
			AckedAt:         ts,
			Note:            meta.Note,
			Until:           meta.Until,
			CIHeadSHA:       meta.CIHeadSHA,
			CIFailingChecks: meta.CIFailingChecks,
			Expired:         st.IsAckExpired(k, now),
		}
	}
	return out
}

func formatAckListMeta(style render.Style, tr i18n.Bundle, tsLabel string, ackedAt time.Time, meta config.AckMeta, now time.Time) string {
	parts := []string{style.Dim(tsLabel + " " + ackedAt.UTC().Format("2006-01-02 15:04 UTC"))}
	if meta.CIHeadSHA != "" {
		parts = append(parts, style.Magenta(tr.AckCIBadge(meta.CIHeadSHA, len(meta.CIFailingChecks))))
	}
	if meta.Until != nil && !meta.Until.IsZero() {
		expired := !now.Before(meta.Until.UTC())
		status := tr.AckUntilStatus(meta.Until.UTC().Sub(now), expired)
		if expired {
			parts = append(parts, style.Yellow(status))
		} else {
			parts = append(parts, style.Cyan(status))
		}
	}
	return strings.Join(parts, style.Dim("  ·  "))
}

func (a *app) runAckClear(dir string, style render.Style, tr i18n.Bundle) int {
	var count int
	err := config.UpdateState(dir, func(st *config.State) bool {
		count = len(st.Acks)
		st.ClearAcks()
		return true
	})
	if err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	a.outln(style.Green("✓ " + tr.AckCleared(count)))
	return 0
}

func (a *app) applyAckUndo(dir string, refs []string, style render.Style, tr i18n.Bundle) int {
	var removed, missing []string
	err := config.UpdateState(dir, func(st *config.State) bool {
		for _, ref := range refs {
			if st.DeleteAck(ref) {
				removed = append(removed, ref)
			} else {
				missing = append(missing, ref)
			}
		}
		return len(removed) > 0
	})
	if err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	for _, ref := range removed {
		a.outln(style.Green("✓ " + tr.AckRemoved(ref)))
	}
	for _, ref := range missing {
		a.outln(style.Dim("○ " + tr.AckMissing(ref)))
	}
	return 0
}

func (a *app) applyAckSet(dir string, refs []string, o ackOptions, style render.Style, tr i18n.Bundle) int {
	err := config.UpdateState(dir, func(st *config.State) bool {
		for _, ref := range refs {
			st.SetAckWithMeta(ref, o.now, o.note, o.until)
		}
		return true
	})
	if err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	ts := o.now.Format("2006-01-02 15:04 UTC")
	untilStr := ""
	if !o.until.IsZero() {
		untilStr = o.until.UTC().Format("2006-01-02 15:04 UTC")
	}
	for _, ref := range refs {
		a.outln(style.Green("✓ " + tr.AckSavedWithMeta(ref, ts, untilStr, o.note)))
	}
	return 0
}

type ciAckSnapshot struct {
	ackFlakeEntry
	err error
}

func (a *app) saveCIAckSnapshots(dir string, snaps []ciAckSnapshot, o ackOptions, style render.Style, tr i18n.Bundle) int {
	entries := make([]ackFlakeEntry, 0, len(snaps))
	code := 0
	for _, snap := range snaps {
		switch {
		case snap.err != nil:
			a.errf("error fetching %s: %v\n", snap.PR, snap.err)
			code = 1
		case snap.HeadSHA == "":
			a.outln(style.Yellow("! " + tr.AckCINoFailing(snap.PR)))
			code = 1
		default:
			entries = append(entries, snap.ackFlakeEntry)
		}
	}
	if len(entries) == 0 {
		return code
	}
	if err := persistFlakeAcks(dir, entries, o); err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	until := ""
	if !o.until.IsZero() {
		until = o.until.UTC().Format("2006-01-02 15:04 UTC")
	}
	for _, e := range entries {
		a.outln(style.Green("✓ " + tr.AckCISaved(e.PR, e.HeadSHA, len(e.FailingChecks), until, o.note)))
	}
	return code
}

func fetchCIAckSnapshots(ctx context.Context, svc githubService, refs []github.PRRef) []ciAckSnapshot {
	out := make([]ciAckSnapshot, len(refs))
	forEachCI(len(refs), maxConcurrentPRDiagnoses, func(i int) {
		snap := &out[i]
		snap.PR = refs[i].String()
		if snap.err = ctx.Err(); snap.err != nil {
			return
		}
		_, pr, err := svc.GetPullRequest(ctx, refs[i])
		if err != nil {
			snap.err = err
			return
		}
		if strings.TrimSpace(pr.HeadSHA) == "" {
			snap.err = errors.New("PR has no head commit SHA")
			return
		}
		snap.FailingChecks = triage.FailingCheckNames(pr.Checks)
		if len(snap.FailingChecks) > 0 || pr.CIState == "FAILURE" || pr.CIState == "ERROR" {
			snap.HeadSHA = pr.HeadSHA
		}
	})
	return out
}
