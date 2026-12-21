# AGENTS.md — Coding Agent Instructions for `gh-prloop`

This repository welcomes AI-assisted development. Follow these project rules strictly when reading, editing, or testing code in `gh-prloop`.

## Project Overview

`gh-prloop` is a Go CLI & `gh` CLI extension for closing the post-PR follow-up loop:
- `cmd/prloop/`: CLI subcommands (`inbox`, `ci`, `pack`, `ack`, `watch`, `stats`) and flag parsing.
- `internal/github/`: Minimal HTTP GraphQL/REST client and token resolver (`GH_TOKEN` / `GITHUB_TOKEN` / `gh auth token`).
- `internal/triage/`: Deterministic bot filtering, timeline-aware PR bucket classification, and CI log error extraction / flake classification.
- `internal/pack/`: Token-efficient Markdown prompt generator for coding agents.
- `internal/render/`: ANSI terminal formatting helpers (must honor `NO_COLOR` and non-TTY output).

## Hard Rules (Do Not Violate)

1. **Zero dependencies in core CLI**: Do not add third-party packages to `go.mod` for `internal/` or existing CLI commands (`inbox`, `ci`, `pack`, `stats`). Any new dependency requires explicit maintainer approval.
2. **Read-only by default**: Never add silent write side-effects (pushing, merging, closing, commenting) to read commands.
3. **Credential hygiene**:
   - Never print, log, or include GitHub tokens or `Authorization` headers in errors, stdout, stderr, JSON, or Markdown bundles.
   - Preserve cross-host redirect header stripping in `internal/github/client.go`.
   - Keep response body reads bounded with `io.LimitReader`.
4. **Scoped diffs**: Keep changes minimal and focused on the requested task. Do not reformat unrelated files.
5. **Bilingual docs & Skill sync**: When adding or changing CLI flags, subcommands, config keys, or buckets, update `README.md`, `README_CN.md`, and `skills/gh-prloop/SKILL.md` in the same PR (verified automatically by `make check-sync`).

## Required Reading

- Follow [docs/CODE_STYLE.md](docs/CODE_STYLE.md) (short functions `gocyclo <= 18`, early returns `nestif < 5`, consumer-side interfaces + `io.Writer` injection, `ST1005` errors, `context.Context`, table-driven tests, `.golangci.yml`).
- Follow [docs/DOCS_STYLE.md](docs/DOCS_STYLE.md) (keep `README.md`, `README_CN.md`, and `CHANGELOG.md` in sync; no real secrets/URLs in docs).

## Elegance Self-Check Before Finishing

- Did this change introduce any function > 60 lines or > 3 levels of nested `if`s? If so, extract focused helpers.
- Did this change duplicate logic across files? Consolidate shared helpers cleanly.
- Is every new code path covered by fast, offline unit tests (`make cover`)?

## Release & Auto-Sync Protocol

Whenever preparing or publishing a new version `vX.Y.Z`:
1. Run `make release-prep VERSION=vX.Y.Z` (or trigger `.github/workflows/release-sync.yml` manually) to promote `CHANGELOG.md`, sync version badges/labels in `docs/demo.svg` and `docs/demo_zh.svg`, update `skills/gh-prloop/SKILL.md`, and validate SVG XML.
2. Review `git log <prev-tag>..HEAD` for headline `feat:` changes: if a major capability or UX shift shipped, refresh the relevant `README.md` / `README_CN.md` examples, `skills/gh-prloop/SKILL.md` playbook guidance, and `docs/demo.svg` / `docs/demo_zh.svg` showcase scenes (visually verify SVG renders in Chrome when modifying layout/text).
3. Run `make check` (includes `make check-sync`), merge the release-prep PR into `main`, then push tag `vX.Y.Z`.
4. `.github/workflows/release.yml` automatically builds precompiled binaries + SLSA provenance, populates GitHub Release Notes from `CHANGELOG.md`, warms `pkg.go.dev`, and opens a sync PR if any release surface drifted (`.github/workflows/release-sync.yml` handles manual Web UI releases and on-demand `workflow_dispatch` runs).
5. Run `make sync-local` to upgrade the local `gh prloop` extension and mirror `skills/gh-prloop/SKILL.md` into installed local agent skill directories.

## Mandatory Verification Before Finishing

Run `make check` (which runs `fmt-check`, `vet`, `check-sync`, race tests, and `build`) and ensure zero failures/warnings:

```bash
make check
make cover
```

- Every bug fix must add or update a focused unit test in `*_test.go` covering the exact failure mode.
- Use Conventional Commit messages (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`).
