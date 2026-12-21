package prloop

import (
	"context"
	"flag"
	"sort"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
)

func (a *app) runAck(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("ack", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	undo := fs.Bool("undo", false, "Remove the local acknowledgment for the given PR")
	list := fs.Bool("list", false, "List all locally acknowledged PRs")
	clearAll := fs.Bool("clear", false, "Clear all locally acknowledged PRs")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON (with --list)")
	if handled, code := parseSubcommandFlags(fs, args, true); handled {
		return code
	}

	dir, err := a.configDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	switch {
	case *list:
		return a.runAckList(dir, fs.NArg(), *jsonOut)
	case *clearAll:
		return a.runAckClear(dir, fs.NArg())
	default:
		return a.runAckToggle(ctx, dir, fs.Args(), *undo)
	}
}

func (a *app) runAckList(dir string, extraArgs int, jsonOut bool) int {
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
		a.outln("No locally acknowledged PRs.")
		return 0
	}
	keys := make([]string, 0, len(st.Acks))
	for k := range st.Acks {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		a.outf("  %-44s  acked %s\n", k, st.Acks[k].UTC().Format(time.RFC3339))
	}
	return 0
}

func (a *app) runAckClear(dir string, extraArgs int) int {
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
	a.outf("Cleared %d local acknowledgment(s).\n", count)
	return 0
}

func (a *app) runAckToggle(ctx context.Context, dir string, args []string, undo bool) int {
	ref, code := a.resolveAckRef(ctx, args)
	if code != 0 {
		return code
	}
	st, err := config.LoadState(dir)
	if err != nil {
		a.errf("error loading state: %v\n", err)
		return 1
	}

	key := config.AckKey(ref.Owner+"/"+ref.Repo, ref.Number)
	if undo {
		if !st.DeleteAck(key) {
			a.outf("No local acknowledgment found for %s.\n", ref)
			return 0
		}
		if err := config.SaveState(dir, st); err != nil {
			a.errf("error saving state: %v\n", err)
			return 1
		}
		a.outf("Removed local acknowledgment for %s.\n", ref)
		return 0
	}

	now := a.now().UTC()
	st.SetAck(key, now)
	if err := config.SaveState(dir, st); err != nil {
		a.errf("error saving state: %v\n", err)
		return 1
	}
	a.outf("Acknowledged %s locally at %s (will resurface on new activity).\n", ref, now.Format(time.RFC3339))
	return 0
}

func (a *app) resolveAckRef(ctx context.Context, args []string) (ref github.PRRef, exitCode int) {
	if len(args) > 1 {
		a.errln("usage: gh prloop ack [owner/repo#number|PR-URL] [--undo] [--list] [--clear]")
		return github.PRRef{}, 2
	}
	if len(args) == 1 {
		ref, err := github.ParsePRRef(args[0])
		if err != nil {
			a.errf("error: %v\n", err)
			return github.PRRef{}, 2
		}
		return ref, 0
	}
	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return github.PRRef{}, 1
	}
	ref, err = a.currentPR(ctx, svc)
	if err != nil {
		a.errf("error: %v\n", err)
		return github.PRRef{}, 1
	}
	return ref, 0
}
