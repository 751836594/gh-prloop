package prloop

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"

	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

type gitlabBranchFinder interface {
	FindOpenMRByBranch(ctx context.Context, targetProject, sourceProject, branch string) (gitlab.MRRef, error)
}

type gitlabPackReader interface {
	gitlabBranchFinder
	GetMergeRequest(context.Context, gitlab.MRRef) (string, review.Change, error)
	FetchMRDiff(context.Context, gitlab.MRRef) ([]gitlab.Diff, error)
}

func (a *app) packGitLab(ctx context.Context, f packFlags, projects map[string]string) int {
	var ref gitlab.MRRef
	var source, branch string
	var err error
	if len(f.args) > 0 {
		ref, err = gitlab.ParseMRRef(f.args[0], f.cfg.GitLabHost, f.cfg.GitLabRemoteHosts...)
		if err != nil {
			a.errf("error: %v\n", err)
			return 2
		}
	} else {
		source, branch, err = gitLabSourceBranch(ctx, projects)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
	}
	svc, err := a.gitlabPack(ctx, f.cfg.GitLabHost, f.filter)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	if branch != "" {
		ref, err = currentMR(ctx, svc, source, projects["upstream"], branch)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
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
	return a.emitPackOutput(ctx, ref.String(), item, f)
}

func (f *packFlags) loadMRDiff(ctx context.Context, svc gitlabPackReader, ref gitlab.MRRef, item *triage.TriagedPR) {
	diffs, err := svc.FetchMRDiff(ctx, ref)
	if err != nil {
		f.opts.Warnings = []string{fmt.Sprintf("Could not fetch the GitLab diff: %v", err)}
		return
	}
	// Some instances return null for diffStats. Reuse this response for the file list.
	fillFileList := len(item.PR.ChangedFiles) == 0
	for _, d := range diffs {
		name := d.NewPath
		if d.DeletedFile || name == "" {
			name = d.OldPath
		}
		if fillFileList {
			item.PR.ChangedFiles = append(item.PR.ChangedFiles, name)
		}
		if !d.GeneratedFile {
			continue
		}
		if f.opts.GeneratedFiles == nil {
			f.opts.GeneratedFiles = make(map[string]bool)
		}
		f.opts.GeneratedFiles[name] = true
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
