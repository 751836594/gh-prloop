---
name: gh-prloop
description: Close the post-PR follow-up loop with gh prloop — triage authored or review-requested open PRs with bot noise filtered, diagnose flaky vs. real CI failures (including external checks such as CodeQL, Codecov, and Vercel), protect approved PRs (APPROVED_CI_FAIL), pack clean review/diffHunk/file:line anchor context for coding agents, and locally acknowledge non-blocking maintainer notes. Use whenever the user asks to check open PRs, triage PRs awaiting their review, handle PR review feedback, inspect failing PR CI jobs, or review PR contributor stats.
---

# `gh-prloop` — Post-PR Follow-up Workflow

Use `gh prloop` (or standalone `gh-prloop`) to inspect, triage, and diagnose open GitHub pull requests without pulling raw bot spam or full GitHub Actions logs into context.

## 1. Check Installation

Verify the CLI is installed (prefer `v0.8.0+`):

```bash
gh prloop version
```

If unavailable, install as a precompiled `gh` CLI extension (no Go required) or standalone binary, or upgrade an existing install:

```bash
gh extension install 751836594/gh-prloop
# Upgrade an existing install:
gh extension upgrade prloop
# Or via Homebrew (macOS / Linux, installs standalone binary + shell completions):
brew install 751836594/tap/gh-prloop
# Or standalone with Go:
go install github.com/751836594/gh-prloop@latest
```

Authentication automatically uses `GH_TOKEN`, `GITHUB_TOKEN`, or the active `gh auth token` session. Never print or log token values.

## 2. Core Post-PR Playbook

### Step A — Triage Open PRs (`inbox`)

Start by triaging actionable PRs with full feedback previews:

```bash
gh prloop inbox --verbose
```

Use targeted flags when the user mentions a specific repo, bucket, has a large PR backlog (100+ open PRs), or wants structured output:

```bash
gh prloop inbox --role reviewer --verbose         # Reviewer/maintainer mode: triage review-requested:@me PRs
gh prloop inbox --changes                         # Show changes since the previous snapshot (merged, feedback, conflicts)
gh prloop inbox --format md                       # Export paste-ready Markdown status summary (supports --changes and --lang zh)
gh prloop inbox --repo owner/a,owner/b --verbose  # Fast server-side multi-repo GitHub search
gh prloop inbox --sort stars --exclude-repo org/noisy,vendor/*  # Sort high-star repos first and exclude noisy repos
gh prloop inbox --group-by repo --all             # Group PRs by repository with per-repo bucket counts (works with --format md)
gh prloop inbox --stale 14d                       # List untouched PRs older than 14d across all buckets (oldest first)
gh prloop inbox --cache 60s --verbose             # Reuse local PR snapshot across consecutive bucket checks
gh prloop inbox --limit 50 --verbose              # Fast triage of the 50 most recently updated PRs
gh prloop inbox --bucket ACTION_REQUIRED,CI_FAILED --no-drafts
gh prloop inbox --all                             # Include APPROVED / AWAITING_RE_REVIEW / WAITING_REVIEW
gh prloop inbox --json                            # Machine-readable triage output
gh prloop inbox --no-acks                         # Temporarily ignore local acknowledgments
gh prloop inbox --ignore-bots custom-ci-bot       # Ignore additional bot accounts (or --include-bots to disable bot filtering)
```

In `--role reviewer` mode (`review-requested:@me`), `gh prloop` reuses the same canonical buckets from a reviewer's perspective (`ACTION_REQUIRED` for fresh review requests or post-review author updates, `WAITING_REVIEW` for drafts or waiting on the author, and `APPROVED` / `APPROVED_CI_FAIL` for PRs you already approved), with `--cache` and `--changes` snapshots isolated from author queues.

Avoid running multiple uncached full-inbox fetches back-to-back on large queues: pass `--cache 60s` (or configure `"cacheTTL": "60s"` in `config.json`) when switching between `--bucket` / `--verbose` / post-`ack` views, and use `--repo owner/a,owner/b` to re-verify specific repositories after pushing.

### Step B — Act According to Triage Bucket

1. **`ACTION_REQUIRED` (unaddressed human feedback)**
   - Pull clean, bot-filtered review context including inline `diffHunk` snippets, automatically extracted `file:line` comment anchors, and CI diagnostics:
     ```bash
     gh prloop pack owner/repo#123
     # Reviewer mode (includes PR description, filtered diff by default, and review checklist):
     gh prloop pack --role reviewer owner/repo#123
     # Or with no argument when checked out on the PR's git branch:
     gh prloop pack
     ```
   - `pack` automatically extracts comment database IDs and permalinks (so you can reply directly in-thread without an extra `gh api` lookup), inline `diffHunk` snippets, and matching diff hunks for `file:line(-end)` / `#L` references without dumping the full diff (pass `--anchors=false` to disable anchor extraction, `--ci=false` to skip CI diagnostics, `--copy` to copy canonical raw Markdown to the system clipboard, `--json` for structured machine-readable JSON, or `--raw` to force raw Markdown even inside a TTY; piped/non-TTY output is always pure raw Markdown). Pass `--diff` only when broader file context is needed (lockfiles and generated artifacts are skipped automatically, `## Changed Files` includes per-file `(+add/-del)` counts, and output is capped via `--max-diff-lines=400`; pass `--file path/to/file` to inspect a specific file's diff or `--max-diff-lines=0` for full diff).
   - Distinguish **real code/test change requests** from **non-blocking maintainer status updates** (e.g. "looks good, waiting for merge train", "nothing needed from you"):
     - If changes are requested: apply minimal, well-scoped edits, add/update regression tests, verify locally, and confirm with the user before pushing or commenting on GitHub.
     - If no action is needed: do **not** post noisy "thanks" replies just to clear the inbox; acknowledge one or more PRs locally in a single call instead:
       ```bash
       gh prloop ack owner/repo#123 owner/repo#456
       gh prloop ack owner/repo#123 --note "Saturday merge train" --until 3d
       gh prloop ack owner/repo#123 --ci --note "upstream flake" --until 7d
       gh prloop ack --ci --all-flakes --dry-run  # Preview pure-flake failing PRs eligible for batch snooze
       ```
       Local acknowledgments live in `~/.config/gh-prloop/state.json` and automatically resurface the PR when newer feedback arrives or when an optional `--until` deadline (e.g. `3d`, `12h`, `1w`, `YYYY-MM-DD`) expires. Pass `--ci` to snooze confirmed external CI flakes (`CI_FAILED` / `APPROVED_CI_FAIL`) bound to the current `headSHA` and failing check names (auto-wakes on any new commit, new failing check, or new comment), or use `ack --ci --all-flakes [--dry-run]` to batch-snooze PRs whose failing checks are all classified `LIKELY_EXTERNAL_OR_FLAKE` (automatically skipping regressions and unknown failures).

2. **`APPROVED_CI_FAIL` (approval-safe CI alert)**
   - **Never push or force-push blindly** — this PR is already approved, and pushing commits may dismiss existing approvals.
   - Check the failing check name already shown in `inbox` (useful for spotting shared matrix flakes across multiple PRs), and diagnose the failing job before touching the branch:
     ```bash
     gh prloop ci owner/repo#123
     gh prloop ci owner/repo#123 owner/repo#456  # Diagnose multiple failing PRs concurrently
     gh prloop ci --failed --summary             # Auto-scan all failing PRs grouped by root cause
     gh prloop ci --failed --rerun-flakes --dry-run  # Preview flaky Actions jobs eligible for re-run (read-only)
     # Or inside the PR branch checkout:
     gh prloop ci
     ```
   - `gh prloop ci` diagnoses both GitHub Actions failure logs and external `CheckRun` / `StatusContext` checks (CodeQL, Codecov, Vercel, SonarCloud, CircleCI, etc.) automatically when Actions logs are unavailable.
   - If classified `LIKELY_EXTERNAL_OR_FLAKE`: report the failure lines and flake reason to the user and recommend re-running the failed CI job without modifying commits (preview safely with `gh prloop ci [PR] --rerun-flakes --dry-run`; only execute live `--rerun-flakes` with explicit user approval, especially on external repositories where HTTP 403 indicates maintainer action is needed).
   - Only propose code changes if classified `LIKELY_PR_REGRESSION` (or verified in extracted error lines) and get explicit user approval before pushing.

3. **`CI_FAILED` (failing checks on unapproved PR)**
   - Run `gh prloop ci [owner/repo#123]` (or `gh prloop pack [owner/repo#123]`).
   - If `LIKELY_PR_REGRESSION`: fix locally and run the affected test suite.
   - If `LIKELY_EXTERNAL_OR_FLAKE`: summarize the transient error and suggest re-triggering CI.

4. **`CONFLICTING` (rebase needed)**
   - Before rebasing, check whether upstream already fixed or ported the change.
   - Rebase cleanly onto the latest base branch without dropping upstream commits, re-run tests/linters, and confirm with the user before `git push --force-with-lease`.

5. **`APPROVED` / `AWAITING_RE_REVIEW` / `WAITING_REVIEW`**
   - No blocking action required; report status briefly.

### Step C — Managing Local Acknowledgments, Config & Stats

```bash
gh prloop ack --list                # Show locally acknowledged PRs
gh prloop ack --undo owner/repo#123 # Restore PR to normal triage
gh prloop ack --clear               # Clear all local acknowledgments
gh prloop watch --interval 5m --notify        # Read-only polling monitor with optional desktop notifications (--count N for bounded runs, --json for NDJSON)
gh prloop stats                     # Contributor merge rate & Pull Shark progress
gh prloop stats --json
gh prloop doctor                    # Self-check token source (never prints secrets), GraphQL/REST rate limits, and local config/state health
gh prloop doctor --json
gh prloop init                      # Interactive setup wizard to create ~/.config/gh-prloop/config.json (--yes --force for non-interactive overwrite)
gh prloop completion zsh            # Generate shell completions for zsh, bash, or fish (supports both gh prloop and gh-prloop)
gh prloop help inbox --lang zh      # Show bilingual subcommand flags and examples
```

Persistent defaults can be configured in `~/.config/gh-prloop/config.json` (or `$GH_PRLOOP_CONFIG_DIR/config.json`):

```json
{
  "ignoreBots": ["custom-ci-bot"],
  "ignoreRepos": ["org/noisy-repo", "vendor/*"],
  "excludeDrafts": false,
  "maxDiffLines": 400,
  "cacheTTL": "60s",
  "lang": "en"
}
```

Pass `--lang zh` (or `en` / `auto`) on any command, or set `GH_PRLOOP_LANG` / `"lang"` in `config.json`, when the user prefers localized Chinese or English terminal output (`--json` and `pack` remain canonical). Pass `--no-color` (or set `NO_COLOR=1`) to force plain uncolored text.

## 3. Safety Rules

- `gh prloop` commands are read-only by default on GitHub; only `gh prloop ci --rerun-flakes` (without `--dry-run`) performs a GitHub Actions job re-run write action and must only be invoked with explicit user approval. Local files under `~/.config/gh-prloop/` are written only on opt-in (`state.json` via `ack`, `inbox-cache.json` via `--cache`/`cacheTTL`, and `snapshot.json` via `--changes`).
- Never push commits, force-push, close PRs, merge PRs, or post GitHub comments without explicit user approval.
- Before committing in any fresh or temporary clone of a PR repository, inspect the PR's existing commit author (`git log -1 --format='%an <%ae>'`) and set repo-local `user.name` / `user.email` to match so personal or corporate global Git emails are never accidentally leaked into public open-source PRs.
- Never print, echo, or serialize GitHub tokens or `Authorization` headers.
- Always run `gh prloop ci` before touching any `APPROVED_CI_FAIL` pull request.
