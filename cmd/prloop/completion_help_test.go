package prloop

import (
	"context"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/junwen-lu/gh-prloop/internal/i18n"
)

func TestBilingualSubcommandHelpAndRouting(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)
	commands := []string{"inbox", "status", "ci", "pack", "ack", "watch", "stats", "doctor", "init", "completion"}

	for _, cmd := range commands {
		// Default EN help writes to stdout with Usage / Flags / Examples.
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), []string{cmd, "--help"}); code != 0 {
			t.Fatalf("%s --help code=%d err=%q", cmd, code, h.stderr.String())
		}
		enOut := h.stdout.String()
		for _, want := range []string{"gh prloop " + cmd, "Usage:", "Flags:", "Examples:"} {
			if !strings.Contains(enOut, want) {
				t.Fatalf("%s EN --help missing %q:\n%s", cmd, want, enOut)
			}
		}

		// ZH help via trailing --lang zh AND leading --lang zh AND `help <cmd> --lang zh`.
		for _, argv := range [][]string{
			{cmd, "--help", "--lang", "zh"},
			{"--lang", "zh", cmd, "--help"},
			{"help", cmd, "--lang", "zh"},
		} {
			h.stdout.Reset()
			h.stderr.Reset()
			if code := h.app.run(context.Background(), argv); code != 0 {
				t.Fatalf("%v code=%d err=%q", argv, code, h.stderr.String())
			}
			zhOut := h.stdout.String()
			for _, want := range []string{"gh prloop " + cmd, "用法:", "参数:", "示例:"} {
				if !strings.Contains(zhOut, want) {
					t.Fatalf("%v ZH help missing %q:\n%s", argv, want, zhOut)
				}
			}
		}
	}

	// `help unknown` returns exit code 2.
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"help", "nonexistent"}); code != 2 {
		t.Fatalf("help nonexistent code=%d, want 2", code)
	}

	// Unknown flag on a subcommand prints a concise localized help hint instead of raw Go usage.
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"--lang", "zh", "inbox", "--not-a-flag"}); code != 2 {
		t.Fatalf("unknown flag code=%d, want 2", code)
	}
	if !strings.Contains(h.stderr.String(), "gh prloop inbox --help") {
		t.Fatalf("expected localized help hint on stderr, got %q", h.stderr.String())
	}

	// Passing `--help` as the value of a string flag (e.g. `ack --note --help`) must NOT trigger help.
	dir := t.TempDir()
	h.app.configDir = func() (string, error) { return dir, nil }
	h.stdout.Reset()
	h.stderr.Reset()
	if code := h.app.run(context.Background(), []string{"ack", "org/repo#1", "--note", "--help", "--no-color"}); code != 0 {
		t.Fatalf("ack --note --help code=%d err=%q", code, h.stderr.String())
	}
	if strings.Contains(h.stdout.String(), "Usage:") || !strings.Contains(h.stdout.String(), `"--help"`) {
		t.Fatalf("expected ack confirmation with note \"--help\", got %q", h.stdout.String())
	}
}

func TestUnifiedInboxHelp(t *testing.T) {
	for _, tc := range []struct {
		lang    string
		copy    string
		limit   string
		example string
	}{
		{"en", "incoming review requests", "per platform and role", "gh prloop inbox --unified --json --compact"},
		{"zh", "收到的评审请求", "按平台和角色", "gh prloop inbox --unified --json --compact --lang zh"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			h := newTestHarness(&fakeService{viewer: "me"}, nil)
			args := []string{"inbox", "--help", "--lang", tc.lang}
			if code := h.app.run(context.Background(), args); code != 0 {
				t.Fatalf("%v code=%d err=%q", args, code, h.stderr.String())
			}
			out := h.stdout.String()
			for _, want := range []string{"\n  --unified ", "GitHub.com", "gitlabHost", "gitlab.com", "defaultPlatform", tc.copy, tc.limit, tc.example} {
				if !strings.Contains(out, want) {
					t.Errorf("inbox help missing %q:\n%s", want, out)
				}
			}
		})
	}
}

func TestCompletionGenerationAndFlagParity(t *testing.T) {
	h := newTestHarness(&fakeService{viewer: "me"}, nil)

	// Capture every subcommand's real registered *flag.FlagSet to prevent drift forever.
	captured := map[string]*flag.FlagSet{}
	h.app.onFlagSet = func(cmd string, fs *flag.FlagSet) {
		captured[cmd] = fs
	}

	specs := i18n.Commands()
	for _, spec := range specs {
		h.stdout.Reset()
		if code := h.app.run(context.Background(), []string{spec.Name, "--help"}); code != 0 {
			t.Fatalf("%s --help code=%d", spec.Name, code)
		}
	}

	scripts := map[string]string{}
	for _, shell := range []string{"zsh", "bash", "fish"} {
		h.stdout.Reset()
		h.stderr.Reset()
		if code := h.app.run(context.Background(), []string{"completion", shell}); code != 0 {
			t.Fatalf("completion %s code=%d err=%q", shell, code, h.stderr.String())
		}
		scripts[shell] = h.stdout.String()
	}

	// Invalid / missing shell arguments return exit code 2.
	for _, bad := range [][]string{
		{"completion"},
		{"completion", "powershell"},
		{"completion", "zsh", "extra"},
	} {
		h.stderr.Reset()
		if code := h.app.run(context.Background(), bad); code != 2 {
			t.Fatalf("%v code=%d, want 2", bad, code)
		}
	}

	// Verify 1-to-1 flag parity between live FlagSets, bilingual help specs, and all 3 shell scripts.
	for _, spec := range specs {
		assertCommandFlagParity(t, spec, captured[spec.Name], scripts)
	}
	if !strings.Contains(scripts["zsh"], "'--match=[") || !strings.Contains(scripts["fish"], "-l match -r ") {
		t.Error("expected --match to take a value in zsh and fish completions")
	}

	// Verify key enum values and `gh prloop` wrapper exist in all 3 shell scripts.
	for shell, script := range scripts {
		for _, want := range []string{"ACTION_REQUIRED", "APPROVED_CI_FAIL", "reviewer", "author", "markdown", "github gitlab auto", "prloop"} {
			if !strings.Contains(script, want) {
				t.Errorf("%s completion script missing %q", shell, want)
			}
		}
	}
}

func assertCommandFlagParity(t *testing.T, spec i18n.CommandSpec, fs *flag.FlagSet, scripts map[string]string) {
	t.Helper()
	if fs == nil {
		t.Fatalf("did not capture FlagSet for %q", spec.Name)
	}
	specFlags := make(map[string]i18n.FlagSpec, len(spec.Flags))
	for _, f := range spec.Flags {
		specFlags[f.Name] = f
	}
	liveFlags := make(map[string]bool)
	fs.VisitAll(func(f *flag.Flag) {
		liveFlags[f.Name] = true
		sf, ok := specFlags[f.Name]
		if !ok {
			t.Errorf("%s: registered flag --%s is missing from i18n.CommandSpec", spec.Name, f.Name)
			return
		}
		bf, isBool := f.Value.(boolFlag)
		actualBool := isBool && bf.IsBoolFlag()
		if sf.IsBool != actualBool {
			t.Errorf("%s: flag --%s IsBool=%v, live FlagSet bool=%v", spec.Name, f.Name, sf.IsBool, actualBool)
		}
		assertFlagInCompletionScripts(t, spec.Name, f.Name, scripts)
	})
	for name := range specFlags {
		if !liveFlags[name] {
			t.Errorf("%s: i18n.CommandSpec documents unknown flag --%s", spec.Name, name)
		}
	}
}

func assertFlagInCompletionScripts(t *testing.T, cmdName, flagName string, scripts map[string]string) {
	t.Helper()
	for shell, script := range scripts {
		needle := "--" + flagName
		if shell == "fish" {
			needle = "-l " + flagName
		}
		if !strings.Contains(script, needle) {
			t.Errorf("%s completion missing flag %q for %s", shell, needle, cmdName)
		}
	}
}

func TestCompletionScriptsPassShellSyntaxCheck(t *testing.T) {
	for _, tc := range []struct {
		shell string
		bin   string
	}{
		{"zsh", "zsh"},
		{"bash", "bash"},
		{"fish", "fish"},
	} {
		path, err := exec.LookPath(tc.bin)
		if err != nil {
			continue
		}
		script, err := renderCompletionScript(tc.shell)
		if err != nil {
			t.Fatalf("renderCompletionScript(%q): %v", tc.shell, err)
		}
		cmd := exec.CommandContext(context.Background(), path, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s -n syntax check failed: %v\n%s", tc.shell, err, string(out))
		}
	}
}

func TestBashFlagCompletion(t *testing.T) {
	path, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not installed")
	}
	script := generateBashCompletion() + `
COMP_WORDS=("$@")
COMP_CWORD=$((${#COMP_WORDS[@]} - 1))
_gh_prloop_complete
printf '%s\n' "${COMPREPLY[@]}"
`
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"gh-prloop", "inbox", "--platform", "="}, "github gitlab auto"},
		{[]string{"gh", "prloop", "inbox", "--platform", "=", "gitl"}, "gitlab"},
		{[]string{"gh-prloop", "inbox", "--uni"}, "--unified"},
		{[]string{"gh", "prloop", "inbox", "--uni"}, "--unified"},
		{[]string{"gh-prloop", "status", "--platform", ""}, "github gitlab auto"},
		{[]string{"gh-prloop", "pack", "--platform", ""}, "github gitlab auto"},
		{[]string{"gh", "prloop", "pack", "--platform", "gitl"}, "gitlab"},
		{[]string{"gh", "prloop", "pack", "--platform", "=", "gitl"}, "gitlab"},
		{[]string{"gh-prloop", "ack", "--platform", "="}, "github gitlab auto"},
		{[]string{"gh-prloop", "ack", "--impo"}, "--import-legacy"},
		{[]string{"gh", "prloop", "ack", "--platform", "github", "--impo"}, "--import-legacy"},
		{[]string{"gh", "prloop", "watch", "--platform", "=", "aut"}, "auto"},
		{[]string{"gh-prloop", "watch", "--platform=gitl"}, "--platform=gitlab"},
		{[]string{"gh", "prloop", "ci", "--platform", "gitl"}, "gitlab"},
		{[]string{"gh", "prloop", "ci", "--platform", "="}, "github gitlab auto"},
		{[]string{"gh-prloop", "stats", "--platform", ""}, "github gitlab auto"},
		{[]string{"gh", "prloop", "doctor", "--platform=aut"}, "--platform=auto"},
		{[]string{"gh-prloop", "init", "--platform", "=", "gitl"}, "gitlab"},
		{[]string{"gh", "prloop", "completion", "--platform", "="}, ""},
		{[]string{"gh-prloop", "pack", "--json", "--com"}, "--compact"},
		{[]string{"gh", "prloop", "ci", "--json", "--com"}, "--compact"},
	} {
		args := append([]string{"--noprofile", "--norc", "-c", script, "bash"}, tc.args...)
		cmd := exec.CommandContext(context.Background(), path, args...)
		cmd.Env = []string{"PATH=" + dir}
		out, err := cmd.CombinedOutput()
		if err != nil || strings.Join(strings.Fields(string(out)), " ") != tc.want {
			t.Errorf("bash completion for %q got %q, want %q (err=%v)", tc.args, out, tc.want, err)
		}
	}
}

func TestZshFlagCompletion(t *testing.T) {
	path, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh not installed")
	}
	script := generateZshCompletion() + `
_arguments() { printf '%s\n' "$words[1] $CURRENT" "$@"; }
words=(gh-prloop --lang zh "$1" --platform gitl)
CURRENT=6
_gh_prloop
`
	dir := t.TempDir()
	for _, command := range []string{"inbox", "status", "ci", "pack", "ack", "watch", "stats", "doctor", "init"} {
		cmd := exec.CommandContext(context.Background(), path, "-f", "-c", script, "zsh", command)
		cmd.Env = []string{"PATH=" + dir}
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), "]:platform:(github gitlab auto)") {
			t.Errorf("zsh completion for %s did not pass platform choices to _arguments: %v\n%s", command, err, out)
		}
		if !strings.HasPrefix(string(out), command+" 3\n") {
			t.Errorf("zsh completion did not pass the %s words to _arguments:\n%s", command, out)
		}
		if command == "inbox" && !strings.Contains(string(out), "\n--unified[") {
			t.Errorf("zsh completion for inbox did not pass --unified to _arguments:\n%s", out)
		}
		if (command == "pack" || command == "ci") && !strings.Contains(string(out), "\n--compact[") {
			t.Errorf("zsh completion for %s did not pass --compact to _arguments:\n%s", command, out)
		}
		if command == "ack" && !strings.Contains(string(out), "\n--import-legacy[") {
			t.Errorf("zsh completion for ack did not pass --import-legacy to _arguments:\n%s", out)
		}
	}
}

func TestFishFlagCompletion(t *testing.T) {
	path, err := exec.LookPath("fish")
	if err != nil {
		t.Skip("fish not installed")
	}
	dir := t.TempDir()
	// gh's vendor completion script resets gh rules the first time it loads.
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gh.fish"), []byte("complete -c gh -e\ncomplete -c gh -f -a existing-command\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	script := "set -g fish_complete_path \"$argv[1]\"\n" + generateFishCompletion()
	script += `
complete -C "gh existing-com"
for subcmd in inbox status ci pack ack watch stats doctor init
    complete -C "gh prloop $subcmd --platform gitl"
    complete -C "gh-prloop $subcmd --platform=aut"
end
for subcmd in pack ci
    complete -C "gh prloop $subcmd --json --com"
    complete -C "gh-prloop $subcmd --json --com"
end
complete -C "gh prloop inbox --uni"
complete -C "gh-prloop inbox --uni"
complete -C "gh prloop ack --platform github --impo"
complete -C "gh-prloop ack --impo"
`
	cmd := exec.CommandContext(context.Background(), path, "--no-config", "--private", "-c", script, dir)
	cmd.Env = []string{"PATH=" + dir}
	out, err := cmd.CombinedOutput()
	var choices []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		value, _, _ := strings.Cut(line, "\t")
		choices = append(choices, value)
	}
	want := "existing-command " + strings.Repeat("gitlab --platform=auto ", 9) +
		"--compact --compact --compact --compact --unified --unified --import-legacy --import-legacy"
	if err != nil || strings.Join(choices, " ") != want {
		t.Fatalf("fish flag completion got %q, want %q (err=%v)", out, want, err)
	}
}
