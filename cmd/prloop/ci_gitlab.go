package prloop

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"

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
		return a.runGitLabCIFailed(ctx, cfg, opts, tr)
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
			results[i].viewer = viewer
			return
		}
		item := classifyAuthor(mr, viewer, filter, opts.compact)
		results[i] = diagnoseGitLabMR(ctx, svc, item, len(refs) == 1, triage.AckInfo{}, func() ([]string, error) {
			if mr.FileStats != nil || mr.ChangedFiles != nil {
				return mr.ChangedFiles, nil
			}
			return gitlabDiffFiles(ctx, svc, refs[i])
		})
		if opts.compact {
			results[i].setGitLabCompactItem(viewer, item, filter)
		}
	})
	if opts.compact {
		return a.writeCompactCI(newSummarySource(review.GitLab, cfg.GitLabHost, ""), ciChangeScope(results), results)
	}
	if len(results) == 1 && !opts.summaryOnly {
		return a.renderSingleCIResult(results[0], nil, 0, opts, tr)
	}
	return a.renderBatchCIResults(results, nil, 0, opts, tr)
}

func (a *app) runGitLabCIFailed(ctx context.Context, cfg config.Config, opts ciOptions, tr i18n.Bundle) int {
	buckets, err := opts.failingBuckets()
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	q, code := a.buildInboxQuery(ctx, cfg, inboxOptions{
		platform: review.GitLab, role: triage.RoleAuthor, repoFilter: opts.repoFilter, limit: opts.limit,
		cacheTTL: opts.cacheTTL, noAcks: true, compact: opts.compact, bucketFilter: buckets,
	})
	if code != 0 {
		return code
	}
	results, fetched, code := a.scanGitLabCI(ctx, q, buckets, "", tr)
	if code != 0 {
		return code
	}
	if opts.compact {
		scope := summarizeScope(q.inboxOptions, fetched, false)
		return a.writeCompactCI(newSummarySource(review.GitLab, q.gitlabHost, fetched.viewer), scope, results)
	}
	if len(results) == 0 {
		return a.renderCIFailedEmpty(opts, tr)
	}
	return a.renderCIFailedOutput(results, buildCIGroups(results), nil, 0, opts, tr)
}

func (a *app) scanGitLabCI(ctx context.Context, q inboxQuery, buckets map[triage.Bucket]struct{}, ciDir string, tr i18n.Bundle) (results []ciPRResult, fetched inboxFetchResult, exitCode int) {
	fetched, code := a.fetchInbox(ctx, &q, tr)
	if code != 0 {
		return nil, fetched, code
	}
	var feedback, snoozed map[string]triage.AckInfo
	if ciDir != "" {
		now := a.now().UTC()
		state, _ := a.loadAckState(q.dir)
		ci, _ := a.loadAckState(ciDir)
		feedback = activeAckInfoMap(state, now)
		snoozed = activeAckInfoMap(ci, now)
	}
	prs := a.applyInboxPRFilters(fetched.prs, q.inboxOptions)
	fetched.triaged = triage.TriageAllForRoleWithAckInfo(q.role, prs, fetched.viewer, q.filter, feedback)
	var mrs []triage.TriagedPR
	for i := range fetched.triaged {
		item := &fetched.triaged[i]
		if matchesFailedCI(buckets, item.Bucket, item.PR.CIState, item.FailingChecks) {
			mrs = append(mrs, *item)
		}
	}
	results = make([]ciPRResult, len(mrs))
	forEachCI(len(mrs), maxConcurrentPRDiagnoses, func(i int) {
		mr := mrs[i].PR
		ref := gitlab.MRRef{Project: mr.Repo, IID: mr.Number}
		results[i] = diagnoseGitLabMR(ctx, q.gitlab, mrs[i], len(mrs) == 1, snoozed[mr.Key()], func() ([]string, error) {
			files, err := q.gitlab.CIChangedFiles(ctx, ref, mr.HeadSHA)
			if err != nil || files != nil {
				return files, err
			}
			return gitlabDiffFiles(ctx, q.gitlab, ref)
		})
		if q.compact {
			results[i].setGitLabCompactItem(fetched.viewer, mrs[i], q.filter)
		}
	})
	return slices.DeleteFunc(results, func(r ciPRResult) bool { return r.Error == "" && r.CIState != "FAILURE" }), fetched, 0
}

func gitlabDiffFiles(ctx context.Context, svc gitlabCIReader, ref gitlab.MRRef) ([]string, error) {
	diffs, err := svc.FetchMRDiff(ctx, ref)
	if err != nil {
		return nil, err
	}
	return gitlab.DiffPaths(diffs), nil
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

func diagnoseGitLabMR(ctx context.Context, svc gitlabCIReader, item triage.TriagedPR, single bool, snoozed triage.AckInfo, loadFiles func() ([]string, error)) ciPRResult {
	mr := item.PR
	result := ciPRResult{
		Platform: review.GitLab, PR: mr.Ref(), Title: mr.Title, State: mr.State, Review: item.EffectiveReview,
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
	pipelineURL := refreshedGitLabPipelineURL(p, mr.PipelineURL)
	result.pipelineURL = &pipelineURL
	if len(checks) == 0 {
		result.CIState = p.CIState()
		if result.CIState == "FAILURE" || result.CIState == "UNKNOWN" {
			return gitlabCIError(result.PR, errors.New("no required failed jobs available for this pipeline"))
		}
		result.Diagnoses = []triage.JobDiagnosis{}
		return result
	}
	result.failingChecks = gitlabCheckKeys(checks)
	if snoozed.MatchesCI(mr.HeadSHA, result.failingChecks) {
		return ciPRResult{}
	}
	if loadFiles != nil {
		mr.ChangedFiles, err = loadFiles()
		if err != nil {
			return gitlabCIError(result.PR, err)
		}
	}
	if mr.FileStats == nil && mr.ChangedFiles == nil {
		return gitlabCIError(result.PR, errors.New("cannot confirm changed files for the current GitLab commit"))
	}
	result.Files = len(mr.ChangedFiles)
	result.Diagnoses, result.Error = diagnoseGitLabJobs(ctx, svc, p, checks, mr.ChangedFiles, single)
	return result
}

func refreshedGitLabPipelineURL(p gitlab.Pipeline, previous string) string {
	if p.WebURL != "" {
		return p.WebURL
	}
	link, err := url.Parse(previous)
	if err != nil {
		return ""
	}
	pipelinePath := fmt.Sprintf("/-/pipelines/%d", p.ID)
	if strings.HasSuffix(strings.TrimSuffix(link.Path, "/"), pipelinePath) {
		return previous
	}
	return ""
}

func (r *ciPRResult) setGitLabCompactItem(viewer string, item triage.TriagedPR, filter *triage.BotFilter) {
	if r.updateGitLabCI(&item) {
		item = triage.Classify(item.PR, item.PR.Author, filter)
	}
	r.setCompactItem(viewer, &item)
}

// A confirmed pipeline replaces the original link and jobs together. Only
// reclassify if the state or checks used by the classifier have changed.
func (r *ciPRResult) updateGitLabCI(item *triage.TriagedPR) bool {
	if r.pipelineURL == nil {
		return false
	}
	pr := &item.PR
	pr.PipelineURL, pr.ChecksTruncated = *r.pipelineURL, false
	if pr.CIState != r.CIState || len(pr.Checks) > 0 {
		pr.CIState, pr.Checks = r.CIState, nil
		for _, job := range r.Diagnoses {
			pr.Checks = append(pr.Checks, review.Check{Name: job.CheckName, Conclusion: "FAILURE"})
		}
		return true
	}
	// The MR detail query omits jobs. Keep raw JSON separate from diagnostics.
	item.FailingChecks = make([]string, len(r.Diagnoses))
	for i, job := range r.Diagnoses {
		item.FailingChecks[i] = job.CheckName
	}
	return false
}

func diagnoseGitLabJobs(ctx context.Context, svc gitlabCIReader, p gitlab.Pipeline, checks []review.Check, files []string, single bool) (jobs []triage.JobDiagnosis, message string) {
	// Batch scans already run multiple MRs concurrently. Only fan out a single MR.
	limit := 1
	if single {
		limit = maxConcurrentLogFetches
	}
	var unavailable atomic.Int32
	jobs = make([]triage.JobDiagnosis, len(checks))
	forEachCI(len(checks), limit, func(i int) {
		check := checks[i]
		raw, err := svc.FetchJobTrace(ctx, p.ProjectID, check.JobID)
		if err != nil {
			unavailable.Add(1)
			jobs[i] = triage.JobDiagnosis{CheckName: check.Name, JobID: check.JobID, DetailsURL: check.DetailsURL,
				Classification: triage.CIUnknown, Reason: "could not download log: " + err.Error()}
			return
		}
		jobs[i] = triage.DiagnoseGitLabJob(check, raw, files)
	})
	if missing := unavailable.Load(); missing > 0 {
		return jobs, fmt.Sprintf("could not download %d of %d job logs", missing, len(checks))
	}
	return jobs, ""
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
func (a *app) gitlabInboxAcks(ctx context.Context, q inboxQuery, prs []review.Change, fetched *inboxFetchResult) map[string]triage.AckInfo {
	now := a.now().UTC()
	state := &fetched.ackState
	feedback := activeAckInfoMap(*state, now)
	ci, err := a.loadAckState(gitlabCIDir(q.dir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fetched.warn(ackStateUnavailable)
		return feedback
	}
	snoozed := activeAckInfoMap(ci, now)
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
			fetched.warn("ci_ack_unverified")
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
		// Both renderers use this in-memory copy. Never persist a CI note as feedback.
		if state.AckMeta == nil {
			state.AckMeta = make(map[string]config.AckMeta)
		}
		state.AckMeta[key] = config.AckMeta{Note: ci.AckNote(key)}
	}
	return feedback
}
