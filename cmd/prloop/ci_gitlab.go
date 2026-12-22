package prloop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

func (a *app) runGitLabCI(ctx context.Context, cfg config.Config, opts ciOptions, args []string, projects map[string]string, tr i18n.Bundle) int {
	if opts.rerunFlakes {
		a.errln("error: --rerun-flakes is only available for GitHub")
		return 2
	}
	if opts.failedMode {
		return a.runGitLabCIFailed(ctx, opts, tr)
	}
	refs, err := parseGitLabRefs(args, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	filter := triage.NewBotFilter(false, cfg.IgnoreBots)
	svc, refs, code := a.gitlabMRs(ctx, cfg, filter, refs, projects)
	if code != 0 {
		return code
	}
	results := make([]ciPRResult, len(refs))
	forEachCI(len(refs), maxConcurrentPRDiagnoses, func(i int) {
		viewer, mr, err := svc.GetMergeRequest(ctx, refs[i])
		if err != nil {
			results[i] = gitlabCIError(refs[i].String(), err)
			return
		}
		status := triage.EffectiveReviewDecision(mr, viewer, filter)
		results[i] = diagnoseGitLabMR(ctx, svc, mr, status, len(refs) == 1, triage.AckInfo{})
	})
	if len(results) == 1 && !opts.summaryOnly {
		return a.renderSingleCIResult(results[0], nil, 0, opts, tr)
	}
	return a.renderBatchCIResults(results, nil, 0, opts, tr)
}

func (a *app) runGitLabCIFailed(ctx context.Context, opts ciOptions, tr i18n.Bundle) int {
	buckets, err := parseFailingBucketFilter(opts.bucketArg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	q, _, code := a.prepareInbox(ctx, inboxOptions{
		platform: review.GitLab, role: triage.RoleAuthor, repoFilter: opts.repoFilter, limit: opts.limit,
		cacheTTL: opts.cacheTTL, noAcks: true, langFlag: opts.langFlag,
	})
	if code != 0 {
		return code
	}
	results, code := a.scanGitLabCI(ctx, q, buckets, tr)
	if code != 0 {
		return code
	}
	if len(results) == 0 {
		return a.renderCIFailedEmpty(opts, tr)
	}
	return a.renderCIFailedOutput(results, buildCIGroups(results), nil, 0, opts, tr)
}

func (a *app) scanGitLabCI(ctx context.Context, q inboxQuery, buckets map[triage.Bucket]struct{}, tr i18n.Bundle) (results []ciPRResult, exitCode int) {
	fetched, code := a.fetchInbox(ctx, q, time.Time{}, tr)
	if code != 0 {
		return nil, code
	}
	var feedback, snoozed map[string]triage.AckInfo
	if !q.noAcks {
		now := a.now().UTC()
		feedback = activeAckInfoMap(a.loadAckState(q.dir), now)
		snoozed = activeAckInfoMap(a.loadAckState(filepath.Join(q.dir, "ci")), now)
	}
	prs := a.applyInboxPRFilters(fetched.prs, q.inboxOptions)
	items := triage.TriageAllForRoleWithAckInfo(q.role, prs, fetched.viewer, q.filter, feedback)
	mrs := filterTriagedByBuckets(items, buckets)
	results = make([]ciPRResult, len(mrs))
	forEachCI(len(mrs), maxConcurrentPRDiagnoses, func(i int) {
		mr := mrs[i].PR
		ref := gitlab.MRRef{Project: mr.Repo, IID: mr.Number}
		files, err := q.gitlab.CIChangedFiles(ctx, ref, mr.HeadSHA)
		if err != nil {
			results[i] = gitlabCIError(mr.Ref(), err)
			return
		}
		mr.ChangedFiles = files
		results[i] = diagnoseGitLabMR(ctx, q.gitlab, mr, mrs[i].EffectiveReview, len(mrs) == 1, snoozed[mr.Key()])
	})
	return slices.DeleteFunc(results, func(r ciPRResult) bool { return r.PR == "" }), 0
}

func gitlabCIError(ref string, err error) ciPRResult {
	return ciPRResult{Platform: review.GitLab, PR: ref, Error: err.Error()}
}

// Only use the jobs of the current commit, even if the inbox came from cache.
func gitlabFailureChecks(ctx context.Context, svc gitlabCIReader, ref gitlab.MRRef, expectedSHA string) (gitlab.Pipeline, []review.Check, error) {
	p, err := svc.HeadPipeline(ctx, ref)
	if err != nil {
		return p, nil, err
	}
	if expectedSHA != "" && p.SHA != expectedSHA {
		return p, nil, errors.New("pipeline does not match the selected MR commit")
	}
	if !strings.EqualFold(p.Status, "failed") {
		return p, nil, nil
	}
	checks, err := svc.FailedJobs(ctx, p)
	return p, checks, err
}

func diagnoseGitLabMR(ctx context.Context, svc gitlabCIReader, mr review.Change, status string, single bool, snoozed triage.AckInfo) ciPRResult {
	result := ciPRResult{
		Platform: review.GitLab, PR: mr.Ref(), Title: mr.Title, State: mr.State, Review: status,
		CIState: mr.CIState, Files: len(mr.ChangedFiles), headSHA: mr.HeadSHA,
	}
	if mr.CIState == "UNKNOWN" || (mr.CIState == "FAILURE" && mr.HeadSHA == "") {
		return gitlabCIError(result.PR, errors.New("cannot confirm the pipeline for this MR commit"))
	}
	if mr.CIState != "FAILURE" {
		result.Diagnoses = []triage.JobDiagnosis{}
		return result
	}
	ref := gitlab.MRRef{Project: mr.Repo, IID: mr.Number}
	p, checks, err := gitlabFailureChecks(ctx, svc, ref, mr.HeadSHA)
	if err != nil {
		return gitlabCIError(result.PR, err)
	}
	if len(checks) == 0 {
		return gitlabCIError(result.PR, errors.New("no required failed jobs available for this pipeline"))
	}
	result.failingChecks = gitlabCheckKeys(checks)
	if snoozed.MatchesCI(mr.HeadSHA, result.failingChecks) {
		return ciPRResult{}
	}
	// Batch scans already run multiple MRs concurrently. Only fan out a single MR.
	limit := 1
	if single {
		limit = maxConcurrentLogFetches
	}
	var unavailable atomic.Int32
	result.Diagnoses = make([]triage.JobDiagnosis, len(checks))
	forEachCI(len(checks), limit, func(i int) {
		check := checks[i]
		raw, err := svc.FetchJobTrace(ctx, p.ProjectID, check.JobID)
		if err != nil {
			unavailable.Add(1)
			result.Diagnoses[i] = triage.JobDiagnosis{CheckName: check.Name, JobID: check.JobID, DetailsURL: check.DetailsURL,
				Classification: triage.CIUnknown, Reason: "could not download log: " + err.Error()}
			return
		}
		result.Diagnoses[i] = triage.DiagnoseGitLabJob(check, raw, mr.ChangedFiles)
	})
	if missing := unavailable.Load(); missing > 0 {
		result.Error = fmt.Sprintf("could not download %d of %d job logs", missing, len(checks))
	}
	return result
}

// GitLab creates a new job ID on retry, even for the same commit and job name.
func gitlabCheckKeys(checks []review.Check) []string {
	keys := make([]string, len(checks))
	for i, check := range checks {
		keys[i] = fmt.Sprintf("%s@%d", check.Name, check.JobID)
	}
	return keys
}

// Only compare live job IDs for active snoozes on this commit. Never advance
// the ordinary feedback cutoff when a user acknowledges a pipeline failure.
func (a *app) applyGitLabCIAcks(ctx context.Context, q inboxQuery, prs []review.Change, feedback map[string]triage.AckInfo) map[string]triage.AckInfo {
	snoozed := activeAckInfoMap(a.loadAckState(filepath.Join(q.dir, "ci")), a.now().UTC())
	if len(snoozed) == 0 {
		return feedback
	}
	snaps := make([]ciAckSnapshot, len(prs))
	forEachCI(len(prs), maxConcurrentPRDiagnoses, func(i int) {
		mr := &prs[i]
		ack, ok := snoozed[mr.Key()]
		if !ok || mr.CIState != "FAILURE" || mr.HeadSHA == "" || mr.HeadSHA != ack.CIHeadSHA {
			return
		}
		ref := gitlab.MRRef{Project: mr.Repo, IID: mr.Number}
		snaps[i] = gitlabCIAckSnapshot(ctx, q.gitlab, ref, mr.HeadSHA)
	})
	for i, snap := range snaps {
		if snap.err != nil {
			a.errf("warning: cannot verify CI acknowledgment for %s: %v\n", snap.PR, snap.err)
			continue
		}
		if snap.HeadSHA == "" {
			continue
		}
		key := prs[i].Key()
		if !snoozed[key].MatchesCI(snap.HeadSHA, snap.FailingChecks) {
			continue
		}
		if feedback == nil {
			feedback = make(map[string]triage.AckInfo)
		}
		// GitLab inbox rows carry only the commit and pipeline status. Job IDs
		// were verified above and never belong in the cached review data.
		info := feedback[key]
		info.CIHeadSHA = snap.HeadSHA
		feedback[key] = info
	}
	return feedback
}
