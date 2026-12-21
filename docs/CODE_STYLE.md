# Go Coding Standards

This document defines both **correctness** and **elegance** conventions for `gh-prloop`. Mechanical checks are enforced automatically via `gofmt`, `go vet`, and `.golangci.yml` in CI.

## 1. Architecture & Package Boundaries

Keep responsibilities strictly separated:

- `main.go` — Minimal entry point only; delegates immediately to `cmd/prloop.Run`.
- `cmd/prloop/` — CLI flag parsing, exit codes, command orchestration, and output formatting. **Do not** place GitHub GraphQL/REST query construction or triage rules here.
- `internal/github/` — GitHub API communication, auth token lookup, PR reference parsing, and bounded HTTP I/O.
- `internal/triage/` — Pure, deterministic domain logic (bot filtering, timeline bucketing, CI log extraction & classification). **Must not** perform network I/O or read environment variables directly.
- `internal/pack/` — Pure Markdown prompt generation from triaged PR structs.
- `internal/render/` — Terminal formatting helpers; must respect `NO_COLOR`, `TERM=dumb`, and non-TTY piped output.

## 2. Five Principles for Elegant Go Code

1. **Short, single-purpose functions**: Aim for <= 50–60 lines per function (`gocyclo` <= 18). Reading a top-level orchestrator (`Classify`, `runInbox`) should read like a table of contents.
2. **Happy path left-aligned (Guard Clauses)**: Handle errors and edge cases early with `return`/`continue` (`nestif` < 5, no `if ... { return } else { ... }`).
3. **Accept interfaces, return structs**: Define small consumer-side interfaces (1–3 methods) and inject `io.Writer` in `cmd/prloop` so every command can be unit-tested offline without mocking global state or hitting GitHub.
4. **Data-driven over long `if/else` chains**: Express bot rules, flake heuristics, bucket ordering, and label tables declaratively so extending behavior adds data rather than branches.
5. **Rule of Three & named constants**: Extract shared package helpers (like `writeJSON` or `render.Fallback`) once repeated, and name magic numbers (`approvalGraceWindow`, `maxConcurrentLogFetches`).

## 3. Formatting & Imports

- Format all Go files with `gofmt` (Tabs for Go; see `.editorconfig`).
- Group imports into two blocks separated by a blank line:
  1. Go standard library packages
  2. Internal module packages (`github.com/751836594/gh-prloop/...`)
- Keep core CLI packages dependency-free (zero external packages in `go.mod` unless explicitly approved for an optional subsystem such as a future TUI).

## 4. Error Handling & Exit Codes

- Always check returned errors; never silently discard meaningful errors with `_`.
- Wrap errors with context using `%w`: `fmt.Errorf("fetch PR %s: %w", ref, err)`.
- Follow Go `ST1005`: error strings start with a **lowercase** letter (unless starting with a proper noun/acronym like `GitHub` or `HTTP`) and **never** end with punctuation.
- Never include raw tokens, `Authorization` headers, or unredacted secrets in error messages.
- Consistent CLI exit codes:
  - `0`: Success
  - `1`: Runtime / network / auth / API error
  - `2`: Invalid CLI arguments or flags

## 5. Context, Concurrency & Resource Bounds

- Every outbound HTTP request and subprocess call (`exec.CommandContext`) must accept and propagate `context.Context`.
- Always close HTTP response bodies (`defer resp.Body.Close()`) and bound reads with `io.LimitReader`.
- Cap concurrent goroutines with a bounded semaphore/worker pool.
- Avoid package-level mutable state so tests always pass under `go test -race`.

## 6. Testing & Coverage Baseline

- Prefer **table-driven tests** (`[]struct{ ... }` with `t.Run`).
- Every bug fix must include an offline regression test that reproduces the exact failure mode.
- Target coverage baselines:
  - Pure logic packages (`internal/triage`, `internal/pack`, `internal/render`): **>= 80%**
  - HTTP layer (`internal/github`): cover error handling, redirect auth stripping, and response parsing via `net/http/httptest`
  - CLI layer (`cmd/prloop`): cover flag validation, exit codes, JSON output, and human output via injected fakes
- Run `make check` and `make cover` before opening a PR.
