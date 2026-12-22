---
name: gh-prloop
description: Triage authored or review-requested GitHub pull requests and GitLab merge requests with gh-prloop. Check merge status and review progress, pack review context, diagnose CI failures (including APPROVED_CI_FAIL), acknowledge feedback and known flakes locally, watch queue changes, and report contributor stats.
---

# `gh-prloop` — GitHub PR and GitLab MR Follow-up

Use `gh prloop` (or standalone `gh-prloop`) to triage open GitHub PRs or GitLab merge requests (MRs), pack review feedback with bot noise filtered, and diagnose failed checks or jobs.

## 1. Check Installation

Verify the CLI is installed (prefer `v0.10.0+`):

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

GitHub authentication uses `GH_TOKEN`, `GITHUB_TOKEN`, or the active `gh auth token` session. Never print or log token values.

## 2. Core Post-PR Playbook

### Check one change (`status`)

```bash
gh prloop status owner/repo#123 --json
gh prloop status 'group/project!42' --timeline --json
```

Use a reference, a GitHub.com or configured GitLab URL, or omit it for the current branch. Read `items[0].state` first. For a merge or closure question, report the state and available timestamp and stop. A failed branch lookup proves nothing about merging.

For review progress, check `changesRequestedAt` even when GitHub has no overall decision. Use `--timeline` for recent evidence and the author-side bucket on open changes. Check discussion flags (`resolved`, `outdated`), `warnings` and excerpt truncation. A comment or commit alone cannot establish resolution or approval. Use `pack` for full context or on older installations without `status`.

### Step A — Triage Open PRs and MRs (`inbox`)

For a GitLab MR, use the [GitLab inbox](#gitlab-inbox) or [pack the MR](#pack-a-gitlab-mr) directly. For GitHub, start with full feedback previews.

```bash
gh prloop inbox --verbose
```

Pass `--platform github` on GitHub inbox commands when `defaultPlatform` is `gitlab` or `auto`.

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
gh prloop inbox --json --compact                  # Quick structured queue overview
gh prloop inbox --json --compact --all --match 'retry-backoff'
gh prloop inbox --no-acks                         # Temporarily ignore local acknowledgments
gh prloop inbox --ignore-bots custom-ci-bot       # Ignore additional bot accounts (or --include-bots to disable bot filtering)
```

For GitHub and GitLab, start with `--json --compact` (also `--format json --compact`). Check `platform`, `host`, `viewer`, and `limitations`. In schema version 1, `checkedScope` counts entries fetched (`fetched`), kept after local scope filters (`matched`), and shown (`returned`). `repoExclusions` and `customBotFilter` are true when their rules are active. The lists stay local. Use `bucketCounts` for all seven totals before bucket selection.

`items` defaults to `ACTION_REQUIRED`, `CONFLICTING`, `CI_FAILED`, and `APPROVED_CI_FAIL`. Use `--bucket` to narrow the list. `feedbackCount` counts unaddressed feedback and is omitted at zero. `latestFeedback` shows one excerpt. Its `truncated` flag applies only to the text. For multiple entries, check `status --timeline` or `pack` before judging whether all feedback is resolved.

For inline feedback, check `outdated` and, when available, `diffSide` (`old` or `new`). Verify old or outdated lines against the current diff. Check `warnings` for unreadable configuration (`config_unavailable`), unavailable acknowledgments (`ack_state_unavailable`), or an unverified CI acknowledgment (`ci_ack_unverified`).

To find an open change, add `--all --match <text>`. This matches project paths, references, titles, or source branches case-insensitively within the fetched `--limit`. Keep all plausible candidates. Neither `--compact` nor `--match` works with `--changes`.

In `--role reviewer` mode (`review-requested:@me`), `gh prloop` reuses the same canonical buckets from a reviewer's perspective (`ACTION_REQUIRED` for fresh review requests or post-review author updates, `WAITING_REVIEW` for drafts or waiting on the author, and `APPROVED` / `APPROVED_CI_FAIL` for PRs you already approved), with `--cache` and `--changes` snapshots isolated from author queues.

For large GitHub queues, use `--cache 60s` (or set `"cacheTTL": "60s"` in `config.json`) when switching between `--bucket`, `--verbose`, and post-`ack` views. Use `--repo owner/a,owner/b` to re-verify specific repositories after pushing.

#### GitLab inbox

```bash
gh prloop inbox --platform gitlab                   # Merge requests you opened
gh prloop inbox --platform gitlab --role reviewer   # Requests for your review
gh prloop inbox --platform gitlab --repo group/subgroup/project --all
gh prloop inbox --platform gitlab --cache 60s
gh prloop inbox --platform gitlab --changes --json
```

For a self-managed instance, set the API host in `config.json` first, for example `{"gitlabHost":"gitlab.example.com"}`. Set `defaultPlatform` to `gitlab` to open this inbox with `gh-prloop` and no arguments. Authentication uses `GITLAB_TOKEN` first, then `glab` login credentials for the configured host. Keep tokens out of `config.json`.

Use the inbox filters, sorting, grouping, and English or Chinese output. `--format md` exports Markdown. Plain `--json` returns an array whose entries include `"platform": "gitlab"` and a `pr` field. Report MRs using `group/subgroup/project!123` and their GitLab links.

Reviewer mode checks for commits after an approval or change request. Comments do not renew that review. If GitLab omits the review time, verify the latest commit yourself. GitLab bot filters use account type, bot suffixes, and the configured ignore list. They apply to approvals without overriding GitLab's review requirements.

Track the MR overview and each discussion separately. An author's inline reply leaves overview feedback pending. If the reviewer only commented on the overview, treat replies in discussions that predate their first comment as context.

Enable GitLab inbox caching with an explicit `--cache` duration. The `cacheTTL` setting applies to GitHub. On GitLab, `--changes` establishes a baseline on first use and fetches live data by default. With explicit caching it can reuse data within the requested age and at least as recent as the previous snapshot.

GitLab `inbox --changes` JSON and `watch` NDJSON use top-level `"platform": "gitlab"`, change keys like `group/subgroup/project!123`, and `NEW_PR` for new MRs. Report `REMOVED` as leaving the queried open queue with the final state unconfirmed.

#### Pack a GitLab MR

```bash
gh prloop pack 'group/subgroup/project!123'
gh prloop pack --role reviewer 'group/subgroup/project!123'
gh prloop pack 'https://gitlab.com/group/subgroup/project/-/merge_requests/123' --json
gh prloop pack --platform gitlab
```

A GitLab reference or an HTTPS MR URL on `gitlabHost` or a configured alias selects GitLab ahead of `defaultPlatform`. An explicit `--platform github` or `--platform gitlab` must match the reference. For branch lookup, use `--platform gitlab`, `--platform auto`, or the corresponding `defaultPlatform`. Lookup supports `origin` as the fork and `upstream` as the target. If multiple MRs match, pass the full reference or URL.

Read the reviewer Markdown for the MR description, comments, both sides of open discussions, and filtered diff. Use `unaddressedFeedback` for pending responses only. For a change request with no note, check the MR before editing. Pack resolves relative and reference links by destination. It includes a snippet once per discussion for the source branch in its own project or the exact head commit in the source or target project. Use `--file` to inspect a generated file or `--diff=false` to skip the full diff.

The GitLab CI section includes pipeline status and a link when available and diagnoses failed pipelines by default. Use `--ci=false` to omit CI details. If Markdown summarizes omitted diffs, use plain `--json` for the full `warnings` list. That format includes `"platform": "gitlab"` and a `pr` field.

### Step B — Act by Triage Bucket

```bash
gh prloop pack owner/repo#123 --json --compact
gh prloop ci --failed --summary --json --compact
```

Both commands require `--json` with `--compact`. On GitHub and GitLab, they return a single-line JSON object with `schemaVersion` set to `1`. Read `platform`, `host`, `viewer`, `checkedScope`, `items`, and `warnings`.

Compact `pack` includes status, CI diagnoses, up to 12 paths, and up to eight feedback excerpts (240 characters each at most). GitLab reviewer previews retain the latest pending reply. Check `feedback[].unaddressed` before treating discussion as pending work. Add `--diff` or `--file` for a diff and cap it with `--max-diff-lines`. Use plain `--json` for Markdown, raw PR or MR data, or automatic anchor snippets. `--anchors=true` is incompatible with `--compact`. Use `--ci=false` to skip diagnoses or `--copy` to copy the JSON.

Compact `ci` includes review progress, diagnoses, and root-cause `groups` even with `--summary`. Each diagnosis includes up to three log lines. If a batch exits with code 1, inspect `warnings` and each item's `error`. `--failed` scans your open changes in `CI_FAILED` and `APPROVED_CI_FAIL`. Pass a reference to check other buckets. `--rerun-flakes` is incompatible with `--compact`.

Use `jobId` when available to match group members to diagnoses. With `changed_files_incomplete`, a missing path alone cannot establish a flake. If GitHub reports a cached account mismatch, retry with `--cache=0`.

Check `state` before using `bucket` in `pack` JSON. If `state` is `MERGED` or `CLOSED`, report that state and treat comments as context. Apply the bucket instructions to open items and check the overall review decision (`pr.reviewDecision` in plain `--json`).

The `Author comment after request` timestamp establishes timing only. Check the discussion and current review for a reply, resolution, or approval. If GitHub omits the overall decision, report individual change requests as review feedback and check the PR's merge requirements.

#### GitHub PRs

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
   - **Never push or force-push blindly**. Pushing may dismiss existing approvals.
   - Check the failing check name already shown in `inbox` (useful for spotting shared matrix flakes across multiple PRs), and diagnose the failing job before touching the branch:
     ```bash
     gh prloop ci owner/repo#123
     gh prloop ci owner/repo#123 owner/repo#456  # Diagnose multiple failing PRs concurrently
     gh prloop ci --failed --summary             # Group your failing PRs by root cause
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
   - If the overall decision is `CHANGES_REQUESTED`, report that changes are still requested and check the latest review.
   - Report the bucket and its reason. `AWAITING_RE_REVIEW` can reflect a local `ack`. Before reporting a PR as ready to merge, verify the overall decision and merge requirements, including when you have personally approved it.

#### Diagnose GitLab CI failures

```bash
gh prloop ci 'group/subgroup/project!123'
gh prloop ci 'group/subgroup/project!123' 'group/subgroup/project!456'
gh prloop ci 'https://gitlab.com/group/subgroup/project/-/merge_requests/123' --json
gh prloop ci --platform gitlab  # Current branch's open MR
gh prloop ci --platform gitlab --failed --summary \
  --repo group/subgroup/project --limit 20 --bucket APPROVED_CI_FAIL --cache 60s
```

Diagnose `CI_FAILED` and `APPROVED_CI_FAIL` before editing an MR. Read the failed job excerpts and their classifications. Use `--failed` to scan open MRs you authored, `--summary` for root-cause groups, `--cache` to reuse a recent inbox fetch, and `--json` for structured results. Use `--platform github|gitlab|auto` or the same MR reference and branch lookup rules as `pack`. Reruns and their `--dry-run` previews are specific to GitHub Actions.

If `ci` exits with code 1 and returns partial diagnoses, keep the available evidence. Unavailable job logs and logs over 4 MiB produce `UNKNOWN`. Check the job in GitLab before recommending a fix or snoozing the failure.

A cached inbox can include an MR that has since recovered. `ci --failed` checks the live pipeline before requesting files or logs. If GitLab omits the file list, `ci` and `pack` use the MR diff. When files or the head SHA cannot be verified, inspect the pipeline in GitLab. Merged results pipelines may run on a temporary commit.

### Step C — Managing Local Acknowledgments, Config & Stats

```bash
gh prloop ack --list                # Show locally acknowledged PRs
gh prloop ack --undo owner/repo#123 # Restore PR to normal triage
gh prloop ack --platform github --clear      # Clear GitHub acknowledgments
gh prloop watch --interval 5m --notify        # Read-only polling monitor with optional desktop notifications (--count N for bounded runs, --json for NDJSON)
gh prloop stats                     # Contributor merge rate & Pull Shark progress
gh prloop stats --json
gh prloop doctor                    # Self-check token source (never prints secrets), GraphQL/REST rate limits, and local config/state health
gh prloop doctor --json
gh prloop init                      # Interactive setup wizard to create ~/.config/gh-prloop/config.json (--yes --force for non-interactive overwrite)
gh prloop completion zsh            # Generate shell completions for zsh, bash, or fish (supports both gh prloop and gh-prloop)
gh prloop help inbox --lang zh      # Show bilingual subcommand flags and examples
```

Use `gh pr` or `gh api` for additional GitHub context.

#### GitLab acknowledgments and watch

```bash
gh prloop ack 'group/subgroup/project!123' --note "Waiting for merge train" --until 3d
gh prloop ack 'group/subgroup/project!123' 'group/subgroup/project!456'
gh prloop ack --platform gitlab                 # Current branch's MR
gh prloop ack --platform gitlab --list --json    # Omit --json for text
gh prloop ack --undo 'group/subgroup/project!123'
gh prloop ack --platform gitlab --clear          # Clear for the current GitLab host and account
gh prloop watch --platform gitlab --role reviewer --notify
gh prloop watch --platform gitlab --count 2 --json
```

Apply the `pack` reference and branch lookup rules to `ack`, including HTTPS MR URLs on `gitlabHost` or a configured alias. Keep each batch on a single platform. Plain `ack` acknowledges non-blocking feedback. New human feedback or `--until` expiry can bring the MR back into the actionable queue. Formal change requests, re-review reminders after new commits, and merge conflicts stay visible.

GitLab `watch` reads local acknowledgments and fetches live data on every poll. Watches with different roles, projects, or `--bucket` filters keep separate baselines, independent of manual `inbox --changes` snapshots. Pass `--no-acks` to `inbox` or `watch` to bypass both feedback and CI acknowledgments.

GitLab acknowledgments, caches, and snapshots live under `gitlab/` in the configuration directory. They are scoped by API host (including its port) and numeric GitLab user ID. Acknowledgment operations and cache hits require online identity verification. GitHub continues to use `state.json`, `inbox-cache.json`, and `snapshot.json` in the configuration root.

#### Snooze known GitLab CI flakes

```bash
gh prloop ack 'group/subgroup/project!123' --ci --until 7d --note "Runner timeout"
gh prloop ack 'group/subgroup/project!123' 'group/subgroup/project!456' --ci
gh prloop ack --platform gitlab --ci  # Current branch's MR
gh prloop ack --platform gitlab --ci --all-flakes --dry-run --json \
  --repo group/subgroup/project --limit 20
gh prloop ack --platform gitlab --ci --list --json
gh prloop ack 'group/subgroup/project!123' --ci --undo
gh prloop ack --platform gitlab --ci --clear
```

Use `ci` to confirm every failure is a flake before snoozing specific MRs. `--all-flakes` selects only MRs whose failed jobs are all classified `LIKELY_EXTERNAL_OR_FLAKE`. Add `--dry-run` to preview a batch. Snoozes match the head commit SHA and failed job IDs. Set a deadline with `--until` and an optional local reason with `--note`.

GitLab saves CI acknowledgments to `ci/state.json` under the host and account directory. Add `--ci` to `--list`, `--undo`, or `--clear` to manage just those records.

#### GitLab stats and setup

```bash
gh prloop stats --platform gitlab --json
gh prloop doctor --platform gitlab --json
gh prloop init --platform gitlab
```

`stats` counts MRs you authored and reports `merged / (merged + closed)`. It ranks projects from up to 100 merged MRs, ordered by most recent update. Pull Shark progress is specific to GitHub. `doctor` runs read-only checks for the current GitLab account and configured host. `init --platform` saves `defaultPlatform`. In interactive GitLab setup, it prompts for `gitlabHost` and `gitlabRemoteHosts`.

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

- Set `defaultPlatform` to `github` (default), `gitlab`, or `auto` for `inbox`, `watch`, `stats`, `doctor`, and reference-free `ci`, `pack`, and `ack`. Use `--platform github|gitlab|auto` to override it. Without a reference, `auto` uses Git fetch remotes. If no remote matches or both platforms match, pass `--platform github` or `--platform gitlab`.
- `gitlabHost` sets the GitLab API host as `host[:port]` without a scheme. It defaults to `gitlab.com`. GitLab API requests use this host and its credentials.
- `gitlabRemoteHosts` lists optional aliases for Git fetch remotes and HTTPS MR URLs, for example `["gitlab-mirror.example.com"]`. HTTPS must match the configured host and port (default 443). SSH can use a different port.

Pass `--lang zh` (or `en` / `auto`) on any command, or set `GH_PRLOOP_LANG` / `"lang"` in `config.json`, when the user prefers localized Chinese or English terminal output (`--json` and `pack` remain canonical). Pass `--no-color` (or set `NO_COLOR=1`) to force plain uncolored text.

## 3. Safety Rules

- Review data is read-only on both platforms. Invoke `gh prloop ci --rerun-flakes` without `--dry-run` only with explicit user approval to rerun GitHub Actions jobs. Acknowledgments, caches, and snapshots are local.
- Require explicit user approval before pushing, force-pushing, closing or merging PRs or MRs, or posting comments on either platform.
- Before committing in any fresh or temporary clone of a PR repository, inspect the PR's existing commit author (`git log -1 --format='%an <%ae>'`) and set repo-local `user.name` / `user.email` to match so personal or corporate global Git emails are never accidentally leaked into public open-source PRs.
- Never print, echo, or serialize GitHub or GitLab tokens or authentication headers.
- Always run `gh prloop ci` before editing a PR or MR in `APPROVED_CI_FAIL`.
