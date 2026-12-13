<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_identity_binding
tfe_alias: n/a
kind: resource
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/identity_binding.go)
---
# stackweaver_identity_binding

**Native resource - no TFE equivalent.** An identity binding names the Kubernetes ServiceAccount a
job pod of a customer agent pool runs as and the cloud workload identity mechanism it uses
(`aws-irsa`, `aws-pod-identity`, `azure-workload-identity`, `gcp-workload-identity`). Model:
`core/models/identity_binding.go` (`IdentityBinding`). Registered as `stackweaver_identity_binding`
only (no `tfe_` alias).

## Client approach

`native-client`. Served by `IdentityBindingsService` in `internal/stackweaver/identity_binding.go`
(Create, Read, Update, Delete, and `ListOrganization`, which the data source uses), a framework
resource in `internal/provider/resource_stackweaver_identity_binding.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | server id |
| `agent_pool_id` | string | Required | yes | - | no | the route's pool id; a canonical lowercase UUID (plan-time), as the API returns it; read from the `agent-pool` relationship |
| `name` | string | Required | no | - | no | unique within the pool |
| `mechanism` | string | Required | no | - | no | plan-time `OneOf` the four mechanisms |
| `service_account` | string | Required | no | - | no | Kubernetes ServiceAccount name |
| `annotations` | map(string) | Optional | no | - | no | at least one entry when set (plan-time); an empty map reads as null; removal sends `{}` |
| `per_job_sa` | bool | Optional+Computed | no | `false` | no | removal sends `false` |
| `reference` | bool | Optional+Computed | no | `false` | no | removal sends `false` |
| `declared_externally` | bool | Computed | - | - | no | |
| `external_manager` | string | Computed | - | - | no | `""` reads as null |
| `object_present` | bool | Computed | - | - | no | nullable; null until the launcher reports |

## Wire contract

- **Create:** `POST /agent-pools/:id/identity-bindings` with every configured attribute: `name`,
  `mechanism`, `service-account`, `annotations?`, `per-job-sa`, `reference`.
- **Read:** `GET /identity-bindings/:id`. 404 removes the resource from state.
- **Update:** `PATCH /identity-bindings/:id` with only the changed attributes. The API keeps a field
  a PATCH omits, so a removed Optional attribute is sent as its empty value (`"annotations": {}`,
  `false`).
- **Delete:** `DELETE /identity-bindings/:id`; a 404 counts as deleted. The API clears the binding
  from every workspace, project, organization, job template, inventory source and inventory that
  selected it, and each falls back to the next level (`IdentityBindingRepository.Delete` in
  `core/repository/identity_binding.go`). A change of `agent_pool_id` deletes it through the
  replacement; the registry page gives the order that avoids the fallback: a new binding in its own
  block, the consumers moved to it, then the old block removed. That order needs the new binding on
  the consumers' pool: the API refuses a binding of another pool than the consumer runs on, and a
  pool change that leaves the resolved binding (its own, or one inherited from its project or
  organization) on the old pool (`checkIdentityBindingOffered` in
  `backend/internal/api/v2/handlers/terraform/workspaces.go`). The API accepts a pool and binding
  change together, and the provider sends them in one native PATCH when an update changes both
  (`workspacePoolBindingMove`, `spec/resources/tfe_workspace.md`), so a workspace moves to a binding
  on another pool in one apply without the fallback; that is the documented move, including for a
  workspace that inherits a project or organization binding on the old pool, which cannot change its
  pool alone. The move needs the workspace's stored `execution_mode` to be `agent`, or
  `execution_mode = "agent"` set in the same apply, which the one PATCH then carries: a workspace can
  run on an agent pool through project or organization defaults while its stored mode is `remote`
  (`core/settings/agentpool.go:38-62`), and the API refuses a pool for it otherwise with
  "agent-pool-id needs execution-mode agent" (`applyPoolAssignment`, `workspaces.go:124-132`). A shared binding is not moved first: the API accepts a project or organization binding
  without checking the pools of the consumers that inherit it (`handlers/projects.go:147-153`,
  `handlers/organizations.go:223-232`), and a run of a consumer whose pool does not offer the
  resolved binding is refused (`handlers/terraform/runs.go:779-792`), while clearing it makes them
  fall back. The registry page says to read `stackweaver_effective_settings` for every consumer that
  inherits a shared binding and move those first. Terraform changes the selections of workspaces,
  projects and organizations; a job template's, inventory source's or VCS inventory's direct
  selection has no provider argument in this version and changes through the UI or
  `PATCH /api/v2/ansible/job-templates/:id`, `/ansible/inventory-sources/:id` or
  `/ansible/inventories/:id` with `identity-binding-id` (`handlers/ansible/playbooks.go:336-337`,
  `inventory_sources.go:165-166`, `job_types.go:425`). Before anything changes, every selection of the
  old binding is recorded: project and organization selections read directly (the resources'
  `identity_binding_id`, or `identity-binding-id` from `GET /api/v2/projects/:id` and
  `GET /api/v2/organizations/:name`), and workspaces, job templates, inventory sources and
  inventories with `stackweaver_effective_settings`, which covers only those four kinds
  (`routes/routes.go:552-555`; all at `70610744d`). Before the old binding is deleted, each recorded
  selection is read again and must be the new binding's id, not merely another value. The `level`
  `stackweaver_effective_settings` reports separates a direct selection, changed on the object
  itself, from an inherited one (`project` or `organization`), which follows the parent's change and
  is only verified; writing a selection on an inheriting object would stop it following the parent.
  Only a VCS inventory takes a direct `identity-binding-id`: the API refuses it on any other
  inventory with 422 "identity-binding-id is set only on an inventory of type vcs; ..."
  (`handlers/ansible/inventories.go:47-53,595-603` at `70610744d`), so such an inventory is moved at
  its project or organization. A VCS inventory that keeps inheriting moves with the parent: its file
  syncs are placed on the pool of the binding it resolves (`fileSyncPlacement`,
  `core/services/ansible/work_items.go:354-416` at `70610744d`), so a parent change moves them to the
  new binding's pool, refused with "identity binding ... places this file sync on agent pool ...,
  which does not let the inventory's project use it" unless that pool is organization-scoped or
  allows the inventory's project, and refused when the inventory's VCS connection holds a stored
  credential the organization does not allow on agent pools. The registry page lists both checks
  before a parent change.
- **Trimmed values:** the API trims `name` and `service-account`; a configured value that is empty or
  starts or ends with whitespace fails at plan, so the read-back always equals the configuration.
- **JSON:API type:** `identity-bindings`. The API's 409 and 422 sentences reach the diagnostic
  unchanged: a binding declared outside Stackweaver refuses any request carrying `mechanism`,
  `service-account`, `annotations`, `per-job-sa` or `reference` with "the binding's ServiceAccount is
  declared outside Stackweaver (<manager>); change it where it is declared", and its deletion, unless
  it is a reference binding, with "...; remove it there, or reference it instead". A
  `azure-workload-identity` or `aws-irsa` binding whose ServiceAccount Stackweaver creates needs the
  `azure.workload.identity/client-id` or `eks.amazonaws.com/role-arn` annotation (422).
- **Import:** by id (`ImportStatePassthroughID`); `agent_pool_id` comes from the `agent-pool`
  relationship.

## Acceptance criteria (these ARE the test)

1. `apply` creates an `azure-workload-identity` binding with its client id annotation; every
   attribute round-trips into state, and a re-`plan` shows no drift.
2. Changing `annotations` applies in place; `ImportStateVerify` with the binding id passes.
3. Changing `agent_pool_id` plans a replacement.
4. `mechanism = "bogus"` fails at plan.
5. Removing the annotations of a `gcp-workload-identity` binding with `reference = true` sends
   `"annotations": {}` and the API then reads empty annotations.
6. `destroy` removes the binding.

## Runtime criterion

A job of the pool that selects the binding runs as its ServiceAccount with the mechanism's
annotations, so it reaches the cloud through workload identity. The provider's tests prove the
configuration; the runtime effect belongs to the launcher.

## Docs + example

- Provider docs page: `website/docs/r/identity_binding.html.markdown`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
