# Security Policy

## Security Guarantees

`gh-prloop` interacts with the GitHub API on behalf of the authenticated user and follows strict credential-handling rules:

- **No token persistence**: Tokens are read in memory from `GH_TOKEN`, `GITHUB_TOKEN`, or `gh auth token` and are never written to disk, logs, JSON output, or Markdown bundles.
- **Cross-host redirect protection**: When downloading GitHub Actions job logs (which redirect to external storage hosts), the `Authorization` header is explicitly stripped on host changes.
- **Read-only core commands**: `inbox`, `ci`, `pack`, and `stats` perform read-only API calls only.
- **Bounded response reads**: HTTP response bodies (GraphQL responses, CI logs, PR diffs) are capped via `io.LimitReader` to prevent unbounded memory consumption.

## Reporting a Vulnerability

If you discover a security vulnerability (such as token leakage, header forwarding on redirect, or command injection), please **do not** open a public issue or public pull request.

Instead, report it privately via **GitHub Private Vulnerability Reporting** (`Security` tab → `Report a vulnerability` on `junwen-lu/gh-prloop`).

Please include:
- A clear description of the issue and potential impact
- Minimal reproduction steps or test input
- The version / commit SHA affected

We aim to acknowledge reports within 72 hours and coordinate a fix before public disclosure.
