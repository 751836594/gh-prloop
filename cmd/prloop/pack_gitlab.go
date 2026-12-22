package prloop

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

type gitlabBranchFinder interface {
	FindOpenMRByBranch(ctx context.Context, targetProject, sourceProject, branch string) (gitlab.MRRef, error)
}

type gitlabPackReader interface {
	gitlabBranchFinder
	gitlabCIReader
	GetMergeRequest(context.Context, gitlab.MRRef) (string, review.Change, error)
	GetMergeRequestStatus(context.Context, gitlab.MRRef, bool) (string, review.Change, error)
}

func (a *app) resolveMRArg(ctx context.Context, args []string, cfg config.Config, filter *triage.BotFilter, projects map[string]string) (gitlabPackReader, gitlab.MRRef, int) {
	refs, err := parseGitLabRefs(args, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, gitlab.MRRef{}, 2
	}
	svc, refs, code := a.gitlabMRs(ctx, cfg, filter, refs, projects)
	if code != 0 {
		return nil, gitlab.MRRef{}, code
	}
	return svc, refs[0], 0
}

func (a *app) packGitLab(ctx context.Context, f packFlags, projects map[string]string) int {
	svc, ref, code := a.resolveMRArg(ctx, f.args, f.cfg, f.filter, projects)
	if code != 0 {
		return code
	}
	viewer, mr, err := svc.GetMergeRequest(ctx, ref)
	if err != nil {
		a.errf("error fetching %s: %v\n", ref, err)
		return 1
	}
	if !f.includeCI {
		mr.PipelineURL = ""
	}
	item := f.classifyForPack(mr, viewer)
	if f.needsDiff(&item) || (mr.FileStats == nil && mr.ChangedFiles == nil) {
		f.loadMRDiff(ctx, svc, ref, &item)
	}
	if f.includeCI && (mr.CIState == "FAILURE" || mr.CIState == "UNKNOWN") {
		res := diagnoseGitLabMR(ctx, svc, item, true, triage.AckInfo{}, nil)
		if res.CIState != "" && res.CIState != mr.CIState {
			item.PR.CIState = res.CIState
			item = f.classifyForPack(item.PR, viewer)
		}
		if res.Error != "" {
			f.opts.Warnings = append(f.opts.Warnings, "GitLab CI: "+res.Error)
		}
		f.opts.Diagnoses = res.Diagnoses
		for _, d := range res.Diagnoses {
			item.FailingChecks = append(item.FailingChecks, d.CheckName)
		}
	}
	return a.emitPackOutput(ctx, ref.String(), item, f)
}

func (f *packFlags) loadMRDiff(ctx context.Context, svc gitlabPackReader, ref gitlab.MRRef, item *triage.TriagedPR) {
	diffs, err := svc.FetchMRDiff(ctx, ref)
	if err != nil {
		f.opts.Warnings = []string{fmt.Sprintf("Could not fetch the GitLab diff: %v", err)}
		return
	}
	// Some instances return null for diffStats. Reuse this response for the file list.
	if item.PR.ChangedFiles == nil && item.PR.FileStats == nil {
		item.PR.ChangedFiles = gitlab.DiffPaths(diffs)
	}
	for _, d := range diffs {
		if !d.GeneratedFile {
			continue
		}
		if f.opts.GeneratedFiles == nil {
			f.opts.GeneratedFiles = make(map[string]bool)
		}
		f.opts.GeneratedFiles[d.Path()] = true
	}
	f.opts.DiffText, f.opts.FileWarnings = gitlab.UnifiedDiff(diffs)
	if total := len(item.PR.ChangedFiles); len(diffs) < total {
		f.opts.Warnings = append(f.opts.Warnings, fmt.Sprintf("GitLab returned diffs for %d of %d changed files", len(diffs), total))
	}
}

func gitLabSourceBranch(ctx context.Context, projects map[string]string) (source, branch string, err error) {
	source = projects["origin"]
	if len(projects) == 1 {
		for _, project := range projects {
			source = project
		}
	}
	if source == "" {
		return "", "", errors.New("cannot identify the GitLab source project (pass group/project!123 explicitly)")
	}
	out, err := exec.CommandContext(ctx, "git", "branch", "--show-current").Output()
	branch = strings.TrimSpace(string(out))
	if err != nil || branch == "" {
		return "", "", errors.New("cannot determine the current Git branch (pass group/project!123 explicitly)")
	}
	return source, branch, nil
}

func currentMR(ctx context.Context, svc gitlabBranchFinder, source, upstream, branch string) (gitlab.MRRef, error) {
	targets := []string{source}
	if upstream != "" && !strings.EqualFold(upstream, source) {
		targets = append(targets, upstream)
	}
	var found gitlab.MRRef
	for _, target := range targets {
		ref, err := svc.FindOpenMRByBranch(ctx, target, source, branch)
		if errors.Is(err, gitlab.ErrNoMRForBranch) {
			continue
		}
		if err != nil {
			return gitlab.MRRef{}, err
		}
		if found.IID != 0 {
			return gitlab.MRRef{}, fmt.Errorf("multiple merge requests match branch %q (pass group/project!123 explicitly)", branch)
		}
		found = ref
	}
	if found.IID == 0 {
		return gitlab.MRRef{}, fmt.Errorf("%w %q (pass group/project!123 explicitly)", gitlab.ErrNoMRForBranch, branch)
	}
	return found, nil
}

// Pack, ci and status can resolve the current branch, including fork MRs.
// Validate local remotes and branch before consulting credentials.
func (a *app) gitlabMRs(ctx context.Context, cfg config.Config, filter *triage.BotFilter, refs []gitlab.MRRef, projects map[string]string) (gitlabPackReader, []gitlab.MRRef, int) {
	var source, branch string
	var err error
	if len(refs) == 0 {
		source, branch, err = gitLabSourceBranch(ctx, projects)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, nil, 1
		}
	}
	svc, err := a.gitlabPack(ctx, cfg.GitLabHost, filter)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, nil, 1
	}
	if branch != "" {
		ref, err := currentMR(ctx, svc, source, projects["upstream"], branch)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, nil, 1
		}
		refs = []gitlab.MRRef{ref}
	}
	return svc, refs, 0
}
