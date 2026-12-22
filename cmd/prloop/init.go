package prloop

import (
	"bufio"
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
)

const (
	defaultInitCacheTTL     = "60s"
	defaultInitMaxDiffLines = 400
)

func (a *app) runInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	langFlag := fs.String("lang", "", "Default output language (en, zh, auto)")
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

	existing := a.loadConfig()
	tr, langCode := a.resolveLang(*langFlag, existing)
	if langCode != 0 {
		return langCode
	}
	st := render.NewStyleFor(a.stdout, *noColor)

	dir, err := a.resolveConfigDir()
	if err != nil {
		a.errf("error: %v\n", err)
		return 1
	}
	cfgPath := filepath.Join(dir, "config.json")
	_, statErr := os.Stat(cfgPath)
	exists := statErr == nil

	interactive := !*yes && a.isInteractiveInput()
	var reader *bufio.Reader
	if interactive {
		reader = bufio.NewReader(a.inputReader())
	}

	if exists && !*force {
		if !interactive {
			a.outln("  " + st.Yellow("! "+tr.InitExistingNotice(cfgPath)))
			return 0
		}
		ok, err := a.promptBool(reader, tr.InitPrompts().Overwrite, false)
		if err != nil {
			a.errf("error: %v\n", err)
			return 1
		}
		if !ok {
			a.outln("  " + st.Dim(tr.InitCancelled()))
			return 0
		}
	}

	cfg, err := a.buildInitConfig(reader, interactive, *langFlag, existing, tr)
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
	a.outln("  " + st.Dim(tr.InitNextStep()))
	return 0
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

func (a *app) buildInitConfig(reader *bufio.Reader, interactive bool, langFlag string, existing config.Config, tr i18n.Bundle) (config.Config, error) {
	existing.Lang = cmp.Or(strings.TrimSpace(langFlag), existing.Lang, "auto")
	existing.CacheTTL = cmp.Or(existing.CacheTTL, defaultInitCacheTTL)
	if existing.MaxDiffLines == nil {
		maxDiff := defaultInitMaxDiffLines
		existing.MaxDiffLines = &maxDiff
	}
	if !interactive {
		return existing, nil
	}
	return a.collectInteractiveInitConfig(reader, existing, tr)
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
