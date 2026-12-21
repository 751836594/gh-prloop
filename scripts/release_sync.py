#!/usr/bin/env python3
"""Release synchronization, drift checking, Release Notes, and audit tooling for gh-prloop.

Uses only the Python standard library so CI, local Make targets, and release workflows
stay fast, deterministic, and dependency-free.
"""

from __future__ import annotations

import argparse
import datetime as dt
import pathlib
import re
import subprocess
import sys
import xml.etree.ElementTree as ET
from dataclasses import dataclass

REPO_SLUG = "751836594/gh-prloop"
SEMVER_RE = re.compile(r"^v?(\d+\.\d+\.\d+)$")
CHANGELOG_HEADER_RE = re.compile(r"^## \[(\d+\.\d+\.\d+)\]\s*-\s*(\d{4}-\d{2}-\d{2})\s*$", re.MULTILINE)
UNRELEASED_LINK_RE = re.compile(
    r"^\[Unreleased\]:\s*https://github\.com/[^/\s]+/[^/\s]+/compare/v(\d+\.\d+\.\d+)\.\.\.HEAD\s*$",
    re.MULTILINE,
)
CLI_FLAG_RE = re.compile(
    r'fs\.(?:String|Bool|Int|Duration)(?:Var)?\(\s*(?:&[^,]+,\s*)?"([a-z0-9-]+)"'
)
CONFIG_JSON_KEY_RE = re.compile(r'`json:"([a-zA-Z0-9_]+)(?:,omitempty)?"`')
SKILL_VERSION_RE = re.compile(r"\(prefer `v(\d+\.\d+\.\d+)\+`\)")
SVG_ARIA_VERSION_RE = re.compile(r"(aria-label=\"gh-prloop )v\d+\.\d+\.\d+")
SVG_PILL_VERSION_RE = re.compile(r"(>)v\d+\.\d+\.\d+( · )")
SVG_ANY_VERSION_RE = re.compile(r"\bv(\d+\.\d+\.\d+)\b")

DOC_TARGETS = ("README.md", "README_CN.md", "skills/gh-prloop/SKILL.md")
DEMO_SVGS = ("docs/demo.svg", "docs/demo_zh.svg")


@dataclass
class CoverageReport:
    cli_flags: list[str]
    config_keys: list[str]
    missing_flags: dict[str, list[str]]
    missing_config_keys: dict[str, list[str]]


def normalize_version(raw: str) -> str:
    """Validate and return version without leading 'v' (e.g., '0.4.0')."""
    match = SEMVER_RE.match(raw.strip())
    if not match:
        raise ValueError(f"invalid semantic version {raw!r} (expected vX.Y.Z or X.Y.Z)")
    return match.group(1)


def parse_changelog_versions(changelog_text: str) -> list[tuple[str, str]]:
    """Return all (version, date) entries in CHANGELOG.md in file order."""
    return [(m.group(1), m.group(2)) for m in CHANGELOG_HEADER_RE.finditer(changelog_text)]


def extract_cli_flags(repo_root: pathlib.Path) -> list[str]:
    """Scan cmd/prloop/*.go (non-test) for registered flag names."""
    flags: set[str] = set()
    cmd_dir = repo_root / "cmd" / "prloop"
    for path in sorted(cmd_dir.glob("*.go")):
        if path.name.endswith("_test.go"):
            continue
        for match in CLI_FLAG_RE.finditer(path.read_text(encoding="utf-8")):
            flags.add("--" + match.group(1))
    return sorted(flags)


def extract_config_keys(repo_root: pathlib.Path) -> list[str]:
    """Scan internal/config/config.go Config struct for public JSON field names."""
    config_path = repo_root / "internal" / "config" / "config.go"
    text = config_path.read_text(encoding="utf-8")
    struct_match = re.search(r"type Config struct \{(.*?)\n\}", text, re.DOTALL)
    if not struct_match:
        return []
    keys = {m.group(1) for m in CONFIG_JSON_KEY_RE.finditer(struct_match.group(1))}
    return sorted(keys)


def compute_doc_coverage(repo_root: pathlib.Path) -> CoverageReport:
    """Check whether all CLI flags and config.json keys appear across core docs."""
    flags = extract_cli_flags(repo_root)
    keys = extract_config_keys(repo_root)
    missing_flags: dict[str, list[str]] = {}
    missing_keys: dict[str, list[str]] = {}
    for rel in DOC_TARGETS:
        text = (repo_root / rel).read_text(encoding="utf-8")
        missing_flags[rel] = [f for f in flags if f not in text]
        missing_keys[rel] = [k for k in keys if k not in text]
    return CoverageReport(
        cli_flags=flags,
        config_keys=keys,
        missing_flags=missing_flags,
        missing_config_keys=missing_keys,
    )


def validate_svg_file(path: pathlib.Path, expected_ver: str) -> list[str]:
    """Verify SVG is well-formed XML and all embedded version badges match expected_ver."""
    errors: list[str] = []
    content = path.read_text(encoding="utf-8")
    try:
        root = ET.fromstring(content)
    except ET.ParseError as exc:
        return [f"{path.name}: invalid XML ({exc})"]

    aria_label = root.attrib.get("aria-label", "")
    if f"v{expected_ver}" not in aria_label:
        errors.append(f"{path.name}: aria-label missing v{expected_ver}")

    pill_match = SVG_PILL_VERSION_RE.search(content)
    if not pill_match or f">v{expected_ver} · " not in content:
        errors.append(f"{path.name}: title-bar version pill does not match v{expected_ver}")

    found_versions = sorted(set(SVG_ANY_VERSION_RE.findall(content)))
    stale = [v for v in found_versions if v != expected_ver]
    if stale:
        errors.append(f"{path.name}: stale version string(s) found: {', '.join('v' + v for v in stale)}")
    return errors


def check_repo(repo_root: pathlib.Path, expected_tag: str | None = None) -> list[str]:
    """Run all version, SVG XML, skill frontmatter, and CLI/config drift checks."""
    errors: list[str] = []

    changelog_path = repo_root / "CHANGELOG.md"
    changelog = changelog_path.read_text(encoding="utf-8")
    versions = parse_changelog_versions(changelog)
    if not versions:
        return ["CHANGELOG.md: no released version heading '## [X.Y.Z] - YYYY-MM-DD' found"]

    latest_ver = versions[0][0]
    if expected_tag:
        tag_ver = normalize_version(expected_tag)
        if tag_ver != latest_ver:
            errors.append(f"CHANGELOG.md: latest release is v{latest_ver}, expected v{tag_ver}")
        target_ver = tag_ver
    else:
        target_ver = latest_ver

    unreleased_match = UNRELEASED_LINK_RE.search(changelog)
    if not unreleased_match or unreleased_match.group(1) != target_ver:
        errors.append(f"CHANGELOG.md: [Unreleased] compare link does not point from v{target_ver}...HEAD")
    if f"[{target_ver}]:" not in changelog:
        errors.append(f"CHANGELOG.md: missing bottom reference link [{target_ver}]:")

    for svg_rel in DEMO_SVGS:
        errors.extend(validate_svg_file(repo_root / svg_rel, target_ver))

    readme = (repo_root / "README.md").read_text(encoding="utf-8")
    readme_cn = (repo_root / "README_CN.md").read_text(encoding="utf-8")
    if "docs/demo.svg" not in readme:
        errors.append("README.md: missing reference to docs/demo.svg")
    if "docs/demo_zh.svg" not in readme_cn:
        errors.append("README_CN.md: missing reference to docs/demo_zh.svg")

    skill = (repo_root / "skills/gh-prloop/SKILL.md").read_text(encoding="utf-8")
    if not skill.startswith("---\nname: gh-prloop\n"):
        errors.append("skills/gh-prloop/SKILL.md: missing valid YAML frontmatter header")
    skill_ver_match = SKILL_VERSION_RE.search(skill)
    if not skill_ver_match or skill_ver_match.group(1) != target_ver:
        found = f"v{skill_ver_match.group(1)}" if skill_ver_match else "none"
        errors.append(f"skills/gh-prloop/SKILL.md: recommended CLI version is {found}, expected v{target_ver}")

    coverage = compute_doc_coverage(repo_root)
    for rel, missing in coverage.missing_flags.items():
        if missing:
            errors.append(f"{rel}: missing CLI flag(s): {', '.join(missing)}")
    for rel, missing in coverage.missing_config_keys.items():
        if missing:
            errors.append(f"{rel}: missing config.json key(s): {', '.join(missing)}")

    return errors


def git_commits_since(repo_root: pathlib.Path, prev_tag: str, target_ref: str = "HEAD") -> list[str]:
    """Return commit subject lines between prev_tag and target_ref, or empty if unavailable."""
    try:
        proc = subprocess.run(
            ["git", "log", "--no-merges", "--pretty=format:%s", f"{prev_tag}..{target_ref}"],
            cwd=repo_root,
            check=True,
            capture_output=True,
            text=True,
        )
    except (OSError, subprocess.CalledProcessError):
        return []
    return [line.strip() for line in proc.stdout.splitlines() if line.strip()]


def format_commits_as_changelog(commits: list[str]) -> str:
    """Group conventional commit subjects into Keep a Changelog subsections."""
    added: list[str] = []
    fixed: list[str] = []
    changed: list[str] = []
    for subj in commits:
        if subj.startswith("feat"):
            added.append(f"- {subj}")
        elif subj.startswith("fix"):
            fixed.append(f"- {subj}")
        elif not subj.startswith(("chore(release)", "ci:")):
            changed.append(f"- {subj}")

    sections: list[str] = []
    if added:
        sections.append("### Added\n" + "\n".join(added))
    if changed:
        sections.append("### Changed\n" + "\n".join(changed))
    if fixed:
        sections.append("### Fixed\n" + "\n".join(fixed))
    if not sections:
        sections.append("### Changed\n- Maintenance and documentation updates.")
    return "\n\n".join(sections)


def sync_changelog(repo_root: pathlib.Path, version: str, release_date: str) -> bool:
    """Promote [Unreleased] into [version] - date and update compare links. Returns True if modified."""
    path = repo_root / "CHANGELOG.md"
    original = path.read_text(encoding="utf-8")
    versions = parse_changelog_versions(original)
    prev_ver = versions[0][0] if versions else None

    if any(ver == version for ver, _ in versions):
        updated = original
        if prev_ver == version:
            updated = UNRELEASED_LINK_RE.sub(
                f"[Unreleased]: https://github.com/{REPO_SLUG}/compare/v{version}...HEAD",
                updated,
            )
        if updated != original:
            path.write_text(updated, encoding="utf-8")
            return True
        return False

    unreleased_marker = "## [Unreleased]"
    idx = original.find(unreleased_marker)
    if idx == -1:
        raise ValueError("CHANGELOG.md missing '## [Unreleased]' section")

    after_unreleased = idx + len(unreleased_marker)
    first_release = CHANGELOG_HEADER_RE.search(original, after_unreleased)
    if first_release:
        unreleased_body = original[after_unreleased : first_release.start()].strip()
        tail = original[first_release.start() :]
    else:
        unreleased_body = ""
        tail = original[after_unreleased:].lstrip("\n")

    if not unreleased_body:
        commits = git_commits_since(repo_root, f"v{prev_ver}") if prev_ver else []
        unreleased_body = format_commits_as_changelog(commits)

    new_section = f"\n\n## [{version}] - {release_date}\n\n{unreleased_body}\n\n"
    updated = original[:after_unreleased] + new_section + tail

    if prev_ver:
        new_links = (
            f"[Unreleased]: https://github.com/{REPO_SLUG}/compare/v{version}...HEAD\n"
            f"[{version}]: https://github.com/{REPO_SLUG}/compare/v{prev_ver}...v{version}"
        )
        updated, count = UNRELEASED_LINK_RE.subn(new_links, updated, count=1)
        if count == 0:
            updated = updated.rstrip() + "\n\n" + new_links + "\n"

    path.write_text(updated, encoding="utf-8")
    return True


def sync_svg(path: pathlib.Path, version: str) -> bool:
    """Update version markers in a demo SVG and validate XML before writing."""
    original = path.read_text(encoding="utf-8")
    updated = SVG_ARIA_VERSION_RE.sub(rf"\1v{version}", original)
    updated = SVG_PILL_VERSION_RE.sub(rf"\1v{version}\2", updated)
    if updated == original:
        ET.fromstring(original)
        return False
    ET.fromstring(updated)
    path.write_text(updated, encoding="utf-8")
    return True


def sync_skill(path: pathlib.Path, version: str) -> bool:
    """Update the recommended CLI version floor in skills/gh-prloop/SKILL.md."""
    original = path.read_text(encoding="utf-8")
    updated, count = SKILL_VERSION_RE.subn(f"(prefer `v{version}+`)", original, count=1)
    if count == 0:
        raise ValueError(f"{path}: could not locate '(prefer `vX.Y.Z+`)' version marker")
    if updated == original:
        return False
    path.write_text(updated, encoding="utf-8")
    return True


def sync_repo(repo_root: pathlib.Path, version: str, release_date: str) -> list[str]:
    """Synchronize CHANGELOG, demo SVGs, and Skill version markers for version."""
    changed: list[str] = []
    if sync_changelog(repo_root, version, release_date):
        changed.append("CHANGELOG.md")
    for svg_rel in DEMO_SVGS:
        if sync_svg(repo_root / svg_rel, version):
            changed.append(svg_rel)
    if sync_skill(repo_root / "skills/gh-prloop/SKILL.md", version):
        changed.append("skills/gh-prloop/SKILL.md")
    return changed


def extract_changelog_section(changelog_text: str, version: str) -> str | None:
    """Extract the body of '## [version] - YYYY-MM-DD' from CHANGELOG.md."""
    matches = list(CHANGELOG_HEADER_RE.finditer(changelog_text))
    for i, match in enumerate(matches):
        if match.group(1) != version:
            continue
        start = match.end()
        if i + 1 < len(matches):
            end = matches[i + 1].start()
        else:
            ref_link = re.search(r"^\[Unreleased\]:", changelog_text[start:], re.MULTILINE)
            end = start + ref_link.start() if ref_link else len(changelog_text)
        return changelog_text[start:end].strip()
    return None


def find_previous_version(changelog_text: str, version: str) -> str | None:
    """Return the version immediately preceding `version` in CHANGELOG.md."""
    versions = [ver for ver, _ in parse_changelog_versions(changelog_text)]
    if version in versions:
        idx = versions.index(version)
        return versions[idx + 1] if idx + 1 < len(versions) else None
    return versions[0] if versions else None


def build_release_notes(repo_root: pathlib.Path, version: str) -> str:
    """Build GitHub Release Notes from CHANGELOG.md with install/upgrade and Skill sync snippets."""
    changelog = (repo_root / "CHANGELOG.md").read_text(encoding="utf-8")
    prev_ver = find_previous_version(changelog, version)
    body = extract_changelog_section(changelog, version)
    if not body:
        commits = git_commits_since(repo_root, f"v{prev_ver}", f"v{version}") if prev_ver else []
        body = format_commits_as_changelog(commits)

    parts = [
        body,
        "### Install or Upgrade",
        "```bash\n"
        "# As a gh CLI extension (precompiled binaries, no Go required)\n"
        f"gh extension upgrade prloop || gh extension install {REPO_SLUG}\n\n"
        "# Or with Homebrew (macOS / Linux, includes shell completions)\n"
        "brew install 751836594/tap/gh-prloop\n\n"
        "# Or standalone with Go\n"
        f"go install github.com/{REPO_SLUG}@v{version}\n"
        "```",
        "### Sync Official Agent Skill",
        "```bash\n"
        f"npx skills add {REPO_SLUG}\n"
        "```",
    ]
    if prev_ver:
        parts.append(
            f"**Full Changelog**: https://github.com/{REPO_SLUG}/compare/v{prev_ver}...v{version}"
        )
    return "\n\n".join(parts) + "\n"


def build_audit_report(repo_root: pathlib.Path, version: str, prev_tag: str | None = None) -> str:
    """Build a structured PR description summarizing synced surfaces and qualitative review items."""
    changelog = (repo_root / "CHANGELOG.md").read_text(encoding="utf-8")
    if not prev_tag:
        prev_ver = find_previous_version(changelog, version)
        prev_tag = f"v{prev_ver}" if prev_ver else None

    commits = git_commits_since(repo_root, prev_tag) if prev_tag else []
    feats = [c for c in commits if c.startswith("feat")]
    fixes = [c for c in commits if c.startswith("fix")]
    coverage = compute_doc_coverage(repo_root)

    lines = [
        f"## Release Sync for `v{version}`",
        "",
        "Automated synchronization across release surfaces:",
        f"- `CHANGELOG.md`: release heading & compare links synced to `v{version}`",
        f"- `docs/demo.svg` & `docs/demo_zh.svg`: version badge and `aria-label` updated to `v{version}` (XML validated)",
        f"- `skills/gh-prloop/SKILL.md`: recommended CLI version updated to `v{version}+`",
        "",
        "### CLI Flag & Config Drift Audit",
        "",
        "| Surface | CLI Flags (`cmd/prloop`) | Config Keys (`config.json`) |",
        "| :--- | :--- | :--- |",
    ]
    for rel in DOC_TARGETS:
        mf = coverage.missing_flags[rel]
        mk = coverage.missing_config_keys[rel]
        f_status = "All covered" if not mf else f"Missing: `{'`, `'.join(mf)}`"
        k_status = "All covered" if not mk else f"Missing: `{'`, `'.join(mk)}`"
        lines.append(f"| `{rel}` | {f_status} | {k_status} |")

    lines.extend(["", "### Headline Commits Since Previous Release"])
    if prev_tag:
        lines.append(f"Comparing `{prev_tag}..HEAD`:")
    if feats or fixes:
        for commit in feats + fixes:
            lines.append(f"- `{commit}`")
    else:
        lines.append("- No new `feat:` or `fix:` commits detected since previous release.")

    lines.extend([
        "",
        "### Qualitative Refresh Checklist (Human / Coding Agent Review)",
        "- [ ] If major features shipped, refresh highlight examples in `README.md` and `README_CN.md`",
        "- [ ] If terminal UX or flagship workflow changed, refresh the 3 showcase scenes in `docs/demo.svg` and `docs/demo_zh.svg`",
        "- [ ] If workflow recommendations changed, refine playbooks in `skills/gh-prloop/SKILL.md`",
        "- [ ] After merge, run `make sync-local` to update your local CLI extension and Agent Skill copy",
    ])
    return "\n".join(lines) + "\n"


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description="gh-prloop release sync and drift checker")
    parser.add_argument(
        "--root",
        type=pathlib.Path,
        default=pathlib.Path(__file__).resolve().parent.parent,
        help="Repository root directory",
    )
    sub = parser.add_subparsers(dest="command", required=True)

    p_check = sub.add_parser("check", help="Verify docs, SVGs, Skill, and CHANGELOG sync")
    p_check.add_argument("--tag", help="Assert latest release matches this tag (e.g. v0.4.0)")

    p_sync = sub.add_parser("sync", help="Synchronize version markers across release surfaces")
    p_sync.add_argument("--version", required=True, help="Target semantic version (e.g. v0.5.0)")
    p_sync.add_argument(
        "--date",
        default=dt.date.today().isoformat(),
        help="Release date in YYYY-MM-DD format (default: today)",
    )

    p_notes = sub.add_parser("notes", help="Render GitHub Release Notes from CHANGELOG.md")
    p_notes.add_argument("--version", required=True, help="Target semantic version (e.g. v0.5.0)")

    p_audit = sub.add_parser("audit", help="Render Markdown audit report for release-sync PR")
    p_audit.add_argument("--version", required=True, help="Target semantic version (e.g. v0.5.0)")
    p_audit.add_argument("--prev-tag", help="Optional previous git tag for commit diff")

    args = parser.parse_args(argv)
    root = args.root.resolve()

    if args.command == "check":
        errors = check_repo(root, expected_tag=args.tag)
        if errors:
            print("Release/docs sync check FAILED:", file=sys.stderr)
            for err in errors:
                print(f"  - {err}", file=sys.stderr)
            return 1
        cov = compute_doc_coverage(root)
        latest = parse_changelog_versions((root / "CHANGELOG.md").read_text(encoding="utf-8"))[0][0]
        print(
            f"OK: v{latest} synced across CHANGELOG, demo SVGs (XML valid), "
            f"README/README_CN, and SKILL.md ({len(cov.cli_flags)} CLI flags, {len(cov.config_keys)} config keys)."
        )
        return 0

    if args.command == "sync":
        ver = normalize_version(args.version)
        changed = sync_repo(root, ver, args.date)
        if changed:
            print(f"Synced v{ver}: updated {', '.join(changed)}")
        else:
            print(f"Already in sync for v{ver}.")
        return 0

    if args.command == "notes":
        ver = normalize_version(args.version)
        sys.stdout.write(build_release_notes(root, ver))
        return 0

    if args.command == "audit":
        ver = normalize_version(args.version)
        sys.stdout.write(build_audit_report(root, ver, prev_tag=args.prev_tag))
        return 0

    return 2


if __name__ == "__main__":
    raise SystemExit(main())
