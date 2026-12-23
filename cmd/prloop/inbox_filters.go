package prloop

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

type inboxSort string

const (
	inboxSortUpdated inboxSort = "updated"
	inboxSortStars   inboxSort = "stars"
	inboxSortAge     inboxSort = "age"
)

func parseInboxSort(raw string) (inboxSort, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "updated":
		return inboxSortUpdated, nil
	case "stars":
		return inboxSortStars, nil
	case "age":
		return inboxSortAge, nil
	default:
		return "", fmt.Errorf("unsupported --sort %q (supported: updated, stars, age)", raw)
	}
}

func filterExcludedRepos(prs []review.Change, patterns []string) []review.Change {
	if len(prs) == 0 || len(patterns) == 0 {
		return prs
	}
	exact := make(map[string]struct{}, len(patterns))
	var prefixes []string
	for _, raw := range patterns {
		p := strings.ToLower(strings.TrimSpace(raw))
		if p == "" {
			continue
		}
		if ownerPrefix, ok := strings.CutSuffix(p, "/*"); ok && ownerPrefix != "" {
			prefixes = append(prefixes, ownerPrefix+"/")
			continue
		}
		if strings.HasSuffix(p, "/") {
			prefixes = append(prefixes, p)
			continue
		}
		exact[p] = struct{}{}
	}
	if len(exact) == 0 && len(prefixes) == 0 {
		return prs
	}

	out := make([]review.Change, 0, len(prs))
	for _, pr := range prs {
		if matchesExcludedRepo(strings.ToLower(pr.Repo), exact, prefixes) {
			continue
		}
		out = append(out, pr)
	}
	return out
}

func matchesExcludedRepo(repo string, exact map[string]struct{}, prefixes []string) bool {
	if _, ok := exact[repo]; ok {
		return true
	}
	for _, p := range prefixes {
		if strings.HasPrefix(repo, p) {
			return true
		}
	}
	return false
}

func filterStalePRs(prs []review.Change, now time.Time, minAge time.Duration) []review.Change {
	if minAge <= 0 || len(prs) == 0 {
		return prs
	}
	out := make([]review.Change, 0, len(prs))
	for _, pr := range prs {
		if !pr.UpdatedAt.IsZero() && now.UTC().Sub(pr.UpdatedAt.UTC()) >= minAge {
			out = append(out, pr)
		}
	}
	return out
}

func filterMatchingChanges(prs []review.Change, query string) []review.Change {
	if query == "" || len(prs) == 0 {
		return prs
	}
	query = strings.ToLower(query)
	var out []review.Change
	for i := range prs {
		pr := &prs[i]
		if strings.Contains(pr.Key(), query) ||
			strings.Contains(strings.ToLower(pr.Title), query) ||
			strings.Contains(strings.ToLower(pr.HeadRef), query) {
			out = append(out, *pr)
		}
	}
	return out
}

func sortTriagedPRs(triaged []triage.TriagedPR, sortBy inboxSort) {
	if len(triaged) < 2 || sortBy == "" || sortBy == inboxSortUpdated {
		return
	}
	sort.SliceStable(triaged, func(i, j int) bool {
		return inboxLess(&triaged[i], &triaged[j], sortBy)
	})
}

func inboxLess(a, b *triage.TriagedPR, sortBy inboxSort) bool {
	if a.Bucket != b.Bucket {
		return triage.BucketOrder(a.Bucket) < triage.BucketOrder(b.Bucket)
	}
	if sortBy == inboxSortStars && a.PR.RepoStars != b.PR.RepoStars {
		return a.PR.RepoStars > b.PR.RepoStars
	}
	if sortBy == inboxSortAge {
		return a.PR.UpdatedAt.Before(b.PR.UpdatedAt)
	}
	return a.PR.UpdatedAt.After(b.PR.UpdatedAt)
}

func formatCompactStars(stars int) string {
	if stars >= 1000 {
		return fmt.Sprintf("★%.1fk", float64(stars)/1000)
	}
	return fmt.Sprintf("★%d", stars)
}

func resolveInboxDisplayModes(opts inboxOptions) (sortBy inboxSort, showAll bool) {
	sortBy = opts.sortBy
	showAll = opts.showAll
	if opts.staleAfter > 0 {
		if !opts.sortSet {
			sortBy = inboxSortAge
		}
		if !opts.showAllSet && len(opts.bucketFilter) == 0 {
			showAll = true
		}
	}
	return sortBy, showAll
}
