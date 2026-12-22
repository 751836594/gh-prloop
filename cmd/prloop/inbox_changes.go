package prloop

import (
	"context"
	"fmt"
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

const (
	maxDisappearedProbes = 10
	maxConcurrentProbes  = 4
)

func (a *app) outputInboxChanges(opts inboxOptions, fetched inboxFetchResult, tr i18n.Bundle) int {
	switch opts.format {
	case inboxFormatJSON:
		return a.writeJSON(fetched.delta)
	case inboxFormatMarkdown:
		a.renderInboxDeltaMarkdown(opts.role, fetched.viewer, fetched.delta, fetched.triaged, fetched.fromCache, fetched.cacheAge, a.style(opts.noColor), tr)
	default:
		a.renderInboxDelta(tr.ChangesTitle(opts.role), fetched.viewer, fetched.delta, fetched.fromCache, fetched.cacheAge, render.NewStyleFor(a.stdout, opts.noColor), tr)
	}
	return 0
}

func (a *app) loadSnapshot(q inboxQuery) config.InboxSnapshot {
	prev, _, err := config.LoadInboxSnapshot(q.snapshotDir, q.scopeKey)
	if err != nil {
		a.errf("warning: could not load previous snapshot (creating fresh baseline): %v\n", err)
	}
	return prev
}

func (a *app) computeAndSaveDelta(ctx context.Context, q inboxQuery, prev config.InboxSnapshot, fetched inboxFetchResult) (delta triage.InboxDelta, exitCode int) {
	at := a.now().UTC()
	if !fetched.fetchedAt.IsZero() {
		at = fetched.fetchedAt
	}
	next := config.InboxSnapshot{Viewer: fetched.viewer, SavedAt: at, PRs: triage.BuildSnapshotMap(fetched.triaged)}
	if prev.SavedAt.IsZero() {
		delta = triage.InboxDelta{Baseline: true, CurrentAt: at, CurrentOpen: len(fetched.triaged)}
	} else {
		var states map[string]string
		if q.limit == 0 {
			keys := triage.DisappearedKeys(prev.PRs, next.PRs)
			states = probeDisappearedPRStates(ctx, q, keys, prev.PRs)
		}
		delta = triage.ComputeDelta(prev.PRs, fetched.triaged, states, prev.SavedAt, at)
		if len(q.bucketFilter) > 0 {
			delta.Changes = filterDeltasByBuckets(delta.Changes, q.bucketFilter)
		}
	}
	if q.gitlab != nil {
		delta.Platform = review.GitLab
	}
	if delta.Changes == nil {
		delta.Changes = []triage.PRDelta{}
	}
	if err := config.SaveInboxSnapshot(q.snapshotDir, q.scopeKey, next); err != nil {
		a.errf("error: could not save inbox snapshot: %v\n", err)
		return triage.InboxDelta{}, 1
	}
	if q.github != nil && q.role == triage.RoleAuthor && !fetched.fromCache && len(fetched.ackState.Acks) > 0 {
		a.pruneClosedAcks(q.dir, delta.Changes, fetched.ackState.Acks)
	}
	return delta, 0
}

// The author queue omits reviewer ACKs. Only a confirmed final state justifies removal.
func (a *app) pruneClosedAcks(dir string, changes []triage.PRDelta, acks map[string]time.Time) {
	var closed []string
	for _, change := range changes {
		if change.Kind == triage.DeltaMerged || change.Kind == triage.DeltaClosed {
			if _, ok := acks[change.Key]; ok {
				closed = append(closed, change.Key)
			}
		}
	}
	if len(closed) == 0 {
		return
	}
	err := config.UpdateState(dir, func(st *config.State) bool {
		changed := false
		for _, key := range closed {
			if st.Acks[key].Equal(acks[key]) {
				st.DeleteAck(key)
				changed = true
			}
		}
		return changed
	})
	if err != nil {
		a.errf("warning: could not prune closed acknowledgments: %v\n", err)
	}
}

func (a *app) resolveConfigDir() (string, error) {
	if a.configDir == nil {
		return "", fmt.Errorf("config directory unavailable")
	}
	return a.configDir()
}

func probeDisappearedPRStates(ctx context.Context, q inboxQuery, keys []string, prev map[string]triage.PRSnapshot) map[string]string {
	if len(keys) == 0 {
		return nil
	}
	var lookup func(triage.PRSnapshot) (string, error)
	if gl := q.gitlab; gl != nil {
		lookup = func(s triage.PRSnapshot) (string, error) {
			return gl.MergeRequestState(ctx, gitlab.MRRef{Project: s.Repo, IID: s.Number})
		}
	} else {
		lookup = func(s triage.PRSnapshot) (string, error) {
			owner, repo, ok := strings.Cut(s.Repo, "/")
			if !ok || owner == "" || repo == "" {
				return "", nil
			}
			_, pr, err := q.github.GetPullRequest(ctx, github.PRRef{Owner: owner, Repo: repo, Number: s.Number})
			return pr.State, err
		}
	}
	keys = keys[:min(len(keys), maxDisappearedProbes)]
	states := make(map[string]string, len(keys))
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, maxConcurrentProbes)
	for _, key := range keys {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			state, err := lookup(prev[key])
			if err != nil || state == "" {
				return
			}
			mu.Lock()
			states[key] = state
			mu.Unlock()
		}()
	}
	wg.Wait()
	return states
}

func deltaRef(ch triage.PRDelta, tr i18n.Bundle) string {
	ref := review.Change{Repo: ch.Repo, Number: ch.Number}
	if tr.GitLab {
		ref.Platform = review.GitLab
	}
	return ref.Ref()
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

func groupDeltas(changes []triage.PRDelta, tr i18n.Bundle) (grouped map[triage.DeltaKind][]triage.PRDelta, closed int) {
	grouped = make(map[triage.DeltaKind][]triage.PRDelta)
	for _, ch := range changes {
		grouped[ch.Kind] = append(grouped[ch.Kind], ch)
	}
	closed = len(grouped[triage.DeltaClosed])
	if !tr.GitLab {
		closed += len(grouped[triage.DeltaRemoved])
	}
	return grouped, closed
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

	grouped, closedTotal := groupDeltas(delta.Changes, tr)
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
	if n := len(grouped[triage.DeltaRemoved]); tr.GitLab && n > 0 {
		metrics = append(metrics, render.Metric{Label: tr.DeltaShortLabel(triage.DeltaRemoved), Count: n, Color: st.Dim})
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
	ref := deltaRef(ch, tr)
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
