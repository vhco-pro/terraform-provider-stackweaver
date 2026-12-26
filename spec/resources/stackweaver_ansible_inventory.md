<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_inventory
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
# stackweaver_ansible_inventory

**Native resource - no TFE equivalent.** Manages an Ansible inventory: a named collection of hosts and
groups, either org-scoped or project-scoped, of one of four types (`static`, `dynamic`, `vcs`,
`constructed`). Hosts (`stackweaver_ansible_host`), groups (`stackweaver_ansible_group`), and dynamic
sources hang off it; a sync action refreshes dynamic/VCS/constructed inventories.
Model: `core/models/ansible_inventory.go` (`AnsibleInventory`, ~line 47).

## Client approach

`native-client`. Not in `go-tfe`; served by a new `internal/stackweaver` `AnsibleInventories` service
(List/Create/Read/Update/Delete + a `Sync` action) calling the Stackweaver Ansible API over HTTP.

**Envelope is a JSON:API-style wrapper, not the plain model JSON of `stackweaver_ansible_playbook`.**
Requests wrap attributes as `{"data":{"type":"...","attributes":{...},"relationships":{...}}}` and the
attribute keys are **kebab-case** (`inventory-type`, `vcs-repository`, `vcs-branch`, `inventory-path`,
`source-vars`, `constructed-limit`, `constructed-cache-timeout`, `input-inventory-ids`); the API refuses a
member it does not know. The model's `type` field is keyed `inventory-type`
in the attributes object (to avoid clashing with the JSON:API `data.type`). `project_id` and
`vcs_connection_id` are passed as **relationships**, not attributes. The native client owns this
marshalling; confirm exact keys against the handler at implement time.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string (uuid) | Computed | - | - | no | server-assigned |
| `organization` | string | Required | yes | - | no | org **name**; URL scoping segment (`/organizations/:name/...`); maps to model `organization_id` |
| `project_id` | string (uuid) | Optional+Computed | yes, when configured | - | no | `relationships.project` on create, read from the response's `project` relationship; left out, Stackweaver assigns the organization's `default` project. An API that leaves the member out keeps the prior value (#84). `(organization,name)` unique |
| `name` | string | Required | no | - | no | not-null; unique within org; updatable in place |
| `description` | string | Optional | no | `""` | no | |
| `type` | string | Optional+Computed | **yes** | `static` | no | `static` \| `dynamic` \| `vcs` \| `constructed`; **not in update body → ForceNew** |
| `variables` | dynamic / jsonb | Optional+Computed | no | `{}` | no | global inventory variables, an object; values keep their JSON type (a string, number, boolean, null, list or object) both ways; a number that does not survive Stackweaver's 64-bit float round trip fails at plan, or, when it is unknown at plan, at apply before the request that would send it (in a destroy-first replacement Terraform may already have deleted the old object), with fixed text that names only the argument (`plan/features/ansible-variable-types.md`, D4); may carry secret values (not encrypted at rest) |
| `source` | string | Optional | no | `""` | no | deprecated for VCS inventories; plugin config / legacy VCS URL |
| `vcs_connection_id` | string (uuid) | Optional | no | - | no | `relationships.vcs_connection`; GitHub-App VCS connection |
| `vcs_repository` | string | Optional | no | `""` | no | `"owner/repo"` (type `vcs`) |
| `vcs_branch` | string | Optional+Computed | no | the repository's default branch, chosen by the platform | no | keeps its value until `vcs_repository` changes |
| `inventory_path` | string | Optional | no | `""` | no | path to inventory file within the repo |
| `identity_binding_id` | string (uuid) | Optional | no | - (inherit) | no | `identity-binding-id`; the binding the inventory's file syncs run as. Only `type = vcs` accepts it: setting it with another type is a plan-time error that opens with the API's exact sentence ("identity-binding-id is set only on an inventory of type vcs; every file sync, of any inventory type, inherits the binding of its project or organization") and then names `identity_binding_id`. Null inherits from the project or organization An explicit `""` fails at plan (the API would read it as a clear and the read would return null); removing the argument inherits.; an id in another spelling of the same UUID (uppercase, say) is kept as configured, since Stackweaver answers in lowercase |
| `credential_id` | string (uuid) | Optional | no | - (none) | no | `relationships.credential` (`ansible-credentials`); the aws, azure, gcp or vmware credential the file sync hands to the inventory plugin. Only `type = vcs` accepts it: another type fails at plan with the API's sentence, "Only an inventory of type vcs has a credential; a static inventory's cloud sources have their own". Conflicts with `identity_binding_id` |
| `update_on_launch` | bool | Optional+Computed | no | `false` | no | `update-on-launch`; a job on the inventory waits for a sync of its file. Only `type = vcs` may turn it on; another type fails at plan with the API's sentence, "update-on-launch and update-cache-timeout apply only to VCS inventories" |
| `update_cache_timeout` | int | Optional+Computed | no | `0` | no | `update-cache-timeout`; how old, in seconds, a successful sync a launch may reuse; 0 to 2147483647, above 0 only on `type = vcs` |
| `require_refresh` | bool | Optional+Computed | no | `false` | no | `require-refresh`; a job on the inventory fails when a refresh before it did not succeed. Any `type` |
| `source_vars` | string | Optional | no | `""` | no | constructed: YAML compose/groups/keyed_groups rules |
| `constructed_limit` | string | Optional | no | `""` | no | constructed: host limit expression |
| `constructed_cache_timeout` | int | Optional+Computed | no | `0` | no | constructed: rebuild cache TTL seconds (0 = always) |
| `input_inventory_ids` | list(string uuid) | Optional | no | - | no | constructed: ordered input inventories (`input-inventory-ids`); the API requires at least one, so removing it fails |
| `last_sync_at` | string (RFC3339) | Computed | - | - | no | sync readback |
| `last_sync_status` | string | Computed | - | - | no | `syncing` \| `successful` \| `failed` |
| `last_sync_error` | string | Computed | - | - | no | |
| `last_sync_hosts_discovered` | int | Computed | - | - | no | |
| `last_sync_log` | string | Computed | - | - | no | ansible-inventory stderr/warnings |
| `created_at` / `updated_at` | string (RFC3339) | Computed | - | - | no | |

## Wire contract

- **Create:** `POST /organizations/:name/ansible/inventories` - envelope
  `{"data":{"attributes":{"name","description","inventory-type","source","variables","vcs-repository",
  "vcs-branch","inventory-path","source-vars","constructed-limit","constructed-cache-timeout",
  "input-inventory-ids"},"relationships":{"project":{"data":{"id"}},"vcs-connection":{"data":{"type","id"}}}}}`.
  `name` is `binding:"required"`. Org taken from the `:name` path segment. `identity-binding-id` is
  added only when the inventory's type is `vcs` and a binding is set; the API refuses the key on any
  other type, even as null.
- **Read:** `GET /ansible/inventories/:id`.
- **Update:** `PATCH /ansible/inventories/:id` - same envelope with **pointer** attributes (all optional);
  `inventory-type` is **absent** from the update body, so `type` cannot change in place (ForceNew).
  On a `vcs` inventory, `identity-binding-id` carries the planned value when set and JSON `null` when
  the plan is null and the state holds a value (clears it so it inherits); it is omitted otherwise and
  never sent for another type. Read stores the `identity-binding-id` attribute or null.
- **Delete:** `DELETE /ansible/inventories/:id`.
- **Action (not CRUD):** `POST /ansible/inventories/:id/actions/sync` - refreshes dynamic/VCS/constructed
  inventory. Optional resource action, not a lifecycle requirement.
- **Exports (read-only, not resource state):** `GET /ansible/inventories/:id/ini`,
  `GET /ansible/inventories/:id/json` - rendered inventory formats (data-source / import aid only).
- **Envelope:** JSON:API-style wrapper with kebab-case attribute keys (see Client approach).
  Response envelope is `{"data":{...},"meta":{"pagination":{...}}}` for List. Native client owns marshalling.

**Update rule (#63, #83).** An update sends only the attributes whose planned value differs from prior state, a configured, unchanged one included. After the PATCH, every attribute the plan knew keeps its planned value in state and the response supplies only planned-unknown ones, so the apply matches the plan; the next refresh shows a concurrent change to an unsent attribute as drift (`keepKnownPlanned`, `stackweaver_changed_only.go`). Proven by `TestJobTemplateUpdateSendsOnlyChanged`, `TestInventoryUpdateSendsOnlyChanged`, `TestScheduleUpdateSendsOnlyChanged` and the saved-plan acceptance tests `TestAccStackweaverAnsibleColumnScoped_*`.

**`sync_schedulable` (#82).** Computed bool read from `sync-schedulable`: true exactly when an `inventory_sync`
schedule may target the inventory; null when the API does not report it. Also on the
[`stackweaver_ansible_inventory` data source](../data-sources/stackweaver_ansible_inventory.md).

**Update on launch.** A create sends `update-on-launch` only when it is true and `update-cache-timeout` only
above 0; an update sends each on its own, when it changed, so a change of the timeout leaves the flag as
Stackweaver holds it. A response that leaves both members out comes from a Stackweaver without the setting:
both read as `false` and `0`, and an apply that sets either fails with "Update on launch is not available".

**Refresh requirement.** A create sends `require-refresh` only when it is true; an update sends it when it
changed, an explicit `false` included. A response without it comes from a Stackweaver without the setting: it
reads as `false`, and an apply that turns it on fails with "The refresh requirement is not available".

**Credential (#126).** A create sends `relationships.credential` only when `credential_id` is set. An update sends
it only when it changed: the credential's linkage, or `{"data": null}` when the argument was removed. Read
stores the linkage's id, or null. A response without the relationship comes from a Stackweaver that has no
such setting: it reads as null, and an apply that sets the argument fails with "A credential is not available".
Stackweaver approves a credential for the repository the inventory names: a create or update that attaches one,
or changes the source of an inventory that keeps one, answers 422 when the VCS connection cannot read that
repository, and the apply fails with that message.

**Older names (michielvha/stackweaver#1459).** An API before the kebab-case names answers `vcs_repository`,
`vcs_branch`, `inventory_path` and `vcs_connection_id` and ignores the current names. Both leave out an empty
member, so a missing current name proves nothing. An old name in the answer does: an older API answers
`vcs_branch` even for an inventory without a repository. A read of a VCS inventory with an old name, or of any
inventory whose repository, path or connection has one, is an error (`ErrInventoryNames`), so nothing is planned
from it (`TestInventoryReadRefusesOlderNames`).

**Source as sent.** A create or update compares the connection, repository, branch and path it sent with the
answer, before the plan reaches the state. An answer with an old name, or without a value that was sent, fails
with "The source of the inventory was not stored". An answer with another value fails with "The source of the
inventory was not stored as sent". An empty branch is not compared, because Stackweaver answers it with the
default branch (`TestInventoryUpdateChecksTheSource`).

**Removing the connection.** Leaving `vcs_connection_id` out keeps the connection. An explicit `""` on a `vcs`
inventory that has one fails at plan, or at apply before any request when the value was unknown at plan, because
the API refuses a null `vcs-connection` there. On an inventory of another type `""` sends `{"data": null}`,
which detaches it (`TestInventoryEmptyConnection`, `TestInventoryUpdateDetachesConnection`).

**Branch with a new repository.** Stackweaver reads the default branch when an update names a new repository and
no branch. An update that changes `vcs_repository` therefore sends a configured `vcs_branch` also when it did
not change (`branchForUpdate`, `TestBranchForUpdate`).

## Acceptance criteria (these ARE the test)

1. `apply` of `{organization, name, type="static"}` creates the inventory; `id`, `organization`,
   `name`, `type`, `variables` round-trip into state.
2. Re-`plan` after apply shows **no drift** - the computed sync fields (`last_sync_*`) and
   `created_at`/`updated_at` must not produce a perpetual diff; `variables`/`type`/
   `constructed_cache_timeout` settle to their defaults (`{}`/`static`/`0`) when omitted; an omitted
   `vcs_branch` reads what the platform stored.
3. Updating `name`/`description`/`variables`/`vcs_*`/`inventory_path`/`source_vars`/
   `constructed_limit`/`constructed_cache_timeout` applies **in place**.
4. Changing `type` or `organization`, or setting `project_id` to a different project, forces
   **recreate** (ForceNew); removing `project_id` from the configuration keeps the inventory.
5. A project-scoped apply (`project_id` set) lands under that project; an apply with `project_id`
   unset reads the `default` project Stackweaver assigned. Both re-`plan` clean, and importing either
   with a configuration that names the same project or leaves it out plans no change
   (`TestInventoryProjectFromAPI`, `TestAccStackweaverAnsibleInventory_projectID`). State written by
   provider 0.10.0 plans no change (`TestAccStackweaverAnsibleInventory_projectIDUpgrade`, #84).
6. For `type="constructed"`, `input_inventory_ids` round-trips as an ordered set of inventory ids.
7. `destroy` removes it; a subsequent `GET /ansible/inventories/:id` returns 404.
8. `variables` holding a number, a boolean, a null, a list and a nested object round-trips with each JSON type, read back through the API and in state, and a value another client stored reads with its type; `variables = { big = 9007199254740993 }` fails at plan. State at schema version 0 (a string map) upgrades to version 1, keeping each stored string, and the next refresh reads the types Stackweaver holds (`TestAnsibleVariablesUpgrade`, `TestAccStackweaverAnsibleVariables_types`, `_otherWriter`, `_inexactNumber`, `_upgrade`, #55).
9. On a `vcs` inventory `update_on_launch` and `update_cache_timeout` round-trip through state, the API and an
   import into fresh state; a change of the timeout alone leaves a flag another client changed after the plan;
   removing both resets them; another type, or a timeout outside 0 to 2147483647, fails at plan
   (`TestAccStackweaverAnsibleInventory_updateOnLaunch`, `_updateOnLaunchTimeoutOnly`,
   `TestInventoryUpdateOnLaunch`).
10. `require_refresh` goes to true and back to false, each confirmed by a read of the API, survives an import into
   fresh state, and is reset when the argument is removed (`TestAccStackweaverAnsibleInventory_requireRefresh`,
   `TestInventoryRequireRefresh`).
11. On a `vcs` inventory `credential_id` is set, read back, kept through an import into fresh state, replaced and
    removed, each confirmed by a read of the API; beside `identity_binding_id`, or on another type, it fails at
    plan (`TestAccStackweaverAnsibleInventory_credential`, `TestInventoryCredential`,
    `TestInventoryCredentialIgnored`). An apply that keeps it for a repository Stackweaver cannot read fails and
    leaves the inventory as it was (`TestAccStackweaverAnsibleInventory_credentialRepository`).
12. State that provider 0.23.0 wrote for a `vcs` inventory with a connection, repository, branch and path plans no
    change after the upgrade of both Stackweaver and the provider (`TestInventoryUpgradeFromV0230`).
13. `vcs_connection_id = ""` on a `vcs` inventory with a connection fails at plan and leaves the connection
    (`TestAccStackweaverAnsibleInventory_emptyConnection`).

## Runtime criterion

The inventory is a real execution target, not dead config: a job template / job resolves it and jobs
run against its hosts, and (for dynamic/VCS/constructed) the `sync` action populates hosts/groups from
the external source. Verified: create an inventory, add a host, launch (or dry-run) a job template
bound to it, and confirm the host resolves; for a dynamic/VCS inventory, `sync` discovers hosts
(`last_sync_status = successful`, `last_sync_hosts_discovered > 0`).

## Docs + example

- Provider docs page: `docs/resources/ansible_inventory.md` - cover the four types and which attributes
  each type consumes.
- Example: `examples/resources/stackweaver_ansible_inventory/resource.tf` - a static org-scoped
  inventory plus a VCS-backed inventory (referencing a VCS connection id).

## Divergences from upstream / TFE

Native resource - no TFE equivalent. Wire divergence vs `stackweaver_ansible_playbook`: this endpoint
uses a **JSON:API-style envelope with mixed snake/kebab attribute keys** (`inventory-type`,
`source-vars`, `constructed-*`, `input-inventory-ids`), and `project`/`vcs_connection` are
relationships. `sync` and the `ini`/`json` exports are Stackweaver actions with no Terraform analogue.
