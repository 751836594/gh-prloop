# Contributing to `gh-prloop`

Thank you for your interest in contributing to `gh-prloop`! This document outlines our workflow, engineering rules, and expectations so reviews stay fast and predictable.

## Workflow & Branch Rules

- **`main` is protected**: All changes — including maintainer changes — go through a Pull Request.
- **Squash and merge**: PRs are merged via **Squash and merge** with automatic head-branch deletion to keep `main` history linear and readable.
- **One concern per PR**: Keep each PR focused on a single bug fix, feature, or documentation improvement. Avoid mixing unrelated refactors or formatting churn.
- **Conventional Commits**: PR titles (and commit messages) must follow [Conventional Commits](https://www.conventionalcommits.org/):
  - `feat(inbox): ...`
  - `fix(ci): ...`
  - `docs: ...`
  - `refactor(triage): ...`
  - `test(pack): ...`
  - `chore: ...`

## Engineering Principles

1. **Zero external dependencies in the core CLI**: Keep `internal/` and the core CLI commands (`inbox`, `ci`, `pack`, `stats`) built purely on the Go standard library. Third-party dependencies may only be considered for optional, clearly justified additions (such as a future interactive TUI package) after discussion in an Issue or Discussion.
2. **Safe-by-default (read-only)**: Core commands must stay strictly read-only. Never force-push, close PRs, modify branches, or post GitHub comments without explicit user intent and opt-in subcommands.
3. **Never leak tokens**: Never log, print, or serialize `GH_TOKEN`, `GITHUB_TOKEN`, or `Authorization` headers into stdout, stderr, JSON, or Markdown output. Strip `Authorization` on cross-host HTTP redirects.
4. **Deterministic core**: Triage classification, bot filtering, CI log extraction, and Markdown packing must remain deterministic and independent of any specific LLM vendor API.

## Standards & Guides

Before submitting code or docs, please review:

- [Code Style Guide](docs/CODE_STYLE.md) — package boundaries, error handling, concurrency, naming, and testing rules (enforced via `.editorconfig` and `.golangci.yml`).
- [Documentation Style Guide](docs/DOCS_STYLE.md) — bilingual README sync (`README.md` + `README_CN.md`), `CHANGELOG.md`, and Conventional Commits.
- [Code of Conduct](CODE_OF_CONDUCT.md) and [Security Policy](SECURITY.md).

## Local Development & Verification

Enable the repository's pre-commit hook once after cloning:

```bash
make hooks
```

Before opening or updating a PR, run:

```bash
make check
make cover
```

(`make check` runs `gofmt` check, `go vet ./...`, `golangci-lint` if installed, `go test -race -count=1 ./...`, and `go build`; `make cover` prints per-package coverage.)

- Every bug fix **must** include a minimal regression test that fails before the fix and passes after it.
- Keep `README.md`, `README_CN.md`, and `CHANGELOG.md` (`[Unreleased]`) in sync for user-facing changes.

## AI-Assisted Contributions

AI coding tools are welcome! However, the human author of a PR is fully responsible for its quality:

- Read and understand every line in your diff before opening the PR.
- Include minimal reproduction/regression tests for bug fixes and verify that `go vet ./...` and `go test -race ./...` pass locally.
- Do not submit unverified bulk-generated PRs or speculative changes without a concrete reproduction case.
