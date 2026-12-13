<!-- Copyright (c) HashiCorp, Inc. (upstream schema) / VH & Co BV (Stackweaver spec). SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_agent_pool
tfe_alias: tfe_agent_pool
kind: resource
family: agent-pools
origin: forked
backing_api: implemented
client_approach: go-tfe-clean
status: spec'd
upstream_file: internal/provider/resource_tfe_agent_pool.go
go_tfe_type: AgentPool
compat_doc: docs/internal/tfe-compatibility/resources/agent-pools/tfe_agent_pool.md
---
# stackweaver_agent_pool

An agent pool is a named group that self-hosted agents (runners) register into; workspaces with
`execution_mode = "agent"` route their runs to a pool. `organization_scoped` controls the default
access mode: when true every workspace in the org may use the pool (narrowed by
`stackweaver_agent_pool_excluded_workspaces`), when false only explicitly allowed
workspaces/projects may. Maps 1:1 onto Stackweaver's agent-pool concept. It also carries five
Stackweaver settings with no TFE equivalent (`keep_failed_jobs_for`, `cpu_limit`, `memory_limit`,
`limits_required`, `local_readthrough`), sent in a native request after the go-tfe one.

## Client approach

`go-tfe-clean`. Stackweaver's agent-pools endpoints accept and return the stock `go-tfe` `AgentPool`
JSON:API shape (`agent-pools` type) unchanged
(`docs/internal/tfe-compatibility/resources/agent-pools/tfe_agent_pool.md`); no wrapper. The upstream
resource is a legacy SDKv2 resource (`resourceTFEAgentPool` at
`internal/provider/resource_tfe_agent_pool.go:22`) driving the `go-tfe` `AgentPools` service verbatim
(`Create`/`Read`/`Update`/`Delete`).

The native settings live in a marked Stackweaver seam in the same file. They use the native seam
helper (`nativeRead` and `nativePatch` on `ConfiguredClient`, `internal/provider/native_seam.go`),
never go-tfe, so go-tfe's requests are byte for byte what they were before the seam (pinned by
goldens in `internal/provider/testdata/agent_pool_gotfe_create.golden` and
`agent_pool_gotfe_update.golden`). Create is a `CreateContext` so a refused native PATCH can be a
warning.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | `agent-pools` JSON:API primary id (UUID) |
| `name` | string | Required | no | - | no | pool name, unique within the org |
| `organization` | string | Optional+Computed | yes | provider default | no | org name; changing it recreates |
| `organization_scoped` | bool | Optional | no | `true` | no | true = all workspaces may use by default |
| `keep_failed_jobs_for` | int | Optional+Computed | no | none | no | seconds a failed job's container or pod is kept; reset value `0` |
| `cpu_limit` | string | Optional+Computed | no | none | no | each job's CPU limit (`0.5`, `500m`); reset value `""`; a value that starts or ends with whitespace, Unicode included, fails at plan (`validateAgentPoolLimit`), because the API trims it |
| `memory_limit` | string | Optional+Computed | no | none | no | each job's memory limit (`512Mi`); reset value `""`; a value that starts or ends with whitespace, Unicode included, fails at plan, because the API trims it |
| `limits_required` | bool | Optional+Computed | no | none | no | refuse a placement that cannot enforce the limits; reset value `false`; while true the API refuses clearing the last limit with "limits-required needs a cpu-limit or a memory-limit" (`agent_pools.go:949-975` at `70610744d`), so clearing it needs `limits_required = false` in the same change or the other limit kept |
| `local_readthrough` | bool | Optional+Computed | no | none | no | launchers keep a node-local read-through cache copy; reset value `true` (a new pool reads it on) |

The five native settings have no default, so a configuration that names none of them, a
`tfe_agent_pool` configuration included, plans no change. Removing one from the configuration keeps
the server value; a configuration clears one by setting its reset value, which returns it to what a
new pool has. `agentPoolNativeCustomizeDiff` plans a configured reset value that differs from state,
which the SDK would otherwise read as unset.

Note: `agent_count` exists on the go-tfe `AgentPool` struct (computed on read) but the upstream SDKv2
resource does not expose it in its schema, so it is not a resource attribute here.

## Wire contract

- **Create:** `AgentPools.Create(org, AgentPoolCreateOptions)` → `POST /organizations/:org/agent-pools`.
  Attrs sent: `name`, `organization-scoped?` (omitempty).
- **Read:** `AgentPools.Read(id)` → `GET /agent-pools/:id`. Response attrs: `name`,
  `organization-scoped`, `agent-count`, `created-at`; `organization` relation (Read sets
  `organization` from `agentPool.Organization.Name`).
- **Update:** `AgentPools.Update(id, AgentPoolUpdateOptions)` → `PATCH /agent-pools/:id` - `name` and
  `organization_scoped` in place.
- **Delete:** `AgentPools.Delete(id)` → `DELETE /agent-pools/:id`.
- **Native settings:** wire keys `keep-failed-jobs-for`, `cpu-limit`, `memory-limit`,
  `limits-required`, `local-readthrough`, written in one `PATCH /agent-pools/:id` (type
  `agent-pools`). Three sequences: a create sends the go-tfe create, then one native PATCH with every
  native setting the configuration sets (none when it sets none); an update that changes `name` or
  `organization_scoped` sends the go-tfe update, then one native PATCH with the native settings that
  changed (none when none did); an update of native settings alone sends only the native PATCH. After every read, a native `GET /agent-pools/:id` reads them back; go-tfe's
  `AgentPool` carries none of the settings, although the API's pool document includes them, so this
  second read cannot be dropped without forking go-tfe. When go-tfe reads the pool but the settings
  read fails (a 5xx, a transport error, or a 404 for a pool go-tfe found), a refresh keeps the pool
  and its last known settings and warns "Agent pool settings not confirmed"; the next refresh reads
  them again. A go-tfe 404 on an ordinary refresh removes the pool from state.
- **Native settings after a create:** neither a failed native PATCH nor a failed read-back fails the
  create, which would taint the new pool; the create returns one warning that agrees with the saved
  state (`agentPoolCreateDiagnostics`). The PATCH is reported as refused when the API answered 4xx,
  with its sentence, and as having an unknown outcome on a 5xx or a transport error. With the
  read-back, the warning is "Agent pool created without confirmed native settings" and the pool is
  saved with the values Stackweaver holds, so the next plan shows any setting that did not apply as
  an in-place update. Without it, the warning is "Agent pool created with unconfirmed native
  settings" (or "Agent pool created but not read back" when the PATCH succeeded): the pool id is
  kept, also when the read-back right after the create answers 404, which is reported as "agent pool
  <id> was not found when read back right after its creation" instead of clearing the id, the state holds the configured values, which the warning names as not confirmed, and it asks
  for a refresh (`terraform apply -refresh-only`) before the next apply. On update a refused native
  PATCH is an error, and the native settings go back to their prior values before the read-back, so a
  refused value is never saved when the read-back fails too.
- **JSON:API type:** `agent-pools`. No write-only fields. The `allowed-workspaces` /
  `allowed-projects` / `excluded-workspaces` relations are managed by the separate
  `stackweaver_agent_pool_*` resources, not this one.

## Acceptance criteria (these ARE the test)

1. `apply` of `{name, organization, organization_scoped = false}` creates the pool; `id`, `name`,
   `organization`, `organization_scoped` round-trip into state.
2. Re-`plan` after apply shows **no drift**.
3. Updating `name` in place applies without recreate; toggling `organization_scoped` applies in place.
4. `organization` is ForceNew - changing it recreates the pool (new `id`).
5. `destroy` removes it; a subsequent `AgentPools.Read(id)` returns 404.
6. Default assertion: applying with `organization_scoped` unset reads back `true`.
7. Every native setting can be set, changed and imported; setting every reset value leaves the pool
   reading like a new one (`cpu-limit` and `memory-limit` empty, `keep-failed-jobs-for` 0,
   `limits-required` false, `local-readthrough` true).
8. A `tfe_agent_pool` configuration naming none of the native settings plans no change after apply.
9. A create whose native settings the API refuses (`cpu_limit = "1m"`) leaves an untainted pool and
   the warning; the next apply with a valid value plans an in-place update and sends only the native
   PATCH.

## Runtime criterion

Not `CRUD-only`. The pool is the routing target for agent-mode runs: after a runner registers into the
pool (via `stackweaver_agent_token`) a workspace with `execution_mode = "agent"` bound to the pool
dispatches its plan/apply to a registered agent. Verified indirectly - a registered runner appears in
the pool's `agent-count` and an agent-mode run is picked up. The resource itself is CRUD; the routing
is exercised by the runner + workspace.

## Docs + example

- Provider docs page: `docs/resources/agent_pool.md` - arguments (name/organization/
  organization_scoped), computed `id`, import by id or `<ORGANIZATION>/<NAME>`.
- Example: `examples/resources/stackweaver_agent_pool/resource.tf` - a minimal named pool in an org
  (organization-scoped and a restricted variant).

## Divergences from upstream / TFE

The five native settings are Stackweaver-extra. go-tfe's requests are unchanged, so it stays a
drop-in with `tfe_agent_pool`. A hosted pool's `max-concurrent-jobs` and `placement-group` are not
exposed: the routes this resource uses load customer pools only.
