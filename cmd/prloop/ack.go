package prloop

import (
	"context"
	"flag"
	"sort"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
)

func (a *app) runAck(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	undo := fs.Bool("undo", false, "Remove the local acknowledgment for the given PR")
	list := fs.Bool("list", false, "List all locally acknowledged PRs")
	clearAll := fs.Bool("clear", false, "Clear all locally acknowledged PRs")
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON (with --list)")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}

	tr, langCode := a.resolveLang(*langFlag, a.loadConfig())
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
	default:
		return a.runAckToggle(ctx, dir, fs.Args(), *undo, st, tr)
	}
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
	if jsonOut {
		return a.writeJSON(st.Acks)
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
		if i == len(keys)-1 {
			branch = "└─"
		}
		a.outf("  %s %s  %s\n",
			style.Dim(branch),
			style.Bold(render.PadRight(k, keyW)),
			style.Dim(tsLabel+" "+st.Acks[k].UTC().Format("2006-01-02 15:04 UTC")),
		)
	}
	return 0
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

func (a *app) runAckToggle(ctx context.Context, dir string, args []string, undo bool, style render.Style, tr i18n.Bundle) int {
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
	return a.applyAckSet(dir, st, refs, style, tr)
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

func (a *app) applyAckSet(dir string, st config.State, refs []github.PRRef, style render.Style, tr i18n.Bundle) int {
	now := a.now().UTC()
	for _, ref := range refs {
		key := config.AckKey(ref.Owner+"/"+ref.Repo, ref.Number)
		st.SetAck(key, now)
	}
	if err := config.SaveState(dir, st); err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	ts := now.Format(time.RFC3339)
	for _, ref := range refs {
		a.outln(style.Green("✓ " + tr.AckSaved(ref.String(), ts)))
	}
	return 0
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
