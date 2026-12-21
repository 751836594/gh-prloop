#!/usr/bin/env bash
# Sync release surfaces (CHANGELOG, demo SVGs, SKILL.md) and open/update a PR if changes exist.
set -euo pipefail

VERSION="${1:-}"
if [[ ! "${VERSION}" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "error: version must match vX.Y.Z (got '${VERSION}')" >&2
  exit 1
fi

python3 scripts/release_sync.py sync --version "${VERSION}"

if [[ -z "$(git status --porcelain)" ]]; then
  echo "All release surfaces are already in sync for ${VERSION}; skipping PR."
  exit 0
fi

PYTHONDONTWRITEBYTECODE=1 python3 -m unittest discover -s scripts -p 'test_*.py'
if ! PYTHONDONTWRITEBYTECODE=1 python3 scripts/release_sync.py check --tag "${VERSION}"; then
  echo "::warning::Some doc/flag items still require manual review; opening sync PR with full audit table."
fi

PR_BODY_FILE="$(mktemp)"
trap 'rm -f "${PR_BODY_FILE}"' EXIT
python3 scripts/release_sync.py audit --version "${VERSION}" > "${PR_BODY_FILE}"

BRANCH="chore/release-sync-${VERSION}"
TITLE="chore(release): sync docs, demo SVGs and skill for ${VERSION}"

git config user.name "github-actions[bot]"
git config user.email "41898282+github-actions[bot]@users.noreply.github.com"
git checkout -B "${BRANCH}"
git add CHANGELOG.md docs/demo.svg docs/demo_zh.svg skills/gh-prloop/SKILL.md
git commit -m "${TITLE}"
git push --force origin "${BRANCH}"

EXISTING_PR="$(gh pr list --head "${BRANCH}" --state open --json number --jq '.[0].number // empty')"
if [[ -n "${EXISTING_PR}" ]]; then
  gh pr edit "${EXISTING_PR}" --title "${TITLE}" --body-file "${PR_BODY_FILE}"
  echo "Updated existing release-sync PR #${EXISTING_PR}"
else
  gh pr create --base main --head "${BRANCH}" --title "${TITLE}" --body-file "${PR_BODY_FILE}"
fi
