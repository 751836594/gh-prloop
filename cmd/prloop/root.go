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

// githubService is the consumer-side interface required by CLI commands.
type githubService interface {
	ListOpenPRs(ctx context.Context, repoFilter string, limit int, onProgress func(loaded int)) (string, []github.PullRequest, error)
	GetPullRequest(ctx context.Context, ref github.PRRef) (string, github.PullRequest, error)
	FindOpenPRByBranch(ctx context.Context, owner, repo, branch, headRepo string) (github.PRRef, error)
	FetchJobLog(ctx context.Context, owner, repo string, jobID int64) (string, error)
	FetchPRDiff(ctx context.Context, owner, repo string, number int) (string, error)
	GetUserStats(ctx context.Context) (github.UserStats, error)
}

type app struct {
	stdout    io.Writer
	stderr    io.Writer
	service   func(context.Context) (githubService, error)
	currentPR func(context.Context, githubService) (github.PRRef, error)
	configDir func() (string, error)
	now       func() time.Time
}

func defaultApp() *app {
	return &app{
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
		currentPR: func(ctx context.Context, svc githubService) (github.PRRef, error) {
			return github.ResolveCurrentPR(ctx, svc)
		},
		configDir: config.Dir,
		now:       func() time.Time { return time.Now().UTC() },
	}
}

// Run executes the gh-prloop CLI with the provided arguments and returns an exit code.
func Run(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return defaultApp().run(ctx, args)
}

func (a *app) run(ctx context.Context, args []string) int {
	if len(args) == 0 {
		return a.runInbox(ctx, nil)
	}

	switch args[0] {
	case "inbox":
		return a.runInbox(ctx, args[1:])
	case "ci":
		return a.runCI(ctx, args[1:])
	case "pack":
		return a.runPack(ctx, args[1:])
	case "ack":
		return a.runAck(ctx, args[1:])
	case "stats":
		return a.runStats(ctx, args[1:])
	case "version", "--version", "-v":
		a.outf("gh-prloop %s\n", buildVersion())
		return 0
	case "help", "--help", "-h":
		a.printUsage()
		return 0
	default:
		if args[0] != "" && args[0][0] == '-' {
			return a.runInbox(ctx, args)
		}
		a.errf("unknown command %q\n\n", args[0])
		a.printUsage()
		return 2
	}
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

func parseSubcommandFlags(fs *flag.FlagSet, args []string, interspersed bool) (handled bool, exitCode int) {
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
		return true, 0
	}
	return true, 2
}

func (a *app) writeJSON(v any) int {
	enc := json.NewEncoder(a.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		a.errf("error encoding JSON: %v\n", err)
		return 1
	}
	return 0
}

func (a *app) loadConfig() config.Config {
	if a.configDir == nil {
		return config.Config{}
	}
	dir, err := a.configDir()
	if err != nil || dir == "" {
		return config.Config{}
	}
	cfg, err := config.LoadConfig(dir)
	if err != nil {
		a.errf("warning: could not load config.json: %v\n", err)
		return config.Config{}
	}
	return cfg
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

func (a *app) printUsage() {
	a.outstr(`gh-prloop — Post-PR triage, CI flake diagnosis, and AI follow-up context packer.

Usage:
  gh prloop [command] [flags]

Commands:
  inbox    Triage open PRs into actionable buckets with bot noise filtered (default)
  ci       Diagnose failing CI checks on a PR (extract errors + classify flake vs regression)
  pack     Export a token-efficient Markdown prompt bundle for coding agents (Claude/Codex/etc.)
  ack      Acknowledge a PR locally until new human activity arrives
  stats    Show PR merge statistics and Pull Shark achievement progress
  version  Print version information

Examples:
  gh prloop                                  # Show actionable open PRs
  gh prloop inbox --changes                  # Show what changed since the last snapshot (merged, feedback, conflicts)
  gh prloop inbox --all --verbose            # Show every bucket with full feedback previews
  gh prloop ci                               # Diagnose current branch's PR
  gh prloop ci owner/repo#123 owner/repo#456 # Diagnose one or more PRs concurrently
  gh prloop ci --failed --summary            # Auto-scan all failing PRs grouped by root cause
  gh prloop pack | pbcopy                    # Pack current branch's PR
  gh prloop pack owner/repo#123 --diff | claude -p -
  gh prloop ack owner/repo#123               # Silence non-blocking note until new activity
  gh prloop stats
`)
}
