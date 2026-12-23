package prloop

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
)

type doctorStatus string

const (
	doctorOK    doctorStatus = "ok"
	doctorWarn  doctorStatus = "warn"
	doctorError doctorStatus = "error"
)

type doctorCheck struct {
	Name    string       `json:"name"`
	Status  doctorStatus `json:"status"`
	Summary string       `json:"summary"`
	Detail  string       `json:"detail,omitempty"`
}

type doctorReport struct {
	Platform   string            `json:"platform,omitempty"`
	Version    string            `json:"version"`
	Runtime    string            `json:"runtime"`
	Healthy    bool              `json:"healthy"`
	ConfigDir  string            `json:"configDir,omitempty"`
	AuthSource string            `json:"authSource,omitempty"`
	Viewer     string            `json:"viewer,omitempty"`
	APIHealth  *github.APIHealth `json:"apiHealth,omitempty"`
	Checks     []doctorCheck     `json:"checks"`
}

func (a *app) runDoctor(ctx context.Context, args []string) int {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	langFlag := fs.String("lang", "", "Output language (en, zh, auto)")
	platformFlag := fs.String("platform", "", "Platform: github, gitlab, or auto")
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := a.parseSubcommandFlags(fs, "doctor", args, false); handled {
		return code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	platform, err := parsePlatformFlag(fs, *platformFlag)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	dir, cfg, present, configErr := a.readDoctorConfig(platform)
	tr, langCode := a.resolveLang(*langFlag, cfg)
	if langCode != 0 {
		return langCode
	}

	if configErr == nil {
		platform, err = resolvePlatform(ctx, platform, cfg)
		if err != nil {
			a.errf("error: %v\n", err)
			return 2
		}
	} else if platform == "" && strings.EqualFold(cfg.DefaultPlatform, review.GitLab) {
		platform = review.GitLab
	}
	tr.GitLab = platform == review.GitLab
	report := a.buildDoctorReport(ctx, platform, cfg.GitLabHost, dir, inspectDoctorConfig(dir, cfg, present, configErr, tr), tr)
	if *jsonOut {
		if code := a.writeJSON(report); code != 0 {
			return code
		}
	} else {
		a.renderDoctorReport(report, render.NewStyleFor(a.stdout, *noColor), tr)
	}
	if !report.Healthy {
		return 1
	}
	return 0
}

func (a *app) buildDoctorReport(ctx context.Context, platform, host, dir string, configCheck doctorCheck, tr i18n.Bundle) doctorReport {
	ver := buildVersion()
	rt := fmt.Sprintf("%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	rep := doctorReport{
		Version:   ver,
		Runtime:   rt,
		Healthy:   true,
		ConfigDir: dir,
		Checks: []doctorCheck{
			{Name: "cli", Status: doctorOK, Summary: fmt.Sprintf("gh-prloop %s (%s)", ver, rt)},
		},
	}

	if platform == platformGitHub {
		host = a.appendDoctorAuthAndAPI(ctx, &rep, tr)
	}
	rep.Checks = append(rep.Checks, configCheck)
	switch platform {
	case platformGitHub:
		if dir != "" && rep.APIHealth != nil {
			account, err := githubAccountDir(dir, host, rep.APIHealth.ViewerID)
			if err != nil {
				rep.Checks = append(rep.Checks, doctorLocalFileCheck("state", "github/", err, tr))
				break
			}
			rep.Checks = append(rep.Checks, inspectGitHubDoctorFiles(dir, account, a.now().UTC(), tr)...)
		}
	case review.GitLab:
		rep.Platform = review.GitLab
		if configCheck.Status == doctorOK {
			a.appendGitLabDoctorChecks(ctx, &rep, host, tr)
		}
	}

	for _, ch := range rep.Checks {
		if ch.Status == doctorError {
			rep.Healthy = false
			break
		}
	}
	return rep
}

func (a *app) appendGitLabDoctorChecks(ctx context.Context, rep *doctorReport, host string, tr i18n.Bundle) {
	instance, err := gitlabInstanceDir(rep.ConfigDir, host)
	if err != nil {
		rep.Checks = append(rep.Checks, doctorLocalFileCheck("state", "gitlab/", err, tr))
		return
	}
	svc, err := a.gitlabDoctor(ctx, host)
	if err != nil {
		rep.Checks = append(rep.Checks, doctorCheck{
			Name: "auth", Status: doctorError, Summary: tr.DoctorAuthMissing(), Detail: err.Error(),
		})
		return
	}
	rep.AuthSource = svc.AuthSource()
	rep.Checks = append(rep.Checks, doctorCheck{Name: "auth", Status: doctorOK, Summary: tr.DoctorAuthOK(rep.AuthSource)})

	id, viewer, err := svc.CurrentUser(ctx)
	rep.Checks = append(rep.Checks, gitLabDoctorAPICheck("gitlab_rest", "GitLab REST /user", viewer, err, tr))
	rep.Checks = append(rep.Checks, gitLabDoctorAPICheck("gitlab_graphql", "GitLab GraphQL", "", svc.CheckHealth(ctx), tr))
	if err == nil {
		rep.Viewer = viewer
		rep.Checks = append(rep.Checks, inspectGitLabDoctorFiles(instance, id, a.now().UTC(), tr)...)
	}
}

func gitLabDoctorAPICheck(name, label, viewer string, err error, tr i18n.Bundle) doctorCheck {
	if err != nil {
		return doctorCheck{Name: name, Status: doctorError, Summary: tr.DoctorGitLabAPIFailed(label), Detail: err.Error()}
	}
	return doctorCheck{Name: name, Status: doctorOK, Summary: tr.DoctorGitLabAPIOK(label, viewer)}
}

func (a *app) appendDoctorAuthAndAPI(ctx context.Context, rep *doctorReport, tr i18n.Bundle) string {
	srcFn := a.tokenSource
	if srcFn == nil {
		srcFn = func(ctx context.Context) (string, error) {
			_, src, err := github.ResolveTokenWithSource(ctx)
			return src, err
		}
	}
	src, err := srcFn(ctx)
	if err != nil {
		rep.Checks = append(rep.Checks, doctorCheck{
			Name:    "auth",
			Status:  doctorError,
			Summary: tr.DoctorAuthMissing(),
			Detail:  err.Error(),
		})
		return ""
	}
	rep.AuthSource = src
	rep.Checks = append(rep.Checks, doctorCheck{
		Name:    "auth",
		Status:  doctorOK,
		Summary: tr.DoctorAuthOK(src),
	})

	svc, err := a.service(ctx)
	if err != nil {
		rep.Checks = append(rep.Checks, doctorCheck{
			Name:    "github_api",
			Status:  doctorError,
			Summary: tr.DoctorAPIFailed(),
			Detail:  err.Error(),
		})
		return ""
	}
	health, err := svc.CheckHealth(ctx)
	if err != nil {
		rep.Checks = append(rep.Checks, doctorCheck{
			Name:    "github_api",
			Status:  doctorError,
			Summary: tr.DoctorAPIFailed(),
			Detail:  err.Error(),
		})
		return ""
	}
	rep.Viewer = health.Viewer
	rep.APIHealth = &health

	now := a.now().UTC()
	rep.Checks = append(rep.Checks, doctorCheck{
		Name:    "github_api",
		Status:  doctorOK,
		Summary: tr.DoctorAPIOK(health.Viewer),
	})
	rep.Checks = append(rep.Checks, makeRateLimitCheck("graphql_rate_limit", "GraphQL", health.GraphQL, now, tr))
	if health.REST != nil {
		rep.Checks = append(rep.Checks, makeRateLimitCheck("rest_rate_limit", "REST", *health.REST, now, tr))
	}
	return svc.Host()
}

func makeRateLimitCheck(name, apiLabel string, bucket github.RateLimitBucket, now time.Time, tr i18n.Bundle) doctorCheck {
	status := doctorOK
	if bucket.Limit > 0 && bucket.Remaining*10 < bucket.Limit {
		status = doctorWarn
	}
	resetNote := ""
	if !bucket.ResetAt.IsZero() && bucket.ResetAt.After(now) {
		resetNote = tr.FormatDuration(bucket.ResetAt.Sub(now))
	}
	return doctorCheck{
		Name:    name,
		Status:  status,
		Summary: tr.DoctorRateLimit(apiLabel, bucket.Remaining, bucket.Limit, resetNote),
	}
}

func (a *app) readDoctorConfig(platform string) (dir string, cfg config.Config, present bool, err error) {
	dir, err = a.resolveConfigDir()
	if err != nil || strings.TrimSpace(dir) == "" {
		return "", config.Config{}, false, errors.New("config directory unavailable")
	}
	path := filepath.Join(dir, "config.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return dir, config.Config{}, false, nil
	}
	if err == nil && info.Mode()&os.ModeSymlink != 0 {
		info, err = os.Stat(path)
	}
	if err != nil || !info.Mode().IsRegular() {
		return dir, config.Config{}, true, errors.New("cannot read config.json")
	}
	cfg, err = config.LoadConfig(dir)
	if err != nil {
		return dir, config.Config{}, true, errors.New("config.json could not be read or contains invalid settings")
	}
	return dir, cfg, true, validateDoctorConfig(platform, cfg)
}

func validateDoctorConfig(explicit string, cfg config.Config) error {
	platform, err := selectPlatform(explicit, "", cfg.DefaultPlatform)
	if err != nil || platform == platformGitHub {
		return err
	}
	if cfg.GitLabHost != "" && !validDoctorGitLabHost(cfg.GitLabHost) {
		return errors.New("invalid gitlabHost (expected host or host:port)")
	}
	for _, host := range cfg.GitLabRemoteHosts {
		if !validDoctorGitLabHost(host) {
			return errors.New("invalid gitlabRemoteHosts entry (expected host or host:port)")
		}
	}
	return nil
}

func validDoctorGitLabHost(host string) bool {
	_, err := normalizeInitGitLabHost(host)
	return err == nil && !strings.Contains(host, "/")
}

func inspectDoctorConfig(dir string, cfg config.Config, present bool, err error, tr i18n.Bundle) doctorCheck {
	if err != nil {
		return doctorCheck{
			Name:    "config",
			Status:  doctorError,
			Summary: tr.DoctorConfigError(),
			Detail:  err.Error(),
		}
	}
	cfgPath := filepath.Join(dir, "config.json")
	summary := tr.DoctorConfigLoaded(cfgPath)
	var active []string
	if !present {
		summary = tr.DoctorConfigDefault()
		active = append(active, cfgPath)
	}
	if cfg.Lang != "" {
		active = append(active, "lang="+cfg.Lang)
	}
	if cfg.CacheTTL != "" {
		active = append(active, "cacheTTL="+cfg.CacheTTL)
	}
	if cfg.ExcludeDrafts {
		active = append(active, "excludeDrafts=true")
	}
	if cfg.MaxDiffLines != nil {
		active = append(active, fmt.Sprintf("maxDiffLines=%d", *cfg.MaxDiffLines))
	}
	if len(cfg.IgnoreBots) > 0 {
		active = append(active, fmt.Sprintf("ignoreBots=%d", len(cfg.IgnoreBots)))
	}
	if len(cfg.IgnoreRepos) > 0 {
		active = append(active, fmt.Sprintf("ignoreRepos=%d", len(cfg.IgnoreRepos)))
	}
	if tr.GitLab {
		active = append(active, "gitlabHost="+cmp.Or(cfg.GitLabHost, gitlab.DefaultHost))
		// An explicit platform can bypass validation of the configured default.
		if configured, err := selectPlatform("", "", cfg.DefaultPlatform); cfg.DefaultPlatform != "" && err == nil {
			active = append(active, "defaultPlatform="+configured)
		}
		if count := len(cfg.GitLabRemoteHosts); count > 0 {
			active = append(active, fmt.Sprintf("gitlabRemoteHosts=%d", count))
		}
	}
	return doctorCheck{
		Name:    "config",
		Status:  doctorOK,
		Summary: summary,
		Detail:  strings.Join(active, " · "),
	}
}

func inspectGitHubDoctorFiles(root, account string, now time.Time, tr i18n.Bundle) []doctorCheck {
	inbox, total := inspectDoctorInboxFiles(account, tr)
	st, size, err := config.ReadState(account)
	state := doctorCheck{Name: "state", Status: doctorError, Summary: tr.DoctorStateError()}
	missing := errors.Is(err, os.ErrNotExist)
	if err == nil || missing {
		state = summarizeDoctorState("state", st, now, size+total, tr)
	}
	checks := []doctorCheck{state}
	if missing && hasLegacyAcks(root) {
		checks = append(checks, doctorCheck{Name: "legacy_acks", Status: doctorWarn, Summary: tr.LegacyAckHint()})
	}
	return append(checks, inbox...)
}

func summarizeDoctorState(name string, st config.State, now time.Time, totalBytes int64, tr i18n.Bundle) doctorCheck {
	activeCount, ciCount, expiredCount := 0, 0, 0
	for k := range st.Acks {
		if st.IsAckExpired(k, now) {
			expiredCount++
			continue
		}
		activeCount++
		if st.AckMeta[k].CIHeadSHA != "" {
			ciCount++
		}
	}
	status := doctorOK
	if expiredCount > 0 {
		status = doctorWarn
	}
	return doctorCheck{
		Name:    name,
		Status:  status,
		Summary: tr.DoctorStateSummary(activeCount, ciCount, expiredCount, totalBytes),
	}
}

func inspectGitLabDoctorFiles(instance string, id int64, now time.Time, tr i18n.Bundle) []doctorCheck {
	account, err := accountPath(instance, id)
	if err != nil {
		return []doctorCheck{doctorLocalFileCheck("state", "gitlab/", err, tr)}
	}
	acks := []doctorCheck{
		inspectDoctorGitLabACKs(account, "state", "state.json", now, tr),
		inspectDoctorGitLabACKs(account, "ci_state", "ci/state.json", now, tr),
	}
	inbox, _ := inspectDoctorInboxFiles(account, tr)
	return append(acks, inbox...)
}

func inspectDoctorInboxFiles(account string, tr i18n.Bundle) (checks []doctorCheck, totalBytes int64) {
	cacheSize, cacheErr := readDoctorFile(account, "inbox-cache.json", config.CheckInboxCache)
	snapshotSize, snapshotErr := readDoctorFile(account, "snapshot.json", config.CheckSnapshotStore)
	return []doctorCheck{
		doctorLocalFileCheck("inbox_cache", "inbox-cache.json", cacheErr, tr),
		doctorLocalFileCheck("snapshot", "snapshot.json", snapshotErr, tr),
		inspectDoctorWatchSnapshots(account, tr),
	}, cacheSize + snapshotSize
}

func inspectDoctorGitLabACKs(account, name, path string, now time.Time, tr i18n.Bundle) doctorCheck {
	dir := filepath.Join(account, filepath.Dir(path))
	if err := config.CheckStateDirectory(dir); err != nil {
		return doctorLocalFileCheck(name, path, err, tr)
	}
	st, size, err := config.ReadState(dir)
	if err != nil {
		return doctorLocalFileCheck(name, path, err, tr)
	}
	check := summarizeDoctorState(name, st, now, size, tr)
	check.Summary = path + " · " + check.Summary
	return check
}

func inspectDoctorWatchSnapshots(account string, tr i18n.Bundle) doctorCheck {
	const name, label = "watch_snapshots", "watch/*/snapshot.json"
	dir := filepath.Join(account, "watch")
	if err := config.CheckStateDirectory(dir); err != nil {
		return doctorLocalFileCheck(name, label, err, tr)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return doctorLocalFileCheck(name, label, err, tr)
	}
	count := 0
	for _, entry := range entries {
		if !entry.IsDir() && entry.Type()&os.ModeSymlink == 0 {
			continue
		}
		_, err := readDoctorFile(filepath.Join(dir, entry.Name()), "snapshot.json", config.CheckSnapshotStore)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return doctorLocalFileCheck(name, label, err, tr)
		}
		count++
	}
	return doctorCheck{Name: name, Status: doctorOK, Summary: tr.DoctorWatchSnapshots(count)}
}

func doctorLocalFileCheck(name, path string, err error, tr i18n.Bundle) doctorCheck {
	switch {
	case err == nil:
		return doctorCheck{Name: name, Status: doctorOK, Summary: tr.DoctorLocalFileOK(path)}
	case errors.Is(err, os.ErrNotExist):
		return doctorCheck{Name: name, Status: doctorOK, Summary: tr.DoctorLocalFileAbsent(path)}
	default:
		return doctorCheck{Name: name, Status: doctorError, Summary: tr.DoctorLocalFileError(path)}
	}
}

func readDoctorFile(dir, name string, check func(string) error) (int64, error) {
	size, err := stateFileSize(dir, name)
	if err != nil {
		return 0, err
	}
	return size, check(dir)
}

func (a *app) renderDoctorReport(rep doctorReport, st render.Style, tr i18n.Bundle) {
	okCount, warnCount, errCount := 0, 0, 0
	for _, ch := range rep.Checks {
		switch ch.Status {
		case doctorOK:
			okCount++
		case doctorWarn:
			warnCount++
		case doctorError:
			errCount++
		}
	}
	lbl := tr.Doctor()
	metrics := []render.Metric{
		{Label: lbl.Pass, Count: okCount, Color: st.Green},
		{Label: lbl.Warn, Count: warnCount, Color: st.Yellow},
		{Label: lbl.Fail, Count: errCount, Color: st.Red},
	}
	meta := rep.Version
	if rep.Viewer != "" {
		meta = "@" + rep.Viewer + " · " + rep.Version
	}
	if rep.Platform == review.GitLab {
		meta = "GitLab · " + meta
	}
	a.outstr(render.HeaderCard(st, "gh-prloop doctor", meta, metrics))
	a.outln()

	for _, ch := range rep.Checks {
		var glyph string
		switch ch.Status {
		case doctorWarn:
			glyph = st.Yellow("!")
		case doctorError:
			glyph = st.Red("✗")
		default:
			glyph = st.Green("✓")
		}
		a.outf("  %s %s\n", glyph, ch.Summary)
		if ch.Detail != "" {
			a.outf("    %s %s\n", st.Dim("└─"), st.Dim(ch.Detail))
		}
	}
}
