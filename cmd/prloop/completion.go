package prloop

import (
	"flag"
	"fmt"
	"strings"

	"github.com/751836594/gh-prloop/internal/i18n"
)

func (a *app) runCompletion(args []string) int {
	fs := flag.NewFlagSet("completion", flag.ContinueOnError)
	fs.SetOutput(a.stderr)
	if handled, code := a.parseSubcommandFlags(fs, "completion", args, false); handled {
		return code
	}

	tr, _ := a.resolveLang("", a.loadConfig())
	if fs.NArg() != 1 {
		a.errln("error: expected one shell argument (zsh, bash, fish)")
		a.errln(tr.HelpHint("completion"))
		return 2
	}

	shell := strings.ToLower(strings.TrimSpace(fs.Arg(0)))
	script, err := renderCompletionScript(shell)
	if err != nil {
		a.errf("error: %v\n", err)
		a.errln(tr.HelpHint("completion"))
		return 2
	}
	a.outstr(script)
	return 0
}

func renderCompletionScript(shell string) (string, error) {
	switch shell {
	case "zsh":
		return generateZshCompletion(), nil
	case "bash":
		return generateBashCompletion(), nil
	case "fish":
		return generateFishCompletion(), nil
	default:
		return "", fmt.Errorf("unsupported shell %q (supported: zsh, bash, fish)", shell)
	}
}

func generateZshCompletion() string {
	specs := i18n.Commands()
	var sb strings.Builder

	sb.WriteString(`#compdef gh-prloop
# Zsh completion for gh-prloop (supports both "gh prloop" and standalone "gh-prloop").
#
# Quick enable (add to ~/.zshrc):
#   eval "$(gh prloop completion zsh)"
#
# Or install into your $fpath (standalone gh-prloop):
#   gh prloop completion zsh > "${fpath[1]}/_gh-prloop"

_gh_prloop_subcommands() {
  local -a commands
  commands=(
`)
	for _, cmd := range specs {
		fmt.Fprintf(&sb, "    '%s:%s'\n", cmd.Name, escapeSingleQuote(cmd.SummaryEN))
	}
	sb.WriteString("    'version:Print version information'\n")
	sb.WriteString("    'help:Show help for gh-prloop or a subcommand'\n")
	sb.WriteString(`  )
  _describe -t commands 'gh-prloop command' commands
}

_gh_prloop() {
  local subcmd=""
  local i=2
  while (( i < CURRENT )); do
    case "${words[i]}" in
      --lang|-lang)
        (( i += 2 ))
        continue
        ;;
      --lang=*|-lang=*)
        (( i++ ))
        continue
        ;;
      -*)
        (( i++ ))
        continue
        ;;
      *)
        subcmd="${words[i]}"
        break
        ;;
    esac
  done

  if [[ -z "$subcmd" ]]; then
    if [[ "${words[CURRENT-1]:-}" == "--lang" || "${words[CURRENT-1]:-}" == "-lang" ]]; then
      _values 'language' en zh auto
      return
    fi
    if [[ "${words[CURRENT]:-}" == -* ]]; then
      _arguments \
        '--lang[Output language]:language:(en zh auto)' \
        '(-h --help)'{-h,--help}'[Show help]' \
        '(-v --version)'{-v,--version}'[Print version]'
      return
    fi
    _gh_prloop_subcommands
    return
  fi

  # _arguments expects words[1] to be the command it is completing.
  shift $((i - 1)) words
  (( CURRENT -= i - 1 ))
  case "$subcmd" in
`)
	for _, cmd := range specs {
		writeZshCommandCase(&sb, cmd)
	}
	writeZshHelpCase(&sb, specs)
	sb.WriteString(`  esac
}

_gh_prloop_dispatch_gh() {
  if (( CURRENT >= 3 )) && [[ "${words[2]}" == "prloop" ]]; then
    shift words
    (( CURRENT-- ))
    _gh_prloop "$@"
    return
  fi
  if [[ -n "${_gh_prloop_orig_gh_comp:-}" ]] && (( $+functions[$_gh_prloop_orig_gh_comp] )); then
    "$_gh_prloop_orig_gh_comp" "$@"
  elif (( $+functions[_gh] )); then
    _gh "$@"
  else
    _default "$@"
  fi
}

if [[ "${funcstack[1]:-}" == "_gh_prloop" ]]; then
  _gh_prloop "$@"
elif (( $+functions[compdef] )); then
  compdef _gh_prloop gh-prloop
  if [[ -z "${_gh_prloop_orig_gh_comp:-}" ]] && [[ -n "${_comps[gh]:-}" ]] && [[ "${_comps[gh]}" != "_gh_prloop_dispatch_gh" ]]; then
    _gh_prloop_orig_gh_comp="${_comps[gh]}"
  fi
  compdef _gh_prloop_dispatch_gh gh
fi
`)
	return sb.String()
}

func writeZshCommandCase(sb *strings.Builder, cmd i18n.CommandSpec) {
	fmt.Fprintf(sb, "    %s)\n      _arguments -S \\\n", cmd.Name)
	for _, f := range cmd.Flags {
		desc := escapeZshArgDesc(f.DescEN)
		switch {
		case f.IsBool:
			fmt.Fprintf(sb, "        '--%s[%s]' \\\n", f.Name, desc)
		case len(f.Values) > 0 && f.CSVValues:
			fmt.Fprintf(sb, "        '--%s=[%s]:%s:_values -s , %s %s' \\\n",
				f.Name, desc, f.Name, f.Name, strings.Join(f.Values, " "))
		case len(f.Values) > 0:
			fmt.Fprintf(sb, "        '--%s=[%s]:%s:(%s)' \\\n",
				f.Name, desc, f.Name, strings.Join(f.Values, " "))
		default:
			hint := f.ValueHintEN
			if hint == "" {
				hint = f.Name
			}
			fmt.Fprintf(sb, "        '--%s=[%s]:%s:' \\\n", f.Name, desc, escapeZshArgDesc(hint))
		}
	}
	if len(cmd.Positional) > 0 {
		fmt.Fprintf(sb, "        '1:target:(%s)' \\\n", strings.Join(cmd.Positional, " "))
	}
	sb.WriteString("        '(-h --help)'{-h,--help}'[Show help for this command]'\n")
	sb.WriteString("      ;;\n")
}

func writeZshHelpCase(sb *strings.Builder, specs []i18n.CommandSpec) {
	names := make([]string, 0, len(specs))
	for _, c := range specs {
		names = append(names, c.Name)
	}
	sb.WriteString("    help)\n      _arguments -S \\\n")
	sb.WriteString("        '--lang=[Output language]:lang:(en zh auto)' \\\n")
	fmt.Fprintf(sb, "        '1:command:(%s)'\n", strings.Join(names, " "))
	sb.WriteString("      ;;\n")
}

func generateBashCompletion() string {
	specs := i18n.Commands()
	subNames := make([]string, 0, len(specs)+2)
	helpTargets := make([]string, 0, len(specs))
	for _, c := range specs {
		subNames = append(subNames, c.Name)
		helpTargets = append(helpTargets, c.Name)
	}
	subNames = append(subNames, "version", "help")

	var sb strings.Builder
	sb.WriteString(`# Bash completion for gh-prloop (supports both "gh prloop" and standalone "gh-prloop").
# Compatible with Bash 3.2+ (including macOS default bash).
#
# Quick enable (add to ~/.bashrc or ~/.bash_profile):
#   source <(gh prloop completion bash)

_gh_prloop_complete_csv() {
  local cur="$1"
  local values="$2"
  local prefix=""
  local last="$cur"
  if [[ "$cur" == *,* ]]; then
    prefix="${cur%,*},"
    last="${cur##*,}"
  fi
  local matches=""
  local item
  for item in $values; do
    if [[ "$item" == "$last"* ]]; then
      matches="$matches ${prefix}${item}"
    fi
  done
  COMPREPLY=( $(compgen -W "$matches" -- "$cur") )
}

_gh_prloop_complete_flag_value() {
  local subcmd="$1"
  local flag="$2"
  local val="$3"
  local prefix="$4"
  local values=""
  local csv=0

  case "${subcmd}:${flag}" in
`)
	for _, cmd := range specs {
		for _, f := range cmd.Flags {
			if len(f.Values) == 0 {
				continue
			}
			csvInt := 0
			if f.CSVValues {
				csvInt = 1
			}
			fmt.Fprintf(&sb, "    %s:--%s) values=\"%s\"; csv=%d ;;\n",
				cmd.Name, f.Name, strings.Join(f.Values, " "), csvInt)
		}
	}
	sb.WriteString(`    *:--lang|*:-lang) values="en zh auto"; csv=0 ;;
  esac

  if [[ -z "$values" ]]; then
    return 1
  fi
  if [[ -n "$prefix" ]]; then
    if [[ "$csv" -eq 1 && "$val" == *,* ]]; then
      local head="${val%,*},"
      local tail="${val##*,}"
      local out=""
      local item
      for item in $values; do
        if [[ "$item" == "$tail"* ]]; then
          out="$out ${prefix}${head}${item}"
        fi
      done
      COMPREPLY=( $(compgen -W "$out" -- "${prefix}${val}") )
      return 0
    fi
    local out=""
    local item
    for item in $values; do
      out="$out ${prefix}${item}"
    done
    COMPREPLY=( $(compgen -W "$out" -- "${prefix}${val}") )
    return 0
  fi
  if [[ "$csv" -eq 1 ]]; then
    _gh_prloop_complete_csv "$val" "$values"
    return 0
  fi
  COMPREPLY=( $(compgen -W "$values" -- "$val") )
  return 0
}

_gh_prloop_complete() {
  local start=1
  if [[ "${COMP_WORDS[0]}" == "gh" && "${COMP_WORDS[1]:-}" == "prloop" ]]; then
    start=2
  fi
  local cur="${COMP_WORDS[COMP_CWORD]:-}"
  local prev=""
  if (( COMP_CWORD > 0 )); then
    prev="${COMP_WORDS[COMP_CWORD-1]}"
  fi

  local subcmd=""
  local i=$start
  while (( i < COMP_CWORD )); do
    case "${COMP_WORDS[i]}" in
      --lang|-lang)
        (( i += 2 ))
        continue
        ;;
      --lang=*|-lang=*)
        (( i++ ))
        continue
        ;;
      -*)
        (( i++ ))
        continue
        ;;
      *)
        subcmd="${COMP_WORDS[i]}"
        break
        ;;
    esac
  done

  # Bash splits --platform=value at '=' with the default COMP_WORDBREAKS.
  if [[ "$cur" == "=" && "$prev" == "--platform" ]] &&
     _gh_prloop_complete_flag_value "$subcmd" "--platform" "" ""; then
    return 0
  fi
  if [[ "$prev" == "=" && "${COMP_WORDS[COMP_CWORD-2]:-}" == "--platform" ]] &&
     _gh_prloop_complete_flag_value "$subcmd" "--platform" "$cur" ""; then
    return 0
  fi

  if [[ "$cur" == --*=* ]]; then
    local fpart="${cur%%=*}"
    local vpart="${cur#*=}"
    if _gh_prloop_complete_flag_value "$subcmd" "$fpart" "$vpart" "${fpart}="; then
      return 0
    fi
  fi

  if [[ "$prev" == --* || "$prev" == -lang ]]; then
    if _gh_prloop_complete_flag_value "$subcmd" "$prev" "$cur" ""; then
      return 0
    fi
  fi

  if [[ -z "$subcmd" ]]; then
    if [[ "$cur" == -* ]]; then
      COMPREPLY=( $(compgen -W "--lang --help -h --version -v" -- "$cur") )
    else
`)
	fmt.Fprintf(&sb, "      COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") )\n", strings.Join(subNames, " "))
	sb.WriteString(`    fi
    return 0
  fi

  case "$subcmd" in
`)
	for _, cmd := range specs {
		flags := make([]string, 0, len(cmd.Flags)+2)
		for _, f := range cmd.Flags {
			flags = append(flags, "--"+f.Name)
		}
		flags = append(flags, "--help", "-h")
		if len(cmd.Positional) > 0 {
			fmt.Fprintf(&sb, "    %s)\n      if [[ \"$cur\" == -* ]]; then\n        COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") )\n      else\n        COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") )\n      fi\n      ;;\n",
				cmd.Name, strings.Join(flags, " "), strings.Join(cmd.Positional, " "))
		} else {
			fmt.Fprintf(&sb, "    %s)\n      COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") )\n      ;;\n",
				cmd.Name, strings.Join(flags, " "))
		}
	}
	fmt.Fprintf(&sb, "    help)\n      if [[ \"$cur\" == -* ]]; then\n        COMPREPLY=( $(compgen -W \"--lang\" -- \"$cur\") )\n      else\n        COMPREPLY=( $(compgen -W \"%s\" -- \"$cur\") )\n      fi\n      ;;\n",
		strings.Join(helpTargets, " "))
	sb.WriteString(`  esac
}

_gh_prloop_dispatch_gh() {
  if (( COMP_CWORD >= 2 )) && [[ "${COMP_WORDS[1]:-}" == "prloop" ]]; then
    _gh_prloop_complete
    return 0
  fi
  if [[ -n "${_GH_PRLOOP_ORIG_GH_FUNC:-}" ]] && declare -F "$_GH_PRLOOP_ORIG_GH_FUNC" >/dev/null 2>&1; then
    "$_GH_PRLOOP_ORIG_GH_FUNC" "$@"
  elif declare -F __start_gh >/dev/null 2>&1; then
    __start_gh "$@"
  fi
}

complete -F _gh_prloop_complete gh-prloop
if [[ -z "${_GH_PRLOOP_ORIG_GH_FUNC:-}" ]]; then
  _gh_prloop_existing_gh="$(complete -p gh 2>/dev/null || true)"
  if [[ "$_gh_prloop_existing_gh" == *"-F "* ]]; then
    _gh_prloop_fn="${_gh_prloop_existing_gh#*-F }"
    _gh_prloop_fn="${_gh_prloop_fn%% *}"
    if [[ -n "$_gh_prloop_fn" && "$_gh_prloop_fn" != "_gh_prloop_dispatch_gh" ]]; then
      _GH_PRLOOP_ORIG_GH_FUNC="$_gh_prloop_fn"
    fi
  fi
  unset _gh_prloop_existing_gh _gh_prloop_fn
fi
complete -o default -F _gh_prloop_dispatch_gh gh
`)
	return sb.String()
}

func generateFishCompletion() string {
	specs := i18n.Commands()
	var sb strings.Builder

	sb.WriteString(`# Fish completion for gh-prloop (supports both "gh prloop" and standalone "gh-prloop").
#
# Quick enable:
#   gh prloop completion fish | source
#
# Persistent install:
#   gh prloop completion fish > ~/.config/fish/completions/gh-prloop.fish

# Load gh first. Its vendor script clears previously registered gh completions.
if type -q gh
    complete -C 'gh ' >/dev/null 2>&1
end

function __gh_prloop_is_gh_prloop
    set -l tokens (commandline -opc)
    test (count $tokens) -ge 2; and test "$tokens[1]" = "gh"; and test "$tokens[2]" = "prloop"
end

function __gh_prloop_subcmd
    set -l tokens (commandline -opc)
    set -l idx 2
    if test (count $tokens) -ge 2; and test "$tokens[1]" = "gh"; and test "$tokens[2]" = "prloop"
        set idx 3
    end
    while test $idx -le (count $tokens)
        set -l t "$tokens[$idx]"
        switch $t
            case --lang -lang
                set idx (math $idx + 2)
                continue
            case '--lang=*' '-lang=*'
                set idx (math $idx + 1)
                continue
            case '-*'
                set idx (math $idx + 1)
                continue
            case '*'
                echo $t
                return 0
        end
    end
    return 1
end

function __gh_prloop_needs_subcmd
    not __gh_prloop_subcmd >/dev/null
end

function __gh_prloop_using_subcmd
    set -l cmd (__gh_prloop_subcmd)
    test "$cmd" = "$argv[1]"
end

function __gh_prloop_gh_needs_subcmd
    __gh_prloop_is_gh_prloop; and __gh_prloop_needs_subcmd
end

function __gh_prloop_gh_using_subcmd
    __gh_prloop_is_gh_prloop; and __gh_prloop_using_subcmd $argv[1]
end
`)

	for _, target := range []struct {
		cmd       string
		needsCond string
		usingFn   string
	}{
		{"gh-prloop", "__gh_prloop_needs_subcmd", "__gh_prloop_using_subcmd"},
		{"gh", "__gh_prloop_gh_needs_subcmd", "__gh_prloop_gh_using_subcmd"},
	} {
		writeFishEntries(&sb, target.cmd, target.needsCond, target.usingFn, specs)
	}
	return sb.String()
}

func writeFishEntries(sb *strings.Builder, prog, needsCond, usingFn string, specs []i18n.CommandSpec) {
	fmt.Fprintf(sb, "\n# Completions for %s\n", prog)
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -l lang -r -a 'en zh auto' -d 'Output language'\n", prog, needsCond)
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -s h -l help -d 'Show help'\n", prog, needsCond)
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -s v -l version -d 'Print version information'\n", prog, needsCond)

	helpTargets := make([]string, 0, len(specs))
	for _, cmd := range specs {
		helpTargets = append(helpTargets, cmd.Name)
		fmt.Fprintf(sb, "complete -c %s -f -n '%s' -a '%s' -d '%s'\n",
			prog, needsCond, cmd.Name, escapeSingleQuote(cmd.SummaryEN))
	}
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -a 'version' -d 'Print version information'\n", prog, needsCond)
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -a 'help' -d 'Show help for gh-prloop or a subcommand'\n", prog, needsCond)

	for _, cmd := range specs {
		cond := fmt.Sprintf("%s %s", usingFn, cmd.Name)
		for _, f := range cmd.Flags {
			desc := escapeSingleQuote(f.DescEN)
			switch {
			case f.IsBool:
				fmt.Fprintf(sb, "complete -c %s -f -n '%s' -l %s -d '%s'\n", prog, cond, f.Name, desc)
			case len(f.Values) > 0:
				fmt.Fprintf(sb, "complete -c %s -f -n '%s' -l %s -r -a '%s' -d '%s'\n",
					prog, cond, f.Name, strings.Join(f.Values, " "), desc)
			default:
				fmt.Fprintf(sb, "complete -c %s -n '%s' -l %s -r -d '%s'\n", prog, cond, f.Name, desc)
			}
		}
		if len(cmd.Positional) > 0 {
			fmt.Fprintf(sb, "complete -c %s -f -n '%s' -a '%s'\n",
				prog, cond, strings.Join(cmd.Positional, " "))
		}
		fmt.Fprintf(sb, "complete -c %s -f -n '%s' -s h -l help -d 'Show help for this command'\n", prog, cond)
	}

	helpCond := fmt.Sprintf("%s help", usingFn)
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -l lang -r -a 'en zh auto' -d 'Output language'\n", prog, helpCond)
	fmt.Fprintf(sb, "complete -c %s -f -n '%s' -a '%s'\n", prog, helpCond, strings.Join(helpTargets, " "))
}

func escapeSingleQuote(s string) string {
	return strings.ReplaceAll(s, "'", `'\''`)
}

func escapeZshArgDesc(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `'`, `'\''`)
	s = strings.ReplaceAll(s, `[`, `\[`)
	s = strings.ReplaceAll(s, `]`, `\]`)
	return s
}
