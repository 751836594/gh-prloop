package prloop

import (
	"bufio"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/junwen-lu/gh-prloop/internal/config"
	"github.com/junwen-lu/gh-prloop/internal/gitlab"
	"github.com/junwen-lu/gh-prloop/internal/i18n"
	"github.com/junwen-lu/gh-prloop/internal/render"
)

const (
	defaultInitCacheTTL     = "60s"
	defaultInitMaxDiffLines = 400
)

func (a *app) runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	langFlag := fs.String("lang", "", "Default output language (en, zh, auto)")
	platformFlag := fs.String("platform", "", "Default platform: github, gitlab, or auto")
	yes := fs.Bool("yes", false, "Non-interactive mode: write sensible defaults without prompting")
	force := fs.Bool("force", false, "Overwrite an existing config.json without confirmation")
	noColor := fs.Bool("no-color", false, "Disable ANSI color output")
	if handled, code := a.parseSubcommandFlags(fs, "init", args, false); handled {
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

	dir, err := a.resolveConfigDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	cfgPath := filepath.Join(dir, "config.json")
	existing, err := config.LoadConfig(dir)
	if err != nil {
		a.errln("warning: could not load config.json")
	}
	tr, langCode := a.resolveLang(*langFlag, existing)
	if langCode != 0 {
		return langCode
	}
	st := render.NewStyleFor(a.stdout, *noColor)

	var reader *bufio.Reader
	if !*yes && a.isInteractiveInput() {
		reader = bufio.NewReader(a.inputReader())
	}
	if proceed, code := a.confirmInitConfig(reader, cfgPath, *force, st, tr); !proceed {
		return code
	}

	cfg, err := a.buildInitConfig(reader, *langFlag, platform, existing, tr)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}

	if err := config.SaveConfig(dir, cfg); err != nil {
		a.errf("error saving config: %v\n", err)
		return 1
	}

	a.outstr(render.HeaderCardLines(st, "gh-prloop init", buildVersion(), []string{st.Dim(tr.InitSubtitle())}))
	a.outln()
	a.outln("  " + st.Green("✓ "+tr.InitSaved(cfgPath)))
	a.outln("  " + st.Dim(tr.InitNextStep(cfg.DefaultPlatform)))
	return 0
}

func (a *app) confirmInitConfig(reader *bufio.Reader, path string, force bool, st render.Style, tr i18n.Bundle) (proceed bool, exitCode int) {
	_, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true, 0
	}
	if err != nil {
		a.errf("error: %v\n", err)
		return false, 1
	}
	if force {
		return true, 0
	}
	if reader == nil {
		a.outln("  " + st.Yellow("! "+tr.InitExistingNotice(path)))
		return false, 0
	}
	ok, err := a.promptBool(reader, tr.InitPrompts().Overwrite, false)
	if err != nil {
		a.errf("error: %v\n", err)
		return false, 1
	}
	if !ok {
		a.outln("  " + st.Dim(tr.InitCancelled()))
	}
	return ok, 0
}

func (a *app) inputReader() io.Reader {
	if a.stdin != nil {
		return a.stdin
	}
	return os.Stdin
}

func (a *app) isInteractiveInput() bool {
	if a.stdinIsTTY != nil {
		return a.stdinIsTTY()
	}
	f, ok := a.inputReader().(*os.File)
	if !ok {
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return (fi.Mode() & os.ModeCharDevice) != 0
}

func (a *app) buildInitConfig(reader *bufio.Reader, langFlag, platform string, existing config.Config, tr i18n.Bundle) (config.Config, error) {
	existing.Lang = cmp.Or(strings.TrimSpace(langFlag), existing.Lang, "auto")
	existing.CacheTTL = cmp.Or(existing.CacheTTL, defaultInitCacheTTL)
	if existing.MaxDiffLines == nil {
		maxDiff := defaultInitMaxDiffLines
		existing.MaxDiffLines = &maxDiff
	}
	if platform != "" {
		existing.DefaultPlatform = platform
	}
	if reader == nil {
		return existing, nil
	}
	cfg, err := a.collectInteractiveInitConfig(reader, existing, tr)
	if err != nil {
		return config.Config{}, err
	}
	return a.collectInitPlatform(reader, cfg, platform, tr.InitPrompts())
}

func (a *app) collectInteractiveInitConfig(reader *bufio.Reader, cfg config.Config, tr i18n.Bundle) (config.Config, error) {
	p := tr.InitPrompts()

	langVal, err := a.promptLine(reader, p.Lang, cfg.Lang)
	if err != nil {
		return config.Config{}, err
	}
	if _, err := i18n.NormalizeLang(langVal); err != nil {
		return config.Config{}, err
	}

	ttlVal, err := a.promptLine(reader, p.CacheTTL, cfg.CacheTTL)
	if err != nil {
		return config.Config{}, err
	}
	ttlVal, err = normalizeInitTTL(ttlVal)
	if err != nil {
		return config.Config{}, err
	}

	excludeDrafts, err := a.promptBool(reader, p.ExcludeDrafts, cfg.ExcludeDrafts)
	if err != nil {
		return config.Config{}, err
	}

	maxDiffRaw, err := a.promptLine(reader, p.MaxDiffLines, strconv.Itoa(*cfg.MaxDiffLines))
	if err != nil {
		return config.Config{}, err
	}
	maxDiff, err := strconv.Atoi(strings.TrimSpace(maxDiffRaw))
	if err != nil || maxDiff < 0 {
		return config.Config{}, fmt.Errorf("invalid maxDiffLines %q (expected non-negative integer)", maxDiffRaw)
	}

	botsRaw, err := a.promptLine(reader, p.IgnoreBots, strings.Join(cfg.IgnoreBots, ", "))
	if err != nil {
		return config.Config{}, err
	}
	reposRaw, err := a.promptLine(reader, p.IgnoreRepos, strings.Join(cfg.IgnoreRepos, ", "))
	if err != nil {
		return config.Config{}, err
	}

	cfg.Lang = langVal
	cfg.CacheTTL = ttlVal
	cfg.ExcludeDrafts = excludeDrafts
	cfg.MaxDiffLines = &maxDiff
	cfg.IgnoreBots = splitCSV(botsRaw)
	cfg.IgnoreRepos = splitCSV(reposRaw)
	return cfg, nil
}

func (a *app) collectInitPlatform(reader *bufio.Reader, cfg config.Config, platform string, labels i18n.InitPromptLabels) (config.Config, error) {
	if platform == "" {
		defaultPlatform, _ := selectPlatform("", "", cfg.DefaultPlatform)
		value, err := a.promptLine(reader, labels.Platform, defaultPlatform)
		if err != nil {
			return config.Config{}, err
		}
		platform, err = selectPlatform(value, "", cfg.DefaultPlatform)
		if err != nil {
			return config.Config{}, err
		}
		if platform != platformGitHub || cfg.DefaultPlatform != "" {
			cfg.DefaultPlatform = platform
		}
	}
	if platform == platformGitHub {
		return cfg, nil
	}
	return a.collectInitGitLab(reader, cfg, labels)
}

func (a *app) collectInitGitLab(reader *bufio.Reader, cfg config.Config, labels i18n.InitPromptLabels) (config.Config, error) {
	// Display only validated defaults. A pasted URL may contain credentials.
	defaultHost, _ := normalizeInitGitLabHost(cmp.Or(cfg.GitLabHost, gitlab.DefaultHost))
	value, err := a.promptLine(reader, labels.GitLabHost, defaultHost)
	if err != nil {
		return config.Config{}, err
	}
	host, err := normalizeInitGitLabHost(value)
	if err != nil {
		return config.Config{}, err
	}
	if host != gitlab.DefaultHost || cfg.GitLabHost != "" {
		cfg.GitLabHost = host
	}
	aliases, aliasesErr := normalizeInitGitLabAliases(cfg.GitLabRemoteHosts)
	value, err = a.promptLine(reader, labels.GitLabRemoteHosts, strings.Join(aliases, ", "))
	if err != nil {
		return config.Config{}, err
	}
	if value == "" && aliasesErr != nil {
		return config.Config{}, aliasesErr
	}
	cfg.GitLabRemoteHosts, err = normalizeInitGitLabAliases(splitCSV(value))
	return cfg, err
}

func normalizeInitGitLabAliases(raw []string) ([]string, error) {
	var aliases []string
	for _, value := range raw {
		if strings.TrimSpace(value) == "" {
			continue
		}
		host, err := normalizeInitGitLabHost(value)
		if err != nil {
			return nil, fmt.Errorf("invalid GitLab remote alias: %w", err)
		}
		aliases = append(aliases, host)
	}
	return aliases, nil
}

var errInitGitLabHost = errors.New("expected a GitLab host, host:port, or HTTPS homepage")

func normalizeInitGitLabHost(raw string) (string, error) {
	input := strings.TrimSpace(raw)
	if !strings.Contains(input, "://") {
		input = "https://" + input
	}
	u, err := url.Parse(input)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" ||
		strings.ContainsAny(input, "?#") || (u.EscapedPath() != "" && u.EscapedPath() != "/") || strings.HasSuffix(u.Host, ":") {
		return "", errInitGitLabHost
	}
	return normalizeGitLabAuthority(u)
}

func normalizeGitLabAuthority(u *url.URL) (string, error) {
	host := strings.ToLower(u.Hostname())
	if strings.ContainsAny(u.Host, "[]") || strings.Contains(host, ":") {
		addr, err := netip.ParseAddr(host)
		if err != nil || !addr.Is6() || addr.Zone() != "" || !strings.HasPrefix(u.Host, "[") {
			return "", errInitGitLabHost
		}
	}
	if u.Port() == "" {
		return strings.ToLower(u.Host), nil
	}
	port, err := strconv.ParseUint(u.Port(), 10, 16)
	if err != nil || port == 0 {
		return "", errInitGitLabHost
	}
	return net.JoinHostPort(host, strconv.FormatUint(port, 10)), nil
}

func normalizeInitTTL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "0" || s == "0s" {
		return "", nil
	}
	d, err := time.ParseDuration(s)
	if err != nil || d < 0 {
		return "", fmt.Errorf("invalid cacheTTL %q (use duration like 60s or 0)", raw)
	}
	return s, nil
}

func (a *app) promptLine(reader *bufio.Reader, label, defVal string) (string, error) {
	if defVal != "" {
		a.outf("  %s [%s]: ", label, defVal)
	} else {
		a.outf("  %s: ", label)
	}
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return defVal, nil
	}
	return trimmed, nil
}

func (a *app) promptBool(reader *bufio.Reader, label string, defVal bool) (bool, error) {
	hint := "y/N"
	if defVal {
		hint = "Y/n"
	}
	a.outf("  %s [%s]: ", label, hint)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false, err
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return defVal, nil
	case "y", "yes":
		return true, nil
	case "n", "no":
		return false, nil
	default:
		return false, fmt.Errorf("invalid yes/no response %q", strings.TrimSpace(line))
	}
}
