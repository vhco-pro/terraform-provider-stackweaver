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
  replacement.
- **Replacement (registry page):** every selection of the old binding is recorded first, project and
  organization selections read directly (the resources' `identity_binding_id`, or
  `identity-binding-id` from `GET /api/v2/projects/:id` and `GET /api/v2/organizations/:name`) and
  the other objects with `stackweaver_effective_settings`, which covers only workspaces, job
  templates, inventory sources and inventories (`routes/routes.go:552-555` at `70610744d`). Each
  selection is changed where its `level` says it is made, inherited ones follow their parent, and
  before the old binding is deleted each recorded selection must read the new binding's id. Terraform
  changes the selections of workspaces, projects and organizations; a job template's, inventory
  source's or VCS inventory's direct selection changes in the Stackweaver UI or API.
- **Workspace pool move:** the API refuses a binding of another pool than the workspace runs on, and a
  pool change that leaves its resolved binding on the old pool (`checkIdentityBindingOffered` in
  `backend/internal/api/v2/handlers/terraform/workspaces.go`). The provider sends the pool, the
  binding and `execution-mode` `agent` in one native PATCH when an update changes pool and binding
  together (`workspacePoolBindingMove`, `spec/resources/tfe_workspace.md`), so a workspace moves in one
  apply without the fallback, also when it inherits a project or organization binding. The move needs
  the workspace's stored `execution_mode` to be `agent` or set to `agent` in the same apply: a
  workspace can run on an agent pool through project or organization defaults with a stored mode of
  `remote` (`core/settings/agentpool.go:38-62`), and the API refuses a pool for it otherwise with
  "agent-pool-id needs execution-mode agent" (`workspaces.go:124-132`). A project's or organization's
  binding is not moved to another pool before the workspaces that inherit it have moved: the API
  accepts it without checking their pools (`handlers/projects.go:147-153`,
  `handlers/organizations.go:223-232`) and refuses their runs (`handlers/terraform/runs.go:779-792`).
- **Ansible consumers on another pool:** moving job templates, inventory sources and inventories to
  a binding on another pool depends on Stackweaver's placement of Ansible work, which differs by kind
  of work and which the provider does not drive; the provider docs make no placement claim and point
  to Stackweaver's documentation (michielvha/stackweaver#1328).
- **ServiceAccount per launcher-managed binding:** a pool's launcher creates every launcher-managed
  binding's (`reference = false`, or `per_job_sa`) ServiceAccount by its `service-account` name in
  one namespace (`backend/internal/launcher/driver/kubernetes.go:708-751`,
  `handlers/runner_agent_bindings.go:219-231` at `70610744d`), so a replacement that needs another
  identity gives the new binding its own `service_account`, and its `object_present` is checked
  `true` before consumers switch. Only the Kubernetes driver creates and reports these accounts;
  `object_present` stays null otherwise.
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
