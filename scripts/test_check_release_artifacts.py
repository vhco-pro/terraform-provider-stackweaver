#!/usr/bin/env python3
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
"""Tests for check_release_artifacts.py without invoking goreleaser."""

from __future__ import annotations

import hashlib
import json
import pathlib
import subprocess
import sys
import tempfile
import unittest
import zipfile

SCRIPT = pathlib.Path(__file__).resolve().parent / "check_release_artifacts.py"
STAGE_SCRIPT = SCRIPT.with_name("stage_registry_manifest.sh")

SAMPLE_GORELEASER = """\
version: 2
builds:
  - goos:
      - linux
      - darwin
      - windows
    goarch:
      - amd64
      - arm64
checksum:
  extra_files:
    - glob: 'terraform-registry-manifest.json'
      name_template: '{{ .ProjectName }}_{{ .Version }}_manifest.json'
  name_template: "{{ .ProjectName }}_{{ .Version }}_SHA256SUMS"
  algorithm: sha256
release:
  extra_files:
    - glob: 'terraform-registry-manifest.json'
      name_template: '{{ .ProjectName }}_{{ .Version }}_manifest.json'
"""

SAMPLE_MANIFEST = json.dumps(
    {"version": 1, "metadata": {"protocol_versions": ["6.0"]}}, indent=2
) + "\n"

PLATFORMS = [
    ("linux", "amd64"),
    ("linux", "arm64"),
    ("darwin", "amd64"),
    ("darwin", "arm64"),
    ("windows", "amd64"),
    ("windows", "arm64"),
]


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def build_fake_release(
    root: pathlib.Path,
    *,
    project: str = "terraform-provider-stackweaver",
    version: str = "0.0.1",
    platforms: list[tuple[str, str]] = PLATFORMS,
    manifest_content: str = SAMPLE_MANIFEST,
    goreleaser_content: str = SAMPLE_GORELEASER,
    include_manifest_in_sums: bool = True,
) -> tuple[pathlib.Path, pathlib.Path, pathlib.Path]:
    dist = root / "dist"
    dist.mkdir(parents=True, exist_ok=True)

    config_path = root / ".goreleaser.yml"
    config_path.write_text(goreleaser_content, encoding="utf-8")

    manifest_path = root / "terraform-registry-manifest.json"
    manifest_path.write_text(manifest_content, encoding="utf-8")

    sums_lines: list[str] = []
    for goos, goarch in platforms:
        zip_name = f"{project}_{version}_{goos}_{goarch}.zip"
        bin_name = f"{project}_v{version}" + (".exe" if goos == "windows" else "")
        zip_path = dist / zip_name
        with zipfile.ZipFile(zip_path, "w") as zf:
            zf.writestr(bin_name, b"fake provider binary")
        sums_lines.append(f"{sha256_bytes(zip_path.read_bytes())}  {zip_name}")

    manifest_asset = f"{project}_{version}_manifest.json"
    (dist / manifest_asset).write_text(manifest_content, encoding="utf-8")
    if include_manifest_in_sums:
        sums_lines.append(
            f"{sha256_bytes(manifest_content.encode('utf-8'))}  {manifest_asset}"
        )

    sums_lines.sort(key=lambda line: line.split("  ", 1)[1])
    (dist / f"{project}_{version}_SHA256SUMS").write_text(
        "\n".join(sums_lines) + "\n", encoding="utf-8"
    )
    return dist, config_path, manifest_path


def run_check(
    dist: pathlib.Path,
    config: pathlib.Path | None = None,
    manifest: pathlib.Path | None = None,
) -> subprocess.CompletedProcess[str]:
    cmd = [sys.executable, str(SCRIPT), "--dist", str(dist)]
    if config is not None:
        cmd.extend(["--config", str(config)])
    if manifest is not None:
        cmd.extend(["--manifest", str(manifest)])
    return subprocess.run(cmd, capture_output=True, text=True, check=False)


def run_stage(root: pathlib.Path) -> subprocess.CompletedProcess[str]:
    return subprocess.run(
        ["bash", str(STAGE_SCRIPT)], cwd=root, capture_output=True, text=True, check=False
    )


class CheckReleaseArtifactsTest(unittest.TestCase):
    def test_valid_snapshot_layout_passes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            dist, cfg, manifest = build_fake_release(root)
            (dist / "terraform-provider-stackweaver_0.0.1_manifest.json").unlink()
            staged = run_stage(root)
            self.assertEqual(staged.returncode, 0, staged.stderr)
            result = run_check(dist, cfg, manifest)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)
            self.assertIn("OK:", result.stdout)

    def test_staging_keeps_existing_dist_manifest(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            root = pathlib.Path(tmp)
            dist, cfg, manifest = build_fake_release(root)
            manifest.unlink()
            staged = run_stage(root)
            self.assertEqual(staged.returncode, 0, staged.stderr)
            result = run_check(dist, cfg, manifest)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)

    def test_staging_requires_one_checksum_file(self) -> None:
        for count in (0, 2):
            with self.subTest(count=count), tempfile.TemporaryDirectory() as tmp:
                root = pathlib.Path(tmp)
                dist = root / "dist"
                dist.mkdir()
                (root / "terraform-registry-manifest.json").write_text(
                    SAMPLE_MANIFEST, encoding="utf-8"
                )
                for version in range(count):
                    (dist / f"terraform-provider-stackweaver_0.0.{version}_SHA256SUMS").touch()
                staged = run_stage(root)
                self.assertEqual(staged.returncode, 1, staged.stderr)
                self.assertIn("Expected exactly one SHA256SUMS file", staged.stderr)
                self.assertEqual(list(dist.glob("*_manifest.json")), [])

    def test_missing_archive_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(pathlib.Path(tmp))
            (dist / "terraform-provider-stackweaver_0.0.1_windows_arm64.zip").unlink()
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("windows_arm64.zip", result.stderr)

    def test_wrong_binary_name_inside_archive_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(pathlib.Path(tmp))
            zip_path = dist / "terraform-provider-stackweaver_0.0.1_linux_amd64.zip"
            with zipfile.ZipFile(zip_path, "w") as zf:
                zf.writestr("wrong-binary-name", b"fake")
            sums_path = dist / "terraform-provider-stackweaver_0.0.1_SHA256SUMS"
            lines = sums_path.read_text(encoding="utf-8").splitlines()
            updated = []
            for line in lines:
                digest, name = line.split("  ", 1)
                if name == zip_path.name:
                    digest = sha256_bytes(zip_path.read_bytes())
                updated.append(f"{digest}  {name}")
            sums_path.write_text("\n".join(updated) + "\n", encoding="utf-8")

            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("terraform-provider-stackweaver_v0.0.1", result.stderr)

    def test_checksum_mismatch_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(pathlib.Path(tmp))
            zip_path = dist / "terraform-provider-stackweaver_0.0.1_darwin_amd64.zip"
            with zipfile.ZipFile(zip_path, "w") as zf:
                zf.writestr("terraform-provider-stackweaver_v0.0.1", b"tampered bytes")
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("checksum mismatch", result.stderr.lower())

    def test_missing_manifest_in_checksums_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(
                pathlib.Path(tmp), include_manifest_in_sums=False
            )
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("manifest.json", result.stderr)

    def test_missing_dist_manifest_fails_with_source_still_present(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(pathlib.Path(tmp))
            (dist / "terraform-provider-stackweaver_0.0.1_manifest.json").unlink()
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0, result.stdout)
            self.assertIn("terraform-provider-stackweaver_0.0.1_manifest.json", result.stderr)

    def test_flow_style_platform_list_passes(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            cfg_text = SAMPLE_GORELEASER.replace(
                "goos:\n      - linux\n      - darwin\n      - windows",
                "goos: [linux, darwin, windows]",
            )
            dist, cfg, manifest = build_fake_release(
                pathlib.Path(tmp), goreleaser_content=cfg_text
            )
            result = run_check(dist, cfg, manifest)
            self.assertEqual(result.returncode, 0, result.stderr + result.stdout)

    def test_invalid_manifest_json_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(
                pathlib.Path(tmp),
                manifest_content='{"version": 1, "metadata": {"protocol_versions": []}}\n',
            )
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("protocol_versions", result.stderr)

    def test_extra_unexpected_zip_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(pathlib.Path(tmp))
            with zipfile.ZipFile(
                dist / "terraform-provider-stackweaver_0.0.1_freebsd_amd64.zip", "w"
            ) as zf:
                zf.writestr("terraform-provider-stackweaver_v0.0.1", b"extra")
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("freebsd_amd64.zip", result.stderr)

    def test_missing_sha256sums_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            dist, cfg, manifest = build_fake_release(pathlib.Path(tmp))
            (dist / "terraform-provider-stackweaver_0.0.1_SHA256SUMS").unlink()
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("SHA256SUMS", result.stderr)

    def test_missing_release_extra_files_in_goreleaser_config_fails(self) -> None:
        with tempfile.TemporaryDirectory() as tmp:
            broken_cfg = """\
version: 2
builds:
  - goos:
      - linux
      - darwin
      - windows
    goarch:
      - amd64
      - arm64
release:
  draft: false
"""
            dist, cfg, manifest = build_fake_release(
                pathlib.Path(tmp), goreleaser_content=broken_cfg
            )
            result = run_check(dist, cfg, manifest)
            self.assertNotEqual(result.returncode, 0)
            self.assertIn("release.extra_files", result.stderr)


if __name__ == "__main__":
    unittest.main()
