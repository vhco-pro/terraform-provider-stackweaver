<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
# Repository instructions

Read the personal conventions at
https://github.com/vhco-pro/docs/blob/9ee5506f3c7a5e373f0b9adaaef55c6ba7ec2a6b/AGENTS.md
and follow the task routes there before implementation.

For all code, read conventions/coding.md at that revision. Before diagnosing a failure,
writing or changing a test, or claiming that a run proves a change, read conventions/testing.md.
To specify, plan or implement a feature, read conventions/feature-documents.md.
For Go, also read conventions/go.md; for CI and releases, conventions/delivery.md and
knowledge/shared-delivery.md. For an HTTP API client, read conventions/http-api.md.
Edit all prose a reader will see, including commit messages and PR and issue bodies, with
guides/humanize-prose.md.
When onboarding or bootstrapping, read the matching guides/ page.

Load only the relevant documents. If they are inaccessible, report it and stop.
Preserve this repository's local instructions; report a conflict instead of
silently overriding either source.

Feature documents: plan/features/

## What this repository is

The Terraform provider for Stackweaver, derived from `hashicorp/terraform-provider-tfe`
(see `FORK-NOTICE.md`). It is a pure client of the Stackweaver `/api/v2` API. Every Stackweaver
capability an organization, project or workspace can configure gets a native provider surface
here; the Stackweaver repository records each one in its provider plan
(`docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md`).

## Local rules

- **Per-resource contracts stay in `spec/`.** `spec/resources/<name>.md` and
  `spec/data-sources/<name>.md` hold each surface's schema, wire contract and acceptance
  criteria, indexed by `spec/README.md`; `plan/plan.md` and `plan/tasks.md` record the original
  build. A feature document under `plan/features/` groups one coherent change, and its tasks
  update the per-resource spec files it touches in the same feature, so `spec/` keeps describing
  the current surface.
- **Never change the TFE wire contract.** Forked `tfe_*` resources keep the bytes stock `go-tfe`
  sends and reads. Stackweaver additions are native attributes, resources or data sources.
  Never fork `go-tfe`; native endpoints go through `internal/stackweaver/`.
- **Upstream sync is diff-based**, never `git merge` from the fetch-only `upstream` remote.
  Keep Stackweaver deltas in marked seams so backports stay small.
- Conventional commits (`feat(provider): ...`, `fix(client): ...`). Never credit an AI
  assistant. Never use em-dashes or en-dashes.
- Feature work lands through one PR per feature. The agent merges a PR that is a contract-verified
  change under the `contract_verified_merge` classes in `.vh-adlc/loop.yaml` (vh-adlc 0.48.0 or later);
  the owner merges every other PR.

## Local commands

| Purpose | Command |
| --- | --- |
| Build and vet | `go build ./... && go vet ./...` |
| Unit tests (what CI runs) | `make test` |
| Lint | `golangci-lint run --new-from-rev=origin/main` (main carries existing findings; new code adds none) |
| Acceptance tests | `make testacc` against a live Stackweaver stack, with `TFE_HOSTNAME`, `TFE_TOKEN` and a `~/.terraformrc` `dev_overrides` block pointing at the built binary |

For acceptance runs from the Stackweaver monorepo, provision an isolated worktree slot with
`scripts/agent-slot.sh create` in a monorepo worktree and point `TFE_HOSTNAME` at that slot's
API, never at a shared stack. A test cleans up only the objects it created.

The repository is public: hosted CI (`.github/workflows/ci.yml`) runs on pull requests and
`main`. A release is a pushed `vX.Y.Z` tag; `release.yml` builds with goreleaser, signs and
publishes the GitHub release the Terraform Registry ingests.
