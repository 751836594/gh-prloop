# ![gh-prloop](docs/banner.svg)

[简体中文](README_CN.md) · [AI assistant](#use-an-ai-assistant) · [Install](#install) · [CLI](#usage) · [Roadmap](ROADMAP.md)

**Know what changed. Know what’s next.**

`gh-prloop` is a local tool for following code reviews and checks on GitHub and GitLab. Ask your AI assistant in your own words or use the terminal directly. Read-only by default.

![An assistant follows a customer page from a request for an extra export column through a shared login timeout to merge. Deployment is still unconfirmed.](docs/demo.svg)

- **Know whose turn it is.** Filter out bots and see which comments need a reply and which changes are waiting for another review.
- **Spot shared failures.** Three changes hit the same login timeout? Check what they share before editing your code.
- **Give your assistant less to read.** With the [official Skill](skills/gh-prloop/SKILL.md), your assistant checks status for “Did it merge?” and fetches code only when needed.

<details>
<summary>Example conversation and commands</summary>

This example uses fictional projects on GitHub and GitLab. Replace `team/crm#128` with your own pull request.

**What needs my attention today?** Mira asked for a change to the customer page on GitHub. You also have a review request on GitLab.

```bash
gh prloop inbox --unified --json --compact
```

**What should I change?** Mira asked for the date each customer was added. Include it in the export.

```bash
gh prloop pack team/crm#128 --json --compact --ci=false
```

**Did my change break the tests?** Two other changes hit the same login timeout. The cause is still unclear.

```bash
gh prloop ci --failed --json --compact
```

**What happened after the fix?** Lin merged it at 10:42 UTC. Check the deployment records to see if it’s live.

```bash
gh prloop status team/crm#128 --json
```

</details>

[![CI](https://github.com/junwen-lu/gh-prloop/actions/workflows/ci.yml/badge.svg)](https://github.com/junwen-lu/gh-prloop/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/junwen-lu/gh-prloop)](https://github.com/junwen-lu/gh-prloop/releases/latest)
[![License: MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

<a name="use-with-coding-agents-official-skill"></a>

## Use an AI assistant

Open your project in Codex, Claude Code or another assistant that can run local commands. Paste this request with a project link if needed.

> Install the CLI and official Skill from `junwen-lu/gh-prloop`. Use my current project and existing sign-in. Ask me first if the project, host or account is unclear. After setup, use read-only queries to show me what needs my attention and why. Include links.

Try “Who needs my review?” or “Why did the checks fail?” For a specific change, share a feature name, branch or link.

**For agents** · Check permissions and scope in [SKILL.md](skills/gh-prloop/SKILL.md). Start with `status REF --json` for one known change. Use `--json --compact` with `inbox`, `pack` or `ci`. Stop when the evidence answers the question.

<details>
<summary>Install the Skill manually</summary>

[Install the CLI and sign in](#install) first. The Skill guides your assistant in using the CLI.

```bash
npx skills add junwen-lu/gh-prloop
```

Or copy [SKILL.md](skills/gh-prloop/SKILL.md) to `~/.agents/skills/gh-prloop/` or `~/.claude/skills/gh-prloop/`.

</details>

## Install

Choose one method. Both work with GitHub and GitLab. Replace `gh prloop` with `gh-prloop` in the examples if you install the standalone CLI.

### GitHub CLI extension

If you use the [GitHub CLI](https://cli.github.com/), install the extension.

```bash
gh extension install junwen-lu/gh-prloop
```

### Standalone CLI

Install with Homebrew on macOS or Linux, including shell completions.

```bash
brew install junwen-lu/tap/gh-prloop
```

Or build from source with Go.

```bash
go install github.com/junwen-lu/gh-prloop@latest
```

### GitHub

Use your `gh` login (`gh auth login`), `GH_TOKEN` or `GITHUB_TOKEN`.

```bash
gh prloop inbox --platform github
```

### GitLab

Use your `glab` login for the target host or `GITLAB_TOKEN`. GitLab defaults to `gitlab.com`.

**For self-managed GitLab**, confirm the host before your first query. Run the interactive setup if needed. It saves the host and sets GitLab as your default platform locally.

```bash
gh prloop init --platform gitlab
```

Then check your GitLab inbox.

```bash
gh prloop inbox --platform gitlab
```

## Where we’re headed

Anyone should be able to follow a change from review to merge. `gh-prloop` provides the evidence, your assistant explains it, and **you decide what to do**.

We plan to show what changed in the code and discussions since your last review. See the [roadmap](ROADMAP.md).

## Usage

Inside a repository, `--platform auto` uses your Git remotes. With no reference or platform setting, the default is GitHub.

```bash
gh prloop status --platform auto
gh prloop inbox --platform auto --role reviewer
gh prloop ci --platform auto --failed --summary
```

Use `gh prloop inbox --unified` to see your open changes and current review requests across GitHub and GitLab.

“What changed since I last checked my inbox?” Run `gh prloop inbox --changes` to save a local baseline. Each later run compares against the previous `--changes` snapshot for that inbox.

The Go core has no third-party dependencies and makes no model calls. Local state is separate by platform, host and account. `gh-prloop` writes to the remote only when you explicitly request a rerun of eligible GitHub Actions jobs.

<details>
<summary><a name="check-one-pr-or-mr"></a><a name="status"></a><strong>status</strong> · Did it merge? View the review timeline.</summary>

```bash
gh prloop status                              # Current branch
gh prloop status owner/repo#123 --json
gh prloop status owner/repo#123 --role reviewer --timeline --json
gh prloop status 'group/project!42' --timeline --json
```

Pass a reference or a link to GitHub.com or your configured GitLab host to check an open, merged or closed change outside a checkout. With no reference, `--platform auto` selects the platform from Git remotes. A missing branch match does not establish that a change was merged.

`--json` returns a compact, versioned response including `author`. Read `items[0].state` first. `reviewDecision` is the overall decision and `effectiveReview` accounts for the available review records and bot filter. The default query skips discussions, files, diffs, CI logs and local acknowledgments. It omits `bucket` and may omit `nextAction` when the evidence is insufficient.

On open changes, `changesRequestedAt` records the latest dated, active request for changes. An individual GitHub reviewer can request changes even when `reviewDecision` is empty.

Add `--timeline` for up to eight events in chronological order, prioritizing current decisions, pending feedback and recent author activity. Open changes include an author-side `bucket` by default, or pass `--role reviewer` to evaluate `bucket` and `nextAction` from your reviewer perspective. Match replies by `discussionId` when available. Two threads can share a `line`. Check `resolved`, `outdated` and the optional `diffSide`. An `author_comment` alone cannot establish resolution. See `warnings` for incomplete history, missing timestamps or unreadable configuration (`config_unavailable`) and `truncated` for excerpts longer than 240 characters.

</details>

<details>
<summary><a name="1-triage-your-open-pr--mr-inbox-github--gitlab"></a><a name="inbox"></a><strong>inbox</strong> · What needs my attention?</summary>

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

── ● ACTION_REQUIRED (1)  check whether the feedback needs a response ──────────────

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
- `ACTION_REQUIRED` — As an author, check new human feedback after your latest commit or reply. As a reviewer, check a review or re-review request.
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

For a single GitHub or GitLab queue, `--compact` with `--json` or `--format json` returns a single-line object. Plain `--json` returns the full array.

- `schemaVersion` is `1`. `platform`, `host`, and `viewer` identify the inbox.
- `checkedScope` reports the role, filters, number fetched (`fetched`), number left after local scope filters (`matched`), and number shown (`returned`). `repoExclusions` and `customBotFilter` are true when their rules are active. The lists stay local.
- `bucketCounts` counts all seven buckets after local filtering, before selecting which buckets to show.
- `items` follows the text view. The default buckets are `ACTION_REQUIRED`, `CONFLICTING`, `CI_FAILED`, and `APPROVED_CI_FAIL`. Use `--all` or select buckets with `--bucket`. Entries include status and available failing check names.
- `feedbackCount` counts feedback since the last relevant activity and is omitted at zero. `latestFeedback` shows one excerpt. If the count exceeds one or `truncated` is true, read `unaddressedFeedback` in full JSON before deciding who acts next.
- Inline feedback includes `outdated` and, when available, `diffSide` (`old` or `new`). Check the current diff before acting on an old or outdated line.
- `limitations` describes coverage. The reviewer inbox only lists current review requests.
- Check `warnings` for unreadable configuration (`config_unavailable`), unavailable local acknowledgments (`ack_state_unavailable`), or an unverified CI acknowledgment (`ci_ack_unverified`).

Use `--match <text>` in any inbox format to match a substring of the project path, full reference, title, or source branch, ignoring case. It searches the entries fetched within `--limit`. Add `--all` to search across buckets. Neither `--match` nor `--compact` can be combined with `--changes`.

#### Unified inbox

```bash
gh prloop inbox --unified
gh prloop inbox --unified --format md
gh prloop inbox --unified --json
gh prloop inbox --unified --json --compact
gh prloop inbox --unified --platform gitlab --role reviewer --repo group/subgroup/project
```

`--unified` uses your current accounts on GitHub.com and the configured GitLab host (`gitlabHost`, default `gitlab.com`). It queries both your open changes and current review requests, ignoring `defaultPlatform`. Pass `--platform github` or `--platform gitlab` to select one platform, or `--platform auto` to select one from your Git remotes. Pass `--role author` or `--role reviewer` to select one role. Use `--repo` with an explicit `--platform`.

The usual filters apply. `--limit` applies to each platform and role. The unified inbox shows the same four attention buckets by default. Use `--all` to include all buckets or `--bucket` to pick specific ones. Use a single queue for `--changes`, `--group-by repo`, or `--verbose`.

`--json` returns an object with `schemaVersion` set to `1`. Add `--compact` for a concise single line.

- `sources` describes each query by `platform`, `host` and `role`. Check its `viewer`, `checkedScope`, `warnings` and `limitations` where available.
- `items` lists each change once per `platform`, `host` and `ref`. A match in either queue keeps both roles when available. Each entry in `roles` includes the `role`, `bucket`, `reason` and `nextAction`. Each source counts its own bucket matches in `checkedScope.returned`.
- Each item includes `state` and the platform's `reviewDecision`, which can be empty. Each role includes `effectiveReview` when it differs from that decision, plus `changesRequestedAt` and `authorCommentAt` when available. A later author comment alone cannot establish that a request was addressed.
- Full JSON includes the underlying `pr` and each role's `unaddressedFeedback`. Compact JSON keeps the latest feedback excerpt and count per role.

The CLI flags new feedback. The [Skill](skills/gh-prloop/SKILL.md) guides the assistant to separate requests for edits, replies or reviews from confirmations and work others have taken over. For example, a maintainer who verified the fix and will merge it owns the next step. Conflicts and failed checks still need attention.

If a source fails, the command keeps the other results and exits with code 1. In JSON, check `sources[].error` for failed queries. Invalid arguments exit with code 2.

The [offline benchmark](docs/USAGE_BENCHMARK.md) compares the returned tasks, CLI calls and output sizes for three inbox questions.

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

</details>

<details>
<summary><a name="2-diagnose-failing-ci-jobs-on-github-and-gitlab"></a><a name="ci"></a><strong>ci</strong> · Why did these checks fail?</summary>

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

</details>

<details>
<summary><a name="3-pack-clean-follow-up--review-context-for-your-coding-agent-github--gitlab"></a><a name="pack"></a><strong>pack</strong> · Show the feedback next to the code.</summary>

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

</details>

<details>
<summary><a name="4-acknowledge-non-blocking-maintainer-notes--known-ci-flakes-locally"></a><a name="ack"></a><strong>ack</strong> · Snooze feedback and known failures locally.</summary>

```bash
gh prloop ack owner/repo#123                 # Hide from ACTION_REQUIRED until new human activity arrives
gh prloop ack owner/repo#123 --note "Saturday merge" --until 3d  # Attach local note & auto-resurface after 3d
gh prloop ack owner/repo#123 --ci --note "upstream flake" --until 7d  # Snooze the current failed jobs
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

Merge conflicts stay visible. Plain `ack` leaves failing CI checks visible. On GitHub, `ack --ci` (including `--all-flakes`) matches the commit, failed check names and available job IDs. A failed retry with a new job ID resurfaces even on the same commit with the same check name. New commits, new failures, new human comments and `--until` expiry also bring reminders back.

Checks without a job ID still match by commit and name. An older name-only acknowledgment cannot silence a job with a known ID. If GitHub returns only some checks, `--all-flakes` skips that PR (`checks_incomplete`).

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

</details>

<details>
<summary><a name="5-watch-for-incremental-pr-or-mr-changes-read-only-background-monitor"></a><a name="watch"></a><strong>watch</strong> · Notify me when something changes.</summary>

```bash
gh prloop watch --interval 5m                 # Poll every 5m and print only new changes
gh prloop watch --interval 2m --notify        # Send macOS/Linux desktop notifications on changes
gh prloop watch --role reviewer --notify      # Monitor incoming review requests
gh prloop watch --interval 5m --count 1 --json  # Emit compact NDJSON delta lines for scripting
gh prloop watch --platform gitlab --role reviewer --notify
gh prloop watch --platform gitlab --count 2 --json
```

On both platforms, `watch` and manual `inbox --changes` use separate baselines. Restart `watch` after switching accounts. GitLab `watch` reads local acknowledgments and fetches live data on every poll. Watches with different roles, projects, or `--bucket` filters keep separate baselines. Use `--count` to bound the run or `--json` for newline-delimited baseline and change events.

</details>

<details>
<summary><a name="6-contributor-stats-setup-wizard--environment-health-check-stats--init--doctor"></a><a name="stats"></a><strong>stats · init · doctor</strong> · View activity, set up an account, or check access.</summary>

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

</details>

<details>
<summary><a name="7-shell-completions-zsh--bash--fish--bilingual---help"></a><a name="completion"></a><strong>completion</strong> · Shell completions and help</summary>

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

</details>

<details>
<summary><strong>--lang</strong> · Language settings</summary>

Switch terminal output between English (default) and Simplified Chinese using `--lang`, the `GH_PRLOOP_LANG` environment variable, or `"lang"` in `config.json` (priority: `--lang` > `GH_PRLOOP_LANG` > `config.json` > `en`):
```bash
gh prloop --lang zh                        # Chinese inbox dashboard
gh prloop ci --failed --summary --lang zh  # Chinese CI root-cause summary
gh prloop stats --lang auto                # Detect from LC_ALL / LC_MESSAGES / LANG
```

</details>

<details>
<summary><strong>config.json</strong> · Defaults, filters, and self-managed hosts</summary>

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

- Set `defaultPlatform` to `github` (default), `gitlab`, or `auto` for single-queue `inbox`, `watch`, `stats`, `doctor`, and reference-free `status`, `ci`, `pack`, and `ack`. Use `--platform github|gitlab|auto` to override it. Without a reference, `auto` uses Git fetch remotes. If no remote matches or both platforms match, pass `--platform github` or `--platform gitlab`.
- `gitlabHost` sets the GitLab API host as `host[:port]` without a scheme. It defaults to `gitlab.com`. GitLab API requests use this host and its credentials.
- `gitlabRemoteHosts` lists optional aliases for Git fetch remotes and HTTPS MR URLs, for example `["gitlab-mirror.example.com"]`. HTTPS must match the configured host and port (default 443). SSH can use a different port.

</details>

<details>
<summary><a name="platform-support"></a>Platform Support</summary>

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

</details>

## FAQ

<details>
<summary>How are bot comments filtered?</summary>

`gh-prloop` inspects each author's GraphQL `__typename` (`Bot` / `Mannequin`), checks common bot login suffixes (`[bot]`, `-bot`, `_bot`), and matches a built-in list of automated reviewers and CI bots (including CodeRabbit, Codecov, Greptile, Copilot, Dependabot, Renovate, SonarCloud, and Vercel). You can add custom bot accounts with `--ignore-bots` or persistently via `ignoreBots` in `~/.config/gh-prloop/config.json`, or disable filtering with `--include-bots`.

</details>

<details>
<summary>Why flag failing checks separately after approval?</summary>

Many repositories dismiss existing review approvals when you push a new commit. If an already-approved PR turns red because of a transient CI flake (rate limit, runner timeout, upstream failure), blindly rebasing or pushing a no-op commit can cost you your approval. `gh-prloop` flags these PRs in `APPROVED_CI_FAIL` so you can run `gh prloop ci [PR]` first and distinguish `LIKELY_EXTERNAL_OR_FLAKE` from `LIKELY_PR_REGRESSION`.

</details>

<details>
<summary>How do I share feedback and error logs with an assistant?</summary>

Pipe `gh prloop pack` into your CLI agent or clipboard. Omit the reference to look up the current branch on the selected platform.
```bash
gh prloop pack | claude -p -
gh prloop pack owner/repo#123 --diff | pbcopy
```
By default, `pack` excludes bot chatter and includes available inline diff snippets for unaddressed review threads. It includes CI failure diagnostics for both GitHub PRs and GitLab MRs. Passing `--diff` skips noisy lockfiles and generated files (`go.sum`, `package-lock.json`, `*.pb.go`, etc.) and caps output to `--max-diff-lines` (default `400`, `0` for unlimited). You can also install the official Agent Skill with `npx skills add junwen-lu/gh-prloop`.

</details>

<details>
<summary>Which commands can write to GitHub or GitLab?</summary>

Review data is read-only on both platforms. The only remote write is an explicit `gh prloop ci --rerun-flakes` to rerun GitHub Actions jobs classified as `LIKELY_EXTERNAL_OR_FLAKE`. Use `--dry-run` to preview, and follow the job link if GitHub returns HTTP 403. Acknowledgments, inbox cache, and queue snapshots are saved locally.

</details>

<details>
<summary>How do I snooze a reminder and bring it back?</summary>

Use `gh prloop ack owner/repo#123` for non-blocking comments or `gh prloop ack owner/repo#123 --ci --note "upstream flake" --until 7d` for confirmed CI flakes. New human activity or a failed retry with a new job ID brings the PR back. Conflicts stay visible. Undo with `gh prloop ack --undo owner/repo#123` or temporarily ignore acknowledgments with `gh prloop inbox --no-acks`.

</details>

## Contributing, Standards & Security

- [CONTRIBUTING.md](CONTRIBUTING.md) — workflow, PR rules, and AI-assisted contribution guidelines.
- [docs/CODE_STYLE.md](docs/CODE_STYLE.md) & [docs/DOCS_STYLE.md](docs/DOCS_STYLE.md) — Go coding conventions, `.golangci.yml`, bilingual doc sync, and changelog rules.
- [AGENTS.md](AGENTS.md) — instructions for coding agents working on this repo.
- [CHANGELOG.md](CHANGELOG.md), [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md), and [SECURITY.md](SECURITY.md).
- Brand assets · [Logo](docs/logo.svg) · [Banner](docs/banner.svg) · [Demo](docs/demo.svg)

## License

[MIT](LICENSE)
