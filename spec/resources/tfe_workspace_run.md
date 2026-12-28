<!-- Copyright (c) HashiCorp, Inc. (upstream schema) / VH & Co BV (Stackweaver spec). SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_workspace_run
tfe_alias: tfe_workspace_run
kind: resource
family: runs
origin: forked
backing_api: implemented
client_approach: go-tfe-clean
status: spec'd
upstream_file: internal/provider/resource_tfe_workspace_run.go
go_tfe_type: RunCreateOptions / RunApplyOptions
compat_doc: docs/internal/tfe-compatibility/resources/runs/tfe_workspace_run.md
---
# stackweaver_workspace_run

A **lifecycle-only** resource with no stored object of its own: on `create` it starts an apply run in
`workspace_id` and (by default) waits for it to reach `applied`; on `destroy` it starts a destroy run
and waits; `update` is a no-op. It exists to sequence runs between workspaces (e.g. apply a networking
workspace, wait, then apply an app workspace) without a VCS trigger. It orchestrates Stackweaver's
existing runs API - there is no by-id `workspace-runs` endpoint.

## Client approach

`go-tfe-clean`. The upstream resource (legacy SDKv2,
`internal/provider/resource_tfe_workspace_run.go` and `workspace_run_helpers.go`) orchestrates
runs through the `go-tfe` `Runs` service. The nested `apply {}` and `destroy {}` blocks also accept
Stackweaver run options. The native client sends those options when the provider queues a run.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | synthetic: the apply run id, or a random int for a destroy-only resource |
| `workspace_id` | string | Required | yes | - | no | workspace the run executes in |
| `apply` | list(block) max 1 | Optional | no | - | no | at-least-one-of `apply`/`destroy`; drives a create-time apply run |
| `destroy` | list(block) max 1 | Optional | no | - | no | drives a delete-time destroy run (`is-destroy: true`) |
| `apply/destroy.manual_confirm` | bool | Required (in block) | no | - | no | `false` → provider auto-confirms via `POST /runs/:id/actions/apply`; `true` → waits for out-of-band confirm |
| `apply/destroy.message` | string | Optional | no | - | no | run `message` on create |
| `apply/destroy.retry` | bool | Optional | no | `true` | no | provider-side: retry errored runs |
| `apply/destroy.retry_attempts` | int | Optional | no | `3` | no | provider-side |
| `apply/destroy.retry_backoff_min` | int | Optional | no | `1` | no | provider-side (seconds) |
| `apply/destroy.retry_backoff_max` | int | Optional | no | `30` | no | provider-side (seconds) |
| `apply/destroy.wait_for_run` | bool | Optional | no | `true` | no | provider-side: poll to completion; `false` = fire-and-forget (relies on server-side `auto-apply`) |
| `apply/destroy.target_addrs` | list(string) | Optional | no | - | no | resource or module addresses sent as `target-addrs`; an empty list queues an untargeted run (needs the Stackweaver release after 5.192.0) |
| `apply.replace_addrs` | list(string) | Optional | no | - | no | apply only; resource instance addresses sent as `replace-addrs` (needs the Stackweaver release after 5.192.0) |
| `apply/destroy.refresh` | bool | Optional | no | `true` | no | sent as `refresh: false` when `false`; omitted when `true` (needs the Stackweaver release after 5.192.0) |
| `apply.refresh_only` | bool | Optional | no | `false` | no | apply only; sent as `refresh-only: true` when `true`, omitted when `false`; refused at plan time with `refresh = false` (needs the Stackweaver release after 5.192.0) |
| `apply/destroy.variables` | map(string) | Optional | no | - | yes | run-specific Terraform input variables as HCL expressions sent as `variables` (`[{"key","value"}]`); values are never read back from the API and remain stored in Terraform state; requires workspace variables write permission (needs the Stackweaver release after 5.192.0) |

## Wire contract

- **Create (apply block):** Queue the run with `POST /runs`. The native client sends non-default run
  options as `target-addrs`, `replace-addrs`, `refresh: false`, `refresh-only: true` and `variables`
  (sorted by key as `[{"key","value"}]`). If all options are omitted or at their defaults, the
  provider keeps using stock `go-tfe` `Runs.Create`, with the same request as before. In wait mode,
  the provider polls via `Runs.Read`, confirms the run via `Runs.Apply` when needed, and waits for
  completion. With `replace_addrs` set, the provider retries a failure only when it can confirm it
  happened before apply. Other failures return the failed run ID and stop retries.
- **Run variable diagnostics:** The provider redacts simple variable values in API errors during run
  creation. If a value requires suppressing the API detail, the diagnostic keeps the HTTP status.
  For a 403 it asks the caller to check permissions to queue runs and write workspace variables.
  For other statuses it lists the affected variable keys and suggests checking their HCL expressions.
  Native run creation preserves the status and redacted detail of documented API errors, including 404 responses.
  Transport errors and responses without an API error document retain the client's original error.
- **Create (destroy block, on resource delete):** same, with `IsDestroy: true` -> `is-destroy` on the
  wire, plus any configured `target-addrs`, `refresh: false`, and `variables`. `replace_addrs` and
  `refresh_only` are absent from the `destroy` schema because Stackweaver refuses them on destroy runs.
- **Validation:** The plan refuses empty address strings, null list or map members, and
  `apply.0.refresh_only = true` with `apply.0.refresh = false`. Options unknown during planning must
  resolve before the provider stores them or uses them to start a run. The provider refuses to queue
  a destroy run with malformed options in state. Both blocks require valid Terraform input variable
  names as keys. The provider checks them during planning and before saving the options or starting
  a run. The diagnostic names the block and omits the invalid key.
- **Read:** for an apply resource, `Runs.Read(id)` -> `GET /runs/:id`; a destroy-only resource has no
  server object to read (returns without touching state). Read does not overwrite configured block
  options or `variables` (whose values are never returned by the API), so state keeps the configured
  values and re-plans are empty. No `workspace-runs` endpoint exists.
- **Update:** validates the block options and is otherwise a no-op (changing block options alone updates
  state without starting a new run).
- **Delete:** starts a destroy run via the same create, poll and confirm flow.
- **JSON:API type:** `runs`. Server-side compatibility fixes this resource depends on:
  `resolveRunOperation` binds go-tfe's real `auto-apply`+`plan-only` (the non-standard `operation` /
  `auto-apply-after-plan` bindings remain as **additive fallbacks** for the frontend, not what the
  provider sends); a run with no configuration-version falls back to the workspace's **latest**;
  `GET /runs/:id/task-stages` returns an empty paginated list (no run-tasks subsystem); `is-confirmable`
  mirrors `permissions.can-apply`; `has-changes` counts destroy operations. No write-only fields.

## Acceptance criteria (these ARE the test)

Concrete, testable - the `implement` pipeline generates fixture assertions from these.

1. `apply` of a fixture (workspace with an uploaded config, `apply { manual_confirm = false }`) starts a
   real run that reaches **`applied`**; `id` is set to the apply run id and round-trips into state.
2. `plan -detailed-exitcode` after apply shows **no drift** (exit 0).
3. `workspace_id` is ForceNew - changing it recreates.
4. `destroy` with a `destroy { manual_confirm = false }` block starts a **destroy run** (`is-destroy`)
   that reaches `applied`; after that the apply run id is gone from state.
5. `update` is a no-op - changing a provider-side field (e.g. `message`) does not start a new run.
6. `wait_for_run = true` (default) apply-and-wait: the provider polls `is-confirmable`, confirms via
   `POST /runs/:id/actions/apply`, and the run reaches `applied` (does not hang at `planned`).
7. `wait_for_run = false, manual_confirm = false` fire-and-forget: the run auto-applies server-side via
   `auto-apply:true` and does not hang at `planned`.
8. A normal run with `target_addrs`, `replace_addrs`, `refresh = false` and `variables` sends those
   attributes. A separate refresh-only run sends `refresh-only: true` and uses the default refresh
   behavior. Configured values survive a state refresh with an empty follow-up plan. Changing only
   those values updates state without starting a run.
9. `apply { refresh_only = true, refresh = false }` fails at plan time before contacting the API.

## Runtime criterion

The run **is** the behavior - not CRUD. Verified live: creating the resource starts a real run that
plans, waits at `planned`, is confirmed, and reaches `applied`; destroying it starts a destroy run that
reaches `applied`. The apply-and-wait confirmation and the destroy path both exercise the real
`POST /runs/:id/actions/apply` transition against a runner (remote or agent).

## Docs + example

- Provider docs page: `website/docs/r/workspace_run.html.markdown` - `workspace_id`, the `apply {}` /
  `destroy {}` blocks, the run options (`target_addrs`, `replace_addrs`, `refresh`, `refresh_only`,
  `variables`) needing the Stackweaver release after 5.192.0, the sensitive state note for `variables`,
  the no-op update rule, and the lifecycle-only / no-import nature.
- Example: `examples/resources/stackweaver_workspace_run/resource.tf` - a workspace + a
  `stackweaver_workspace_run` with `apply { manual_confirm = false }` and
  `destroy { manual_confirm = false }`.

## Divergences from upstream / TFE

When run options are omitted or left at their defaults, the resource sends the same `go-tfe` bytes
as upstream. Setting `target_addrs`, `replace_addrs`, `refresh`, `refresh_only` or `variables`
to a non-default value needs the Stackweaver release after 5.192.0. The API never returns variable
values. Terraform keeps them in state. Setting run variables requires workspace variables write
permission (Stackweaver answers 403 without it).
