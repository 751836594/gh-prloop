package prloop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	maxDisappearedProbes = 10
	maxConcurrentProbes  = 4
)

func (a *app) runInboxChanges(
	ctx context.Context,
	repoFilter string,
	limit int,
	fetched inboxFetchResult,
	triaged []triage.TriagedPR,
	bucketFilter map[triage.Bucket]struct{},
	jsonOut, noColor bool,
) int {
	dir, err := a.resolveConfigDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	scopeKey := config.InboxCacheKey(repoFilter, limit)
	prevSnap, found, err := config.LoadInboxSnapshot(dir, scopeKey)
	if err != nil {
		a.errf("warning: could not load previous snapshot (creating fresh baseline): %v\n", err)
		found = false
	}

	now := a.now().UTC()
	currMap := triage.BuildSnapshotMap(triaged)
	nextSnap := config.InboxSnapshot{Viewer: fetched.viewer, SavedAt: now, PRs: currMap}

	var delta triage.InboxDelta
	if !found {
		delta = triage.InboxDelta{
			Baseline:    true,
			CurrentAt:   now,
			CurrentOpen: len(triaged),
		}
	} else {
		var states map[string]string
		if limit == 0 {
			states = a.probeDisappearedPRStates(ctx, triage.DisappearedSnapshots(prevSnap.PRs, triaged))
		}
		delta = triage.ComputeDelta(prevSnap.PRs, triaged, states, prevSnap.SavedAt, now)
		if len(bucketFilter) > 0 {
			delta.Changes = filterDeltasByBuckets(delta.Changes, bucketFilter)
		}
	}

	if err := config.SaveInboxSnapshot(dir, scopeKey, nextSnap); err != nil {
		a.errf("warning: could not save inbox snapshot: %v\n", err)
	}

	if jsonOut {
		return a.writeJSON(delta)
	}
	a.renderInboxDelta(fetched.viewer, delta, fetched.fromCache, fetched.cacheAge, render.NewStyleFor(a.stdout, noColor))
	return 0
}

func (a *app) resolveConfigDir() (string, error) {
	if a.configDir == nil {
		return "", fmt.Errorf("config directory unavailable")
	}
	return a.configDir()
}

func (a *app) probeDisappearedPRStates(ctx context.Context, disappeared []triage.PRSnapshot) map[string]string {
	if len(disappeared) == 0 {
		return nil
	}
	svc, err := a.service(ctx)
	if err != nil {
		return nil
	}
	targets := disappeared
	if len(targets) > maxDisappearedProbes {
		targets = targets[:maxDisappearedProbes]
	}

	states := make(map[string]string, len(targets))
	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	sem := make(chan struct{}, maxConcurrentProbes)
	for _, snap := range targets {
		owner, repo, ok := strings.Cut(snap.Repo, "/")
		if !ok || owner == "" || repo == "" {
			continue
		}
		wg.Add(1)
		go func(s triage.PRSnapshot, ref github.PRRef) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			_, pr, err := svc.GetPullRequest(ctx, ref)
			if err != nil || pr.State == "" {
				return
			}
			mu.Lock()
			states[triage.SnapshotKey(s.Repo, s.Number)] = pr.State
			mu.Unlock()
		}(snap, github.PRRef{Owner: owner, Repo: repo, Number: snap.Number})
	}
	wg.Wait()
	return states
}

func filterDeltasByBuckets(changes []triage.PRDelta, allowed map[triage.Bucket]struct{}) []triage.PRDelta {
	out := make([]triage.PRDelta, 0, len(changes))
	for _, ch := range changes {
		_, currMatch := allowed[ch.CurrBucket]
		_, prevMatch := allowed[ch.PrevBucket]
		if currMatch || prevMatch {
			out = append(out, ch)
		}
	}
	return out
}

func (a *app) renderInboxDelta(viewer string, delta triage.InboxDelta, fromCache bool, cacheAge time.Duration, st render.Style) {
	cacheNote := ""
	if fromCache {
		cacheNote = " " + st.Dim(fmt.Sprintf("[cached %s ago]", cacheAge.Round(time.Second)))
	}
	if delta.Baseline {
		a.outf("%s  %s (%d open PRs)%s\n", st.Bold("gh-prloop changes"), st.Dim("@"+viewer), delta.CurrentOpen, cacheNote)
		a.outln(st.Green(fmt.Sprintf("Saved baseline snapshot (%d open PRs).", delta.CurrentOpen)))
		a.outln(st.Dim("Run `gh prloop inbox --changes` again later to see merged PRs, new feedback, conflicts, and CI shifts."))
		return
	}

	since := formatRelativeDuration(delta.CurrentAt.Sub(delta.PreviousAt))
	a.outf("%s  %s  %s%s\n",
		st.Bold("gh-prloop changes"),
		st.Dim("@"+viewer),
		st.Dim(fmt.Sprintf("(%d -> %d open PRs, vs %s ago)", delta.PreviousOpen, delta.CurrentOpen, since)),
		cacheNote,
	)

	grouped := map[triage.DeltaKind][]triage.PRDelta{}
	for _, ch := range delta.Changes {
		grouped[ch.Kind] = append(grouped[ch.Kind], ch)
	}
	closedTotal := len(grouped[triage.DeltaClosed]) + len(grouped[triage.DeltaRemoved])
	a.outf("  %s %d  |  %s %d  |  %s %d  |  %s %d  |  %s %d  |  %s %d\n\n",
		st.Red("NEW_FEEDBACK:"), len(grouped[triage.DeltaNewFeedback]),
		st.Green("MERGED:"), len(grouped[triage.DeltaMerged]),
		st.Yellow("STATUS:"), len(grouped[triage.DeltaBucketChanged]),
		st.Cyan("CI:"), len(grouped[triage.DeltaCIChanged]),
		st.Cyan("NEW:"), len(grouped[triage.DeltaNewPR]),
		st.Dim("CLOSED:"), closedTotal,
	)

	if len(delta.Changes) == 0 {
		a.outln(st.Green("No changes since the previous snapshot."))
		return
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
	for _, kind := range order {
		items := grouped[kind]
		if len(items) == 0 {
			continue
		}
		a.outf("%s (%d)\n", formatDeltaSectionHeader(st, kind), len(items))
		for _, ch := range items {
			a.outf("  %-42s  %s\n",
				st.Bold(fmt.Sprintf("%s#%d", ch.Repo, ch.Number)),
				render.Truncate(ch.Title, 78))
			a.outf("    %s  %s\n", st.Dim("↳ "+ch.Summary), st.Dim(ch.URL))
		}
		a.outln()
	}
}

func formatDeltaSectionHeader(st render.Style, kind triage.DeltaKind) string {
	switch kind {
	case triage.DeltaNewFeedback:
		return st.Red("● NEW FEEDBACK — unaddressed human comments")
	case triage.DeltaMerged:
		return st.Green("● MERGED")
	case triage.DeltaBucketChanged:
		return st.Yellow("● STATUS CHANGES")
	case triage.DeltaCIChanged:
		return st.Cyan("● CI CHANGES")
	case triage.DeltaNewPR:
		return st.Cyan("● NEW PRs")
	case triage.DeltaClosed:
		return st.Dim("● CLOSED")
	default:
		return st.Dim("● REMOVED FROM OPEN QUEUE")
	}
}

func formatRelativeDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh%dm", int(d.Hours()), int(d.Minutes())%60)
	default:
		return fmt.Sprintf("%dd%dh", int(d.Hours())/24, int(d.Hours())%24)
	}
}
