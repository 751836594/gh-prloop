package prloop

import (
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
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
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
	jsonOut := fs.Bool("json", false, "Output machine-readable JSON")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := a.parseSubcommandFlags(fs, "doctor", args, false); handled {
		return code
	}
	if fs.NArg() > 0 {
		a.errf("unexpected argument %q\n", fs.Arg(0))
		return 2
	}

	cfg := a.loadConfig()
	tr, langCode := a.resolveLang(*langFlag, cfg)
	if langCode != 0 {
		return langCode
	}

	report := a.buildDoctorReport(ctx, tr)
	if *jsonOut {
		if code := a.writeJSON(report); code != 0 {
			return code
		}
		if !report.Healthy {
			return 1
		}
		return 0
	}

	st := render.NewStyleFor(a.stdout, *noColor)
	a.renderDoctorReport(report, st, tr)
	if !report.Healthy {
		return 1
	}
	return 0
}

func (a *app) buildDoctorReport(ctx context.Context, tr i18n.Bundle) doctorReport {
	ver := buildVersion()
	rt := fmt.Sprintf("%s %s/%s", runtime.Version(), runtime.GOOS, runtime.GOARCH)
	rep := doctorReport{
		Version: ver,
		Runtime: rt,
		Healthy: true,
		Checks: []doctorCheck{
			{Name: "cli", Status: doctorOK, Summary: fmt.Sprintf("gh-prloop %s (%s)", ver, rt)},
		},
	}

	a.appendDoctorAuthAndAPI(ctx, &rep, tr)
	a.appendDoctorLocalFiles(&rep, tr)

	for _, ch := range rep.Checks {
		if ch.Status == doctorError {
			rep.Healthy = false
			break
		}
	}
	return rep
}

func (a *app) appendDoctorAuthAndAPI(ctx context.Context, rep *doctorReport, tr i18n.Bundle) {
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
		return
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
		return
	}
	health, err := svc.CheckHealth(ctx)
	if err != nil {
		rep.Checks = append(rep.Checks, doctorCheck{
			Name:    "github_api",
			Status:  doctorError,
			Summary: tr.DoctorAPIFailed(),
			Detail:  err.Error(),
		})
		return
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

func (a *app) appendDoctorLocalFiles(rep *doctorReport, tr i18n.Bundle) {
	dir, err := a.resolveConfigDir()
	if err != nil {
		rep.Checks = append(rep.Checks, doctorCheck{
			Name:    "config",
			Status:  doctorError,
			Summary: tr.DoctorConfigError(),
			Detail:  err.Error(),
		})
		return
	}
	rep.ConfigDir = dir
	rep.Checks = append(rep.Checks, inspectDoctorConfig(dir, tr))
	rep.Checks = append(rep.Checks, inspectDoctorState(dir, a.now().UTC(), tr))
}

func inspectDoctorConfig(dir string, tr i18n.Bundle) doctorCheck {
	cfgPath := filepath.Join(dir, "config.json")
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		return doctorCheck{
			Name:    "config",
			Status:  doctorOK,
			Summary: tr.DoctorConfigDefault(),
			Detail:  cfgPath,
		}
	}
	cfg, err := config.LoadConfig(dir)
	if err != nil {
		return doctorCheck{
			Name:    "config",
			Status:  doctorError,
			Summary: tr.DoctorConfigError(),
			Detail:  err.Error(),
		}
	}
	var active []string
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
	detail := strings.Join(active, " · ")
	return doctorCheck{
		Name:    "config",
		Status:  doctorOK,
		Summary: tr.DoctorConfigLoaded(cfgPath),
		Detail:  detail,
	}
}

func inspectDoctorState(dir string, now time.Time, tr i18n.Bundle) doctorCheck {
	st, err := config.LoadState(dir)
	if err != nil {
		return doctorCheck{
			Name:    "state",
			Status:  doctorError,
			Summary: tr.DoctorStateError(),
			Detail:  err.Error(),
		}
	}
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
	totalBytes := localFilesSize(dir, "state.json", "inbox-cache.json", "snapshot.json")
	status := doctorOK
	if expiredCount > 0 {
		status = doctorWarn
	}
	return doctorCheck{
		Name:    "state",
		Status:  status,
		Summary: tr.DoctorStateSummary(activeCount, ciCount, expiredCount, totalBytes),
	}
}

func localFilesSize(dir string, names ...string) int64 {
	var total int64
	for _, name := range names {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && !fi.IsDir() {
			total += fi.Size()
		}
	}
	return total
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
