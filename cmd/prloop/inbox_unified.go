package prloop

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/i18n"
	"github.com/junwen-lu/gh-prloop/internal/render"
	"github.com/junwen-lu/gh-prloop/internal/review"
	"github.com/junwen-lu/gh-prloop/internal/triage"
)

type unifiedInbox struct {
	SchemaVersion int             `json:"schemaVersion"`
	Sources       []unifiedSource `json:"sources"`
	Items         []unifiedItem   `json:"items"`
}

type unifiedSource struct {
	Platform     string      `json:"platform"`
	Host         string      `json:"host"`
	Role         triage.Role `json:"role"`
	Viewer       string      `json:"viewer,omitempty"`
	CheckedScope *inboxScope `json:"checkedScope,omitempty"`
	Warnings     []string    `json:"warnings,omitempty"`
	Limitations  []string    `json:"limitations,omitempty"`
	Error        string      `json:"error,omitempty"`
}

type unifiedItem struct {
	Platform       string         `json:"platform"`
	Host           string         `json:"host"`
	Ref            string         `json:"ref"`
	Title          string         `json:"title"`
	URL            string         `json:"url"`
	State          string         `json:"state"`
	Author         string         `json:"author,omitempty"`
	UpdatedAt      *time.Time     `json:"updatedAt,omitempty"`
	IsDraft        bool           `json:"isDraft,omitempty"`
	ReviewDecision string         `json:"reviewDecision"`
	CIState        string         `json:"ciState,omitempty"`
	FailingChecks  []string       `json:"failingChecks,omitempty"`
	Roles          []unifiedRole  `json:"roles"`
	PR             *review.Change `json:"pr,omitempty"`

	lead *triage.TriagedPR // Highest-priority matching role, used for ordering.
}

type unifiedRole struct {
	Role       triage.Role   `json:"role"`
	Bucket     triage.Bucket `json:"bucket"`
	NextAction string        `json:"nextAction"`
	Reason     string        `json:"reason"`
	reviewEvidence
	FeedbackCount       int                   `json:"feedbackCount,omitempty"`
	LatestFeedback      *triage.ProgressEvent `json:"latestFeedback,omitempty"`
	UnaddressedFeedback []triage.HumanEvent   `json:"unaddressedFeedback,omitempty"`
	AckedLocally        bool                  `json:"ackedLocally,omitempty"`
	CIAckedLocally      bool                  `json:"ciAckedLocally,omitempty"`
}

func unifiedPlatforms(ctx context.Context, opts inboxOptions, cfg config.Config) ([]string, error) {
	if opts.platform == "" {
		return []string{platformGitHub, review.GitLab}, nil
	}
	platform, err := resolvePlatform(ctx, opts.platform, cfg)
	if err != nil {
		return nil, err
	}
	if opts.repoFilter != "" {
		if platform == review.GitLab {
			_, err = gitlab.ParseProjectFilter(opts.repoFilter)
		} else {
			_, err = github.ParseRepoFilters(opts.repoFilter)
		}
		if err != nil {
			return nil, fmt.Errorf("--repo: %w", err)
		}
	}
	return []string{platform}, nil
}

func (a *app) runUnifiedInbox(ctx context.Context, opts inboxOptions) int {
	cfg, configErr := a.readConfig()
	tr, code := a.resolveLang(opts.langFlag, cfg)
	if code != 0 {
		return code
	}
	if configErr != nil && strings.EqualFold(opts.platform, platformAuto) {
		a.errln("error: cannot select a platform without a readable config")
		return 1
	}
	platforms, err := unifiedPlatforms(ctx, opts, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	report := unifiedInbox{SchemaVersion: 1, Items: []unifiedItem{}}
	for _, platform := range platforms {
		opts.platform = platform
		a.collectUnifiedPlatform(ctx, cfg, configErr, opts, tr, &report)
	}
	sortBy, _ := resolveInboxDisplayModes(opts)
	// A match in either queue keeps both role explanations on the same change.
	report.Items = slices.DeleteFunc(report.Items, func(item unifiedItem) bool { return item.lead == nil })
	sort.SliceStable(report.Items, func(i, j int) bool {
		return inboxLess(report.Items[i].lead, report.Items[j].lead, sortBy)
	})
	switch {
	case opts.compact:
		code = a.writeJSONLine(report)
	case opts.format == inboxFormatJSON:
		code = a.writeJSON(report)
	default:
		a.renderUnifiedInbox(report, opts, tr)
	}
	for _, source := range report.Sources {
		if source.Error != "" {
			return 1
		}
	}
	return code
}

func (a *app) collectUnifiedPlatform(ctx context.Context, cfg config.Config, configErr error, opts inboxOptions, tr i18n.Bundle, report *unifiedInbox) {
	roles := []triage.Role{triage.RoleAuthor, triage.RoleReviewer}
	if opts.role != "" {
		roles = []triage.Role{opts.role}
	}
	opts.role = roles[0]
	tr.GitLab = opts.platform == review.GitLab
	host := newSummarySource(opts.platform, cfg.GitLabHost, "").Host
	if tr.GitLab && (configErr != nil || !validDoctorGitLabHost(host)) {
		// Never guess a destination or echo a malformed host when configuration is unavailable.
		a.errln("error: cannot select a GitLab host from config.json")
		for _, role := range roles {
			report.Sources = append(report.Sources, unifiedSource{Platform: opts.platform, Role: role, Error: "config_unavailable"})
		}
		return
	}

	// Share a single authenticated client across roles. Cache entries remain role-specific.
	q, code := a.buildInboxQuery(ctx, cfg, opts)
	if configErr != nil {
		q.warnings = append(q.warnings, "config_unavailable")
	}
	byRef := make(map[string]int) // Scoped to this platform and host.
	for _, role := range roles {
		report.Sources = append(report.Sources, unifiedSource{Platform: opts.platform, Host: host, Role: role})
		source := &report.Sources[len(report.Sources)-1]
		if code != 0 {
			source.Error = "source_unavailable"
			continue
		}
		if q.role != role {
			q.role = role
			q.setInboxKeys()
		}
		fetched, readCode := a.readInbox(ctx, &q, tr)
		if readCode != 0 {
			source.Error = "fetch_failed"
			continue
		}
		report.addQueue(source, q.inboxOptions, fetched, byRef, tr)
	}
}

func (r *unifiedInbox) addQueue(source *unifiedSource, opts inboxOptions, fetched inboxFetchResult, byRef map[string]int, tr i18n.Bundle) {
	_, showAll := resolveInboxDisplayModes(opts)
	scope := summarizeScope(opts, fetched, showAll)
	source.Viewer, source.CheckedScope = fetched.viewer, &scope
	source.Warnings, source.Limitations = fetched.warnings, inboxLimitations(opts.role)
	for i := range fetched.triaged {
		t := &fetched.triaged[i]
		key := t.PR.Key()
		index, ok := byRef[key]
		if !ok {
			index = len(r.Items)
			byRef[key] = index
			r.Items = append(r.Items, unifiedItem{Platform: source.Platform, Host: source.Host})
		}
		item := &r.Items[index]
		item.addRole(t, opts, tr)
		if !slices.Contains(scope.Buckets, t.Bucket) {
			continue
		}
		scope.Returned++
		if item.lead == nil || triage.BucketOrder(t.Bucket) < triage.BucketOrder(item.lead.Bucket) {
			item.lead = t
		}
	}
}

func (item *unifiedItem) addRole(t *triage.TriagedPR, opts inboxOptions, tr i18n.Bundle) {
	summary := summarizeChange(t, opts.role)
	// Two queues may have been fetched at different times. Keep the newer change details.
	if item.Ref == "" || item.UpdatedAt == nil || t.PR.UpdatedAt.After(*item.UpdatedAt) {
		item.Ref, item.Title, item.URL, item.State = summary.Ref, summary.Title, summary.URL, summary.State
		item.Author, item.UpdatedAt, item.IsDraft = t.PR.Author, summary.UpdatedAt, summary.IsDraft
		item.ReviewDecision, item.CIState, item.FailingChecks = summary.ReviewDecision, summary.CIState, summary.FailingChecks
		if !opts.compact && opts.format == inboxFormatJSON {
			item.PR = &t.PR
		}
	}
	role := unifiedRole{
		Role: opts.role, Bucket: summary.Bucket, NextAction: summary.NextAction, Reason: t.Reason,
		reviewEvidence: summary.reviewEvidence,
		FeedbackCount:  summary.FeedbackCount, AckedLocally: summary.AckedLocally, CIAckedLocally: summary.CIAckedLocally,
	}
	switch {
	case opts.format != inboxFormatJSON:
		role.Reason = tr.FormatTriageReasonForRole(opts.role, *t)
	case opts.compact:
		role.LatestFeedback = t.LatestFeedback()
	default:
		role.UnaddressedFeedback = t.UnaddressedFeedback
	}
	item.Roles = append(item.Roles, role)
}

func (a *app) renderUnifiedInbox(report unifiedInbox, opts inboxOptions, tr i18n.Bundle) {
	md := opts.format == inboxFormatMarkdown
	st := a.style(opts.noColor)
	var sb strings.Builder
	title := tr.UnifiedInboxTitle(len(report.Items))
	if md {
		fmt.Fprintf(&sb, "# %s\n\n", title)
	} else {
		fmt.Fprintln(&sb, st.Bold(title))
	}
	for _, source := range report.Sources {
		if source.Error != "" {
			fmt.Fprintf(&sb, "- %s · %s · %s\n", tr.UnifiedUnavailable(), cmp.Or(source.Host, source.Platform), tr.InboxRole(source.Role))
		}
	}
	for i := range report.Items {
		item := &report.Items[i]
		ref := st.Bold(item.Ref)
		if md {
			ref = formatMarkdownLink(item.Ref, item.URL)
		}
		fmt.Fprintf(&sb, "\n- %s · %s — %s", item.Host, ref, cleanMarkdownInline(item.Title))
		if opts.sortBy == inboxSortStars && item.lead.PR.RepoStars > 0 {
			fmt.Fprintf(&sb, " · %s", formatCompactStars(item.lead.PR.RepoStars))
		}
		sb.WriteByte('\n')
		for _, role := range item.Roles {
			fmt.Fprintf(&sb, "  - %s · %s\n", tr.InboxRole(role.Role), cleanMarkdownInline(role.Reason))
		}
		if !md && item.URL != "" {
			fmt.Fprintln(&sb, "   ", st.Dim(item.URL))
		}
	}
	if md {
		a.outstr(render.Markdown(sb.String(), st))
	} else {
		a.outstr(sb.String())
	}
}
