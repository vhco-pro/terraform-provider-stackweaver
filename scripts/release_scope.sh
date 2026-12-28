#!/usr/bin/env bash
# Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
set -euo pipefail

if [[ "$GITHUB_EVENT_NAME" == workflow_dispatch || "$GITHUB_REF" == refs/heads/main ]]; then
  echo 'run=true' >> "$GITHUB_OUTPUT"
  exit 0
fi

if ! base=$(git merge-base origin/main HEAD); then
  echo 'Could not resolve the merge base with main. Running the release build.' >&2
  echo 'run=true' >> "$GITHUB_OUTPUT"
  exit 0
fi

# Treat renames as a deletion and an addition so both paths can select the build.
if git diff --quiet --no-renames "$base" HEAD -- \
  .goreleaser.yml .github/workflows/ci.yml .github/workflows/release.yml \
  go.mod go.sum go.work go.work.sum vendor/ internal/ version/ \
  ':(glob)**/*.go' ':(glob)**/*.s' ':(glob)**/*.syso' \
  'README*' 'LICENSE*' 'CHANGELOG*' \
  terraform-registry-manifest.json scripts/check_release_artifacts.py \
  scripts/test_check_release_artifacts.py scripts/release_scope.sh \
  scripts/test_release_scope.py scripts/requirements.txt \
  ':(exclude,glob)**/*_test.go' ':(exclude,glob)**/testdata/**' \
  ':(exclude,glob)**/test-fixtures/**'; then
  echo 'run=false' >> "$GITHUB_OUTPUT"
else
  status=$?
  if [[ "$status" != 1 ]]; then
    exit "$status"
  fi
  echo 'run=true' >> "$GITHUB_OUTPUT"
fi
