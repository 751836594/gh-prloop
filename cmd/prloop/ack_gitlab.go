package prloop

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/triage"
)

func (a *app) runGitLabAck(ctx context.Context, root string, cfg config.Config, projects map[string]string, o ackOptions, st render.Style, tr i18n.Bundle) int {
	refs, err := parseGitLabRefs(o.args, cfg)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	var source, branch string
	if o.usesCurrentBranch() {
		source, branch, err = gitLabSourceBranch(ctx, projects)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
	}
	var filter *triage.BotFilter
	if o.allFlakes {
		filter = triage.NewBotFilter(false, cfg.IgnoreBots)
	}
	svc, err := a.gitlabInbox(ctx, cfg.GitLabHost, false, filter)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	if branch != "" {
		ref, err := currentMR(ctx, svc, source, projects["upstream"], branch)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
		refs = []gitlab.MRRef{ref}
	}
	instance, err := gitlabInstanceDir(root, cfg.GitLabHost)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	dir, _, err := gitlabAccountDir(ctx, svc, instance)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	ackDir, err := gitlabAckDir(dir, o.ackCI)
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	if o.allFlakes {
		q := inboxQuery{
			inboxOptions: inboxOptions{role: triage.RoleAuthor, repoFilter: o.repoFilter, limit: o.limit, noDrafts: cfg.ExcludeDrafts, excludeRepos: cfg.IgnoreRepos},
			dir:          dir, gitlab: svc, filter: filter,
		}
		buckets, _ := parseFailingBucketFilter("")
		results, _, code := a.scanGitLabCI(ctx, q, buckets, ackDir, tr)
		if code != 0 {
			return code
		}
		return a.finishAckAllFlakes(ackDir, results, o, st, tr)
	}
	return a.applyGitLabAck(ctx, svc, ackDir, refs, o, st, tr)
}

// Check the same directory and file as doctor before reading or replacing ACKs.
func gitlabAckDir(account string, ci bool) (string, error) {
	dir := account
	if ci {
		dir = filepath.Join(account, "ci")
	}
	if _, err := stateFileSize(dir, "state.json"); err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	return dir, nil
}

func (a *app) loadGitLabAckState(account string, ci bool) (config.State, bool) {
	dir, err := gitlabAckDir(account, ci)
	if err != nil {
		a.errf("warning: ignoring GitLab acknowledgments: %v\n", err)
		return config.State{}, false
	}
	return a.loadAckState(dir)
}

func (a *app) applyGitLabAck(ctx context.Context, svc gitlabCIReader, dir string, refs []gitlab.MRRef, o ackOptions, st render.Style, tr i18n.Bundle) int {
	if o.ackCI && !o.managesAcks() {
		snaps := make([]ciAckSnapshot, len(refs))
		forEachCI(len(refs), maxConcurrentPRDiagnoses, func(i int) {
			snaps[i] = gitlabCIAckSnapshot(ctx, svc, refs[i], "")
		})
		return a.saveCIAckSnapshots(dir, snaps, o, st, tr)
	}
	names := make([]string, len(refs))
	for i, ref := range refs {
		names[i] = ref.String()
	}
	return a.runLocalAck(dir, o, names, st, tr)
}

func gitlabCIAckSnapshot(ctx context.Context, svc gitlabCIReader, ref gitlab.MRRef, sha string) ciAckSnapshot {
	p, checks, err := gitlabFailureChecks(ctx, svc, ref, sha)
	snap := ciAckSnapshot{err: err}
	snap.PR = ref.String()
	if len(checks) > 0 {
		snap.HeadSHA = p.SHA
		snap.FailingChecks = gitlabCheckKeys(checks)
	}
	return snap
}
