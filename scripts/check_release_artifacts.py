#!/usr/bin/env python3
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
"""Verify GoReleaser Terraform Registry artifacts without requiring GoReleaser."""

from __future__ import annotations

import argparse
import hashlib
import json
import pathlib
import re
import sys
import zipfile
from typing import Any

DEFAULT_PROJECT = "terraform-provider-stackweaver"
SHA256_LINE_RE = re.compile(r"^([0-9a-fA-F]{64})  (.+)$")


def strip_yaml_comment(line: str) -> str:
    """Strip an unquoted YAML # comment from a line."""
    in_single = False
    in_double = False
    escaped = False
    for i, ch in enumerate(line):
        if in_double:
            if escaped:
                escaped = False
            elif ch == "\\":
                escaped = True
            elif ch == '"':
                in_double = False
        elif in_single:
            if ch == "'":
                in_single = False
        else:
            if ch == '"':
                in_double = True
            elif ch == "'":
                in_single = True
            elif ch == "#" and (i == 0 or line[i - 1].isspace()):
                return line[:i].rstrip()
    return line.rstrip()


def unquote_yaml(raw: str) -> str:
    s = raw.strip()
    if len(s) >= 2 and s[0] == s[-1] and s[0] in ("'", '"'):
        inner = s[1:-1]
        if s[0] == "'":
            return inner.replace("''", "'")
        return inner.replace('\\"', '"').replace("\\\\", "\\")
    return s


def split_yaml_mapping(text: str) -> tuple[str, str] | None:
    """Split 'key: value' if text is a mapping entry (not a quoted scalar)."""
    if not text or text[0] in ("'", '"'):
        return None
    for i, ch in enumerate(text):
        if ch == ":" and (i + 1 == len(text) or text[i + 1].isspace()):
            key = text[:i].strip()
            val = text[i + 1 :].strip()
            if key:
                return key, val
            return None
    return None


def parse_simple_yaml(text: str) -> dict[str, Any]:
    """Parse the subset of YAML used in .goreleaser.yml using stdlib only."""
    tokens: list[tuple[int, str]] = []
    for raw_line in text.splitlines():
        cleaned = strip_yaml_comment(raw_line)
        if not cleaned.strip():
            continue
        indent = len(cleaned) - len(cleaned.lstrip(" "))
        tokens.append((indent, cleaned[indent:]))

    def parse_block(idx: int, min_indent: int) -> tuple[Any, int]:
        if idx >= len(tokens) or tokens[idx][0] < min_indent:
            return None, idx
        indent, content = tokens[idx]
        if content == "-" or content.startswith("- "):
            return parse_seq(idx, indent)
        return parse_map(idx, indent)

    def parse_seq(idx: int, seq_indent: int) -> tuple[list[Any], int]:
        items: list[Any] = []
        while idx < len(tokens):
            indent, content = tokens[idx]
            if indent != seq_indent or not (content == "-" or content.startswith("- ")):
                break
            after = content[2:].lstrip(" ") if content.startswith("- ") else ""
            item_indent = seq_indent + (len(content) - len(after)) if after else seq_indent + 2
            idx += 1

            if not after:
                if idx < len(tokens) and tokens[idx][0] > seq_indent:
                    val, idx = parse_block(idx, tokens[idx][0])
                    items.append(val)
                else:
                    items.append(None)
                continue

            entry = split_yaml_mapping(after)
            if entry is not None:
                key, val_str = entry
                mapping: dict[str, Any] = {}
                if val_str:
                    mapping[key] = unquote_yaml(val_str)
                elif idx < len(tokens) and (
                    tokens[idx][0] > item_indent
                    or (
                        tokens[idx][0] == item_indent
                        and (tokens[idx][1] == "-" or tokens[idx][1].startswith("- "))
                    )
                ):
                    child, idx = parse_block(idx, tokens[idx][0])
                    mapping[key] = child
                else:
                    mapping[key] = None

                if idx < len(tokens) and tokens[idx][0] == item_indent:
                    rest_map, idx = parse_map(idx, item_indent)
                    mapping.update(rest_map)
                items.append(mapping)
            else:
                items.append(unquote_yaml(after))
        return items, idx

    def parse_map(idx: int, map_indent: int) -> tuple[dict[str, Any], int]:
        mapping: dict[str, Any] = {}
        while idx < len(tokens):
            indent, content = tokens[idx]
            if indent != map_indent:
                break
            if content == "-" or content.startswith("- "):
                break
            entry = split_yaml_mapping(content)
            if entry is None:
                break
            key, val_str = entry
            idx += 1
            if val_str:
                mapping[key] = unquote_yaml(val_str)
            elif idx < len(tokens) and (
                tokens[idx][0] > map_indent
                or (
                    tokens[idx][0] == map_indent
                    and (tokens[idx][1] == "-" or tokens[idx][1].startswith("- "))
                )
            ):
                child, idx = parse_block(idx, tokens[idx][0])
                mapping[key] = child
            else:
                mapping[key] = None
        return mapping, idx

    if not tokens:
        return {}
    result, _ = parse_block(0, 0)
    if not isinstance(result, dict):
        raise ValueError("top-level .goreleaser.yml must be a mapping")
    return result


def normalize_template(template: str) -> str:
    return re.sub(r"\s+", "", template)


def expected_platforms_from_config(cfg: dict[str, Any]) -> list[tuple[str, str]]:
    builds = cfg.get("builds")
    if not isinstance(builds, list) or not builds:
        raise ValueError(".goreleaser.yml must define at least one entry in builds")

    platforms: list[tuple[str, str]] = []
    seen: set[tuple[str, str]] = set()
    for build in builds:
        if not isinstance(build, dict):
            continue
        goos_list = build.get("goos") or []
        goarch_list = build.get("goarch") or []
        if not isinstance(goos_list, list) or not isinstance(goarch_list, list):
            raise ValueError(".goreleaser.yml builds entries must list goos and goarch")

        ignored: set[tuple[str, str]] = set()
        for item in build.get("ignore") or []:
            if isinstance(item, dict) and item.get("goos") and item.get("goarch"):
                ignored.add((str(item["goos"]), str(item["goarch"])))

        for goos in goos_list:
            for goarch in goarch_list:
                pair = (str(goos), str(goarch))
                if pair not in ignored and pair not in seen:
                    seen.add(pair)
                    platforms.append(pair)

    if not platforms:
        raise ValueError(".goreleaser.yml defines no build platforms")
    return platforms


def check_release_extra_files(
    cfg: dict[str, Any], manifest_basename: str
) -> list[str]:
    release = cfg.get("release")
    extra_files = release.get("extra_files") if isinstance(release, dict) else None
    if not isinstance(extra_files, list):
        return [
            ".goreleaser.yml is missing release.extra_files for the Terraform Registry manifest"
        ]

    expected_tmpl = normalize_template("{{ .ProjectName }}_{{ .Version }}_manifest.json")
    for entry in extra_files:
        if not isinstance(entry, dict):
            continue
        glob = str(entry.get("glob") or "")
        tmpl = normalize_template(str(entry.get("name_template") or ""))
        if glob == manifest_basename and tmpl == expected_tmpl:
            return []

    return [
        f".goreleaser.yml release.extra_files must include glob {manifest_basename!r} "
        "with name_template '{{ .ProjectName }}_{{ .Version }}_manifest.json'"
    ]


def sha256_file(path: pathlib.Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest()


def validate_manifest_json(path: pathlib.Path) -> list[str]:
    try:
        data = json.loads(path.read_text(encoding="utf-8"))
    except (OSError, json.JSONDecodeError) as exc:
        return [f"invalid manifest JSON ({path}): {exc}"]

    errors: list[str] = []
    if not isinstance(data, dict):
        return [f"manifest ({path}) must be a JSON object"]

    version = data.get("version")
    if not isinstance(version, int) or isinstance(version, bool) or version != 1:
        errors.append(f"manifest ({path}) version must be 1, got {version!r}")

    metadata = data.get("metadata")
    if not isinstance(metadata, dict):
        errors.append(f"manifest ({path}) must contain a metadata object")
        return errors

    protocol_versions = metadata.get("protocol_versions")
    if (
        not isinstance(protocol_versions, list)
        or not protocol_versions
        or not all(isinstance(v, str) and v.strip() for v in protocol_versions)
    ):
        errors.append(
            f"manifest ({path}) metadata.protocol_versions must be a non-empty list of strings"
        )

    return errors


def check_artifacts(
    dist_dir: pathlib.Path,
    config_path: pathlib.Path,
    manifest_path: pathlib.Path,
    project_override: str | None = None,
) -> tuple[list[str], str]:
    errors: list[str] = []

    if not dist_dir.is_dir():
        return [f"dist directory not found: {dist_dir}"], ""

    if not config_path.is_file():
        return [f"GoReleaser config not found: {config_path}"], ""

    try:
        cfg = parse_simple_yaml(config_path.read_text(encoding="utf-8"))
        platforms = expected_platforms_from_config(cfg)
    except ValueError as exc:
        return [str(exc)], ""

    project = project_override or str(cfg.get("project_name") or DEFAULT_PROJECT)

    errors.extend(check_release_extra_files(cfg, manifest_path.name))

    sums_re = re.compile(rf"^{re.escape(project)}_(.+)_SHA256SUMS$")
    sums_matches: list[tuple[pathlib.Path, str]] = []
    for entry in sorted(dist_dir.iterdir()):
        if entry.is_file():
            m = sums_re.match(entry.name)
            if m:
                sums_matches.append((entry, m.group(1)))

    if not sums_matches:
        errors.append(
            f"missing {project}_<version>_SHA256SUMS in {dist_dir}"
        )
        return errors, ""

    if len(sums_matches) > 1:
        names = ", ".join(p.name for p, _ in sums_matches)
        errors.append(f"expected one SHA256SUMS file in {dist_dir}, found: {names}")
        return errors, ""

    sums_path, version = sums_matches[0]
    if version.startswith("v"):
        errors.append(
            f"SHA256SUMS version must not have a leading 'v': {sums_path.name}"
        )

    expected_zips: dict[str, tuple[str, str]] = {
        f"{project}_{version}_{goos}_{goarch}.zip": (goos, goarch)
        for goos, goarch in platforms
    }
    actual_zips = {
        p.name for p in dist_dir.iterdir() if p.is_file() and p.name.endswith(".zip")
    }

    for missing_zip in sorted(set(expected_zips) - actual_zips):
        errors.append(f"missing release archive: {missing_zip}")

    for extra_zip in sorted(actual_zips - set(expected_zips)):
        errors.append(f"unexpected release archive in {dist_dir}: {extra_zip}")

    for zip_name, (goos, _goarch) in sorted(expected_zips.items()):
        zip_path = dist_dir / zip_name
        if not zip_path.is_file():
            continue
        expected_bin = f"{project}_v{version}" + (".exe" if goos == "windows" else "")
        try:
            with zipfile.ZipFile(zip_path, "r") as zf:
                infos = {info.filename: info for info in zf.infolist()}
        except zipfile.BadZipFile as exc:
            errors.append(f"corrupt zip archive {zip_name}: {exc}")
            continue

        if expected_bin not in infos:
            errors.append(
                f"archive {zip_name} does not contain expected binary {expected_bin}"
            )
        elif infos[expected_bin].file_size == 0:
            errors.append(f"archive {zip_name} contains empty binary {expected_bin}")

    manifest_asset = f"{project}_{version}_manifest.json"
    dist_manifest = dist_dir / manifest_asset
    resolved_manifest: pathlib.Path | None = None
    if dist_manifest.is_file():
        resolved_manifest = dist_manifest
    elif manifest_path.is_file():
        resolved_manifest = manifest_path
    else:
        errors.append(
            f"missing Terraform Registry manifest: neither {dist_manifest} nor {manifest_path} exists"
        )

    if resolved_manifest is not None:
        errors.extend(validate_manifest_json(resolved_manifest))

    checksums: dict[str, str] = {}
    for lineno, raw_line in enumerate(
        sums_path.read_text(encoding="utf-8").splitlines(), start=1
    ):
        if not raw_line.strip():
            continue
        m = SHA256_LINE_RE.match(raw_line)
        if not m:
            errors.append(f"{sums_path.name}:{lineno}: malformed checksum line")
            continue
        digest, asset_name = m.group(1).lower(), m.group(2)
        if asset_name in checksums:
            errors.append(f"{sums_path.name}:{lineno}: duplicate entry {asset_name}")
            continue
        checksums[asset_name] = digest

    expected_sum_assets = set(expected_zips) | {manifest_asset}
    for missing_asset in sorted(expected_sum_assets - set(checksums)):
        errors.append(f"{sums_path.name} is missing entry for {missing_asset}")

    for extra_asset in sorted(set(checksums) - expected_sum_assets):
        errors.append(f"{sums_path.name} has unexpected entry {extra_asset}")

    for zip_name in sorted(expected_zips):
        zip_path = dist_dir / zip_name
        if zip_name in checksums and zip_path.is_file():
            actual_digest = sha256_file(zip_path)
            if actual_digest != checksums[zip_name]:
                errors.append(
                    f"checksum mismatch for {zip_name}: "
                    f"expected {checksums[zip_name]}, got {actual_digest}"
                )

    if manifest_asset in checksums and resolved_manifest is not None:
        actual_manifest_digest = sha256_file(resolved_manifest)
        if actual_manifest_digest != checksums[manifest_asset]:
            errors.append(
                f"checksum mismatch for {manifest_asset}: "
                f"expected {checksums[manifest_asset]}, got {actual_manifest_digest}"
            )

    summary = (
        f"OK: {project} {version} "
        f"({len(expected_zips)} archives, {manifest_asset}, {sums_path.name} verified)"
    )
    return errors, summary


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Verify GoReleaser dist/ artifacts match Terraform Registry requirements."
    )
    parser.add_argument(
        "--dist",
        default="dist",
        help="Path to GoReleaser dist directory (default: dist).",
    )
    parser.add_argument(
        "--config",
        default=".goreleaser.yml",
        help="Path to .goreleaser.yml (default: .goreleaser.yml).",
    )
    parser.add_argument(
        "--manifest",
        default="terraform-registry-manifest.json",
        help="Path to source terraform-registry-manifest.json (default: terraform-registry-manifest.json).",
    )
    parser.add_argument(
        "--project",
        default=None,
        help=f"Override provider project name (default: project_name in config or {DEFAULT_PROJECT}).",
    )
    args = parser.parse_args(argv)

    errors, summary = check_artifacts(
        dist_dir=pathlib.Path(args.dist),
        config_path=pathlib.Path(args.config),
        manifest_path=pathlib.Path(args.manifest),
        project_override=args.project,
    )
    if errors:
        for err in errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1

    print(summary)
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
