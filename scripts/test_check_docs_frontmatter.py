#!/usr/bin/env python3
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
"""Tests for check_docs_frontmatter.py."""

from __future__ import annotations

import pathlib
import subprocess
import sys
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parent / "check_docs_frontmatter.py"


def run_check(docs_dir: pathlib.Path) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        [sys.executable, str(SCRIPT), str(docs_dir)],
        capture_output=True,
        text=True,
        check=False,
    )


class CheckDocsFrontmatterTest(unittest.TestCase):
    def test_valid_pages_pass(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "r").mkdir()
            (root / "index.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                'page_title: "Provider: Stackweaver"\n'
                'description: |-\n'
                '  Manages Stackweaver resources.\n'
                '---\n\n'
                '# Stackweaver Provider\n',
                encoding="utf-8",
            )
            (root / "r" / "example.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                'subcategory: "Ansible"\n'
                'page_title: "Stackweaver: stackweaver_example"\n'
                'description: |-\n'
                '  Manages an example resource.\n'
                '---\n\n'
                '# stackweaver_example\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
            self.assertIn("2 pages", result.stdout)

    def test_missing_frontmatter_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "index.html.markdown").write_text("# No frontmatter\n", encoding="utf-8")
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("missing frontmatter", result.stderr.lower())

    def test_invalid_yaml_escape_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.md").write_text(
                '---\npage_title: Example\ndescription: "bad \\q escape"\n---\n# Body\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn("escape", result.stderr)

    def test_null_description_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.md").write_text(
                '---\npage_title: Example\ndescription: null\n---\n# Body\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn("description", result.stderr)

    def test_unclosed_quote_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                'page_title: "Stackweaver: stackweaver_example\n'
                'description: |-\n'
                '  Example description.\n'
                '---\n\n'
                '# stackweaver_example\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("unexpected end of stream", result.stderr)

    def test_unindented_block_scalar_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                'page_title: "Stackweaver: stackweaver_project"\n'
                'description: |-\n'
                'Manages projects.\n'
                '---\n\n'
                '# stackweaver_project\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("could not find expected ':'", result.stderr)

    def test_missing_required_fields_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                '---\n\n'
                '# Body\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("page_title", result.stderr)
            self.assertIn("description", result.stderr)

    def test_unknown_key_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                'page_title: "Stackweaver: example"\n'
                'description: "Example."\n'
                'page_titel: "typo"\n'
                '---\n\n'
                '# Body\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("page_titel", result.stderr)

    def test_empty_body_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            (root / "bad.html.markdown").write_text(
                '---\n'
                'layout: "stackweaver"\n'
                'page_title: "Stackweaver: example"\n'
                'description: "Example."\n'
                '---\n',
                encoding="utf-8",
            )
            result = run_check(root)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("empty", result.stderr.lower())


if __name__ == "__main__":
    unittest.main()
