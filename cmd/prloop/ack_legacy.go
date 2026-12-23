package prloop

import (
	"errors"
	"fmt"
	"os"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/github"
	"github.com/junwen-lu/gh-prloop/internal/i18n"
)

func (o ackOptions) validateLegacyImport(until string) error {
	if o.managesAcks() || o.ackCI || o.allFlakes || len(o.args) > 0 {
		return errors.New("--import-legacy cannot be combined with references or other ACK operations")
	}
	if o.note != "" || until != "" || o.repoFilter != "" || o.limit != 0 {
		return errors.New("--import-legacy does not accept --note, --until, --repo, or --limit")
	}
	if !o.dryRun && o.confirmAccount == "" {
		return errors.New("preview with --import-legacy --dry-run, then pass --confirm-account HOST/USER_ID")
	}
	return nil
}

type legacyAckImportReport struct {
	Host     string `json:"host"`
	Login    string `json:"login"`
	UserID   int64  `json:"userId"`
	DryRun   bool   `json:"dryRun"`
	Imported int    `json:"imported"`
	Skipped  int    `json:"skipped"`
}

func (a *app) importLegacyAcks(root, dir, host string, id int64, login string, o ackOptions, tr i18n.Bundle) int {
	if !o.dryRun && o.confirmAccount != fmt.Sprintf("%s/%d", host, id) {
		a.errln("error: --confirm-account does not match the current GitHub account. Run --import-legacy --dry-run again")
		return 1
	}
	// The chosen config root may itself be a symlink. LoadState still rejects a linked state.json.
	source, err := config.LoadState(root)
	if err != nil {
		a.errln("error: cannot read legacy state.json. Check the file format and permissions")
		return 1
	}
	report := legacyAckImportReport{Host: host, Login: login, UserID: id, DryRun: o.dryRun}
	if err := report.merge(dir, source); err != nil {
		a.errf("error importing into target state.json: %v\n", err)
		return 1
	}
	if o.jsonOut {
		return a.writeJSON(report)
	}
	a.outln(tr.LegacyAckImport(host, login, id, report.Imported, report.Skipped, o.dryRun))
	return 0
}

func (r *legacyAckImportReport) merge(dir string, source config.State) error {
	// Filter before locking so an empty import creates no account directory.
	for key := range source.Acks {
		if !isLegacyGitHubAckKey(key) {
			source.DeleteAck(key)
			r.Skipped++
		}
	}
	merge := func(target *config.State) bool {
		for key, at := range source.Acks {
			if _, exists := target.Acks[key]; exists {
				r.Skipped++
				continue
			}
			target.SetAckWithMetaEntry(key, at, source.AckMeta[key])
			r.Imported++
		}
		return r.Imported > 0
	}
	if !r.DryRun && len(source.Acks) > 0 {
		return config.UpdateState(dir, merge)
	}
	target, err := config.LoadState(dir)
	if err != nil || !merge(&target) {
		return err
	}
	return target.Validate()
}

func legacyAcksPending(root, dir string) bool {
	if _, err := stateFileSize(dir, "state.json"); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	return hasLegacyAcks(root)
}

func hasLegacyAcks(root string) bool {
	state, err := config.LoadState(root)
	if err != nil {
		return false
	}
	for key := range state.Acks {
		if isLegacyGitHubAckKey(key) {
			return true
		}
	}
	return false
}

func isLegacyGitHubAckKey(key string) bool {
	ref, err := github.ParsePRRef(key)
	return err == nil && ref.String() == key
}
