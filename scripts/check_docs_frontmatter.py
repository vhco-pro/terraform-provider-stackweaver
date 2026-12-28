#!/usr/bin/env python3
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
"""Validate Terraform Registry frontmatter for pages under website/docs."""

from __future__ import annotations

import argparse
import pathlib
import sys

import yaml

ALLOWED_KEYS = frozenset({"layout", "page_title", "description", "subcategory"})
REQUIRED_KEYS = ("page_title", "description")


def check_page(path: pathlib.Path, root: pathlib.Path) -> list[str]:
    rel = path.relative_to(root).as_posix()
    text = path.read_text(encoding="utf-8")
    lines = text.splitlines(keepends=True)

    if not lines or lines[0].strip() != "---":
        return [f"{rel}: missing frontmatter opening '---'"]

    close_idx: int | None = None
    for idx in range(1, len(lines)):
        if lines[idx].rstrip() == "---":
            close_idx = idx
            break

    if close_idx is None:
        return [f"{rel}: missing frontmatter closing '---'"]

    errors: list[str] = []
    try:
        # Keep key nodes so duplicate fields retain their line numbers.
        fields = yaml.compose("".join(lines[1:close_idx]), Loader=yaml.SafeLoader)
    except yaml.MarkedYAMLError as exc:
        mark = exc.context_mark or exc.problem_mark
        line = mark.line + 2 if mark else 2
        return [f"{rel}:{line}: invalid frontmatter YAML: {exc.problem}"]
    except yaml.YAMLError as exc:
        return [f"{rel}: invalid frontmatter YAML: {exc}"]

    if fields is not None and (
        not isinstance(fields, yaml.MappingNode) or fields.tag != "tag:yaml.org,2002:map"
    ):
        return [f"{rel}: frontmatter must be a YAML mapping"]

    seen_keys: set[str] = set()
    entries = fields.value if fields is not None else []
    for key_node, value_node in entries:
        lineno = key_node.start_mark.line + 2
        if not isinstance(key_node, yaml.ScalarNode) or key_node.tag != "tag:yaml.org,2002:str":
            errors.append(f"{rel}:{lineno}: frontmatter key must be a string")
            continue
        if key_node.value not in ALLOWED_KEYS:
            errors.append(f"{rel}:{lineno}: unknown frontmatter key {key_node.value!r}")
            continue

        key = key_node.value
        if key in seen_keys:
            errors.append(f"{rel}:{lineno}: duplicate frontmatter key {key!r}")
            continue
        seen_keys.add(key)

        if (
            not isinstance(value_node, yaml.ScalarNode)
            or value_node.tag != "tag:yaml.org,2002:str"
            or not value_node.value.strip()
        ):
            errors.append(f"{rel}:{lineno}: {key} must be a nonempty string")

    for key in REQUIRED_KEYS:
        if key not in seen_keys:
            errors.append(f"{rel}: missing required frontmatter field {key!r}")

    if not "".join(lines[close_idx + 1 :]).strip():
        errors.append(f"{rel}: document body is empty")

    return errors


def find_doc_pages(docs_dir: pathlib.Path) -> list[pathlib.Path]:
    pages = [
        p
        for p in sorted(docs_dir.rglob("*"))
        if p.is_file() and p.suffix in (".markdown", ".md")
    ]
    return pages


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(
        description="Verify Terraform Registry frontmatter for documentation pages."
    )
    parser.add_argument(
        "docs_dir",
        nargs="?",
        default="website/docs",
        help="Path to the documentation root directory (default: website/docs).",
    )
    args = parser.parse_args(argv)

    docs_dir = pathlib.Path(args.docs_dir)
    if not docs_dir.is_dir():
        print(f"ERROR: docs directory not found: {docs_dir}", file=sys.stderr)
        return 1

    pages = find_doc_pages(docs_dir)
    if not pages:
        print(f"ERROR: no documentation pages found under {docs_dir}", file=sys.stderr)
        return 1

    all_errors: list[str] = []
    for page in pages:
        all_errors.extend(check_page(page, docs_dir))

    if all_errors:
        for err in all_errors:
            print(f"ERROR: {err}", file=sys.stderr)
        return 1

    print(f"OK: checked {len(pages)} pages under {docs_dir}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
