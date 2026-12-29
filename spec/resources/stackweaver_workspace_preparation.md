<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_workspace_preparation
tfe_alias: n/a
kind: resource
family: workspaces
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec)
---
# stackweaver_workspace_preparation

**Native resource - no TFE equivalent.** Manages the generator tool of one workspace: CDK Terrain or a
command of the workspace's own, which runs before the plan. Registered as
`stackweaver_workspace_preparation` only (no `tfe_` alias). It is a separate resource because
`stackweaver_workspace` is a fork of the TFE resource on an unmodified client.

Declare at most one `stackweaver_workspace_preparation` per workspace.

## Client approach

`native-client`. Served by `WorkspacePreparationService` in
`internal/stackweaver/workspace_preparation.go` (`Read`, `Update`, `Clear`), a framework resource in
`internal/provider/resource_stackweaver_workspace_preparation.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | the workspace ID |
| `workspace_id` | string | Required | yes | - | no | |
| `tool` | string | Required | no | - | no | `cdk-terrain` or `custom`; not empty. The API lists the tools at `GET /preparation-tools` and refuses an unknown one, so the schema does not fix the list |
| `directory` | string | Optional+Computed | no | `""` | no | relative to the repository root, `""` is the root; plan-time: a clean path (no leading `/` or `./`, no trailing `/`, no `.` or `..` segment, no surrounding whitespace) |
| `command` | string | Optional+Computed | no | `""` | no | `""` uses the command of the language; plan-time: no surrounding whitespace, because the API trims it |
| `run_image_id` | string | Optional | no | - | no | an OpenTofu run image of the organization; canonical lowercase UUID (plan-time); removing it sends `null` |
| `resolved_command` | string | Computed | - | - | no | what the last preparation ran; `""` until one has; no `UseStateForUnknown`, because it changes on its own |
| `resolved_image` | string | Computed | - | - | no | as above |
| `language` | string | Computed | - | - | no | as above |

Plan-time check across attributes: the `custom` tool needs a non-blank `command` and a `run_image_id`.

## Wire contract

- **Create and update:** `PATCH /workspaces/:id/preparation` with `data.type = "workspace-preparation"`,
  `data.id` the workspace ID and every argument in `data.attributes`: `tool`, `directory`, `command`
  and `run-image-id` (`null` when the argument is not configured, which removes the image).
- **Read:** `GET /workspaces/:id/preparation`. A workspace whose `tool` is empty has nothing to manage,
  so the resource leaves the state. A documented 404 does too. The API answers `""` for a run image
  that is not set, which the resource stores as null.
- **Delete:** `PATCH` with `tool = ""` only, which removes the command, directory and run image as well.
  A documented 404 counts as done.
- **Errors:** 403, 404 and 422 surface their API text. A 422 names the reason, for example a custom
  tool without a command and an image, a run image of another organization or of the Ansible kind, or
  a working directory that is or contains the prepare directory.
- **Import:** `<workspace_id>`.

## Acceptance criteria (these ARE the test)

1. On a workspace and a run image the test creates in the isolated test slot,
   `stackweaver_workspace_preparation` shows the reason of a refused directory, sets `cdk-terrain` with a
   directory, plans nothing the second time, imports by workspace ID and verifies, changes to `custom`
   with a command and the run image, removes the run image again, shows a change made outside Terraform
   as drift, and creates the resource again after the tool was removed outside Terraform. After the
   destroy, the API reports no tool for the workspace
   (`TestAccStackweaverWorkspacePreparation_basic`).
2. Plan-time refusals: `custom` without a command, `custom` without a run image and a directory with a
   leading `./` and a trailing `/` fail before any request
   (`TestAccStackweaverWorkspacePreparation_refusedAtPlan`).
3. Unit tests against a fake API cover schema and registration, the attribute and cross-attribute
   validation, the lifecycle (every argument sent, `null` for a missing run image, an empty tool on
   delete), a read of a workspace without a tool, a gone workspace, drift on read, the reason of a 422
   and import.

## Docs + example

- Provider docs page: `website/docs/r/workspace_preparation.html.markdown`.
- Example: `examples/resources/stackweaver_workspace_preparation/resource.tf`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
