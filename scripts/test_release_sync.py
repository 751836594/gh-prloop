#!/usr/bin/env python3
"""Offline unit tests for scripts/release_sync.py."""

from __future__ import annotations

import pathlib
import tempfile
import unittest

import release_sync as rs


SAMPLE_CHANGELOG = """# Changelog

## [Unreleased]

### Added
- Add awesome feature `--awesome`.

## [0.4.0] - 2026-12-21

### Added
- Initial v0.4.0 feature.

[Unreleased]: https://github.com/751836594/gh-prloop/compare/v0.4.0...HEAD
[0.4.0]: https://github.com/751836594/gh-prloop/releases/tag/v0.4.0
"""

SAMPLE_SVG = """<svg xmlns="http://www.w3.org/2000/svg" width="880" height="440" aria-label="gh-prloop v0.4.0 showcase">
  <text>v0.4.0 · zero deps</text>
</svg>
"""

SAMPLE_SKILL = """---
name: gh-prloop
description: Test skill
---

Verify the CLI is installed (prefer `v0.4.0+`):
Supports --repo, --lang, ignoreBots, lang.
"""

SAMPLE_README = """# gh-prloop
![demo](docs/demo.svg)
Flags: --repo --lang
Config: ignoreBots lang
"""

SAMPLE_README_CN = """# gh-prloop
![demo](docs/demo_zh.svg)
参数: --repo --lang
配置: ignoreBots lang
"""

SAMPLE_CMD_GO = """package prloop
func run() {
    _ = fs.String("repo", "", "repo filter")
    _ = fs.String("lang", "", "lang")
}
"""

SAMPLE_CONFIG_GO = """package config
type Config struct {
    IgnoreBots []string `json:"ignoreBots,omitempty"`
    Lang       string   `json:"lang,omitempty"`
    Internal   int      `json:"-"`
}
"""


def write_fixture_repo(root: pathlib.Path) -> None:
    (root / "cmd" / "prloop").mkdir(parents=True)
    (root / "internal" / "config").mkdir(parents=True)
    (root / "docs").mkdir(parents=True)
    (root / "skills" / "gh-prloop").mkdir(parents=True)

    (root / "CHANGELOG.md").write_text(SAMPLE_CHANGELOG, encoding="utf-8")
    (root / "docs" / "demo.svg").write_text(SAMPLE_SVG, encoding="utf-8")
    (root / "docs" / "demo_zh.svg").write_text(SAMPLE_SVG, encoding="utf-8")
    (root / "skills" / "gh-prloop" / "SKILL.md").write_text(SAMPLE_SKILL, encoding="utf-8")
    (root / "README.md").write_text(SAMPLE_README, encoding="utf-8")
    (root / "README_CN.md").write_text(SAMPLE_README_CN, encoding="utf-8")
    (root / "cmd" / "prloop" / "inbox.go").write_text(SAMPLE_CMD_GO, encoding="utf-8")
    (root / "internal" / "config" / "config.go").write_text(SAMPLE_CONFIG_GO, encoding="utf-8")


class ReleaseSyncTests(unittest.TestCase):
    def test_check_passes_on_synced_fixture(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            write_fixture_repo(root)
            self.assertEqual(rs.check_repo(root), [])
            self.assertEqual(rs.check_repo(root, expected_tag="v0.4.0"), [])

    def test_check_catches_flag_and_config_drift(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            write_fixture_repo(root)
            (root / "cmd" / "prloop" / "extra.go").write_text(
                'package prloop\nfunc x() { _ = fs.Bool("brand-new", false, "") }\n',
                encoding="utf-8",
            )
            errors = rs.check_repo(root)
            self.assertEqual(len(errors), 3)
            self.assertTrue(all("--brand-new" in e for e in errors))

    def test_check_catches_svg_xml_and_version_drift(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            write_fixture_repo(root)
            (root / "docs" / "demo.svg").write_text(
                '<svg><!-- bad -- comment --></svg>',
                encoding="utf-8",
            )
            (root / "docs" / "demo_zh.svg").write_text(
                SAMPLE_SVG.replace("v0.4.0", "v0.3.0"),
                encoding="utf-8",
            )
            errors = rs.check_repo(root)
            self.assertTrue(any("demo.svg: invalid XML" in e for e in errors))
            self.assertTrue(any("demo_zh.svg: aria-label missing v0.4.0" in e for e in errors))

    def test_sync_promotes_changelog_updates_assets_and_is_idempotent(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            write_fixture_repo(root)

            changed = rs.sync_repo(root, "0.5.0", "2026-12-22")
            self.assertEqual(
                changed,
                ["CHANGELOG.md", "docs/demo.svg", "docs/demo_zh.svg", "skills/gh-prloop/SKILL.md"],
            )
            self.assertEqual(rs.check_repo(root, expected_tag="v0.5.0"), [])

            changelog = (root / "CHANGELOG.md").read_text(encoding="utf-8")
            self.assertIn("## [0.5.0] - 2026-12-22", changelog)
            self.assertIn("Add awesome feature `--awesome`.", changelog)
            self.assertIn("[Unreleased]: https://github.com/751836594/gh-prloop/compare/v0.5.0...HEAD", changelog)
            self.assertIn("[0.5.0]: https://github.com/751836594/gh-prloop/compare/v0.4.0...v0.5.0", changelog)

            # Second run must be a no-op
            self.assertEqual(rs.sync_repo(root, "0.5.0", "2026-12-22"), [])

    def test_build_release_notes_and_audit(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            write_fixture_repo(root)
            rs.sync_repo(root, "0.5.0", "2026-12-22")

            notes = rs.build_release_notes(root, "0.5.0")
            self.assertIn("Add awesome feature `--awesome`.", notes)
            self.assertIn("gh extension upgrade prloop", notes)
            self.assertIn("brew install 751836594/tap/gh-prloop", notes)
            self.assertIn("npx skills add 751836594/gh-prloop", notes)
            self.assertIn("compare/v0.4.0...v0.5.0", notes)

            audit = rs.build_audit_report(root, "0.5.0")
            self.assertIn("## Release Sync for `v0.5.0`", audit)
            self.assertIn("| `skills/gh-prloop/SKILL.md` | All covered | All covered |", audit)


if __name__ == "__main__":
    unittest.main()
