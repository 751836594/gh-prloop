# Changelog

All notable changes to `gh-prloop` will be documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Added
- Initial v0.1 CLI (`inbox`, `ci`, `pack`, `stats`) built purely on the Go standard library.
- Timeline-aware PR triage engine with bot comment/command filtering and `APPROVED_CI_FAIL` protection.
- Concurrent GitHub Actions CI log error extractor and flake-vs-regression classifier.
- Coding-agent-ready Markdown context packer (`gh prloop pack`) with optional unified diff support.
- Contributor statistics and Pull Shark achievement progress tracker (`gh prloop stats`).
- Repository governance (`CONTRIBUTING.md`, `AGENTS.md`, `SECURITY.md`, `CODE_OF_CONDUCT.md`), coding & documentation style guides (`docs/CODE_STYLE.md`, `docs/DOCS_STYLE.md`), PR/Issue templates, CI & semantic PR title checks, and precompiled `gh extension` release workflow with build provenance attestations.
