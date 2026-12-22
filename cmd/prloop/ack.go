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
	"github.com/751836594/gh-prloop/internal/gitlab"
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
	undo, list, clearAll, ackCI, allFlakes bool
	dryRun, jsonOut, noColor               bool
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
	fs.BoolVar(&o.ackCI, "ci", false, "Also snooze failing checks on this GitHub head commit")
	fs.BoolVar(&o.allFlakes, "all-flakes", false, "Batch-snooze likely GitHub CI flakes (requires --ci)")
	fs.BoolVar(&o.dryRun, "dry-run", false, "Preview --all-flakes without writing state.json")
	fs.StringVar(&o.repoFilter, "repo", "", "Filter repositories when --all-flakes is set")
	fs.IntVar(&o.limit, "limit", 0, "Max open PRs to scan with --all-flakes (0 = all)")
	fs.StringVar(&o.note, "note", "", "Optional local note explaining the acknowledgment")
	until := fs.String("until", "", "Automatically resurface after a duration or date")
	fs.StringVar(&o.langFlag, "lang", "", "Output language (en, zh, auto)")
	fs.BoolVar(&o.jsonOut, "json", false, "Output JSON with --list or --all-flakes")
	fs.BoolVar(&o.noColor, "no-color", false, "Disable ANSI color output")
	if h, c := a.parseSubcommandFlags(fs, "ack", args, true); h {
		return o, true, c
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
	modes := 0
	for _, on := range []bool{c.undo, c.list, c.clearAll} {
		if on {
			modes++
		}
	}
	if modes > 1 {
		return errors.New("--list, --clear, and --undo are mutually exclusive")
	}
	if (c.ackCI || c.note != "" || strings.TrimSpace(until) != "" || c.allFlakes) && modes > 0 {
		return errors.New("--ci, --all-flakes, --note, and --until cannot be combined with --undo, --list, or --clear")
	}
	if c.jsonOut && !c.list && !c.allFlakes {
		return errors.New("--json can only be used with --list or --all-flakes")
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
		return errors.New("--all-flakes cannot be combined with explicit PR arguments")
	}
	if (c.dryRun || strings.TrimSpace(c.repoFilter) != "" || c.limit > 0) && !c.allFlakes {
		return errors.New("--dry-run, --repo, and --limit require --all-flakes")
	}
	return nil
}

func ackReferencePlatform(args []string) (string, error) {
	var inferred string
	for _, arg := range args {
		platform := referencePlatform(arg)
		if platform == "" {
			continue
		}
		if inferred != "" && inferred != platform {
			return "", errors.New("cannot mix GitHub and GitLab references in one ack command")
		}
		inferred = platform
	}
	return inferred, nil
}

func (a *app) runAck(ctx context.Context, args []string) int {
	o, handled, code := a.parseAckOptions(args)
	if handled {
		return code
	}
	inferred, err := ackReferencePlatform(o.args)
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
	needsBranch := len(o.args) == 0 && !o.list && !o.clearAll && !o.ackCI
	if platform == platformAuto || (platform == review.GitLab && needsBranch) {
		platform, projects, code = a.branchPlatform(ctx, platform, cfg)
		if code != 0 {
			return code
		}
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

func (a *app) runGitHubAck(ctx context.Context, dir string, cfg config.Config, o ackOptions, st render.Style, tr i18n.Bundle) int {
	if o.allFlakes {
		opts := ackAllFlakesOptions{dryRun: o.dryRun, repoFilter: o.repoFilter, limit: o.limit, note: o.note, until: o.until, jsonOut: o.jsonOut}
		return a.runAckAllFlakes(ctx, dir, cfg, opts, o.now, st, tr)
	}
	if o.list || o.clearAll {
		return a.runLocalAck(dir, o, nil, st, tr)
	}
	refs, code := a.resolveAckRefs(ctx, o.args)
	if code != 0 {
		return code
	}
	if o.ackCI {
		state, err := config.LoadState(dir)
		if err != nil {
			a.errf("error loading state: %v\n", err)
			return 1
		}
		return a.applyAckCI(ctx, dir, state, refs, o.note, o.now, o.until, st, tr)
	}
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = ref.String()
	}
	return a.runLocalAck(dir, o, names, st, tr)
}

func (a *app) runGitLabAck(ctx context.Context, root string, cfg config.Config, projects map[string]string, o ackOptions, st render.Style, tr i18n.Bundle) int {
	if o.ackCI {
		a.errln("error: --ci and --all-flakes are only available for GitHub")
		return 2
	}
	refs, err := parseGitLabAckRefs(o.args, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	var source, branch string
	if !o.list && !o.clearAll && len(refs) == 0 {
		source, branch, err = gitLabSourceBranch(ctx, projects)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
	}
	svc, err := a.gitlabInbox(ctx, cfg.GitLabHost, false, nil)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	if branch != "" {
		ref, err := currentMR(ctx, svc, source, projects["upstream"], branch)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
		refs = []string{ref.String()}
	}
	instance, err := gitlabInstanceDir(root, cfg.GitLabHost)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	dir, _, err := gitlabAccountDir(ctx, svc, instance)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	return a.runLocalAck(dir, o, refs, st, tr)
}

func parseGitLabAckRefs(args []string, cfg config.Config) ([]string, error) {
	seen := make(map[string]bool, len(args))
	refs := make([]string, 0, len(args))
	for _, arg := range args {
		ref, err := gitlab.ParseMRRef(arg, cfg.GitLabHost, cfg.GitLabRemoteHosts...)
		if err != nil {
			return nil, err
		}
		name := ref.String()
		key := strings.ToLower(name)
		if !seen[key] {
			seen[key] = true
			refs = append(refs, name)
		}
	}
	return refs, nil
}

func (a *app) runLocalAck(dir string, o ackOptions, refs []string, style render.Style, tr i18n.Bundle) int {
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("error loading state: %v\n", err)
		return 1
	}
	switch {
	case o.list:
		return a.runAckList(st, o.jsonOut, style, tr)
	case o.clearAll:
		return a.runAckClear(dir, st, style, tr)
	case o.undo:
		return a.applyAckUndo(dir, st, refs, style, tr)
	default:
		return a.applyAckSet(dir, st, refs, o.note, o.now, o.until, style, tr)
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

func (a *app) runAckClear(dir string, st config.State, style render.Style, tr i18n.Bundle) int {
	count := len(st.Acks)
	st.ClearAcks()
	if err := config.SaveState(dir, st); err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	a.outln(style.Green("✓ " + tr.AckCleared(count)))
	return 0
}

func (a *app) applyAckUndo(dir string, st config.State, refs []string, style render.Style, tr i18n.Bundle) int {
	var removed, missing []string
	for _, ref := range refs {
		key := strings.ToLower(ref)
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
		a.outln(style.Green("✓ " + tr.AckRemoved(ref)))
	}
	for _, ref := range missing {
		a.outln(style.Dim("○ " + tr.AckMissing(ref)))
	}
	return 0
}

func (a *app) applyAckSet(dir string, st config.State, refs []string, note string, now, until time.Time, style render.Style, tr i18n.Bundle) int {
	for _, ref := range refs {
		key := strings.ToLower(ref)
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
		a.outln(style.Green("✓ " + tr.AckSavedWithMeta(ref, ts, untilStr, note)))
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
