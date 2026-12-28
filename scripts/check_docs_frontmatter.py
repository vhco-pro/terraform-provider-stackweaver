#!/usr/bin/env python3
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
"""Validate Terraform Registry frontmatter for pages under website/docs."""

from __future__ import annotations

import argparse
import pathlib
import re
import sys

ALLOWED_KEYS = frozenset({"layout", "page_title", "description", "subcategory"})
REQUIRED_KEYS = ("page_title", "description")
KEY_VALUE_RE = re.compile(r"^([A-Za-z0-9_-]+)\s*:(.*)$")
BLOCK_SCALAR_RE = re.compile(r"^[|>][+-]?[1-9]?$|^[|>][1-9][+-]?$")


def parse_quoted_scalar(raw: str) -> tuple[str | None, str | None]:
    """Parse a single- or double-quoted YAML scalar.

    Returns (value, error).
    """
    quote = raw[0]
    i = 1
    chars: list[str] = []
    n = len(raw)

    while i < n:
        ch = raw[i]
        if quote == '"':
            if ch == "\\":
                if i + 1 >= n:
                    return None, "unclosed quote"
                chars.append(raw[i + 1])
                i += 2
                continue
            if ch == '"':
                rest = raw[i + 1 :].strip()
                if rest and not rest.startswith("#"):
                    return None, f"unexpected trailing content after closing quote: {rest!r}"
                return "".join(chars), None
            chars.append(ch)
            i += 1
        else:
            if ch == "'":
                if i + 1 < n and raw[i + 1] == "'":
                    chars.append("'")
                    i += 2
                    continue
                rest = raw[i + 1 :].strip()
                if rest and not rest.startswith("#"):
                    return None, f"unexpected trailing content after closing quote: {rest!r}"
                return "".join(chars), None
            chars.append(ch)
            i += 1

    return None, "unclosed quote"


def strip_plain_comment(raw: str) -> str:
    """Remove an inline YAML comment preceded by whitespace from a plain scalar."""
    for i, ch in enumerate(raw):
        if ch == "#" and i > 0 and raw[i - 1].isspace():
            return raw[:i].rstrip()
    return raw.strip()


def check_page(path: pathlib.Path, root: pathlib.Path) -> list[str]:
    rel = path.relative_to(root).as_posix()
    text = path.read_text(encoding="utf-8")
    lines = text.splitlines()

    if not lines or lines[0].strip() != "---":
        return [f"{rel}: missing frontmatter opening '---'"]

    close_idx: int | None = None
    for idx in range(1, len(lines)):
        if lines[idx].strip() == "---":
            close_idx = idx
            break

    if close_idx is None:
        return [f"{rel}: missing frontmatter closing '---'"]

    errors: list[str] = []
    fm_lines = lines[1:close_idx]
    body_lines = lines[close_idx + 1 :]

    fields: dict[str, str] = {}
    seen_keys: set[str] = set()

    block_key: str | None = None
    block_start_line = 0
    block_indent: int | None = None
    block_content: list[str] = []

    def finalize_block() -> bool:
        """Close the active block scalar. Returns True if it had content."""
        nonlocal block_key, block_start_line, block_indent, block_content
        assert block_key is not None
        value = "\n".join(block_content).strip()
        has_content = bool(value)
        if has_content:
            fields[block_key] = value
        else:
            errors.append(
                f"{rel}:{block_start_line}: {block_key}: block scalar must have indented content"
            )
        block_key = None
        block_start_line = 0
        block_indent = None
        block_content = []
        return has_content

    for offset, line in enumerate(fm_lines):
        lineno = offset + 2

        if block_key is not None:
            if not line.strip():
                block_content.append("")
                continue
            if line.startswith("\t"):
                errors.append(
                    f"{rel}:{lineno}: {block_key}: tab indentation is not allowed in frontmatter"
                )
                continue
            if line.startswith(" "):
                indent = len(line) - len(line.lstrip(" "))
                if block_indent is None:
                    block_indent = indent
                elif indent < block_indent:
                    errors.append(
                        f"{rel}:{lineno}: {block_key}: inconsistent indentation in block scalar"
                    )
                    continue
                block_content.append(line[block_indent:])
                continue

            # Column 0 non-blank line terminates the block scalar.
            prev_key = block_key
            had_content = finalize_block()
            if not had_content and not KEY_VALUE_RE.match(line):
                errors.append(
                    f"{rel}:{lineno}: {prev_key}: unindented line inside block scalar"
                )
                continue

        stripped = line.strip()
        if not stripped or stripped.startswith("#"):
            continue

        if line.startswith((" ", "\t")):
            errors.append(f"{rel}:{lineno}: unexpected indentation outside block scalar")
            continue

        match = KEY_VALUE_RE.match(line)
        if not match:
            errors.append(f"{rel}:{lineno}: invalid frontmatter line: {line!r}")
            continue

        key, rest = match.group(1), match.group(2).strip()
        if key not in ALLOWED_KEYS:
            errors.append(f"{rel}:{lineno}: unknown frontmatter key {key!r}")
            continue

        if key in seen_keys:
            errors.append(f"{rel}:{lineno}: duplicate frontmatter key {key!r}")
            continue
        seen_keys.add(key)

        if BLOCK_SCALAR_RE.match(rest):
            block_key = key
            block_start_line = lineno
            block_indent = None
            block_content = []
            continue

        if not rest:
            errors.append(f"{rel}:{lineno}: {key}: empty value")
            continue

        if rest[0] in ('"', "'"):
            value, err = parse_quoted_scalar(rest)
            if err is not None:
                errors.append(f"{rel}:{lineno}: {key}: {err}")
                continue
            assert value is not None
            if not value.strip():
                errors.append(f"{rel}:{lineno}: {key}: empty value")
                continue
            fields[key] = value.strip()
            continue

        plain = strip_plain_comment(rest)
        if not plain:
            errors.append(f"{rel}:{lineno}: {key}: empty value")
            continue
        fields[key] = plain

    if block_key is not None:
        finalize_block()

    for req in REQUIRED_KEYS:
        if req not in seen_keys:
            errors.append(f"{rel}: missing required frontmatter field {req!r}")
        elif req not in fields:
            # Already reported a parse/empty error for this key.
            pass

    if not "".join(body_lines).strip():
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
