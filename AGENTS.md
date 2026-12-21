# AGENTS.md — Coding Agent Instructions for `gh-prloop`

This repository welcomes AI-assisted development. Follow these project rules strictly when reading, editing, or testing code in `gh-prloop`.

## Project Overview

`gh-prloop` is a Go CLI & `gh` CLI extension for closing the post-PR follow-up loop:
- `cmd/prloop/`: CLI subcommands (`inbox`, `ci`, `pack`, `stats`) and flag parsing.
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
5. **Bilingual docs**: When adding or changing CLI flags, subcommands, or buckets, update both `README.md` and `README_CN.md`.

## Required Reading

- Follow [docs/CODE_STYLE.md](docs/CODE_STYLE.md) (short functions `gocyclo <= 18`, early returns `nestif < 5`, consumer-side interfaces + `io.Writer` injection, `ST1005` errors, `context.Context`, table-driven tests, `.golangci.yml`).
- Follow [docs/DOCS_STYLE.md](docs/DOCS_STYLE.md) (keep `README.md`, `README_CN.md`, and `CHANGELOG.md` in sync; no real secrets/URLs in docs).

## Elegance Self-Check Before Finishing

- Did this change introduce any function > 60 lines or > 3 levels of nested `if`s? If so, extract focused helpers.
- Did this change duplicate logic across files? Consolidate shared helpers cleanly.
- Is every new code path covered by fast, offline unit tests (`make cover`)?

## Mandatory Verification Before Finishing

Run `make check` (or all commands below) and ensure zero failures/warnings:

```bash
make check
make cover
```

- Every bug fix must add or update a focused unit test in `*_test.go` covering the exact failure mode.
- Use Conventional Commit messages (`feat:`, `fix:`, `docs:`, `test:`, `refactor:`, `chore:`).
