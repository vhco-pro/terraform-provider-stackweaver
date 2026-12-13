<!-- Copyright (c) HashiCorp, Inc. (upstream schema) / VH & Co BV (Stackweaver spec). SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_agent_pool
tfe_alias: tfe_agent_pool
kind: data-source
family: agent-pools
origin: forked
backing_api: implemented
client_approach: go-tfe-clean
status: spec'd
upstream_file: internal/provider/data_source_agent_pool.go
go_tfe_type: AgentPool
compat_doc: docs/internal/tfe-compatibility/data-sources/agent-pools/tfe_agent_pool.md
---
# stackweaver_agent_pool

Resolves an existing agent pool by `name` within an organization and exposes its organization-scoped
flag and its allowed/excluded workspace and project bindings. Maps onto Stackweaver's agent-pool
concept; read-only lookup companion to `stackweaver_agent_pool`. It also reads the pool's five
native settings and its queue depth, which have no TFE equivalent.

## Client approach

`go-tfe-clean`. The upstream data source is a legacy SDKv2 resource
(`internal/provider/data_source_agent_pool.go:15`) whose read calls the `fetchAgentPool` helper
(`internal/provider/agent_pool_helpers.go:12`), which lists via `AgentPools.List(org)` and matches on
`name`. Stackweaver's `GET /organizations/:org/agent-pools` returns the stock go-tfe `AgentPool`
JSON:API shape - including `organization-scoped` and the allowed/excluded relations (preloaded) - so no
wrapper is needed (`docs/internal/tfe-compatibility/data-sources/agent-pools/tfe_agent_pool.md`).
The native settings and the queue depth are read in a marked Stackweaver seam after the upstream
read, through `nativeRead` (`internal/provider/native_seam.go`); the read is a `ReadContext` so a
refused queue-depth read can be a warning.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `name` | string | Required | - | - | no | lookup key; matched against the org agent-pool list |
| `organization` | string | Optional | - | provider default | no | org name; falls back to provider default |
| `id` | string | Computed | - | - | no | `agent-pools` JSON:API primary id of the matched pool |
| `organization_scoped` | bool | Computed | - | - | no | whether the pool is available org-wide |
| `allowed_workspace_ids` | set(string) | Computed | - | - | no | ids from the `allowed-workspaces` relation |
| `allowed_project_ids` | set(string) | Computed | - | - | no | ids from the `allowed-projects` relation |
| `excluded_workspace_ids` | set(string) | Computed | - | - | no | ids from the `excluded-workspaces` relation |
| `keep_failed_jobs_for` | int | Computed | - | - | no | native, `keep-failed-jobs-for` |
| `cpu_limit` | string | Computed | - | - | no | native, `cpu-limit` |
| `memory_limit` | string | Computed | - | - | no | native, `memory-limit` |
| `limits_required` | bool | Computed | - | - | no | native, `limits-required` |
| `local_readthrough` | bool | Computed | - | - | no | native, `local-readthrough` |
| `pending_by_engine` | map(int) | Computed | - | - | no | queue depth, keys `tofu`, `ansible`, `any`; null when refused or unavailable |
| `capacity` | int | Computed | - | - | no | queue depth; null when refused or unavailable |
| `in_flight` | int | Computed | - | - | no | queue depth, `in-flight`; null when refused or unavailable |
| `headroom` | int | Computed | - | - | no | queue depth; null when refused or unavailable |

## Wire contract

- **Read/lookup:** `AgentPools.List(org, AgentPoolListOptions)` → `GET /organizations/:org/agent-pools`,
  paginated; the provider matches the item whose `name` equals the input and reads its attributes +
  relations. No create/update/delete.
- **JSON:API type:** `agent-pools`. `organization_scoped` from `organization-scoped`;
  `allowed_workspace_ids`/`allowed_project_ids`/`excluded_workspace_ids` collapsed from the
  `allowed-workspaces` / `allowed-projects` / `excluded-workspaces` relations to id sets. No write-only
  or divergent fields.
- **Native settings:** `GET /agent-pools/:id` (native) after the lookup. go-tfe's `AgentPool` carries
  none of the settings, so this read cannot be dropped without forking go-tfe. When it fails (a 5xx,
  a transport error, or a 404 for a pool go-tfe found), the lookup keeps the pool, leaves the settings
  and the queue depth null and warns "Agent pool settings not read" with the reason; a configuration
  that uses only the pool's id still plans. A failed go-tfe lookup still fails it.
- **Queue depth:** `GET /agent-pools/:id/queue-depth` (type `queue-depths`): `pending-by-engine`
  (`tofu`, `ansible`, `any`), `capacity`, `in-flight`, `headroom`. This route authorizes differently
  from the pool read, by credential type (`authorizeQueueDepth` in `backend/internal/api/v2/handlers/agent_pools.go`,
  `registrationKeyVerdict` in `runner_agent.go`, at `70610744d`): a user's credential (session or
  unrestricted API key) needs permission to manage the organization's agent pools; a scoped
  organization API key needs `runner:register` on the pool's organization and an owner who may
  manage its agent pools now; an agent token must belong to the pool. A 403 leaves the four queue-depth attributes null, keeps the
  pool and its settings, and returns the warning "Agent pool queue depth not read" with the API's
  reason and that rule. Any other queue-depth failure, a 5xx such as the API's 500 when the queue
  depth cannot be computed (`agent_pools.go:684-691`) or a transport error, also leaves the four
  attributes null and keeps the pool and its settings, with the warning "Agent pool queue depth not
  read" carrying the reason; a configuration that uses only the pool's id still plans. A failed
  go-tfe pool lookup still fails it; a failed native settings read is the warning above (Native
  settings).

## Acceptance criteria (these ARE the test)

Concrete, testable. The `implement` pipeline generates the fixture assertions from these.

1. Fixture applies a `stackweaver_agent_pool` (`organization_scoped = false`) + a `stackweaver_workspace`
   + an allowed-workspaces binding, then a `data.stackweaver_agent_pool` reading the pool by `name`.
2. `data...id` equals the backing resource's `id`.
3. `data...organization_scoped` equals `false` (matches the resource).
4. `data...allowed_workspace_ids` contains the bound workspace id.
5. Re-`plan` after apply shows **no drift**.
6. The data source reads the pool's native settings and a queue depth with `capacity` and `headroom`
   present.
7. With a key that may read the pool but not its queue depth, the lookup still returns the pool and
   its settings, with the queue-depth attributes null and the warning carrying the API's reason and
   the rule by credential type.
8. With the queue depth unavailable (a 500 or a lost response), the lookup still returns the pool and
   its settings, with the queue-depth attributes null and a warning carrying the reason.

## Runtime criterion

Read-only data source. It resolves an agent pool by name to its id, scope flag, and allowed/excluded
bindings so other config can reference the pool without hardcoding its id. No mutating runtime effect.

## Docs + example

- Provider docs page: `docs/data-sources/agent_pool.md` - arguments (`name`, `organization`), computed
  attributes (`id`, `organization_scoped`, `allowed_workspace_ids`, `allowed_project_ids`,
  `excluded_workspace_ids`).
- Example: `examples/data-sources/stackweaver_agent_pool/data-source.tf` - look up a pool by name and
  reference `data.stackweaver_agent_pool.this.id`.

## Divergences from upstream / TFE

The native settings and the queue depth are Stackweaver-extra; the upstream read is unchanged, so it
stays a drop-in with `tfe_agent_pool`.
