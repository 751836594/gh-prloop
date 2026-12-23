# gh-prloop

[![CI](https://github.com/751836594/gh-prloop/actions/workflows/ci.yml/badge.svg)](https://github.com/751836594/gh-prloop/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/751836594/gh-prloop)](https://github.com/751836594/gh-prloop/releases/latest)
[![Platforms](https://img.shields.io/badge/Platforms-GitHub%20PR%20%C2%B7%20GitLab%20MR-f97316)](https://github.com/751836594/gh-prloop#platform-support)
[![Zero Dependencies](https://img.shields.io/badge/Dependencies-0%20(Go%20stdlib)-10b981)](go.mod)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

**English** | [简体中文](README_CN.md) | [Roadmap](ROADMAP.md)

**Follow up on GitHub pull requests and GitLab merge requests from your terminal.**

> `tuicr` handles pre-PR review. `gh-dash` lists your PRs.
> **`gh-prloop`** filters bot noise, shows which reviews need your attention, and packs feedback and diffs into Markdown for coding agents. It diagnoses CI failures on **GitHub and GitLab**, including self-managed GitLab instances.

- **GitHub PRs & GitLab MRs in one CLI** — triage author & reviewer queues and pack review context for GitHub.com, GitLab.com, and self-managed GitLab (`--platform github|gitlab|auto`).
- **Zero external dependencies in core CLI** — pure Go standard library, fast single binary.
- **Safe-by-default (read-only)** — never force-pushes, closes PRs/MRs, or posts comments behind your back.
- **Timeline-aware triage** — uses commits, comments, and local acknowledgments to identify feedback that needs attention. Tracks GitLab overview feedback and individual discussions separately.
- **Approval-safe CI alerts** — separates `APPROVED_CI_FAIL` from `CI_FAILED` so you don't accidentally force-push over an approved PR/MR because of a flaky CI job.
- **Short answers for coding agents** — check a single change with `status`. Use `--json --compact` with `inbox`, `pack`, or `ci` for focused results. Fetch the full Markdown pack when you need comments and code side by side.

![Triage GitHub PRs, check a GitLab MR timeline, group CI failures, and pack a review](docs/demo.svg)

### Platform Support

| Capability | GitHub PRs | GitLab MRs (`gitlab.com` & self-managed) |
|---|:---:|:---:|
| `inbox` — Author & reviewer triage, bot filtering, `--format md`, `--json`, `--group-by repo`, `--sort`, `--stale`, `--cache`, `--changes` | ✅ | ✅ |
| `status` — Lifecycle, review decision, CI and optional feedback timeline | ✅ | ✅ |
| `pack` — Author & reviewer Markdown/JSON bundles, `--diff`, `--file`, `file:line` & blob anchors, `--copy` | ✅ | ✅ |
| `ack` — Acknowledge non-blocking feedback locally | ✅ | ✅ |
| `watch` — Monitor queue changes with optional desktop alerts | ✅ | ✅ |
| `ci` / `ack --ci` — CI diagnosis and local flake snoozing | ✅ | ✅ |
| `ci --rerun-flakes` (including `--dry-run`) | ✅ | — |
| `stats` / `doctor` / `init` — Contributor stats, health check & setup | ✅ | ✅ |

---

## Install

### As a `gh` CLI extension (recommended — precompiled binaries, no Go required)
```bash
gh extension install 751836594/gh-prloop
```

### Or with Homebrew (macOS / Linux — precompiled binaries + shell completions)
```bash
brew install 751836594/tap/gh-prloop
```

### Or standalone with Go
```bash
go install github.com/751836594/gh-prloop@latest
```

- **GitHub authentication**: uses `GH_TOKEN`, `GITHUB_TOKEN`, or automatically falls back to your active `gh auth token` session.
- **GitLab authentication**: uses `GITLAB_TOKEN`, or falls back to your host-specific `glab` login (set `"gitlabHost": "gitlab.example.com"` in `~/.config/gh-prloop/config.json` for self-managed instances).

---

## Usage

### Check one PR or MR

```bash
gh prloop status                              # Current branch
gh prloop status owner/repo#123 --json
gh prloop status 'group/project!42' --timeline --json
```

Pass a reference or a link to GitHub.com or your configured GitLab host to check an open, merged or closed change outside a checkout. With no reference, `--platform auto` selects the platform from Git remotes. A missing branch match does not establish that a change was merged.

`--json` returns a compact, versioned response. Read `items[0].state` first. `reviewDecision` is the overall decision and `effectiveReview` accounts for the available review records and bot filter. The default query skips discussions, files, diffs, CI logs and local acknowledgments. It omits `bucket` and may omit `nextAction` when the evidence is insufficient.

On open changes, `changesRequestedAt` records the latest dated, active request for changes. An individual GitHub reviewer can request changes even when `reviewDecision` is empty.

Add `--timeline` for up to eight events in chronological order, prioritizing current decisions, pending feedback and recent author activity. Open changes include an author-side `bucket`. Match replies by `discussionId` when available. Two threads can share a `line`. Check `resolved`, `outdated` and the optional `diffSide`. An `author_comment` alone cannot establish resolution. See `warnings` for incomplete history, missing timestamps or unreadable configuration (`config_unavailable`) and `truncated` for excerpts longer than 240 characters.

### 1. Triage your open PR / MR inbox (GitHub & GitLab)
```bash
gh prloop                        # GitHub: show actionable PRs + approved-with-CI-fail warnings
gh prloop inbox --platform gitlab  # GitLab: triage your open MRs (or set defaultPlatform / --platform auto)
gh prloop inbox --role reviewer  # Reviewer/maintainer mode: triage PRs/MRs requesting your review
gh prloop inbox --changes    # Show changes since the previous snapshot (merged, new feedback, conflicts, CI)
gh prloop inbox --format md  # Export a paste-ready Markdown summary for standups or weekly reports
gh prloop inbox --changes --format md  # Export an incremental Markdown progress report (merged, feedback, queue)
gh prloop inbox --all        # Show every bucket including waiting/approved PRs
gh prloop inbox --verbose    # Show full unaddressed feedback bodies for ACTION_REQUIRED PRs
gh prloop inbox --no-drafts --bucket ACTION_REQUIRED,CI_FAILED
gh prloop inbox --repo owner/a,owner/b --limit 20
gh prloop inbox --sort stars --exclude-repo org/noisy,vendor/*  # Prioritize high-star repos & hide noisy ones
gh prloop inbox --group-by repo --all                           # Group PRs by repository with per-repo status counts
gh prloop inbox --stale 14d                                     # Find untouched PRs older than 14d (oldest first)
gh prloop inbox --cache 60s --bucket ACTION_REQUIRED
gh prloop inbox --ignore-bots custom-ci-bot --json
```

Example output:
```text
╭─ gh-prloop inbox ─────────────────────────────────────────────────────── @you · 18 open PRs
│  ● ACTION_REQUIRED 1   ● CONFLICTING 1          ○ CI_FAILED 0         ● APPROVED_CI_FAIL 1
│  ● APPROVED 5          ● AWAITING_RE_REVIEW 3   ○ WAITING_REVIEW 7
╰────────────────────────────────────────────────────────────────────────────────────────────

── ● ACTION_REQUIRED (1)  unaddressed human feedback ───────────────────────────────

  owner/project#142  fix(oauth): handle slash in token68 header
  ├─ new feedback from @maintainer on src/oauth.ts
  │  "Please also add a test case for trailing padding characters."
  └─ https://github.com/owner/project/pull/142

── ● CONFLICTING (1)  rebase needed ────────────────────────────────────────────────

  owner/other#88  feat: add structured retry backoff
  ├─ merge conflicts against main
  └─ https://github.com/owner/other/pull/88

── ● APPROVED_CI_FAIL (1)  approved with failing CI — check before pushing ─────────

  owner/service#305  fix: avoid nil dereference in worker pool
  ├─ failing check: Test Builds / windows-latest
  └─ https://github.com/owner/service/pull/305

  15 approved / awaiting-review PRs hidden · pass --all to view
```

Buckets:
- `ACTION_REQUIRED` — Unaddressed human comment, review, or unresolved inline thread posted **after** your latest commit/reply
- `CONFLICTING` — Merge conflicts against the base branch
- `CI_FAILED` — Failing CI checks on an unapproved PR
- `APPROVED_CI_FAIL` — Already approved, but CI failed (inspect before pushing so you don't dismiss approvals)
- `APPROVED` — Approval recorded (yours in reviewer mode). Check the overall review decision and merge requirements.
- `AWAITING_RE_REVIEW` — Waiting for further review or a response, for example after a new commit, an author comment, or a local `ack`.
- `WAITING_REVIEW` — Waiting for review. Check the reason for any outstanding change request.

#### Compact JSON and inbox search

```bash
gh prloop inbox --json --compact
gh prloop inbox --all --json --compact --match 'retry-backoff'
```

On GitHub and GitLab, `--compact` with `--json` or `--format json` returns a single-line object. Plain `--json` keeps the full array.

- `schemaVersion` is `1`. `platform`, `host`, and `viewer` identify the inbox.
- `checkedScope` reports the role, filters, number fetched (`fetched`), number left after local scope filters (`matched`), and number shown (`returned`). `repoExclusions` and `customBotFilter` are true when their rules are active. The lists stay local.
- `bucketCounts` counts all seven buckets after local filtering, before selecting which buckets to show.
- `items` follows the text view. The default buckets are `ACTION_REQUIRED`, `CONFLICTING`, `CI_FAILED`, and `APPROVED_CI_FAIL`. Use `--all` or select buckets with `--bucket`. Entries include status and available failing check names.
- `feedbackCount` counts unaddressed feedback and is omitted at zero. `latestFeedback` shows one excerpt. Its `truncated` flag applies only to the text. For multiple entries, use `status --timeline` or `pack` for context.
- Inline feedback includes `outdated` and, when available, `diffSide` (`old` or `new`). Check the current diff before acting on an old or outdated line.
- `limitations` describes coverage. The reviewer inbox only lists current review requests.
- Check `warnings` for unreadable configuration (`config_unavailable`), unavailable local acknowledgments (`ack_state_unavailable`), or an unverified CI acknowledgment (`ci_ack_unverified`).

Use `--match <text>` in any inbox format to match a substring of the project path, full reference, title, or source branch, ignoring case. It searches the entries fetched within `--limit`. Add `--all` to search across buckets. Neither `--match` nor `--compact` can be combined with `--changes`.

#### GitLab merge requests

```bash
gh prloop inbox --platform gitlab                   # Your merge requests
gh prloop inbox --platform gitlab --role reviewer   # Requests for your review
gh prloop inbox --platform gitlab --repo group/subgroup/project --all
gh prloop inbox --platform gitlab --cache 60s       # Reuse a recent inbox fetch
gh prloop inbox --platform gitlab --changes --json  # Compare with the previous snapshot
```

GitHub remains the default. GitLab commands use GitLab.com unless you set `gitlabHost` in `~/.config/gh-prloop/config.json`, for example `{"gitlabHost":"gitlab.example.com"}`. Authentication uses `GITLAB_TOKEN` first, then `glab` login credentials for that host. Keep tokens out of the file. Set `defaultPlatform` to `gitlab` to open this inbox with just `gh prloop`.

Merge requests appear as `group/subgroup/project!123`. The same filters, sorting, grouping, and language options apply. Use `--format md` for Markdown or plain `--json` for an array whose entries include `"platform": "gitlab"` and a `pr` field.

Reviewer mode checks for new commits after you approve or request changes. Comments do not renew that review. If GitLab omits the review time, check the latest commit yourself.

As an author, replying in a discussion leaves feedback on the MR overview pending. As a reviewer, if you've only commented on the overview, replies in discussions that started before your first comment stay in the reviewer pack without triggering a reminder.

For GitLab, `gh-prloop` filters bots by account type, bot suffixes (`[bot]`, `-bot`, `_bot`), and your `--ignore-bots` or `ignoreBots` list. Use `--include-bots` to include their comments and approvals. GitLab's review requirements still apply.

GitLab inbox caching requires an explicit `--cache` duration. The `cacheTTL` setting applies to GitHub. The first `--changes` run establishes a baseline. Later runs fetch live data by default. With `--cache`, a comparison can reuse data within the requested age and at least as recent as the previous snapshot. The comparison window uses the time the data was fetched.

GitLab change JSON from `inbox --changes` or `watch` has a top-level `"platform": "gitlab"` and a `key` like `group/subgroup/project!123` for each change. The `NEW_PR` event also labels new MRs. `REMOVED` means the MR left the queried open queue with its final state unconfirmed.

### 2. Diagnose failing CI jobs on GitHub and GitLab
```bash
gh prloop ci                                # Auto-detect current git branch's PR
gh prloop ci owner/repo#123
gh prloop ci owner/repo#123 owner/repo#456  # Diagnose multiple PRs concurrently
gh prloop ci --failed --summary             # Group your failing PRs by root cause
gh prloop ci --failed --rerun-flakes --dry-run  # Preview flaky Actions jobs eligible for re-run (read-only)
gh prloop ci owner/repo#123 --rerun-flakes  # Explicitly re-run LIKELY_EXTERNAL_OR_FLAKE Actions jobs
gh prloop ci --failed --bucket APPROVED_CI_FAIL --json
gh prloop ci https://github.com/owner/repo/pull/123 --json
```

The default read-only `ci --failed` scan finds CI failures on your open PRs and MRs across inbox buckets, including `ACTION_REQUIRED` and `CONFLICTING`. If you pass `--bucket`, specify `CI_FAILED`, `APPROVED_CI_FAIL`, or both. Empty values are invalid. `ci --failed --rerun-flakes` and its `--dry-run` preview only consider those two buckets.

On GitHub, read-only scans recheck each candidate's current state, CI and filters before fetching logs. Use `--cache=0` to refresh the candidate list or if the cached account differs from the current one.

Concurrently fetches failing GitHub Actions job logs — and extracts `CheckRun` output (`title`, `summary`, `annotations` with `file:line`) plus `StatusContext.description` for non-Actions checks (CodeQL, Codecov, CircleCI, Vercel, etc.) — strips timestamps/ANSI noise, classifies whether the failure overlaps with your PR's modified files (`LIKELY_PR_REGRESSION`) or matches transient/external issues (`LIKELY_EXTERNAL_OR_FLAKE`), and clusters shared failure signatures across PRs in batch / `--failed` runs.

#### Compact CI JSON

```bash
gh prloop ci owner/repo#123 owner/repo#456 --json --compact
gh prloop ci --failed --summary --json --compact
```

Use `--json --compact` to get review progress, failure diagnoses, and root-cause `groups` for the current branch, one or more explicit references, or a `--failed` scan. With `--summary`, compact JSON includes both `items` and `groups`. `--rerun-flakes` is incompatible with `--compact`.

On GitHub and GitLab, compact `ci` and `pack` require `--json` and return a single-line JSON object. `schemaVersion` is `1`, and the top-level fields include `platform`, `host`, `viewer`, `checkedScope`, `items`, and `warnings`. Each diagnosis includes up to three log lines. If a CI batch exits with code 1, check `warnings` and each item's `error` before using partial results.

- Each group's `count` counts distinct checks per change, by name on GitHub and by job ID when available on GitLab. Members include `jobId` when known.
- With `changed_files_incomplete`, a missing path alone cannot establish that a failure is unrelated to the change.
- A failed `ciState` can have no check details. The terminal flags these failures, and compact JSON includes `ci_diagnostics_incomplete` even when `groups` is empty.

#### Diagnose GitLab pipelines

```bash
gh prloop ci 'group/subgroup/project!123'
gh prloop ci 'group/subgroup/project!123' 'group/subgroup/project!456'
gh prloop ci 'https://gitlab.com/group/subgroup/project/-/merge_requests/123' --json
gh prloop ci --platform gitlab  # Match the current branch's open MR
gh prloop ci --platform gitlab --failed --summary \
  --repo group/subgroup/project --limit 20 --bucket APPROVED_CI_FAIL --cache 60s
```

`ci` reads failed GitLab job logs and groups failures by root cause. Use `--repo` for project paths, `--limit` to bound the scan, and `--cache` to opt in to reusing a recent inbox fetch. `--summary` shows the grouped failures, and `--json` exports structured results.

GitLab diagnosis uses required failed jobs on the current commit and skips superseded attempts. If a log is unavailable or exceeds 4 MiB, `ci` keeps the other results, marks that job `UNKNOWN`, and exits with code 1. `pack` includes a warning, and `ack --ci --all-flakes` skips the MR.

Even with a cached inbox, `ci --failed` rechecks the current pipeline and skips jobs that have recovered or are still running. If GitLab omits the changed file list, `ci` and `pack` use the MR diff. When the files or commit cannot be verified, check the pipeline in GitLab before snoozing it. Merged results pipelines can use a temporary commit that differs from the MR head.

MR references and HTTPS URLs on the configured GitLab host or its aliases select GitLab. Use `--platform github|gitlab|auto` to select the platform explicitly. Reruns and their `--dry-run` previews are specific to GitHub Actions.

### 3. Pack clean follow-up & review context for your coding agent (GitHub & GitLab)
```bash
gh prloop pack                              # Find the current branch's PR on GitHub by default
gh prloop pack owner/repo#123               # GitHub PR Markdown bundle (comment IDs/links, inline diffHunk & file:line snippets)
gh prloop pack 'group/project!123'          # GitLab MR Markdown bundle (discussions, pipeline status & diff snippets)
gh prloop pack owner/repo#123 --copy        # Copy canonical raw Markdown directly to system clipboard with token estimate
gh prloop pack owner/repo#123 --json        # Output structured JSON context bundle (including canonical Markdown)
gh prloop pack owner/repo#123 --diff | claude -p -
gh prloop pack --role reviewer owner/repo#123 | claude -p -  # Reviewer mode: PR description, diff & review checklist
gh prloop pack owner/repo#123 --file internal/server.go      # Focus diff on specific file(s)
gh prloop pack owner/repo#123 --diff --max-diff-lines=0      # Include full unfiltered-length diff
gh prloop pack owner/repo#123 --anchors=false                # Skip automatic file:line anchor diff snippets
gh prloop pack owner/repo#123 --raw                          # Force raw Markdown even in an interactive TTY
```
In an interactive terminal, `pack` (and `inbox --format md`) automatically renders styled headings, framed color diffs, and badges for human reading while keeping piped/redirected output (`| claude -p -`, `| pbcopy`) 100% pure canonical Markdown (pass `--raw` or `--no-color` to force raw output in a TTY).

With plain `pack --json`, check `state` first. `MERGED` and `CLOSED` take precedence over `bucket`, which is kept for compatibility. For open items, use `bucket` to triage and `pr.reviewDecision` to check the overall review decision.

An overall `CHANGES_REQUESTED` means the request is still active. The `Author comment after request` timestamp establishes timing only. Read the discussion and the current review to check for a reply, resolution, or approval. If GitHub omits the overall decision, individual change requests are review feedback. Check the PR's merge requirements to determine whether they block merging.

#### Compact pack JSON

```bash
gh prloop pack owner/repo#123 --json --compact
gh prloop pack 'group/project!123' --role reviewer --json --compact --file internal/server.go
```

Compact `pack` gives authors and reviewers status, CI diagnoses, up to 12 changed file paths, and up to eight feedback excerpts (240 characters each at most). The GitLab reviewer preview keeps the latest pending reply even in long discussions. Check `feedback[].unaddressed` to see which comments still need attention.

Add `--diff` or `--file` to include a diff and use `--max-diff-lines` to cap it. Use plain `--json` for the raw PR or MR data, canonical Markdown, and automatic anchor snippets. `--anchors=true` is incompatible with `--compact`. Use `--ci=false` to skip failure diagnoses or `--copy` to copy the compact JSON to the clipboard.

#### Pack a GitLab MR

```bash
gh prloop pack 'group/subgroup/project!123'                   # Follow up as the author
gh prloop pack --role reviewer 'group/subgroup/project!123'   # Prepare a review
gh prloop pack 'https://gitlab.com/group/subgroup/project/-/merge_requests/123' --json
gh prloop pack --platform gitlab
```

An MR reference or HTTPS MR URL on `gitlabHost` or a configured alias selects GitLab ahead of `defaultPlatform`. An explicit `--platform github` or `--platform gitlab` must match the reference.

Omit the reference and select GitLab with `--platform gitlab` or `defaultPlatform` to find the current branch's open MR. Use `auto` to select the platform from Git fetch remotes. Branch lookup supports a fork as `origin` and its target project as `upstream`. If several MRs match, pass the full MR reference or URL.

The full `--role reviewer` bundle includes the MR description, existing comments, both sides of unresolved discussions, and a filtered diff. In plain `--json`, `unaddressedFeedback` only lists feedback awaiting your response. If GitLab requests changes without a note, open the MR for details. Use `--diff=false` to skip the full diff or `--file` to inspect a generated file.

Pack uses the destination of a Markdown link, including relative and reference links. It attaches GitLab blob snippets only for the source branch in its own project or the exact head commit in the source or target project. Each discussion shows a given snippet once.

By default, the GitLab CI section shows the pipeline status and link when available and includes diagnostics for a failed pipeline. Use `--ci=false` to skip CI details. If GitLab omits diffs, Markdown lists up to five affected files and summarizes the rest. Plain GitLab `--json` includes all `warnings` and adds `"platform": "gitlab"` alongside the `pr` field.

### 4. Acknowledge non-blocking maintainer notes & known CI flakes locally
```bash
gh prloop ack owner/repo#123                 # Hide from ACTION_REQUIRED until new human activity arrives
gh prloop ack owner/repo#123 --note "Saturday merge" --until 3d  # Attach local note & auto-resurface after 3d
gh prloop ack owner/repo#123 --ci --note "upstream flake" --until 7d  # Snooze known CI failures for current head SHA + failing checks
gh prloop ack --ci --all-flakes --dry-run    # Preview PRs eligible for batch flake snoozing
gh prloop ack --ci --all-flakes --note "runner flake" --until 7d  # Snooze eligible PRs locally (skips regressions/unknowns)
gh prloop ack owner/repo#123 owner/repo#456  # Acknowledge multiple PRs in one command
gh prloop ack                                # Acknowledge current git branch's PR
gh prloop ack --list                         # List acknowledgments for the current account
gh prloop ack --undo owner/repo#123          # Restore one or more PRs to normal triage
gh prloop ack --platform github --clear      # Clear acknowledgments for the current GitHub account
```

On both platforms, `ack --ci --all-flakes` and its `--dry-run` preview only consider `CI_FAILED` and `APPROVED_CI_FAIL`.

For GitHub.com, `gh-prloop` stores acknowledgments, inbox cache, and snapshots locally under `<configDir>/github/<sha256(host:port)>/<numeric-user-id>/`. The host-and-port hash uses `github.com:443`, following the same rule as GitLab. Accounts and platforms share `<configDir>/config.json`. The CLI verifies the GitHub account online before reading cached data or running `ack`, including `--list`, `--undo`, and `--clear`.

On macOS, Linux and Windows, commands take turns updating the same acknowledgment or snapshot file. If a snapshot would exceed 4 MiB, the command reports an error and keeps the previous file. The GitHub author inbox keeps reviewer acknowledgments. Automatic cleanup only runs when `inbox --changes` or `watch` confirms a PR was merged or closed.

Merge conflicts stay visible. Plain `ack` leaves failing CI checks visible. On GitHub, `ack --ci` (including `--all-flakes`) binds to the current `headSHA` and failing check set and resurfaces on any new commit, new failing check, new human comment, or `--until` expiry. If GitHub returns only some checks, `--all-flakes` skips that PR (`checks_incomplete`).

#### Import legacy GitHub acknowledgments

```bash
gh prloop ack --platform github --import-legacy --dry-run
```

Records from the old `state.json` in the configuration root require an explicit import. The old file has no account information. If all records belong to the account in the preview, run the command it prints with `--confirm-account HOST/USER_ID`. A change of host or account stops the import. For scripts, use `--json` and the preview’s `host` and `userId`.

The import copies acknowledgment records with their notes, expiry times, and CI metadata. If the account already has a record for the same `owner/repo#number`, that record takes precedence. The original `state.json`, `inbox-cache.json`, and `snapshot.json` stay untouched. Later runs build fresh caches and baselines in the account directory.

#### Acknowledge GitLab MRs

```bash
gh prloop ack 'group/subgroup/project!123' --note "Waiting for merge train" --until 3d
gh prloop ack 'group/subgroup/project!123' 'group/subgroup/project!456'
gh prloop ack --platform gitlab                # Current branch's MR
gh prloop ack --platform gitlab --list --json  # Omit --json for text
gh prloop ack --undo 'group/subgroup/project!123'
gh prloop ack --platform gitlab --clear        # Clear for the current GitLab host and account
```

`ack` uses the same reference and branch lookup rules as `pack`, including HTTPS MR URLs on `gitlabHost` or a configured alias. Each batch must use references from a single platform.

New human feedback or `--until` expiry can bring an acknowledged MR back into the actionable queue. Plain `ack` handles non-blocking feedback. Formal change requests, re-review reminders after new commits, and merge conflicts stay visible. On either platform, use `--no-acks` with `inbox` or `watch` to ignore local acknowledgments.

GitLab acknowledgments, inbox cache, and snapshots live under `gitlab/` in the configuration directory, scoped by the API host (including its port) and numeric GitLab user ID. The CLI confirms the account with GitLab before using acknowledgments or cached data.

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

For specific MRs, diagnose the failures with `ci` and use `ack --ci` once you confirm that every failed job is a flake. `--all-flakes` requires every failed job to be classified as `LIKELY_EXTERNAL_OR_FLAKE`. Add `--dry-run` to preview the batch.

A snooze is tied to the head commit SHA and failed job IDs. Use `--until` to set its expiry and `--note` to add a local note.

GitLab stores CI acknowledgments in `ci/state.json` under the host and account directory. Combine `--ci` with `--list`, `--undo`, or `--clear` to manage just those records. `--no-acks` bypasses both feedback and CI acknowledgments.

### 5. Watch for incremental PR or MR changes (read-only background monitor)
```bash
gh prloop watch --interval 5m                 # Poll every 5m and print only new changes
gh prloop watch --interval 2m --notify        # Send macOS/Linux desktop notifications on changes
gh prloop watch --role reviewer --notify      # Monitor incoming review requests
gh prloop watch --interval 5m --count 1 --json  # Emit compact NDJSON delta lines for scripting
gh prloop watch --platform gitlab --role reviewer --notify
gh prloop watch --platform gitlab --count 2 --json
```

On both platforms, `watch` and manual `inbox --changes` use separate baselines. Restart `watch` after switching accounts. GitLab `watch` reads local acknowledgments and fetches live data on every poll. Watches with different roles, projects, or `--bucket` filters keep separate baselines. Use `--count` to bound the run or `--json` for newline-delimited baseline and change events.

### 6. Contributor stats, setup wizard & environment health check (`stats` / `init` / `doctor`)
```bash
gh prloop stats
gh prloop stats --json
gh prloop init                              # Interactive wizard to create ~/.config/gh-prloop/config.json
gh prloop init --yes --force --lang en      # Non-interactive defaults (overwrite existing config.json)
gh prloop doctor                            # Check token source, GraphQL/REST quotas, config.json & state.json
gh prloop doctor --json
gh prloop stats --platform gitlab --json
gh prloop doctor --platform gitlab --json
gh prloop init --platform gitlab
```

GitLab `stats` counts MRs you authored. Merge rate is `merged / (merged + closed)`. The project ranking uses up to 100 merged MRs, ordered by most recent update. Pull Shark progress is specific to GitHub.

GitLab `doctor` runs read-only checks for the current account and configured host. `init --platform` saves the selected `defaultPlatform`. Interactive `init --platform gitlab` prompts for `gitlabHost` and `gitlabRemoteHosts`.

### 7. Shell completions (`zsh` / `bash` / `fish`) & bilingual `--help`
Generate zero-dependency tab completion scripts (supporting subcommands, flags, enum values like `--platform` / `--bucket` / `--role` / `--lang` / `--format`, and both `gh prloop` and standalone `gh-prloop`):
```bash
eval "$(gh prloop completion zsh)"        # Add to ~/.zshrc
source <(gh prloop completion bash)       # Add to ~/.bashrc (Bash 3.2+ compatible)
gh prloop completion fish | source        # Or save to ~/.config/fish/completions/gh-prloop.fish
```

Every subcommand includes a bilingual help panel with aligned flags and examples:
```bash
gh prloop inbox --help
gh prloop ci --help --lang zh
gh prloop help pack --lang zh
```

Run `gh prloop <command> --help` to see all flags (`--lang`, `--platform`, `--role`, `--group-by`, `--sort`, `--stale`, `--exclude-repo`, `--format`, `--raw`, `--copy`, `--no-color`, `--verbose`, `--changes`, `--no-acks`, `--no-drafts`, `--bucket`, `--cache`, `--include-bots`, `--ignore-bots`, `--ci=false`, `--anchors=false`, `--file`, `--max-diff-lines`, `--rerun-flakes`, `--all-flakes`, `--dry-run`, `--note`, `--until`, `--yes`, `--force`, `--interval`, `--count`, `--notify`, etc.).

### Language selection (`en` / `zh` / `auto`)
Switch terminal output between English (default) and Simplified Chinese using `--lang`, the `GH_PRLOOP_LANG` environment variable, or `"lang"` in `config.json` (priority: `--lang` > `GH_PRLOOP_LANG` > `config.json` > `en`):
```bash
gh prloop --lang zh                        # Chinese inbox dashboard
gh prloop ci --failed --summary --lang zh  # Chinese CI root-cause summary
gh prloop stats --lang auto                # Detect from LC_ALL / LC_MESSAGES / LANG
```

### Optional configuration (`~/.config/gh-prloop/config.json`)
Set persistent defaults (overridden by CLI flags and configurable via `GH_PRLOOP_CONFIG_DIR` or `XDG_CONFIG_HOME`):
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

---

## Use with Coding Agents (Official Skill)

Ask “Did my change merge?”, “Which comments need a fix?” or “Why did these checks fail?” You can start with a project name, branch or link. The Skill guides your assistant to use `status` for a single change and compact JSON for queues, feedback and failed checks on GitHub and GitLab.

Install with the Agent Skills CLI:
```bash
npx skills add 751836594/gh-prloop
```

Or copy [skills/gh-prloop/SKILL.md](skills/gh-prloop/SKILL.md) manually into your agent's skills directory (for example `~/.agents/skills/gh-prloop/SKILL.md` or `~/.claude/skills/gh-prloop/SKILL.md`).

---

## How `gh-prloop` Compares

`gh-prloop` is designed to complement `gh pr` and `gh-dash` rather than replace an interactive GitHub TUI dashboard:

| Capability | `gh-prloop` | `gh-dash` | `gh pr status` |
| --- | --- | --- | --- |
| Primary workflow | Post-PR follow-up triage, CI diagnosis & agent handoff | Interactive TUI dashboard for PRs & issues | Quick built-in status summary for current repo |
| Automated bot noise filtering | Built-in (`__typename`, bot suffixes, known bots, `--ignore-bots`) | Manual query filters | None |
| Timeline-aware `ACTION_REQUIRED` vs `AWAITING_RE_REVIEW` | Yes (uses commit, comment, and local `ack` timing) | No | No |
| `APPROVED_CI_FAIL` protection | Yes (separated from `CI_FAILED`) | Shows status columns | Shows review & checks separately |
| CI log error extraction & flake vs regression diagnosis | Yes (`gh prloop ci`) | Opens/views check status | `gh pr checks` / `gh run view --log-failed` |
| Coding-agent Markdown packer (`diffHunk` + filtered `--diff`) | Yes (`gh prloop pack`) + official Agent Skill | No | No |
| Interactive TUI browsing & PR actions | No (read-only CLI / JSON output) | Yes | CLI subcommands (`gh pr ...`) |

---

## FAQ

### How does `gh-prloop` filter automated bot comments (CodeRabbit, Codecov, Greptile, Copilot, etc.)?
`gh-prloop` inspects each author's GraphQL `__typename` (`Bot` / `Mannequin`), checks common bot login suffixes (`[bot]`, `-bot`, `_bot`), and matches a built-in list of automated reviewers and CI bots (including CodeRabbit, Codecov, Greptile, Copilot, Dependabot, Renovate, SonarCloud, and Vercel). You can add custom bot accounts with `--ignore-bots` or persistently via `ignoreBots` in `~/.config/gh-prloop/config.json`, or disable filtering with `--include-bots`.

### Why is `APPROVED_CI_FAIL` separated from `CI_FAILED`?
Many repositories dismiss existing review approvals when you push a new commit. If an already-approved PR turns red because of a transient CI flake (rate limit, runner timeout, upstream failure), blindly rebasing or pushing a no-op commit can cost you your approval. `gh-prloop` flags these PRs in `APPROVED_CI_FAIL` so you can run `gh prloop ci [PR]` first and distinguish `LIKELY_EXTERNAL_OR_FLAKE` from `LIKELY_PR_REGRESSION`.

### How do I feed PR review feedback and failing CI logs to Claude Code, Codex, Antigravity, or Cursor?
Pipe `gh prloop pack` into your CLI agent or clipboard. Omit the reference to look up the current branch on the selected platform.
```bash
gh prloop pack | claude -p -
gh prloop pack owner/repo#123 --diff | pbcopy
```
By default, `pack` excludes bot chatter and includes available inline diff snippets for unaddressed review threads. It includes CI failure diagnostics for both GitHub PRs and GitLab MRs. Passing `--diff` skips noisy lockfiles and generated files (`go.sum`, `package-lock.json`, `*.pb.go`, etc.) and caps output to `--max-diff-lines` (default `400`, `0` for unlimited). You can also install the official Agent Skill with `npx skills add 751836594/gh-prloop`.

### Does `gh-prloop` write to GitHub or GitLab?
Review data is read-only on both platforms. The only remote write is an explicit `gh prloop ci --rerun-flakes` to rerun GitHub Actions jobs classified as `LIKELY_EXTERNAL_OR_FLAKE`. Use `--dry-run` to preview, and follow the job link if GitHub returns HTTP 403. Acknowledgments, inbox cache, and queue snapshots are saved locally.

### How do I silence non-blocking maintainer comments or known CI flakes without replying on GitHub?
Run `gh prloop ack owner/repo#123` (or batch multiple PRs: `gh prloop ack owner/repo#123 owner/repo#456`) for non-blocking comments, or `gh prloop ack owner/repo#123 --ci --note "upstream flake" --until 7d` for confirmed external CI flakes. Comment acks resurface as soon as newer human activity arrives; `--ci` acks bind to the current `headSHA` and failing check names, waking up automatically on any new commit, new failing check, new comment, or expiry. Local acknowledgments never suppress `CONFLICTING`, and can be reversed with `gh prloop ack --undo` or bypassed with `gh prloop inbox --no-acks`.

---

## Contributing, Standards & Security

- [CONTRIBUTING.md](CONTRIBUTING.md) — workflow, PR rules, and AI-assisted contribution guidelines.
- [docs/CODE_STYLE.md](docs/CODE_STYLE.md) & [docs/DOCS_STYLE.md](docs/DOCS_STYLE.md) — Go coding conventions, `.golangci.yml`, bilingual doc sync, and changelog rules.
- [AGENTS.md](AGENTS.md) — instructions for coding agents working on this repo.
- [CHANGELOG.md](CHANGELOG.md), [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md), and [SECURITY.md](SECURITY.md).

## License

[MIT](LICENSE)
