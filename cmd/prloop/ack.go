package prloop

import (
	"context"
	"errors"
	"flag"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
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

func (a *app) runAck(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	undo := fs.Bool("undo", false, "Remove the local acknowledgment for the given PR")
	list := fs.Bool("list", false, "List all locally acknowledged PRs")
	clearAll := fs.Bool("clear", false, "Clear all locally acknowledged PRs")
	ackCI := fs.Bool("ci", false, "Also snooze current failing CI checks on this head commit (auto-wakes on new commits or new check failures)")
	allFlakes := fs.Bool("all-flakes", false, "Batch-snooze open failing PRs whose failing checks are all LIKELY_EXTERNAL_OR_FLAKE (requires --ci)")
	dryRun := fs.Bool("dry-run", false, "Preview PRs that --all-flakes would snooze without writing state.json")
	repoFilter := fs.String("repo", "", "Filter repositories when --all-flakes is set (comma-separated owner/repo)")
	limit := fs.Int("limit", 0, "Max open PRs to scan when --all-flakes is set (0 = all)")
	note := fs.String("note", "", "Optional local note explaining why this PR is acknowledged")
	untilArg := fs.String("until", "", "Automatically resurface after duration or date (e.g. 3d, 12h, 1w, 2026-12-27)")
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON (with --list or --all-flakes)")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := a.parseSubcommandFlags(fs, "ack", args, true); handled {
		return code
	}

	hasMetaFlags := *ackCI || strings.TrimSpace(*note) != "" || strings.TrimSpace(*untilArg) != ""
	check := ackFlagCheck{
		undo:         *undo,
		list:         *list,
		clearAll:     *clearAll,
		ackCI:        *ackCI,
		allFlakes:    *allFlakes,
		dryRun:       *dryRun,
		hasScopeFlag: strings.TrimSpace(*repoFilter) != "" || *limit > 0,
		hasPosArgs:   fs.NArg() > 0,
		jsonOut:      *jsonOut,
		hasMetaFlags: hasMetaFlags,
	}
	if err := validateAckFlags(check); err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	now := a.now().UTC()
	untilTime, err := config.ParseUntil(*untilArg, now)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	cfg := a.loadConfig()
	tr, langCode := a.resolveLang(*langFlag, cfg)
	if langCode != 0 {
		return langCode
	}
	st := render.NewStyleFor(a.stdout, *noColor)

	dir, err := a.configDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	switch {
	case *list:
		return a.runAckList(dir, fs.NArg(), *jsonOut, st, tr)
	case *clearAll:
		return a.runAckClear(dir, fs.NArg(), st, tr)
	case *allFlakes:
		opts := ackAllFlakesOptions{
			dryRun:     *dryRun,
			repoFilter: *repoFilter,
			limit:      *limit,
			note:       strings.TrimSpace(*note),
			until:      untilTime,
			jsonOut:    *jsonOut,
		}
		return a.runAckAllFlakes(ctx, dir, cfg, opts, now, st, tr)
	default:
		return a.runAckToggle(ctx, dir, fs.Args(), *undo, *ackCI, strings.TrimSpace(*note), now, untilTime, st, tr)
	}
}

type ackFlagCheck struct {
	undo         bool
	list         bool
	clearAll     bool
	ackCI        bool
	allFlakes    bool
	dryRun       bool
	hasScopeFlag bool
	hasPosArgs   bool
	jsonOut      bool
	hasMetaFlags bool
}

func validateAckFlags(c ackFlagCheck) error {
	modes := 0
	for _, on := range []bool{c.undo, c.list, c.clearAll} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("--list, --clear, and --undo are mutually exclusive")
	}
	if (c.hasMetaFlags || c.allFlakes) && modes > 0 {
		return errors.New("--ci, --all-flakes, --note, and --until cannot be combined with --undo, --list, or --clear")
	}
	if c.allFlakes && !c.ackCI {
		return errors.New("--all-flakes requires --ci")
	}
	if c.allFlakes && c.hasPosArgs {
		return errors.New("--all-flakes cannot be combined with explicit PR arguments")
	}
	if (c.dryRun || c.hasScopeFlag) && !c.allFlakes {
		return errors.New("--dry-run, --repo, and --limit require --all-flakes")
	}
	if c.jsonOut && !c.list && !c.allFlakes {
		return errors.New("--json can only be used with --list or --all-flakes")
	}
	return nil
}

func (a *app) runAckList(dir string, extraArgs int, jsonOut bool, style render.Style, tr i18n.Bundle) int {
	if extraArgs > 0 {
		a.errln("usage: gh prloop ack --list [--json]")
		return 2
	}
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("error loading state: %v\n", err)
		return 1
	}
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

func (a *app) runAckClear(dir string, extraArgs int, style render.Style, tr i18n.Bundle) int {
	if extraArgs > 0 {
		a.errln("usage: gh prloop ack --clear")
		return 2
	}
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("error loading state: %v\n", err)
		return 1
	}
	count := len(st.Acks)
	st.ClearAcks()
	if err := config.SaveState(dir, st); err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	a.outln(style.Green("✓ " + tr.AckCleared(count)))
	return 0
}

func (a *app) runAckToggle(ctx context.Context, dir string, args []string, undo, ackCI bool, note string, now, until time.Time, style render.Style, tr i18n.Bundle) int {
	refs, code := a.resolveAckRefs(ctx, args)
	if code != 0 {
		return code
	}
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("error loading state: %v\n", err)
		return 1
	}

	if undo {
		return a.applyAckUndo(dir, st, refs, style, tr)
	}
	if ackCI {
		return a.applyAckCI(ctx, dir, st, refs, note, now, until, style, tr)
	}
	return a.applyAckSet(dir, st, refs, note, now, until, style, tr)
}

func (a *app) applyAckUndo(dir string, st config.State, refs []github.PRRef, style render.Style, tr i18n.Bundle) int {
	var removed, missing []github.PRRef
	for _, ref := range refs {
		key := config.AckKey(ref.Owner+"/"+ref.Repo, ref.Number)
		if st.DeleteAck(key) {
			removed = append(removed, ref)
		} else {
			missing = append(missing, ref)
		}
	}
	if len(removed) > 0 {
		if err := config.SaveState(dir, st); err != nil {
			a.errf("error saving state: %v\n", err)
			return 1
		}
	}
	for _, ref := range removed {
		a.outln(style.Green("✓ " + tr.AckRemoved(ref.String())))
	}
	for _, ref := range missing {
		a.outln(style.Dim("○ " + tr.AckMissing(ref.String())))
	}
	return 0
}

func (a *app) applyAckSet(dir string, st config.State, refs []github.PRRef, note string, now, until time.Time, style render.Style, tr i18n.Bundle) int {
	for _, ref := range refs {
		key := config.AckKey(ref.Owner+"/"+ref.Repo, ref.Number)
		st.SetAckWithMeta(key, now, note, until)
	}
	if err := config.SaveState(dir, st); err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	ts := now.Format("2006-01-02 15:04 UTC")
	untilStr := ""
	if !until.IsZero() {
		untilStr = until.UTC().Format("2006-01-02 15:04 UTC")
	}
	for _, ref := range refs {
		a.outln(style.Green("✓ " + tr.AckSavedWithMeta(ref.String(), ts, untilStr, note)))
	}
	return 0
}

type ciAckSnapshot struct {
	ref     github.PRRef
	headSHA string
	checks  []string
	noFail  bool
	err     error
}

func (a *app) applyAckCI(ctx context.Context, dir string, st config.State, refs []github.PRRef, note string, now, until time.Time, style render.Style, tr i18n.Bundle) int {
	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	snaps := fetchCIAckSnapshots(ctx, svc, refs)

	var untilPtr *time.Time
	if !until.IsZero() {
		u := until.UTC()
		untilPtr = &u
	}
	saved := 0
	hasErr := false
	for _, snap := range snaps {
		if snap.err != nil {
			a.errf("error fetching %s: %v\n", snap.ref, snap.err)
			hasErr = true
			continue
		}
		if snap.noFail {
			a.outln(style.Yellow("! " + tr.AckCINoFailing(snap.ref.String())))
			hasErr = true
			continue
		}
		key := config.AckKey(snap.ref.Owner+"/"+snap.ref.Repo, snap.ref.Number)
		st.SetAckWithMetaEntry(key, now, config.AckMeta{
			Note:            note,
			Until:           untilPtr,
			CIHeadSHA:       snap.headSHA,
			CIFailingChecks: snap.checks,
		})
		saved++
	}
	if saved > 0 {
		if err := config.SaveState(dir, st); err != nil {
			a.errf("error saving state: %v\n", err)
			return 1
		}
	}
	untilStr := ""
	if untilPtr != nil {
		untilStr = untilPtr.Format("2006-01-02 15:04 UTC")
	}
	for _, snap := range snaps {
		if snap.err != nil || snap.noFail {
			continue
		}
		a.outln(style.Green("✓ " + tr.AckCISaved(snap.ref.String(), snap.headSHA, len(snap.checks), untilStr, note)))
	}
	if hasErr {
		return 1
	}
	return 0
}

func fetchCIAckSnapshots(ctx context.Context, svc githubService, refs []github.PRRef) []ciAckSnapshot {
	out := make([]ciAckSnapshot, len(refs))
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentPRDiagnoses)
	for i, ref := range refs {
		wg.Add(1)
		go func(idx int, target github.PRRef) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				out[idx] = ciAckSnapshot{ref: target, err: ctx.Err()}
				return
			}
			_, pr, err := svc.GetPullRequest(ctx, target)
			if err != nil {
				out[idx] = ciAckSnapshot{ref: target, err: err}
				return
			}
			if strings.TrimSpace(pr.HeadSHA) == "" {
				out[idx] = ciAckSnapshot{ref: target, err: errors.New("PR has no head commit SHA")}
				return
			}
			failing := triage.FailingCheckNames(pr.Checks)
			if len(failing) == 0 && pr.CIState != "FAILURE" && pr.CIState != "ERROR" {
				out[idx] = ciAckSnapshot{ref: target, noFail: true}
				return
			}
			out[idx] = ciAckSnapshot{ref: target, headSHA: pr.HeadSHA, checks: failing}
		}(i, ref)
	}
	wg.Wait()
	return out
}

func (a *app) resolveAckRefs(ctx context.Context, args []string) (refs []github.PRRef, exitCode int) {
	if len(args) == 0 {
		svc, err := a.service(ctx)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, 1
		}
		ref, err := a.currentPR(ctx, svc)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, 1
		}
		return []github.PRRef{ref}, 0
	}
	return a.parseUniquePRRefs(args)
}
