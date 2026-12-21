# Documentation Standards

Good documentation is treated as a first-class deliverable in `gh-prloop`.

## 1. Bilingual, Skill & Demo Sync Policy

- **Primary documentation**: `README.md` (English), `CONTRIBUTING.md`, `AGENTS.md`, `SECURITY.md`, `docs/*.md`, `skills/gh-prloop/SKILL.md`, and `.github/` templates are maintained in clear, concise **English**.
- **Chinese companion**: `README_CN.md` (Simplified Chinese) mirrors `README.md`, and `docs/demo_zh.svg` mirrors `docs/demo.svg`.
- **Same-PR updates**: Any PR that adds, removes, or renames a CLI subcommand, flag, `config.json` key, triage bucket, or installation method **must** update `README.md`, `README_CN.md`, and `skills/gh-prloop/SKILL.md` in the same PR. `make check-sync` (enforced in CI) fails automatically on flag, config-key, version, or SVG XML drift.

## 2. Writing & Formatting Conventions

- **Show commands first**: Lead with runnable CLI examples before lengthy explanations.
- **Keep examples truthful**: Every command, flag, bucket name, and output example shown in docs must exist and match the current implementation.
- **Fenced code blocks**: Always specify a language tag (`bash`, `go`, `json`, `yaml`, `text`, `diff`).
- **Chinese/English spacing**: In `README_CN.md` and Chinese prose, put a single space between Chinese characters and inline English words/numbers/backticks where natural, and avoid mixing half-width/full-width punctuation inconsistently.
- **No real secrets or private URLs**: Never paste real tokens, private repository links, or personal emails into docs or example outputs; use placeholders such as `owner/repo#123` and synthetic tokens.
- **Formatting**: 2-space indentation for Markdown lists/YAML, LF line endings, single trailing newline (see `.editorconfig`).

## 3. Changelog, Versioning & Release Automation

- `gh-prloop` follows [Semantic Versioning](https://semver.org/) (`vMAJOR.MINOR.PATCH`) and [Keep a Changelog](https://keepachangelog.com/).
- User-visible changes (new commands/flags, behavior fixes, breaking changes) should be summarized under `## [Unreleased]` in `CHANGELOG.md` under `Added`, `Changed`, `Fixed`, or `Removed`.
- Before tagging a release (`vX.Y.Z`), run `make release-prep VERSION=vX.Y.Z` to promote `[Unreleased]` into `## [X.Y.Z] - YYYY-MM-DD`, update bottom compare links, bump version metadata in `docs/demo.svg`, `docs/demo_zh.svg`, and `skills/gh-prloop/SKILL.md`, and verify consistency with `make check-sync`.
- Pushing tag `vX.Y.Z` triggers `.github/workflows/release.yml` (cross-platform binaries + SLSA provenance + automatic Release Notes extracted from `CHANGELOG.md` + `pkg.go.dev` index refresh + automatic sync PR if anything drifted). `.github/workflows/release-sync.yml` also supports manual GitHub Web UI releases and one-click `workflow_dispatch` pre-release preparation. Run `make sync-local` afterward to update your local `gh prloop` extension and installed Agent Skill copies.

## 4. Commit Messages & PR Descriptions

- Follow [Conventional Commits](https://www.conventionalcommits.org/):
  `<type>(<optional-scope>): <short imperative summary>`
  - Allowed types: `feat`, `fix`, `docs`, `refactor`, `test`, `perf`, `ci`, `chore`, `build`.
- Keep the subject line under 72 characters, lowercase after the colon, no trailing period.
- PR descriptions should briefly explain *why* the change is needed and include the exact verification commands run.
