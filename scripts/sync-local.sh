#!/usr/bin/env bash
# Synchronize the local gh-prloop CLI extension and installed Agent Skill copies.
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
SRC_SKILL="${REPO_ROOT}/skills/gh-prloop/SKILL.md"

if [[ ! -f "${SRC_SKILL}" ]]; then
  echo "error: skill source not found at ${SRC_SKILL}" >&2
  exit 1
fi

if command -v gh >/dev/null 2>&1; then
  if gh extension list 2>/dev/null | grep -q "prloop"; then
    echo "Upgrading gh-prloop extension..."
    gh extension upgrade prloop || echo "warning: gh extension upgrade failed (offline or local build); skipping" >&2
  else
    echo "note: gh prloop extension not installed (install with: gh extension install 751836594/gh-prloop)"
  fi
fi

# Always ensure the primary ~/.agents/skills/gh-prloop copy is up to date.
PRIMARY_DIR="${HOME}/.agents/skills/gh-prloop"
mkdir -p "${PRIMARY_DIR}"
cp "${SRC_SKILL}" "${PRIMARY_DIR}/SKILL.md"
echo "Synced skill -> ${PRIMARY_DIR}/SKILL.md"

# Mirror into any other already-installed local coding-agent skill directories.
for dir in \
  "${HOME}/.claude/skills/gh-prloop" \
  "${HOME}/.codex/skills/gh-prloop" \
  "${HOME}/.cursor/skills/gh-prloop"
do
  if [[ -d "${dir}" ]]; then
    cp "${SRC_SKILL}" "${dir}/SKILL.md"
    echo "Synced skill -> ${dir}/SKILL.md"
  fi
done

if command -v gh >/dev/null 2>&1 && gh prloop version >/dev/null 2>&1; then
  echo "Active CLI: $(gh prloop version)"
fi
