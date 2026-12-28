<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_host
tfe_alias: n/a
kind: resource
family: ansible
origin: native
backing_api: implemented
client_approach: native-client
status: spec'd
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/ansible_inventory.go)
---
# stackweaver_ansible_host

**Native resource - no TFE equivalent.** Manages a single host within a
`stackweaver_ansible_inventory`: a named target with an optional distinct hostname/IP, SSH port,
per-host variables, and an enabled flag. Model: `core/models/ansible_inventory.go`
(`AnsibleInventoryHost`, ~line 106).

## Client approach

`native-client`. Not in `go-tfe`; served by a new `internal/stackweaver` `AnsibleHosts` service
(List/Create/Read/Update/Delete) calling the Stackweaver Ansible API over HTTP.

**Envelope is a JSON:API document** (like `stackweaver_ansible_inventory`, not the plain model JSON of
`stackweaver_ansible_playbook`). The request carries `type` `ansible-hosts` and kebab-case attributes and
no relationships; the response adds the `inventory` and `groups` relationships. The parent
`inventory_id` is taken from the create URL path, not the body. The native client owns marshalling; the
Wire contract lists the exact keys.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string (uuid) | Computed | - | - | no | server-assigned |
| `inventory_id` | string (uuid) | Required | **yes** (another inventory) | - | no | owning inventory; URL path segment on create; `(inventory_id,name)` unique; compared by UUID value as for groups (`inventoryChangeReplaces` with `keepIDSpelling`): another spelling of the same UUID known at plan is not a replacement, and Create, Read and Update keep the configured spelling when the API answers the same UUID; for an existing host a value unknown at plan fails at plan (`hostUnknownInventoryError` in `ModifyPlan`), because it would replace the host and drop its group memberships even when it resolves to the same inventory; a first create may use one (#69); the plan reads a move destination and refuses VCS and constructed inventories |
| `name` | string | Required | no | - | no | not-null; unique within inventory; updatable in place |
| `description` | string | Optional | no | `""` | no | |
| `hostname` | string | Optional | no | `""` | no | actual hostname/IP if different from `name` |
| `port` | int | Optional | no | - (none) | no | SSH port, 1 to 65535, checked at plan; left out, the host names no port, and 22 is a value like any other (michielvha/stackweaver#1661) |
| `variables` | dynamic / jsonb | Optional+Computed | no | `{}` | no | host-specific variables, an object; values keep their JSON type (a string, number, boolean, null, list or object) both ways; a number that does not survive Stackweaver's 64-bit float round trip fails at plan, or, when it is unknown at plan, at apply before the request that would send it (in a destroy-first replacement Terraform may already have deleted the old object), with fixed text that names only the argument (`plan/features/ansible-variable-types.md`, D4); on a VCS inventory Stackweaver refuses a change of type, so the configuration uses the repository file's types; may carry secret values (not encrypted at rest) |
| `enabled` | bool | Optional+Computed | no | `true` | no | disabled hosts are skipped at run time |
| `source_id` | string (uuid) | Computed | - | - | no | always null: the API omits source ownership from the host response, so Read sets null for every host, a source-owned one included (#71); **not** in create body |
| `created_at` / `updated_at` | string (RFC3339) | Computed | - | - | no | |

## Wire contract

- **Create:** `POST /ansible/inventories/:id/hosts` - request
  `{"data":{"type":"ansible-hosts","attributes":{"name","description","hostname","port","variables","enabled"}}}`
  with no relationships (`CreateHostRequest`); the client sends `name` always and the others only when
  set. An omitted or null `port` stores none.
  `name` is `binding:"required"`; `enabled` is a nullable pointer (omit ⇒ server default `true`).
  `inventory_id` comes from the `:id` path segment.
- **Read:** `GET /ansible/hosts/:id` - response
  `{"data":{"id","type":"ansible-hosts","attributes":{"name","description","hostname","port","variables","enabled","created-at","updated-at"},"relationships":{"inventory":{"data":{"type":"ansible-inventories","id"}},"groups":{"data":[{"type":"ansible-groups","id"}]}}}}`;
  `groups` is always present, `[]` for an ungrouped host. Create and update answer the same document.
- **Update:** `PATCH /ansible/hosts/:id` - request of the same shape (`type` `ansible-hosts`, no
  relationships) with **pointer** attributes
  (`name`, `description`, `hostname`, `port`, `variables`, `enabled`), all optional. The provider sends
  an attribute only when its planned value is known and differs from the state (a removed string is
  sent as `""`, a removed `port` as null). Keeping another writer's unsent fields needs Stackweaver
  5.143.0 or later: against an older API the server still reads and rewrites the whole row, so a
  concurrent change to an unsent field can be lost. The state written after the update keeps every planned value that was known at plan
  time and takes the response only for computed fields (`updated_at`) and planned-unknown attributes,
  so another writer's change to an unsent attribute does not fail the apply and shows as drift on the
  next refresh. A host a sync removed while the write waited answers 404; update reports it and the
  next read removes it from state.
- **Port:** a read answers `port` null when the host has none; a value outside 1 to 65535 answers 422 at
  `/data/attributes/port`. When a create without a port, or an update that removes it, is answered with one,
  that Stackweaver predates 5.188.0: the apply fails with "A host without a port is not available".
- **Delete:** `DELETE /ansible/hosts/:id`.
- **Busy inventory retry:** a write (create, update or delete) answered with HTTP 409 carrying the
  JSON:API error code `inventory-busy` (`CodeInventoryBusy` in Stackweaver's
  `backend/internal/api/v2/handlers/ansible/hosts.go`, #1165; its detail reads "this inventory is busy
  with a sync or another change; nothing was saved, try again") is sent again with the same body by `Client.do`, after waits of 1, 2, 4, 8 and 16 seconds:
  six attempts in all, stopping early when the context ends. The API guarantees the refused write saved
  nothing, so a retried create cannot create twice. Any other 409 is returned at once. After the last
  attempt the error is returned with its detail.
- **Envelope:** request `type` `ansible-hosts` with no relationships; response `type` `ansible-hosts` with
  the `inventory` (`ansible-inventories`) and `groups` (`ansible-groups`) relationships; attribute keys
  `name`, `description`, `hostname`, `port`, `variables`, `enabled`, and in the response `created-at` and
  `updated-at`. Checked against `internal/stackweaver/ansible_host.go`, the API's `HostAttributes` and `HostRelationships` in `backend/internal/api/v2/handlers/ansible/job_types.go`, `formatHostResponse` in `hosts.go` at `70610744d` (`hostResourceType`)
  (R-27 F-03).

## Acceptance criteria (these ARE the test)

1. `apply` of `{inventory_id, name}` creates the host; `id`, `inventory_id`, `name`,
   `enabled` round-trip into state, and `port` is null.
2. Re-`plan` after apply shows **no drift** - `variables`/`enabled` settle to defaults
   (`{}`/`true`), and computed `source_id`/`created_at`/`updated_at` must not cause a perpetual diff.
3. Updating `name`/`description`/`hostname`/`port`/`variables`/`enabled` applies **in place**.
4. Changing `inventory_id` to another eligible inventory forces **recreate** (ForceNew); another spelling of the same
   inventory UUID keeps the host, its id and its group memberships, and an existing host's `inventory_id`
   unknown at plan fails at plan (`TestAccStackweaverAnsibleHost_inventoryIDKept`, #69).
   A move into a VCS or constructed inventory fails at plan and keeps the original host and its
   group memberships (`TestAnsibleHostAndGroupMovePlan`).
5. `source_id` always reads back null, since the API returns no source ownership, and it never appears in
   the create request nor causes drift (#71).
6. `destroy` removes it; a subsequent `GET /ansible/hosts/:id` returns 404.
7. `variables` holding a number, a boolean, a null, a list and a nested object round-trips with each JSON type, read back through the API and in state, and a value another client stored reads with its type; `variables = { big = 9007199254740993 }` fails at plan. State at schema version 0 (a string map) upgrades to version 1, keeping each stored string, and the next refresh reads the types Stackweaver holds (`TestAnsibleVariablesUpgrade`, `TestAccStackweaverAnsibleVariables_types`, `_otherWriter`, `_inexactNumber`, `_upgrade`, #55).

8. `port` is set to 22, changed and removed, each confirmed by a read of the API; it survives an import into fresh state; a host that provider 0.21.0 created without a port plans no change; 0 and 65536 fail at plan (`TestAccStackweaverAnsibleHost_port`, `TestHostPortOptional`, `TestAnsibleHostPort`).

## Runtime criterion

The host is a real execution target: a job launched against its inventory includes this host in the
generated inventory (unless `enabled = false`, in which case it is excluded), applying its `hostname`
and `variables`. Verified: create a host, launch (or dry-run) a job template bound to the parent
inventory, and confirm the host appears in the rendered inventory with its port/vars.

## Docs + example

- Provider docs page: `docs/resources/ansible_host.md`.
- Example: `examples/resources/stackweaver_ansible_host/resource.tf` - an inventory plus two hosts,
  one with a distinct `hostname` and custom `port`/`variables`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent. `source_id` is Computed and always null: the API does not return
source ownership, so it carries no dynamic-source provenance (#71). Wire uses the
JSON:API envelope with kebab-case keys and inventory scoping via the URL path.
