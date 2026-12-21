package prloop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

const (
	maxDisappearedProbes = 10
	maxConcurrentProbes  = 4
)

func (a *app) runInboxChanges(
	ctx context.Context,
	role triage.Role,
	repoFilter string,
	limit int,
	fetched inboxFetchResult,
	triaged []triage.TriagedPR,
	bucketFilter map[triage.Bucket]struct{},
	format inboxFormat,
	noColor bool,
	tr i18n.Bundle,
) int {
	dir, err := a.resolveConfigDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}

	delta := a.computeAndSaveDelta(ctx, dir, role, repoFilter, limit, fetched.viewer, triaged, bucketFilter)
	switch format {
	case inboxFormatJSON:
		return a.writeJSON(delta)
	case inboxFormatMarkdown:
		a.renderInboxDeltaMarkdown(role, fetched.viewer, delta, triaged, fetched.fromCache, fetched.cacheAge, a.style(noColor), tr)
		return 0
	default:
		a.renderInboxDelta(tr.ChangesTitle(role), fetched.viewer, delta, fetched.fromCache, fetched.cacheAge, render.NewStyleFor(a.stdout, noColor), tr)
		return 0
	}
}

func (a *app) computeAndSaveDelta(
	ctx context.Context,
	dir string,
	role triage.Role,
	repoFilter string,
	limit int,
	viewer string,
	triaged []triage.TriagedPR,
	bucketFilter map[triage.Bucket]struct{},
) triage.InboxDelta {
	scopeKey := config.InboxCacheKeyForRole(string(role), repoFilter, limit)
	prevSnap, found, err := config.LoadInboxSnapshot(dir, scopeKey)
	if err != nil {
		a.errf("warning: could not load previous snapshot (creating fresh baseline): %v\n", err)
		found = false
	}

	now := a.now().UTC()
	currMap := triage.BuildSnapshotMap(triaged)
	nextSnap := config.InboxSnapshot{Viewer: viewer, SavedAt: now, PRs: currMap}

	var delta triage.InboxDelta
	if !found {
		delta = triage.InboxDelta{
			Baseline:    true,
			CurrentAt:   now,
			CurrentOpen: len(triaged),
			Changes:     []triage.PRDelta{},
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
		if delta.Changes == nil {
			delta.Changes = []triage.PRDelta{}
		}
	}

	if err := config.SaveInboxSnapshot(dir, scopeKey, nextSnap); err != nil {
		a.errf("warning: could not save inbox snapshot: %v\n", err)
	}
	return delta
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

func (a *app) renderInboxDelta(title, viewer string, delta triage.InboxDelta, fromCache bool, cacheAge time.Duration, st render.Style, tr i18n.Bundle) {
	cacheNote := ""
	if fromCache {
		cacheNote = tr.CacheMeta(cacheAge)
	}
	if delta.Baseline {
		meta := fmt.Sprintf("@%s · %s", viewer, tr.OpenPRsCount(delta.CurrentOpen))
		if cacheNote != "" {
			meta += " · " + cacheNote
		}
		msg, tip := tr.ChangesBaselineSaved(delta.CurrentOpen)
		a.outstr(render.HeaderCardLines(st, title, meta, []string{st.Green("✓ " + msg)}))
		a.outln("  " + st.Dim(tip))
		return
	}

	grouped := map[triage.DeltaKind][]triage.PRDelta{}
	for _, ch := range delta.Changes {
		grouped[ch.Kind] = append(grouped[ch.Kind], ch)
	}
	closedTotal := len(grouped[triage.DeltaClosed]) + len(grouped[triage.DeltaRemoved])
	since := tr.FormatDuration(delta.CurrentAt.Sub(delta.PreviousAt))
	meta := tr.ChangesMeta(viewer, delta.PreviousOpen, delta.CurrentOpen, since, cacheNote)

	metrics := []render.Metric{
		{Label: tr.DeltaShortLabel(triage.DeltaNewFeedback), Count: len(grouped[triage.DeltaNewFeedback]), Color: st.Red},
		{Label: tr.DeltaShortLabel(triage.DeltaMerged), Count: len(grouped[triage.DeltaMerged]), Color: st.Green},
		{Label: tr.DeltaShortLabel(triage.DeltaBucketChanged), Count: len(grouped[triage.DeltaBucketChanged]), Color: st.Yellow},
		{Label: tr.DeltaShortLabel(triage.DeltaCIChanged), Count: len(grouped[triage.DeltaCIChanged]), Color: st.Cyan},
		{Label: tr.DeltaShortLabel(triage.DeltaNewPR), Count: len(grouped[triage.DeltaNewPR]), Color: st.Cyan},
		{Label: tr.DeltaShortLabel(triage.DeltaClosed), Count: closedTotal, Color: st.Dim},
	}
	strip := render.FormatMetricStrip(st, metrics)
	ruleWidth := render.CardWidth(title, meta, []string{strip})
	a.outstr(render.HeaderCardLines(st, title, meta, []string{strip}))
	a.outln()

	if len(delta.Changes) == 0 {
		a.outln("  " + st.Green("✓ "+tr.ChangesNone()))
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
		secTitle, sub := tr.DeltaHeading(kind)
		badge := colorDeltaBadge(st, kind, fmt.Sprintf("● %s (%d)", secTitle, len(items)))
		a.outln(render.SectionDividerWidth(st, badge, sub, ruleWidth))
		a.outln()
		for i, ch := range items {
			a.renderDeltaItem(ch, st, tr)
			if i < len(items)-1 {
				a.outln()
			}
		}
		a.outln()
	}
}

func (a *app) renderDeltaItem(ch triage.PRDelta, st render.Style, tr i18n.Bundle) {
	glyph, headlineColor := deltaDirectionStyle(st, ch)
	ref := fmt.Sprintf("%s#%d", ch.Repo, ch.Number)
	headline := tr.FormatDeltaHeadline(ch)
	a.outf("  %s %s  %s\n", glyph, st.Bold(ref), headlineColor(headline))
	if ch.Title != "" {
		prefix := "├─"
		if ch.URL == "" {
			prefix = "└─"
		}
		a.outf("  %s %s\n", st.Dim(prefix), render.TruncateWidth(ch.Title, render.DefaultRuleWidth-5))
	}
	if ch.URL != "" {
		a.outf("  %s %s\n", st.Dim("└─"), st.Dim(ch.URL))
	}
}

func deltaDirectionStyle(st render.Style, ch triage.PRDelta) (glyph string, colorFn func(string) string) {
	switch ch.Kind {
	case triage.DeltaMerged:
		return st.Green("✓"), st.Green
	case triage.DeltaNewFeedback:
		return st.Red("!"), st.Red
	case triage.DeltaBucketChanged:
		switch ch.CurrBucket {
		case triage.BucketActionRequired, triage.BucketCIFailed:
			return st.Red("!"), st.Red
		case triage.BucketConflicting, triage.BucketApprovedCIFail:
			return st.Yellow("!"), st.Yellow
		case triage.BucketApproved, triage.BucketWaitingReview, triage.BucketAwaitingReReview:
			return st.Green("✓"), st.Green
		default:
			return st.Cyan("○"), st.Cyan
		}
	case triage.DeltaCIChanged:
		upper := strings.ToUpper(ch.Summary)
		if strings.Contains(upper, "-> SUCCESS") {
			return st.Green("✓"), st.Green
		}
		if strings.Contains(upper, "-> FAILURE") || strings.Contains(upper, "-> ERROR") {
			return st.Red("!"), st.Red
		}
		return st.Cyan("○"), st.Cyan
	case triage.DeltaNewPR:
		return st.Cyan("+"), st.Cyan
	default:
		return st.Dim("○"), st.Dim
	}
}

func colorDeltaBadge(st render.Style, kind triage.DeltaKind, text string) string {
	switch kind {
	case triage.DeltaNewFeedback:
		return st.Red(text)
	case triage.DeltaMerged:
		return st.Green(text)
	case triage.DeltaBucketChanged:
		return st.Yellow(text)
	case triage.DeltaCIChanged, triage.DeltaNewPR:
		return st.Cyan(text)
	default:
		return st.Dim(text)
	}
}
