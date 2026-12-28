# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
"""Exercise release selection against branch diffs in a temporary Git repository."""

import os
import pathlib
import subprocess
import tempfile
import unittest

SCRIPT = pathlib.Path(__file__).resolve().parent / "release_scope.sh"
WINDOWS_SOURCE = "internal/client/config_windows.go"


class ReleaseScopeTest(unittest.TestCase):
    def setUp(self) -> None:
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.repo = pathlib.Path(tmp.name)
        self.env = {key: value for key, value in os.environ.items() if not key.startswith("GIT_")}
        self.env.update(GIT_CONFIG_GLOBAL=os.devnull, GIT_CONFIG_NOSYSTEM="1")
        self.git("init", "-q")
        self.write(WINDOWS_SOURCE, "package client\n")
        self.commit()
        self.git("update-ref", "refs/remotes/origin/main", "HEAD")

    def git(self, *args: str) -> None:
        subprocess.run(
            ["git", "-c", "user.name=Test", "-c", "user.email=test@example.com", *args],
            cwd=self.repo, env=self.env, check=True, capture_output=True, text=True,
        )

    def write(self, name: str, content: str) -> None:
        path = self.repo / name
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(content, encoding="utf-8")

    def commit(self) -> None:
        self.git("add", "--all")
        self.git("commit", "-qm", "Fixture change")

    def assert_scope(
        self, expected: str, *, event: str = "push", ref: str = "refs/heads/topic"
    ) -> subprocess.CompletedProcess[str]:
        output = self.repo / "github-output"
        result = subprocess.run(
            ["bash", str(SCRIPT)], cwd=self.repo,
            env=self.env | {
                "GITHUB_EVENT_NAME": event, "GITHUB_REF": ref,
                "GITHUB_OUTPUT": str(output),
            },
            capture_output=True, text=True, check=False,
        )
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(output.read_text(encoding="utf-8"), f"run={expected}\n")
        return result

    def test_windows_only_source_change_selects_release(self) -> None:
        self.write(WINDOWS_SOURCE, "package client\n\nconst changed = true\n")
        self.commit()
        self.assert_scope("true")

    def test_rename_out_of_source_tree_selects_release(self) -> None:
        self.git("mv", WINDOWS_SOURCE, "notes.md")
        self.commit()
        self.assert_scope("true")

    def test_readme_change_skips_release(self) -> None:
        self.write("README.md", "# Provider\n")
        self.commit()
        self.assert_scope("false")

    def test_registry_docs_and_go_tests_skip_release(self) -> None:
        self.write("website/docs/index.md", "# Provider\n")
        self.write("internal/client/config_test.go", "package client\n")
        self.commit()
        self.assert_scope("false")

    def test_main_selects_release_without_changes(self) -> None:
        self.assert_scope("true", ref="refs/heads/main")

    def test_dispatch_selects_release_without_changes(self) -> None:
        self.assert_scope("true", event="workflow_dispatch")

    def test_missing_origin_main_selects_release(self) -> None:
        self.git("update-ref", "-d", "refs/remotes/origin/main")
        result = self.assert_scope("true")
        self.assertIn("Could not resolve the merge base with main", result.stderr)

    def test_manifest_staging_script_change_selects_release(self) -> None:
        self.write("scripts/stage_registry_manifest.sh", "#!/usr/bin/env bash\n")
        self.commit()
        self.assert_scope("true")
