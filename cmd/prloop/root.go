package prloop

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/751836594/gh-prloop/internal/config"
	"github.com/751836594/gh-prloop/internal/github"
	"github.com/751836594/gh-prloop/internal/gitlab"
	"github.com/751836594/gh-prloop/internal/i18n"
	"github.com/751836594/gh-prloop/internal/render"
	"github.com/751836594/gh-prloop/internal/review"
	"github.com/751836594/gh-prloop/internal/triage"
)

// Version is the CLI version string, injected at build time via -ldflags.
var Version = "dev"

func buildVersion() string {
	if Version != "" && Version != "dev" {
		return Version
	}
	if bi, ok := debug.ReadBuildInfo(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return bi.Main.Version
	}
	return "dev"
}

// inboxReader is shared by the GitHub and GitLab inboxes.
type inboxReader interface {
	ListOpenPRs(ctx context.Context, repoFilter string, limit int, onProgress func(loaded int)) (review.Viewer, []review.Change, error)
	ListReviewRequestedPRs(ctx context.Context, repoFilter string, limit int, onProgress func(loaded int)) (review.Viewer, []review.Change, error)
}

type userReader interface {
	CurrentUser(context.Context) (int64, string, error)
}

type gitlabDoctorReader interface {
	userReader
	AuthSource() string
	CheckHealth(context.Context) error
}

type gitlabCIReader interface {
	FetchMRDiff(context.Context, gitlab.MRRef) ([]gitlab.Diff, error)
	HeadPipeline(context.Context, gitlab.MRRef) (gitlab.Pipeline, error)
	FailedJobs(context.Context, gitlab.Pipeline) ([]review.Check, error)
	FetchJobTrace(context.Context, int64, int64) (string, error)
}

type gitlabInboxReader interface {
	inboxReader
	gitlabBranchFinder
	userReader
	gitlabCIReader
	CIChangedFiles(context.Context, gitlab.MRRef, string) ([]string, error)
	MergeRequestState(context.Context, gitlab.MRRef) (string, error)
}

// githubService is the consumer-side interface required by GitHub commands.
type githubService interface {
	inboxReader
	userReader
	Host() string
	GetPullRequestStatus(context.Context, github.PRRef, bool) (string, github.PullRequest, error)
	GetPullRequest(ctx context.Context, ref github.PRRef) (string, github.PullRequest, error)
	FindOpenPRByBranch(ctx context.Context, owner, repo, branch, headRepo string) (github.PRRef, error)
	FetchJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error)
	RerunJob(ctx context.Context, owner, repo string, jobID int64) error
	FetchPRDiff(ctx context.Context, owner, repo string, number int) (string, error)
	GetUserStats(ctx context.Context) (github.UserStats, error)
	CheckHealth(ctx context.Context) (github.APIHealth, error)
}

type app struct {
	stdin         io.Reader
	stdinIsTTY    func() bool
	stdout        io.Writer
	stderr        io.Writer
	service       func(context.Context) (githubService, error)
	gitlabInbox   func(context.Context, string, bool, *triage.BotFilter) (gitlabInboxReader, error)
	gitlabPack    func(context.Context, string, *triage.BotFilter) (gitlabPackReader, error)
	gitlabStats   func(context.Context, string) (review.UserStats, error)
	gitlabDoctor  func(context.Context, string) (gitlabDoctorReader, error)
	tokenSource   func(context.Context) (string, error)
	currentPR     func(context.Context, githubService) (github.PRRef, error)
	configDir     func() (string, error)
	now           func() time.Time
	getenv        func(string) string
	sleep         func(context.Context, time.Duration) error
	notify        func(context.Context, string, string) error
	copyClipboard func(context.Context, string) error
	styleFor      func(io.Writer, bool) render.Style
	onFlagSet     func(cmd string, fs *flag.FlagSet)
	langOverride  string
}

func (a *app) style(noColor bool) render.Style {
	if a.styleFor != nil {
		return a.styleFor(a.stdout, noColor)
	}
	return render.NewStyleFor(a.stdout, noColor)
}

func defaultApp() *app {
	gitlabClient := func(ctx context.Context, host string, stars bool, filter *triage.BotFilter) (*gitlab.Client, error) {
		c, err := gitlab.NewClient(ctx, host)
		if err != nil {
			return nil, err
		}
		c.IncludeStars = stars
		c.SkipReviewTime = filter.IsGitLabBot
		return c, nil
	}
	return &app{
		stdin:  os.Stdin,
		stdout: os.Stdout,
		stderr: os.Stderr,
		service: func(ctx context.Context) (githubService, error) {
			tok, err := github.ResolveToken(ctx)
			if err != nil {
				return nil, err
			}
			github.UserAgent = "gh-prloop/" + buildVersion()
			return github.NewClient(tok), nil
		},
		gitlabInbox: func(ctx context.Context, host string, stars bool, filter *triage.BotFilter) (gitlabInboxReader, error) {
			return gitlabClient(ctx, host, stars, filter)
		},
		gitlabPack: func(ctx context.Context, host string, filter *triage.BotFilter) (gitlabPackReader, error) {
			return gitlabClient(ctx, host, false, filter)
		},
		gitlabStats: func(ctx context.Context, host string) (review.UserStats, error) {
			c, err := gitlab.NewClient(ctx, host)
			if err != nil {
				return review.UserStats{}, err
			}
			return c.GetUserStats(ctx)
		},
		gitlabDoctor: func(ctx context.Context, host string) (gitlabDoctorReader, error) {
			return gitlab.NewClient(ctx, host)
		},
		tokenSource: func(ctx context.Context) (string, error) {
			_, src, err := github.ResolveTokenWithSource(ctx)
			return src, err
		},
		currentPR: func(ctx context.Context, svc githubService) (github.PRRef, error) {
			return github.ResolveCurrentPR(ctx, svc)
		},
		configDir:     config.Dir,
		now:           func() time.Time { return time.Now().UTC() },
		getenv:        os.Getenv,
		sleep:         sleepWithContext,
		notify:        sendDesktopNotification,
		copyClipboard: writeSystemClipboard,
	}
}

// Run executes the gh-prloop CLI with the provided arguments and returns an exit code.
func Run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return defaultApp().run(ctx, args)
}

func (a *app) run(ctx context.Context, args []string) int {
	a.langOverride = ""
	leadingLang, rest, err := extractLeadingLang(args)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	if leadingLang != "" {
		if _, err := i18n.NormalizeLang(leadingLang); err != nil {
			a.errf("error: %v\n", err)
			return 2
		}
		a.langOverride = leadingLang
		args = rest
	}

	return a.runCommand(ctx, args)
}

func (a *app) runCommand(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.runInbox(ctx, nil)
	}
	switch args[0] {
	case "inbox":
		return a.runInbox(ctx, args[1:])
	case "status":
		return a.runStatus(ctx, args[1:])
	case "ci":
		return a.runCI(ctx, args[1:])
	case "pack":
		return a.runPack(ctx, args[1:])
	case "ack":
		return a.runAck(ctx, args[1:])
	case "watch":
		return a.runWatch(ctx, args[1:])
	case "stats":
		return a.runStats(ctx, args[1:])
	case "doctor":
		return a.runDoctor(ctx, args[1:])
	case "init":
		return a.runInit(args[1:])
	case "completion":
		return a.runCompletion(args[1:])
	case "version", "--version", "-v":
		a.outf("gh-prloop %s\n", buildVersion())
		return 0
	case "help", "--help", "-h":
		return a.runHelp(args[1:])
	default:
		if args[0] != "" && args[0][0] == '-' {
			return a.runInbox(ctx, args)
		}
		tr, _ := a.resolveLang("", a.loadConfig())
		a.errf("unknown command %q\n\n", args[0])
		a.printUsage(tr)
		return 2
	}
}

func extractLeadingLang(args []string) (langVal string, rest []string, err error) {
	if len(args) == 0 {
		return "", args, nil
	}
	arg := args[0]
	switch {
	case arg == "--lang" || arg == "-lang":
		if len(args) < 2 || strings.HasPrefix(args[1], "-") {
			return "", nil, errors.New("--lang requires a value (en, zh, auto)")
		}
		return args[1], args[2:], nil
	case strings.HasPrefix(arg, "--lang="):
		return strings.TrimPrefix(arg, "--lang="), args[1:], nil
	case strings.HasPrefix(arg, "-lang="):
		return strings.TrimPrefix(arg, "-lang="), args[1:], nil
	default:
		return "", args, nil
	}
}

func (a *app) resolveLang(flagVal string, cfg config.Config) (bundle i18n.Bundle, exitCode int) {
	effectiveFlag := strings.TrimSpace(flagVal)
	if effectiveFlag == "" {
		effectiveFlag = a.langOverride
	}
	getenv := a.getenv
	if getenv == nil {
		getenv = os.Getenv
	}
	lang, err := i18n.ResolveLang(effectiveFlag, getenv("GH_PRLOOP_LANG"), cfg.Lang, getenv)
	if err != nil {
		a.errf("error: %v\n", err)
		return i18n.For(i18n.LangEN), 2
	}
	return i18n.For(lang), 0
}

func (a *app) outf(format string, args ...any) {
	_, _ = fmt.Fprintf(a.stdout, format, args...)
}

func (a *app) outln(args ...any) {
	_, _ = fmt.Fprintln(a.stdout, args...)
}

func (a *app) outstr(s string) {
	_, _ = fmt.Fprint(a.stdout, s)
}

func (a *app) errf(format string, args ...any) {
	_, _ = fmt.Fprintf(a.stderr, format, args...)
}

func (a *app) errln(args ...any) {
	_, _ = fmt.Fprintln(a.stderr, args...)
}

func (a *app) runHelp(args []string) int {
	helpLang, pos, err := extractLangAndPositionals(args)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	tr, code := a.resolveLang(helpLang, a.loadConfig())
	if code != 0 {
		return code
	}
	if len(pos) == 0 {
		a.printUsage(tr)
		return 0
	}
	if text, ok := tr.SubcommandHelp(pos[0]); ok {
		a.outstr(text)
		return 0
	}
	a.errf("unknown command %q\n\n", pos[0])
	a.printUsage(tr)
	return 2
}

func extractLangAndPositionals(args []string) (langVal string, positionals []string, err error) {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--":
			positionals = append(positionals, args[i+1:]...)
			return langVal, positionals, nil
		case arg == "--lang" || arg == "-lang":
			if i+1 >= len(args) || strings.HasPrefix(args[i+1], "-") {
				return "", nil, errors.New("--lang requires a value (en, zh, auto)")
			}
			i++
			langVal = args[i]
		case strings.HasPrefix(arg, "--lang="):
			langVal = strings.TrimPrefix(arg, "--lang=")
		case strings.HasPrefix(arg, "-lang="):
			langVal = strings.TrimPrefix(arg, "-lang=")
		case strings.HasPrefix(arg, "-"):
			continue
		default:
			positionals = append(positionals, arg)
		}
	}
	return langVal, positionals, nil
}

func (a *app) parseSubcommandFlags(fs *flag.FlagSet, cmdName string, args []string, interspersed bool) (handled bool, exitCode int) {
	if a.onFlagSet != nil {
		a.onFlagSet(cmdName, fs)
	}
	if hasHelpFlag(fs, args) {
		return true, a.renderSubcommandHelp(cmdName, args)
	}

	fs.Usage = func() {}
	var err error
	if interspersed {
		err = parseFlagsInterspersed(fs, args)
	} else {
		err = fs.Parse(args)
	}
	if err == nil {
		return false, 0
	}
	if errors.Is(err, flag.ErrHelp) {
		return true, a.renderSubcommandHelp(cmdName, args)
	}
	tr, _ := a.resolveLang("", a.loadConfig())
	a.errln(tr.HelpHint(cmdName))
	return true, 2
}

func (a *app) renderSubcommandHelp(cmdName string, args []string) int {
	helpLang, _, err := extractLangAndPositionals(args)
	if err != nil {
		a.errf("error: %v\n", err)
		return 2
	}
	tr, code := a.resolveLang(helpLang, a.loadConfig())
	if code != 0 {
		return code
	}
	if text, ok := tr.SubcommandHelp(cmdName); ok {
		a.outstr(text)
		return 0
	}
	a.printUsage(tr)
	return 0
}

func hasHelpFlag(fs *flag.FlagSet, args []string) bool {
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			return false
		}
		if arg == "-h" || arg == "--help" || arg == "-help" {
			return true
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" || strings.Contains(arg, "=") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if f := fs.Lookup(name); f != nil {
			if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
				continue
			}
			i++ // skip value argument belonging to this non-bool flag
		}
	}
	return false
}

func (a *app) writeJSON(v any) int {
	return a.encodeJSON(v, "  ")
}

func (a *app) writeJSONLine(v any) int {
	return a.encodeJSON(v, "")
}

func (a *app) encodeJSON(v any, indent string) int {
	if err := encodeJSONTo(a.stdout, v, indent); err != nil {
		a.errf("error encoding JSON: %v\n", err)
		return 1
	}
	return 0
}

func encodeJSONTo(w io.Writer, v any, indent string) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	return enc.Encode(v)
}

func (a *app) loadConfig() config.Config {
	cfg, _ := a.readConfig()
	return cfg
}

func (a *app) readConfig() (config.Config, error) {
	if a.configDir == nil {
		return config.Config{}, nil
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return config.Config{}, err
	}
	cfg, err := config.LoadConfig(dir)
	if err != nil {
		a.errf("warning: could not load config.json: %v\n", err)
	}
	return cfg, err
}

func flagProvided(fs *flag.FlagSet, name string) bool {
	found := false
	fs.Visit(func(f *flag.Flag) {
		if f.Name == name {
			found = true
		}
	})
	return found
}

func mergeBotLists(base, extra []string) []string {
	if len(base) == 0 {
		return extra
	}
	if len(extra) == 0 {
		return base
	}
	out := make([]string, 0, len(base)+len(extra))
	out = append(out, base...)
	out = append(out, extra...)
	return out
}

func (a *app) resolveGitHubRefs(ctx context.Context, args []string, current bool) (svc githubService, refs []github.PRRef, exitCode int) {
	refs, code := a.parseUniquePRRefs(args)
	if code != 0 {
		return nil, nil, code
	}
	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, nil, 1
	}
	if !current {
		return svc, refs, 0
	}
	ref, err := a.currentPR(ctx, svc)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, nil, 1
	}
	return svc, []github.PRRef{ref}, 0
}

func (a *app) parseUniquePRRefs(args []string) (refs []github.PRRef, exitCode int) {
	seen := make(map[string]struct{}, len(args))
	refs = make([]github.PRRef, 0, len(args))
	for _, arg := range args {
		ref, err := github.ParsePRRef(arg)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, 2
		}
		key := config.AckKey(ref.Owner+"/"+ref.Repo, ref.Number)
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		refs = append(refs, ref)
	}
	return refs, 0
}

// The timeline uses the same detail query, but leaves a missing author
// unattributed. Keep the viewer fallback for the original output formats.
func fetchPRContext(ctx context.Context, svc githubService, ref github.PRRef, compact bool) (viewer string, pr review.Change, err error) {
	if compact {
		return svc.GetPullRequestStatus(ctx, ref, true)
	}
	return svc.GetPullRequest(ctx, ref)
}

func (a *app) resolvePRArg(ctx context.Context, args []string, usage string) (githubService, github.PRRef, int) {
	if len(args) > 1 {
		a.errln(usage)
		return nil, github.PRRef{}, 2
	}
	if len(args) == 1 {
		ref, err := github.ParsePRRef(args[0])
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, github.PRRef{}, 2
		}
		svc, err := a.service(ctx)
		if err != nil {
			a.errf("error: %v\n", err)
			return nil, github.PRRef{}, 1
		}
		return svc, ref, 0
	}
	svc, err := a.service(ctx)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, github.PRRef{}, 1
	}
	ref, err := a.currentPR(ctx, svc)
	if err != nil {
		a.errf("error: %v\n", err)
		return nil, github.PRRef{}, 1
	}
	return svc, ref, 0
}

type boolFlag interface {
	IsBoolFlag() bool
}

// parseFlagsInterspersed allows flags after positional args (e.g. `pack owner/repo#1 --diff`)
// while honoring `--` as the end-of-flags separator.
func parseFlagsInterspersed(fs *flag.FlagSet, args []string) error {
	var flags, positional []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positional = append(positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positional = append(positional, arg)
			continue
		}
		flags = append(flags, arg)
		if strings.Contains(arg, "=") {
			continue
		}
		name := strings.TrimLeft(arg, "-")
		if f := fs.Lookup(name); f != nil {
			if bf, ok := f.Value.(boolFlag); ok && bf.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				i++
				flags = append(flags, args[i])
			}
		}
	}
	if len(positional) > 0 {
		flags = append(flags, "--")
		flags = append(flags, positional...)
	}
	return fs.Parse(flags)
}

func (a *app) printUsage(tr i18n.Bundle) {
	a.outstr(tr.Usage())
}
