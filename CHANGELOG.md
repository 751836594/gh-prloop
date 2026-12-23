# Changelog

All notable changes to `gh-prloop` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.12.0] - 2026-12-23

### Added

- Use `inbox --unified` to see your changes and review requests across GitHub and GitLab in one list, with reasons per role and partial results when a source fails.
- Use `status --role reviewer --timeline` to see the current account's review bucket and next action. `status --json` now includes the change author (`author`) in either role. [#74](https://github.com/junwen-lu/gh-prloop/pull/74)

### Changed

- Use `github.com/junwen-lu/gh-prloop` as the Go module path and `gh extension install junwen-lu/gh-prloop` for new extension installs. [#73](https://github.com/junwen-lu/gh-prloop/pull/73)
- Guide the Skill to check full comments when needed and distinguish requests for action from confirmations and handoffs.

### Fixed

- Show failed GitHub Actions retries with new job IDs after `ack --ci` or `ack --ci --all-flakes`, even when the commit and check name are unchanged.
- Preserve change state, platform review decisions and per-role review evidence in both unified inbox JSON formats.

## [0.11.1] - 2026-12-23

### Fixed

- Report CI failures on GitHub PRs and GitLab MRs in `ACTION_REQUIRED` or `CONFLICTING` with the default read-only `ci --failed` scan.
- Recheck GitHub candidates before fetching logs in all read-only `ci --failed` formats. Reject empty `--bucket` filters.
- Warn about CI failures without check details in terminal output and `--summary`.

## [0.11.0] - 2026-12-23

### Added

- Check one GitHub PR or GitLab MR with `status`. Use `--json` for concise lifecycle, review and CI details, and `--timeline` for recent feedback and commits.
- Use `inbox --json --compact` for a single-line, versioned GitHub or GitLab summary with filter and bucket counts, recent feedback, and warnings. Plain `--json` returns the full array.
- Use `inbox --match <substring>` to find a PR or MR by project path, full reference, title, or source branch within the fetched inbox.
- Add single-line `--json --compact` output to `pack` for status, files, and feedback, and to `ci` for review progress and grouped CI diagnoses.
- To keep GitHub acknowledgments after upgrading, preview them with `gh prloop ack --platform github --import-legacy --dry-run`. Only import if all records belong to the displayed account. The original files and existing account entries stay intact.

### Changed

- Organize the official Skill around everyday questions. Start with `status` or compact JSON and fetch discussions, diffs and logs only as needed.
- Isolate GitHub.com acknowledgments, cache, and snapshots by numeric account ID. GitHub `ack` now verifies the account online, including for `--list`, `--undo`, and `--clear`. `watch` keeps a separate baseline from manual `inbox --changes`.

### Fixed

- Serialize updates to each acknowledgment and snapshot file. Preserve the previous snapshot if an update would exceed 4 MiB.
- Stop treating a GitHub reviewer's earlier change request as pending after they approve. Include discussion IDs when available so replies to separate threads on the same line stay distinct.
- Skip GitHub PRs with incomplete check lists in `ack --ci --all-flakes`.
- Keep reviewer acknowledgments when a PR is absent from the GitHub author inbox. Only remove records for confirmed merges and closures.
- Check GitHub cache and snapshot files in `doctor`. Report snapshot write failures in `inbox --changes` and `watch`.
- Avoid inferring a CI flake from an incomplete file list. Keep GitLab pack links in sync with the diagnosed pipeline.
- Exclude command-only inline comments such as `/retest` from review feedback.
- Reject PR links to unsupported hosts or ports before contacting GitHub.com.
- Pack reports `MERGED` and `CLOSED` consistently for PRs and MRs in JSON and Markdown. JSON retains the original `bucket` for compatibility.
- Pack reports the time of an author comment after a recorded change request. On GitHub, it can show an individual change request as feedback when the overall review decision is missing.

## [0.10.0] - 2026-12-22

### Added

- Acknowledge GitLab MR feedback locally with `ack` and monitor changes to the author or reviewer queue with `watch`. Select the platform with `--platform` or `defaultPlatform`.
- Compare GitLab inbox snapshots with `--changes` and opt in to caching with `--cache`. GitLab acknowledgments, caches, and snapshots are isolated by API host and account.
- Diagnose GitLab pipeline failures with `ci` for specific MRs, the current branch, or the open failed-CI queue. Include failure diagnostics in `pack` by default.
- Snooze known GitLab CI flakes locally with `ack --ci`. Single and batch acknowledgments match the head commit SHA and failed job IDs and use a separate `ci/state.json`.
- Use `--platform github|gitlab|auto` with `ci`, `stats`, `doctor`, and `init`, with completion for Bash, Zsh, and Fish. GitLab supports authored MR statistics, current account verification, and interactive host and alias setup.

### Fixed

- Redact credential-bearing URLs, GitHub tokens, and common access keys from GitLab CI excerpts before rendering diagnostics or packs.
- Recheck cached GitLab failures, use the MR diff when file statistics are missing, and count distinct jobs with the same name.
- Show the active GitLab CI acknowledgment note in the inbox and reject linked acknowledgment paths that could affect another account.
- Prevent `inbox` and `watch` from falling back to GitHub and pruning local acknowledgments when the configuration cannot be read. Pass `--platform github` to select GitHub explicitly.
- Keep separate GitLab `watch` baselines so concurrent watches with different roles, projects, or bucket filters cannot overwrite each other.
- Keep merge conflicts visible to GitLab reviewers after approval and report new author replies while CI or conflicts block an MR.

## [0.9.0] - 2026-12-22

### Added

- Triage GitLab merge requests with `gh prloop inbox --platform gitlab`. Add `--role reviewer` to see incoming review requests. The inbox tracks overview feedback and individual discussions separately and flags new commits after a review.
- Pack an MR with `gh prloop pack 'group/project!123'`, an HTTPS MR URL, or the current branch. Reviewer packs include both sides of open discussions, a filtered diff, and pipeline status when available. Markdown summarizes omitted diffs and JSON retains all warnings.
- Use GitLab.com or set `gitlabHost` for a self-managed instance. Authenticate with `GITLAB_TOKEN` or an existing `glab` login. GitHub remains the default. Choose `--platform auto` to detect the platform from Git remotes.

### Fixed

- Prefer an exact file path when attaching diff snippets to review comments. Skip ambiguous filenames so a comment cannot pick up code from the wrong file.

## [0.8.0] - 2026-12-21

### Added
- Add `--group-by repo` (`bucket|repo`) to `gh prloop inbox` (supporting both terminal and `--format md` output, `--sort stars|age|updated`, and per-repo bucket counts) so repositories with multiple open PRs can be reviewed together at a glance.
- Add batch CI flake snoozing via `gh prloop ack --ci --all-flakes` (with `--dry-run`, `--repo`, `--limit`, `--note`, `--until`, and `--json`), concurrently diagnosing open failing PRs and locally snoozing only those where every failing check is `LIKELY_EXTERNAL_OR_FLAKE` while explicitly reporting skipped regression/unknown PRs.
- Add `gh prloop init` (`--lang`, `--yes`, `--force`, `--no-color`) to interactively or non-interactively generate and validate `~/.config/gh-prloop/config.json` with atomic writes.

### Fixed
- Preserve interactive TTY terminal width detection in `render.NewStyleFor` even when `--no-color`, `NO_COLOR=1`, or `TERM=dumb` disables ANSI colors, and adapt `ci --failed --summary` header widths to narrow terminals.

## [0.7.1] - 2026-12-21

### Fixed
- Report `"No PRs matched the active filters."` / `"没有符合当前筛选条件的 PR。"` instead of `"No open pull requests found."` when `--stale`, `--exclude-repo`, or `--no-drafts` filters out all fetched open PRs.
- Render compact star badges without an internal space (`★10.7k`) so `inbox --sort stars --format md` never splits the star symbol and count across wrapped lines.
- Shrink `HeaderCardLines` and section divider base widths automatically on narrow terminals (e.g. 80 columns) so borders do not wrap, and move the default `config.json` path onto a sub-line in `gh prloop doctor`.

## [0.7.0] - 2026-12-21

### Added
- Add `gh prloop doctor` (`--lang`, `--json`, `--no-color`) to inspect authentication source (without ever exposing secrets), GitHub GraphQL/REST rate limits, `config.json` validity, active/CI/expired local ack counts, and local state/cache footprint.
- Include GitHub review/comment database IDs and permalinks in `gh prloop pack` feedback entries, and add `--copy` (zero-dependency cross-platform clipboard copy with byte/token summary) and `--json` (structured bundle including canonical Markdown) to `pack`.
- Add `--sort updated|stars|age`, `--exclude-repo` (exact `owner/repo` or `owner/*` wildcards, merged with persistent `ignoreRepos` in `config.json`), and `--stale <duration>` (e.g. `14d`, `2w`, `72h`) to `gh prloop inbox` (and honor `ignoreRepos` in `watch`).
- Add smart CI flake snoozing via `gh prloop ack --ci` (optionally with `--note` and `--until`), recording the PR's current `headSHA` and failing check set locally in `state.json` so confirmed external `CI_FAILED` / `APPROVED_CI_FAIL` flakes stay out of `inbox` and `watch` until a new commit, a new failing check, a new human comment, or `--until` expiry wakes them automatically.

## [0.6.2] - 2026-12-21

### Fixed
- Recognize `MERGED` and `CLOSED` PR states in `gh prloop pack` (both `author` and `reviewer` roles) and `gh prloop ci` — showing `MERGED`/`CLOSED` badges, omitting misleading `mergeable=UNKNOWN` / `ACTION_REQUIRED` push recommendations, surfacing post-commit maintainer notes under `## Recent Human Comments`, and skipping `--rerun-flakes` on already-merged or closed PRs.
- Add adaptive terminal width detection (`TIOCGWINSZ` / `COLUMNS`) and ANSI-aware word wrapping with hanging indentation for prose paragraphs, blockquotes (`│ `), bullets, and ordered lists in TTY Markdown output (`pack` and `inbox --format md`), preventing mid-word line breaks, lost indentation, and rule overflow on narrow terminals.
- Style nested inline code spans inside bold Markdown text (`**... `code` ...**`) without leaking raw backticks or dropping bold formatting.

## [0.6.1] - 2026-12-21

### Added
- Add zero-dependency interactive TTY Markdown renderer (`internal/render/markdown.go`) for `gh prloop pack` and `gh prloop inbox --format md` (styled headings, hairline section dividers, framed colorized `diff` blocks with 4-space tab alignment, green/red `(+add/-del)` stats, and semantic status badges) while preserving 100% pure canonical Markdown on pipes/non-TTY and adding `--raw` / `--no-color` to `pack`.
- Publish official Homebrew Tap (`brew install junwen-lu/tap/gh-prloop`) with automated formula updates wired into `.github/workflows/release.yml` and `make sync-homebrew`.

### Fixed
- Omit misleading `(+0/-0)` line counts on binary or zero-line-change files in `gh prloop pack` `## Changed Files`, unify `Head Commit` timestamps to `YYYY-MM-DD HH:MM UTC`, and add consistent blank lines after `##` Markdown headings.

## [0.6.0] - 2026-12-21

### Added
- Add zero-dependency `gh prloop completion zsh|bash|fish` shell completion script generator covering subcommands, flags, and enum values (`--bucket`, `--role`, `--lang`, `--format`) for both `gh prloop` and standalone `gh-prloop` (Bash 3.2+ compatible).
- Upgrade every subcommand (`inbox`, `ci`, `pack`, `ack`, `watch`, `stats`, `completion`) to a unified bilingual English/Chinese `--help` panel with aligned flags and usage examples (also accessible via `gh prloop help <subcommand>`).
- Add explicit opt-in `--rerun-flakes` (with `--dry-run` preview) to `gh prloop ci` to re-run only `LIKELY_EXTERNAL_OR_FLAKE` GitHub Actions jobs while leaving `LIKELY_PR_REGRESSION` and `UNKNOWN` checks untouched, skipping external non-Actions checks cleanly, and surfacing direct job links with actionable permission hints on HTTP 403 responses.
- Add `--format text|md|json` to `gh prloop inbox` (and `inbox --changes --format md`) to export paste-ready English or Chinese Markdown status and incremental progress summaries for standups, weekly reports, and retrospectives.

## [0.5.2] - 2026-12-21

### Changed
- Embed the local wall-clock timestamp directly inside `gh prloop watch` change-event card headers (`gh-prloop watch · HH:MM:SS`) instead of printing an orphaned timestamp line above a `gh-prloop changes` card, and size `gh prloop stats` section dividers dynamically to the header card width.
- Default `gh prloop inbox --changes` to live GitHub fetches even when `config.json` sets `cacheTTL` (an explicit `--cache` flag still overrides).

### Fixed
- Remove stray backticks in `--no-acks` flag usage strings for `inbox --help` and `watch --help` so Go's `flag` package no longer renders a bogus argument placeholder (`-no-acks gh prloop ack`).
- Reject malformed PR references with extra path slashes, whitespace, or empty URL segments in `ParsePRRef`.
- Reject mutually exclusive `gh prloop ack` flags (`--list`, `--clear`, `--undo`), disallow `--json` outside `--list`, and capture a single timestamp for `ackedAt` and relative `--until` deadlines.
- Disable HTML escaping (`SetEscapeHTML(false)`) in JSON and NDJSON outputs so arrows (`->`) and URLs are not mangled into `\u003e` / `\u0026`.

## [0.5.1] - 2026-12-21

### Changed
- Render optional `gh prloop ack --note` values on an indented tree subline in `ack --list` so long repo names and notes stay cleanly inside 84 terminal columns, and unify `ack` confirmation timestamps to `YYYY-MM-DD HH:MM UTC`.
- Demote embedded Markdown headings inside `gh prloop pack --role reviewer` `## PR Description` sections (outside fenced code blocks) so they never collide with outer `##` sections, and tailor the review checklist when `--diff=false` is passed.
- Display local wall-clock timestamps in `gh prloop watch` interactive output and polish Chinese interval spacing (`每 5分钟 轮询`).

### Fixed
- Round remaining durations in `ack --list` to the nearest minute (for durations >= 1m) so freshly created `--until 3d` / `--until 1h` deadlines display `3d` / `1h` instead of `2d23h` / `59m`.
- Serialize empty `changes` as `[]` instead of `null` in `gh prloop watch --json` and `inbox --changes --json` output.

## [0.5.0] - 2026-12-21

### Added
- Add read-only `gh prloop watch` polling monitor (`--interval`, `--count`, `--notify` for safe macOS/Linux desktop notifications, `--json` NDJSON streaming, plus full `--role`/`--repo`/`--bucket` filtering) built on the local snapshot diff engine.
- Add `--note` and `--until` (durations like `3d`, `12h`, `1w`, or dates like `2026-12-27`) to `gh prloop ack` so local acknowledgments can store context notes and automatically resurface when expired, with notes and expiry status surfaced in `ack --list`, `ack --list --json`, and `inbox --all`.
- Add reviewer perspective to `gh prloop pack --role reviewer` (outputs `# PR Review Context`, author metadata, bounded `## PR Description`, total diff volume summary, default-on filtered diff unless `--diff=false`, and a structured `## Review Checklist` for AI-assisted code review).

### Changed
- Include localized event kinds, UTC timestamps, and `N/M latest` (`最新`) markers in `gh prloop inbox --verbose` feedback headers so multi-comment threads clearly distinguish older requests from the latest status.
- Normalize matrix check names (e.g. `Test Builds / macOS-latest`) consistently in single-PR `gh prloop ci` detail headers.
- Tailor `gh prloop pack --ci=false` recommended next steps to suggest running `gh prloop ci <PR>` instead of referencing an omitted CI diagnosis section.

## [0.4.1] - 2026-12-21

### Changed
- Unify `●`/`○` status dots across `ci --failed` and `inbox --changes` header metric strips, align section dividers dynamically to widened header card widths, and compact `APPROVED` entries under `inbox --all`.
- Include per-file `(+add/-del)` counts directly from GraphQL in `gh prloop pack` `## Changed Files` even without `--diff`.
- Refine Chinese UI wording ("真人" instead of "人类") and show role-aware empty-queue messages for `inbox --role reviewer` when zero review requests exist.

### Fixed
- Omit the redundant `"Inspect logs"` footer hint in `gh prloop ci --failed` detail mode when full logs are already printed inline (preserve it in `--summary` mode).
- Automatically prune stale merged/closed PR entries from `~/.config/gh-prloop/state.json` on unfiltered full author `inbox` fetches so `ack --list` stays consistent with active open PRs.

## [0.4.0] - 2026-12-21

### Added
- Add dual-role inbox support via `gh prloop inbox --role reviewer` (fetches `review-requested:@me`, triages fresh review requests and post-review author updates into `ACTION_REQUIRED`, separates drafts / waiting-on-author PRs, and isolates reviewer cache and `--changes` snapshots from author queues).
- Automatically extract `file:line(-end)` / `#L` references and GitHub blob line links from unaddressed comments in `gh prloop pack` and embed matching diff context snippets inline without dumping the full PR diff (disable with `--anchors=false`).
- Diagnose non-GitHub Actions checks (CodeQL, Codecov, CircleCI, Vercel, etc.) by extracting GraphQL `CheckRun` output (`title`, `summary`, `annotations` with `file:line`) and `StatusContext.description`, with automatic fallback when Actions logs are unavailable or empty.
- Add bilingual terminal UI language selection (`--lang en|zh|auto`, `GH_PRLOOP_LANG`, and `"lang"` in `~/.config/gh-prloop/config.json`) across `inbox`, `inbox --changes`, `ci`, `stats`, `ack`, and `help` while keeping `--json` and `pack` output stable.
- Add `gh prloop ci --failed` (with `--bucket`, `--repo`, `--limit`, `--cache`, `--summary`, and `--json`) plus normalized failure signature extraction and root-cause clustering across multi-PR CI diagnostics.
- Add `gh prloop inbox --changes` (and `--changes --json`) to diff open PRs against the previous local snapshot (`~/.config/gh-prloop/snapshot.json`), highlighting newly merged or closed PRs, new human feedback, bucket transitions (conflicts/approvals), CI status shifts, and newly opened PRs.

### Changed
- Redesign terminal rendering across `inbox`, `inbox --changes`, `ci`, `stats`, and `ack` with CJK-aware 84-column alignment, word-boundary truncation, tab-safe soft-wrapping for `--verbose` feedback and CI error lines, open-right rounded header cards with 4-column `●`/`○` metric grids, hairline section dividers, tree connectors, approved-PR `*` markers, collapsed single-PR flake rows, comma-aligned repository stars, and inline repository bars.

## [0.3.0] - 2026-12-21

### Added
- Add `--file` diff filter (`gh prloop pack PR --file path/or/name`, implies `--diff`), per-file `(+add/-del)` annotations in `## Changed Files`, and omitted-file hints when `--max-diff-lines` truncates multi-file diffs.
- Support batch PR arguments in `gh prloop ci PR1 PR2 ...` to fetch and diagnose multiple failing PRs concurrently while preserving single-PR `--json` compatibility.
- Support comma-separated multi-repository server-side filtering in `gh prloop inbox --repo owner/a,owner/b`.
- Add optional TTL inbox snapshot cache (`gh prloop inbox --cache 60s` and `cacheTTL` in `~/.config/gh-prloop/config.json`, stored in `~/.config/gh-prloop/inbox-cache.json`, disabled by default) so consecutive `--bucket`, `--verbose`, and post-`ack` queries run instantaneously without re-paging GitHub.
- Strengthen official Agent Skill (`skills/gh-prloop/SKILL.md`) with Git author identity hygiene rules (match existing PR commit author in fresh clones) and cache/multi-repo usage guidance.

### Fixed
- Reuse `triage` effective review derivation in `gh prloop ci` and `gh prloop pack` headers so approved PRs on repositories without branch-protection rules display `APPROVED` consistently instead of `NONE`.
- Always display local `ack` count hints in `gh prloop inbox` footers when `--bucket` filtering is active.

## [0.2.1] - 2026-12-21

### Added
- Add official Agent Skill ([skills/gh-prloop/SKILL.md](skills/gh-prloop/SKILL.md)) and installation docs so coding agents (`Claude Code`, `Codex`, `Antigravity`, `Cursor`, `OpenCode`) can run the post-PR workflow automatically.
- Support batch PR arguments in `gh prloop ack PR1 PR2 ...` and `gh prloop ack --undo PR1 PR2 ...` with upfront validation and single atomic state writes.

### Changed
- Include failing CI check names (up to 2 plus overflow count) directly in `CI_FAILED` and `APPROVED_CI_FAIL` inbox reasons.
- Show locally acknowledged PR counts in `inbox` footers, expand `inbox --verbose` feedback previews to 10 lines / 1000 runes, and increase GraphQL open-PR paging size from 40 to 75 to cut roundtrips on large PR queues.

## [0.2.0] - 2026-12-21

### Added
- Auto-detect the current git branch's open pull request when running `gh prloop ci` or `gh prloop pack` without a PR argument (uses `gh pr view` when available, with a local git remote + GraphQL fallback supporting fork workflows).
- Display a transient, TTY-only progress status line on `stderr` while paging open PRs in `gh prloop inbox`.
- Include compact inline `diffHunk` code context for unaddressed review threads in `gh prloop pack`, and automatically filter noisy lockfile/generated diffs with `--max-diff-lines` (default `400`, `0` = unlimited) when `--diff` is enabled.
- Add local-only `gh prloop ack [PR]` (`--undo`, `--list`, `--clear`) stored in `~/.config/gh-prloop/state.json` to silence non-blocking maintainer notes until new human activity arrives, plus `gh prloop inbox --verbose` and `--no-acks`.
- Add optional persistent JSON config (`~/.config/gh-prloop/config.json` supporting `ignoreBots`, `excludeDrafts`, and `maxDiffLines`) plus `gh prloop inbox --no-drafts` and `--bucket` filters.

### Changed
- Filter `gh prloop inbox --repo owner/repo` server-side via GitHub GraphQL search instead of paging through all open PRs client-side.

### Fixed
- Derive effective human approval from non-bot `APPROVED` reviews when GitHub returns an empty `reviewDecision` (repositories without branch-protection review rules), preventing approved PRs from falsely landing in `ACTION_REQUIRED` or missing `APPROVED_CI_FAIL` protection.
- Ignore maintainer-pushed commits when computing `LastSelfActionAt` by inspecting commit author/committer logins across recent PR commits.
- Capture failure lines printed immediately before `--- FAIL:` in Go test logs, stop bleeding trailing `--- PASS:` subtests into extracted CI errors, and generalize error/flake extraction patterns across Go, TypeScript, and Rust logs.

## [0.1.0] - 2026-12-21

### Added
- Initial v0.1.0 CLI (`inbox`, `ci`, `pack`, `stats`) built purely on the Go standard library (zero external dependencies).
- Timeline-aware PR triage engine with bot comment/command filtering and `APPROVED_CI_FAIL` protection.
- Concurrent GitHub Actions CI log error extractor and flake-vs-regression classifier.
- Coding-agent-ready Markdown context packer (`gh prloop pack`) with optional unified diff support.
- Contributor statistics and Pull Shark achievement progress tracker (`gh prloop stats`).
- Repository governance (`CONTRIBUTING.md`, `AGENTS.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`), coding & documentation style guides (`docs/CODE_STYLE.md`, `docs/DOCS_STYLE.md`), PR/Issue templates, CI & semantic PR title checks, and precompiled `gh extension` release workflow with SLSA build provenance attestations.

[Unreleased]: https://github.com/junwen-lu/gh-prloop/compare/v0.12.0...HEAD
[0.12.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.11.1...v0.12.0
[0.11.1]: https://github.com/junwen-lu/gh-prloop/compare/v0.11.0...v0.11.1
[0.11.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.10.0...v0.11.0
[0.10.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.7.1...v0.8.0
[0.7.1]: https://github.com/junwen-lu/gh-prloop/compare/v0.7.0...v0.7.1
[0.7.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.6.2...v0.7.0
[0.6.2]: https://github.com/junwen-lu/gh-prloop/compare/v0.6.1...v0.6.2
[0.6.1]: https://github.com/junwen-lu/gh-prloop/compare/v0.6.0...v0.6.1
[0.6.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.5.2...v0.6.0
[0.5.2]: https://github.com/junwen-lu/gh-prloop/compare/v0.5.1...v0.5.2
[0.5.1]: https://github.com/junwen-lu/gh-prloop/compare/v0.5.0...v0.5.1
[0.5.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.4.1...v0.5.0
[0.4.1]: https://github.com/junwen-lu/gh-prloop/compare/v0.4.0...v0.4.1
[0.4.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.2.1...v0.3.0
[0.2.1]: https://github.com/junwen-lu/gh-prloop/compare/v0.2.0...v0.2.1
[0.2.0]: https://github.com/junwen-lu/gh-prloop/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/junwen-lu/gh-prloop/releases/tag/v0.1.0
