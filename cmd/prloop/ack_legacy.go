package prloop

import (
	"errors"
	"os"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/i18n"
)

func (o ackOptions) validateLegacyImport(until string) error {
	if o.managesAcks() || o.ackCI || o.allFlakes || len(o.args) > 0 {
		return errors.New("--import-legacy cannot be combined with references or other ACK operations")
	}
	if o.note != "" || until != "" || o.repoFilter != "" || o.limit != 0 {
		return errors.New("--import-legacy does not accept --note, --until, --repo, or --limit")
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
	source, err := loadLocalAckState(root)
	if err != nil {
		// Decode errors can include private values from malformed fields.
		a.errln("error: cannot read legacy state.json. Check the file format and permissions")
		return 1
	}
	target, err := loadLocalAckState(dir)
	if err != nil {
		a.errln("error: cannot read target state.json. Check the file format and permissions")
		return 1
	}

	report := legacyAckImportReport{Host: host, Login: login, UserID: id, DryRun: o.dryRun}
	for key, at := range source.Acks {
		if _, exists := target.Acks[key]; exists || !isLegacyGitHubAckKey(key) {
			report.Skipped++
			continue
		}
		target.SetAckWithMetaEntry(key, at, source.AckMeta[key])
		report.Imported++
	}
	if !o.dryRun && report.Imported > 0 {
		if err := config.SaveState(dir, target); err != nil {
			a.errf("error saving imported ACKs: %v\n", err)
			return 1
		}
	}
	if o.jsonOut {
		return a.writeJSON(report)
	}
	a.outln(tr.LegacyAckImport(host, login, id, report.Imported, report.Skipped, o.dryRun))
	return 0
}

func legacyAcksPending(root, dir string) bool {
	if _, err := stateFileSize(dir, "state.json"); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	state, err := loadLocalAckState(root)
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
