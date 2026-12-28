<!-- Copyright (c) HashiCorp, Inc. (upstream schema) / VH & Co BV (Stackweaver spec). SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_workspace
tfe_alias: tfe_workspace
kind: resource
family: workspaces
origin: forked
backing_api: implemented
client_approach: go-tfe-clean
status: spec'd
upstream_file: internal/provider/resource_tfe_workspace.go
go_tfe_type: Workspace (WorkspaceCreateOptions / WorkspaceUpdateOptions)
compat_doc: docs/internal/tfe-compatibility/resources/workspaces/tfe_workspace.md
---
# stackweaver_workspace

The flagship resource: a workspace is the unit that holds Terraform config, state, variables and runs.
It can be CLI/API-driven or VCS-driven, and carries execution, VCS, and tagging settings. Maps 1:1 onto
Stackweaver's workspace concept (`ws-`-prefixed id).

## Client approach

`go-tfe-clean`. The upstream resource is a legacy SDKv2 resource
(`internal/provider/resource_tfe_workspace.go:31`) driving `go-tfe`'s `Workspaces` service verbatim
(`Create`, `ReadByIDWithOptions`/`ReadByID`, `UpdateByID`, `SafeDeleteByID`/`DeleteByID`, plus
`AddTags`/`RemoveTags` and `AddRemoteStateConsumers`/`RemoveRemoteStateConsumers`). Stackweaver serves
the stock `workspaces` JSON:API shape unchanged
(`docs/internal/tfe-compatibility/resources/workspaces/tfe_workspace.md`), including the `vcs-repo`
attribute object, the `agent-pool` relationship, and the `setting-overwrites` object required by
`tfe_workspace_settings`; no wrapper.

## Schema

Top-level attributes (kebab-case wire names in Notes where they differ):

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | `ws-` primary id |
| `name` | string | Required | no | - | no | unique in org; rename changes URL, not ForceNew |
| `organization` | string | Optional+Computed | yes | provider default | no | org name |
| `description` | string | Optional+Computed | no | - | no | |
| `agent_pool_id` | string | Optional+Computed | no | - | no | **deprecated** (use `tfe_workspace_settings`); conflicts with `operations`; sets `setting-overwrites` |
| `execution_mode` | string | Optional+Computed | no | - | no | **deprecated**; `remote`/`local`/`agent`; conflicts with `operations`; sets `setting-overwrites` |
| `operations` | bool | Optional+Computed | no | - | no | **deprecated**; conflicts with `execution_mode`/`agent_pool_id`; reads back `true` |
| `allow_destroy_plan` | bool | Optional | no | `true` | no | |
| `auto_apply` | bool | Optional+Computed | no | - | no | |
| `auto_apply_run_trigger` | bool | Optional | no | `false` | no | |
| `file_triggers_enabled` | bool | Optional | no | `true` | no | |
| `global_remote_state` | bool | Optional+Computed | no | - | no | deprecated on this resource; use `tfe_workspace_settings` |
| `queue_all_runs` | bool | Optional | no | `true` (provider) | no | TFE API default is `false`; provider defaults `true` |
| `speculative_enabled` | bool | Optional | no | `true` | no | |
| `structured_run_output_enabled` | bool | Optional | no | `true` | no | |
| `assessments_enabled` | bool | Optional+Computed | no | - | no | drift/health assessments |
| `project_id` | string | Optional+Computed | no | - | no | `project` relationship; changing it moves the workspace in place in the Stackweaver release after 5.192.0 |
| `source_name` | string | Optional | no | - | no | requires `source_url`; "Created via <name>" |
| `source_url` | string | Optional | no | - | no | requires `source_name`; must be http(s) |
| `tag_names` | set(string) | Optional+Computed | no | - | no | via `AddTags`/`RemoveTags`; lowercase alnum + `:_-`, begin/end alnum |
| `tags` | map(string) | Optional+Computed | no | - | no | direct key-value tag bindings |
| `ignore_additional_tags` | bool | Optional | no | `false` | no | excludes unconfigured keys from `tags` in state |
| `terraform_version` | string | Optional+Computed | no | - | no | exact or constraint |
| `trigger_prefixes` | list(string) | Optional | no | - | no | conflicts with `trigger_patterns` |
| `trigger_patterns` | list(string) | Optional | no | - | no | conflicts with `trigger_prefixes` |
| `working_directory` | string | Optional | no | `""` | no | |
| `vcs_repo` | block (0/1) | Optional | no | - | no | VCS-driven workflow; see block below |
| `force_delete` | bool | Optional | no | `false` | no | force (unsafe) delete on destroy |
| `resource_count` | int | Computed | - | - | no | returned `0` by Stackweaver |
| `inherits_project_auto_destroy` | bool | Computed | - | - | no | out of scope (see Divergences) |
| `effective_tags` | map(string) | Computed | - | - | no | direct and inherited key-value tags |

Native settings:

Every native attribute is Optional and Computed with no default and is never ForceNew. An attribute
absent from configuration is never sent, so the server keeps its value and the read puts it in state;
a TFE configuration plans no change. They need Stackweaver 5.130.0 or later.

| Attribute | Type | Wire key | Reset value | Read mapping |
|-----------|------|----------|-------------|--------------|
| `run_timeout` | int, 0 to 86400 (plan-time check) | `run-timeout` | `0`, inherit from the project | as read; the API omits 0, so absent is 0 |
| `run_image_id` | string | `run-image-id` | `""`, inherit | null is `""` |
| `identity_binding_id` | string | `identity-binding-id` | `""`, inherit | null is `""` |
| `provider_lock_mode` | string, `inherit`, `readonly` (plan-time check) | `provider-lock-mode` | `inherit` | as read; absent is `""` |
| `auto_apply_policy` | string, `all-changes`, `creates-and-updates`, `creates-only` (plan-time check) | `auto-apply-policy` | none (server create default `all-changes`) | as read; absent on an older API is `""` |
| `plan_expiry_hours` | int, 0 to 8760 (plan-time check) | `plan-expiry-hours` | none (server create default `336`; `0` disables expiry) | as read; absent on an older API is `0` |

`auto_apply_policy` and `plan_expiry_hours` need the Stackweaver release after 5.192.0. They do not inherit from the project. On an older API that ignores them, an omitted configuration plans no change, and a configured value shows again on the next plan.

A `CustomizeDiff` step plans a configured `""` over a set string as an in-place update known after
apply (the SDKv2 plugin drops it otherwise), and the update takes the `""` from the raw configuration.

VCS repo block (`vcs_repo { ... }`, `TypeList` MaxItems=1; sent as the `vcs-repo` attribute object,
`VCSRepoOptions` fields are `json:` not `jsonapi:`):

| Attribute | Type | Req/Opt | Wire (json) | Notes |
|-----------|------|---------|-------------|-------|
| `identifier` | string | Required | `identifier` | e.g. `owner/repo` |
| `branch` | string | Optional | `branch` | default resolves to `main` server-side |
| `ingress_submodules` | bool | Optional | `ingress-submodules` | default `false` |
| `oauth_token_id` | string | Optional | `oauth-token-id` | Stackweaver VCS connection UUID; conflicts with `github_app_installation_id`; `AtLeastOneOf` the two |
| `github_app_installation_id` | string | Optional | `github-app-installation-id` | conflicts with `oauth_token_id`; `AtLeastOneOf` the two |
| `tags_regex` | string | Optional | `tags-regex` | tag-triggered runs; conflicts with `trigger_patterns`/`trigger_prefixes` |

## Wire contract

- **Create:** `Workspaces.Create(org, WorkspaceCreateOptions)` → `POST /organizations/:org/workspaces`.
  Booleans are `*bool omitempty`, so only configured/known values are sent. `execution_mode` /
  `agent_pool_id` / `operations` each set `setting-overwrites` (`execution-mode` + `agent-pool` = true);
  when none is set the provider sends `setting-overwrites` explicitly `false/false` to defer to
  project/org defaults. `tag_names` go out as the `tags` **relationship**. The `tags` map goes out as
  `tag-bindings`. `project_id` goes out as the `project` relationship. `vcs-repo`
  is a nested attribute object.
- **Read:** `Workspaces.ReadByIDWithOptions(id, {Include:[effective-tag-bindings]})` →
  `GET /workspaces/:id?include=effective-tag-bindings`, with a fallback to `ReadByID`
  (`GET /workspaces/:id`) if the include is unsupported. Response must carry `agent-pool` as a
  **relationship**, `setting-overwrites`, and `vcs-repo` (with `oauth-token-id`,
  `github-app-installation-id`, `branch`, `ingress-submodules`, `tags-regex`) when VCS is configured.
- **Update:** `Workspaces.UpdateByID(id, WorkspaceUpdateOptions)` → `PATCH /workspaces/:id`. Same
  attribute + `vcs-repo` handling. `tag_names` diffs are applied out-of-band via `AddTags`/`RemoveTags`
  (`POST`/`DELETE /workspaces/:id/relationships/tags`). Removing the `vcs_repo` block calls
  `RemoveVCSConnectionByID`. Changes to `tags` alone trigger an update. With
  `ignore_additional_tags = true`, setting `tags = {}` leaves the bindings on the workspace and
  removes them from the `tags` state attribute. A nonempty `tag-bindings` relationship replaces the
  workspace's direct tags with the supplied set. When `project_id` and `identity_binding_id` both
  change, one native `PATCH /workspaces/:id` carries the project relationship, the binding, changed
  execution settings, flags being turned off and a tighter `auto_apply_policy`. With no binding
  change, the go-tfe PATCH moves the workspace, updates execution settings and turns off either flag
  if requested. A native PATCH applies a tighter policy before that go-tfe move. Enabling either flag,
  loosening the policy, disconnecting VCS and `DeleteAllTagBindings` wait until the API accepts the move.
  Before a move with a planned policy change, a native GET checks the current policy against the
  plan's prior value. A mismatch stops the apply before any workspace write and requires a new plan.
  The standalone policy PATCH before a move has no API precondition, so it can overwrite a concurrent policy edit made after that GET.
- **Delete:** default is **safe-delete** - `Workspaces.SafeDeleteByID(id)` →
  `POST /workspaces/:id/actions/safe-delete` (gated on `permissions.can-force-delete` being present in
  the response, which Stackweaver advertises as `true`). With `force_delete = true`,
  `Workspaces.DeleteByID(id)` → `DELETE /workspaces/:id`. Safe-delete refuses (409) a workspace that
  still manages resources.
- **Native settings:** after the go-tfe create or update, one native `PATCH /workspaces/:id` (JSON:API
  type `workspaces`) carries the remaining configured native settings whose value differs from state.
  Updates to `auto_apply_policy`, `identity_binding_id` and `plan_expiry_hours` use the planned
  changes, including the effect of `lifecycle.ignore_changes`.
  Every read follows the go-tfe read with a native `GET /workspaces/:id`.
  The create is a `CreateContext`: after it, a refused native PATCH is a warning naming the settings
  and the state holds the values read back, so the workspace is never tainted; on update it is an
  error. Before enabling `auto_apply` or `auto_apply_run_trigger`, the provider confirms any
  restrictive `auto_apply_policy` (`creates-and-updates` or `creates-only`) on the server, even when
  the plan keeps the same policy. An identity binding must be one the workspace's agent pool offers,
  or the API refuses it.
- **JSON:API type:** `workspaces`. No sensitive/write-only fields on this resource. `resource_count`
  reads back `0`; `operations` reads back `true`.
- **Agent pool policy rules:** `execution-mode: remote` clears the workspace's `agent-pool-id`. The
  API checks a non-empty `agent-pool-id` against the resulting mode, the stored one when the request
  omits `execution-mode` (`applyPoolAssignment`, `workspaces.go:124-132` at `70610744d`), and refuses
  it for a mode other than `agent` with 422 "agent-pool-id needs execution-mode agent". The provider
  checks only a configured `execution_mode` (`validateAgentExecution`): a configuration that sets
  `execution_mode` other than `agent` together with an `agent_pool_id` fails at plan with
  "execution_mode must be set to 'agent' to assign agent_pool_id". A configuration that leaves
  `execution_mode` out and sets only `agent_pool_id` reaches the API, which moves an existing agent
  workspace's pool and refuses a pool for a remote one. A workspace moved from
  `agent` to `remote` without a pool reaches the API and reads back no pool. The resource's requests
  are unchanged; `internal/provider/resource_tfe_workspace_pool_test.go` guards both cases.
- **Pool and identity binding together:** the API checks the binding a workspace resolves (its own,
  then its project's, then its organization's) against its pool on every save that changes either,
  and accepts both in one request (`checkIdentityBindingOffered` in
  `backend/internal/api/v2/handlers/terraform/workspaces.go`). If `project_id` stays the same and the
  planned `execution_mode` is `agent`, an update that changes `agent_pool_id` and
  `identity_binding_id` together first sends one native
  `PATCH /workspaces/:id` with
  `{"data":{"attributes":{"agent-pool-id":"<pool>","execution-mode":"agent","identity-binding-id":"<binding>"},"type":"workspaces"}}`
  (`workspacePoolBindingMove`; `testdata/workspace_gotfe_mode_move.golden` holds go-tfe's bytes when
  the stored mode was `remote`), then the go-tfe update, which repeats the same pool with the bytes it
  always sent (`testdata/workspace_gotfe_pool_move.golden`), and no second native PATCH repeats the
  binding. The move applies in one step, without passing through the fallback. A workspace that
  selects no binding of its own and inherits one on the old pool cannot change its pool alone: the
  API refuses it until the workspace selects a binding of the new pool in the same apply, which is
  the documented move; moving the shared binding first would break or fall back for the other
  consumers that inherit it. A workspace that runs on an agent pool through project or organization
  default execution settings has a stored mode of `remote` (`core/settings/agentpool.go:38-62`); a
  pool change for it is refused with "agent-pool-id needs execution-mode agent" unless the same
  apply sets `execution_mode = "agent"`, which the move then carries.
- **Mode and identity binding together:** when `project_id` stays the same, an update that changes
  `identity_binding_id` together with a configured `execution_mode` other than `agent` sends one
  native `PATCH /workspaces/:id` with
  `{"data":{"attributes":{"execution-mode":"<mode>","identity-binding-id":"<binding>"},"type":"workspaces"}}`
  before the go-tfe update, which then repeats the same mode. Sent apart, the go-tfe mode change is
  refused while the customer binding, which needs its pool, is still selected (`workspaceMoveExecution`,
  #58).
- **Create with an inherited binding of another pool:** the go-tfe create carries no binding, so
  Stackweaver checks the binding the project or organization supplies against the configured pool
  and refuses one of another pool with 422 "identity binding not offered by the pool". When the
  configuration sets the workspace's own `identity_binding_id` together with an `agent_pool_id` or an
  `execution_mode`, the provider answers that refusal with the go-tfe create of a workspace that
  inherits its execution (no `execution-mode`, no `agent-pool-id`, `setting-overwrites` false), which
  resolves the project's or organization's pool and binding together, then one native
  `PATCH /workspaces/:id` with the configured `execution-mode`, `agent-pool-id`, `identity-binding-id`
  and the other configured native settings, which Stackweaver checks together
  (`workspaceInheritedBindingRefused`, `workspaceCreateInheritingThenMove`, #59). A refused PATCH is a
  warning: the workspace is saved inheriting, with the values read back, and the next plan shows the
  configured values as an in-place update. When the project's or organization's default execution
  does not run on the pool of the binding it supplies, the inheriting create is refused as well and
  nothing is created.
- **Repeated pool:** on the go-tfe update that repeats the pool, the API skips the identity binding
  check, because neither the pool, the binding nor the mode changes (`checkIdentityBindingOffered`,
  `workspaces.go:349-357`), but still checks the pool's eligibility under the pool lock
  (`saveWorkspace` and `checkPoolLocked`, `workspaces.go:169-200`, `CheckPoolAccess`, `:212-236`, at
  `70610744d`). A pool policy edit between the two requests can therefore refuse it with 422 "Workspace
  is not allowed to use this agent pool" or "Workspace is excluded from this agent pool".
- **Failure after the move:** any error after the move committed (a refused VCS detach, the go-tfe
  update, a later write) names the destination project, agent pool or execution mode. For a project
  move, the message includes "Stackweaver had already moved workspace <id> to project <project>".
  The provider turns off partial mode and reads the workspace back, so the
  saved state holds what Stackweaver has, and a retry updates the rest in place without a
  second move or a replacement (`workspaceFailedAfterMove`). When the read-back fails too, partial
  mode is restored, so the state keeps the prior values and no unapplied planned value, and the error
  says the state may not match and asks for a refresh (`terraform apply -refresh-only`) before a
  retry.
- **Move with an unknown outcome:** the move PATCH itself can fail after the API committed it, for
  example when its response is lost. The workspace is then read back, so the state holds what
  Stackweaver has; when that read fails too, partial mode keeps the prior state, with no planned value
  that was not applied, and the error says the move may have been applied and asks for a refresh
  before a retry (`workspaceMoveFailed`).

## Acceptance criteria (these ARE the test)

1. `apply` of a CLI-only workspace `{name, organization, description, terraform_version,
   working_directory, auto_apply, queue_all_runs, assessments_enabled}` creates it; `id` (`ws-`),
   `name`, `description`, `terraform_version`, `working_directory`, and the booleans round-trip into
   state.
2. Re-`plan` after apply shows **no drift**, including the computed `effective_tags = {}` and
   `resource_count`.
3. VCS block round-trips: with `vcs_repo { identifier, branch, github_app_installation_id }`, read
   returns a `vcs_repo` with the same `identifier`/`branch`/`github_app_installation_id` and
   `ingress_submodules = false`; the alternate form `vcs_repo { identifier, oauth_token_id }` round-trips
   its `oauth_token_id`. Supplying both `oauth_token_id` and `github_app_installation_id` fails at plan
   (ConflictsWith); supplying neither fails (AtLeastOneOf). `ingress_submodules` set to `true`, set
   back to `false` and left out are each an in-place update that the API reads back.
4. Execution: `execution_mode = "agent"` requires `agent_pool_id` (plan-time
   `validateAgentExecution` error otherwise), and setting `agent_pool_id` with a configured
   `execution_mode` other than `agent` also fails at plan; with `execution_mode` left out, the API
   decides against the stored mode. When set, the create/update request marks
   `setting-overwrites` true so the workspace stops deferring to project/org defaults.
5. `tag_names = ["env:dev","team-a"]` round-trips as a set; adding/removing an entry and re-`apply`
   applies exactly that delta via `AddTags`/`RemoveTags`; an invalid tag (uppercase / bad chars) fails
   at plan.
6. `trigger_prefixes` and `trigger_patterns` are mutually exclusive (plan-time ConflictsWith); each
   round-trips as an ordered list when used alone.
7. `organization` is ForceNew - changing it recreates; `name` change is an in-place rename (not a
   recreate).
8. Default `destroy` of an **empty** workspace safe-deletes and a subsequent `ReadByID` returns 404; a
   workspace that still manages resources refuses destroy (409) unless `force_delete = true`, which then
   hard-deletes it.
9. Against the agent pool policy rules, a workspace moved from `execution_mode = "agent"` to
   `"remote"` reads back an empty `agent_pool_id` and the next plan is empty; a `remote` workspace
   with an `agent_pool_id` fails at plan with "execution_mode must be set to 'agent' to assign
   agent_pool_id"; with `execution_mode` left out, a pool-only update moves an agent workspace's pool
   and is refused for a remote workspace with "agent-pool-id needs execution-mode agent".
10. An agent workspace with a customer identity binding moves to `execution_mode = "remote"` and clears
    its binding in one apply (`TestWorkspaceRemoteClearsCustomerBinding`,
    `TestAccStackweaverWorkspace_remoteClearsCustomerBinding`, #58).
11. Under a project that runs on pool A and selects pool A's binding, a workspace is created on pool B
    with its own pool B binding in one apply, resolves both at its own level, and the next plan is empty
    (`TestWorkspaceCreateWithOwnBindingUnderAnotherPoolsBinding`,
    `TestAccStackweaverWorkspace_createOwnBindingUnderAnotherPoolsBinding`, #59).
12. `auto_apply_policy` and `plan_expiry_hours` validate allowed values at plan time, round-trip on
    create, update and import (including `plan_expiry_hours = 0`), keep the server's values with an
    empty plan when omitted or removed from configuration, and surface API refusals cleanly.
13. A project move, its execution setting changes and a changed identity binding are accepted or
    refused together. A move between projects with different default pools can select the destination
    pool's binding in the same apply. The move turns off `auto_apply` and `auto_apply_run_trigger`
    when requested, even if a later workspace update fails. A tighter policy is applied in the move
    PATCH when the binding changes. With no binding change, a tighter policy must succeed before the
    go-tfe move PATCH. If the move fails, the state shows the tighter policy in the source project.
    Enabling either flag or loosening the policy happens after the move. A move respects
    `lifecycle.ignore_changes` for `auto_apply_policy`. When the plan changes the policy and the live
    policy differs from the plan's prior value, the apply stops before any workspace write.
14. Adding a key-value tag alone saves it on the workspace. If clearing tags after a move fails, the
    state shows the destination project and the retained tags. A retry clears the tags.
15. If enabling auto-apply fails after Stackweaver confirms a restrictive policy, the state shows
    that policy and both flags disabled. A retry enables the flags.

## Runtime criterion

Not CRUD-only - a workspace is the execution surface. Verified: a VCS-driven workspace
(`identifier` + `github_app_installation_id`) receives a webhook/VCS push and queues a run against the
configured `branch`/`working_directory`, honoring `trigger_prefixes`/`trigger_patterns`; an agent-mode
workspace (via `execution_mode`/`agent_pool_id` or `tfe_workspace_settings`) dispatches its run to the
named agent pool; and a run resolves its execution settings down the
`workspace -> project -> organization` chain when the workspace defers.

## Docs + example

- Provider docs page: `docs/resources/workspace.md` - full argument reference, the `vcs_repo` block,
  the deprecation of `execution_mode`/`agent_pool_id`/`global_remote_state` in favor of
  `tfe_workspace_settings`, safe-delete vs `force_delete`, computed `id`/`resource_count`, and import by
  id or `<org>/<name>`.
- Example: `examples/resources/stackweaver_workspace/resource.tf` - a project-scoped workspace with a
  `vcs_repo` block and a companion CLI-only workspace.

## Divergences from upstream / TFE

No wire-shape or value divergence - drop-in with `tfe_workspace` for the implemented surface (client is
go-tfe-clean). The following upstream attributes are **out of scope** (present in the provider schema
but not backed by Stackweaver; they are coverage gaps, not wire divergences):
`auto_destroy_at`, `auto_destroy_activity_duration`, `inherits_project_auto_destroy`, `ssh_key_id`,
`remote_state_consumer_ids`, `ignore_additional_tag_names`, `html_url` and `hyok_enabled`.
Use `tfe_workspace_settings` to manage remote state consumers. `resource_count` is returned as `0`.
