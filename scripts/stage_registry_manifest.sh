#!/usr/bin/env bash
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
set -euo pipefail

shopt -s nullglob
sums=(dist/*_SHA256SUMS)
if [[ "${#sums[@]}" != 1 ]]; then
  echo 'Expected exactly one SHA256SUMS file in dist/' >&2
  exit 1
fi

manifest="${sums[0]%_SHA256SUMS}_manifest.json"
if [[ ! -e "$manifest" ]]; then
  cp terraform-registry-manifest.json "$manifest"
fi
