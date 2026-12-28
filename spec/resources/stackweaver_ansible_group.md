<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_group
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
# stackweaver_ansible_group

**Native resource - no TFE equivalent.** Manages a group within a `stackweaver_ansible_inventory`: a
named grouping of hosts with group-level variables, optionally nested under a parent group. Model:
`core/models/ansible_inventory.go` (`AnsibleInventoryGroup`, ~line 138).

## Client approach

`native-client`. Not in `go-tfe`; served by a new `internal/stackweaver` `AnsibleGroups` service
(List/Create/Read/Update/Delete) calling the Stackweaver Ansible API over HTTP.

**Envelope is a JSON:API document** (like `stackweaver_ansible_inventory`, not the plain model JSON of
`stackweaver_ansible_playbook`). The request carries `type` `ansible-groups`, kebab-case attributes and an
optional `parent` relationship; the response adds the `inventory`, `hosts` and `children`
relationships. The Wire contract lists the exact keys. The parent `inventory_id` comes from the create URL path;
`parent_id` (nested-group link) is a **relationship**, not an attribute. The native client owns
marshalling; confirm exact keys against the handler at implement time.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string (uuid) | Computed | - | - | no | server-assigned |
| `inventory_id` | string (uuid) | Required | **yes** (another inventory) | - | no | owning inventory; URL path segment on create; `(inventory_id,name)` unique; compared by UUID value (`inventoryChangeReplaces` with `keepIDSpelling`): another spelling of the same UUID known at plan is not a replacement, and Create, Read and Update keep the configured spelling when the API answers the same UUID (R-24 F-02); for an existing group a value unknown at plan fails at plan (`groupUnknownInventoryError` in `ModifyPlan`), because it would replace the group and drop its links even when it resolves to the same inventory; a first create may use one (R-26 F-01); a known value `uuid.Parse` refuses fails at plan, and a late one in Create before any request, with the API's "Invalid inventory ID" (`groups.go:140-165` at `70610744d`, `groupInventoryIDSyntax`, R-25 F-02) |
| `name` | string | Required | no | - | no | not-null; unique within inventory; updatable in place; 1 to 255 Unicode code points (`groupNameLength`): the create binding `required` refuses `""` (`groups.go:72-79,152-155`) and the column is `varchar(255)` (`AnsibleInventoryGroup` in `core/models/ansible_inventory.go` at `70610744d`); a known name of another length fails at plan and keeps the group; one resolving only at apply is refused in Create and Update before any request, which in a move comes after Terraform's default order destroyed the source (R-23 F-01, R-24 F-01, R-25 F-03) |
| `description` | string | Optional | no | `""` | no | |
| `variables` | dynamic / jsonb | Optional+Computed | no | `{}` | no | group-specific variables, an object; values keep their JSON type (a string, number, boolean, null, list or object) both ways; a number that does not survive Stackweaver's 64-bit float round trip fails at plan, or, when it is unknown at plan, at apply before the request that would send it (in a destroy-first replacement Terraform may already have deleted the old object), with fixed text that names only the argument (`plan/features/ansible-variable-types.md`, D4); may carry secret values (not encrypted at rest) |
| `parent_id` | string (uuid) | Optional | no | - | no | `relationships.parent`; nested-group parent; changing it to another group applies in place, but not to the group itself or one of its descendants: Stackweaver's `checkParentGroup` checks only existence and inventory, so it accepts that and the rendered inventory gets a cycle; the provider cannot see the parent chain without reading the API, so the docs warn instead (Scope, michielvha/stackweaver#1332, R-26 F-03); on an in-place update, removing it from an existing group fails at plan, because the API cannot detach a parent (its update passes `clearParent=false`), and the group stays under its parent; a known `inventory_id` naming a different inventory UUID replaces the group (a move), so that refusal does not apply and an omitted parent creates a top-level group in the new inventory (`ModifyPlan`, `inventoryChangeReplaces`, R-20 F-02); an existing group's `inventory_id` unknown at plan fails at plan before this rule is reached, and a first create may resolve it at apply (see `inventory_id`, R-26 F-01, R-27 F-02); the move succeeds when the destination accepts manual groups (static or dynamic; VCS and constructed refuse, `checkHandMadeWrite` and `checkParentGroup` in `core/services/ansible/inventory.go:302-318,508-551` at `70610744d`), any parent belongs to it, and the name is not taken there (`DuplicateNameError`, "a group named ... already exists in this inventory", `inventory.go:508-535`, R-22 F-01); the plan reads the destination's type and refuses moves into VCS and constructed inventories; if apply refuses the parent or name, the default order has already deleted the old group; a successful move deletes the source group as well, so its host memberships and its children's parent links go and the destination group has none; operators record them and add them again for the destination (R-23 F-04); `""` names no group and fails on every create and update, at plan and, when late, in Create and Update before any request, top-level groups included (R-24 F-06); a known malformed value fails at plan, and a late one in Create and Update before any request, with the API's "Invalid parent group ID" (`groupParentIDSyntax`, R-25 F-02); the configured spelling of the parent's UUID is kept, and an update sends the parent only when its UUID changes (`groupUpdateOptions`, R-25 F-04); when a replacement's `parent_id` resolves to `""` only at apply, Terraform's default order destroys the old group (its host memberships and its children's parent links with it) before the new one is refused, so make `parent_id` known at plan; with `create_before_destroy` the failed apply leaves the old group deposed with its memberships and links, and the next plan deletes it, which removes them, so check that plan for the deletion (R-19 F-02, R-20 F-04); to make it top-level in the same inventory, remove the block and apply (the delete removes its host memberships and sets its child groups' parent to null, `fk_ansible_inventory_host_groups_ansible_inventory_group` CASCADE and `fk_ansible_inventory_groups_children` SET NULL in `core/models/fk_delete_rules.go` at `70610744d`), then add it back without `parent_id` and apply |
| `source_id` | string (uuid) | Computed | - | - | no | always null: the API omits source ownership from the group response, so Read sets null for every group, a source-owned one included (#71); **not** in create body |
| `created_at` / `updated_at` | string (RFC3339) | Computed | - | - | no | |

## Wire contract

- **Create:** `POST /ansible/inventories/:id/groups` - request
  `{"data":{"type":"ansible-groups","attributes":{"name","description","variables"},"relationships":{"parent":{"data":{"type":"ansible-groups","id"}}}}}`.
  `name` is `binding:"required"`. `inventory_id` comes from the `:id` path segment; `parent` relationship
  is optional (omit for a top-level group).
- **Read:** `GET /ansible/groups/:id` - answers `{"data":{"id","type":"ansible-groups","attributes":{"name","description","variables","created-at","updated-at"},"relationships":{"inventory":{"data":{"type":"ansible-inventories","id"}},"hosts":{"data":[...]},"children":{"data":[...]},"parent":{"data":{"type":"ansible-groups","id"}}}}}`; `parent` is omitted for a top-level group, `hosts` and `children` are always present (`GroupAttributes`, `GroupRelationships` in `backend/internal/api/v2/handlers/ansible/job_types.go`, `formatGroupResponse` in `groups.go` at `70610744d`). Create and update answer the same document.
- **Update:** `PATCH /ansible/groups/:id` - same envelope (`type` `ansible-groups`, parent `type` `ansible-groups`) with **pointer** attributes
  (`name`, `description`, `variables`) plus the optional `parent` relationship; all optional. The
  provider sends an attribute, or the `parent` relationship, only when its planned value is known and
  differs from the state. Keeping another writer's unsent fields needs Stackweaver 5.143.0 or later:
  against an older API the server still reads and rewrites the whole row, so a concurrent change to an
  unsent field can be lost. The state written after the update keeps every planned value that was known
  at plan time and takes the response only for computed fields (`updated_at`) and planned-unknown
  attributes, so another writer's change to an unsent attribute does not fail the apply and shows as
  drift on the next refresh. A group a sync removed while the write waited answers 404; update reports
  it and the next read removes it from state.
- **Delete:** `DELETE /ansible/groups/:id`.
- **Busy inventory retry:** a write (create, update or delete) answered with HTTP 409 carrying the
  JSON:API error code `inventory-busy` (`CodeInventoryBusy` in Stackweaver's
  `backend/internal/api/v2/handlers/ansible/hosts.go`, #1165; its detail reads "this inventory is busy
  with a sync or another change; nothing was saved, try again") is sent again with the same body by `Client.do`, after waits of 1, 2, 4, 8 and 16 seconds:
  six attempts in all, stopping early when the context ends. The API guarantees the refused write saved
  nothing, so a retried create cannot create twice. Any other 409 is returned at once. After the last
  attempt the error is returned with its detail.
- **Envelope:** request `type` `ansible-groups` with attribute keys `name`, `description` and `variables`
  and an optional `parent` relationship of `type` `ansible-groups`; response `type` `ansible-groups` with
  attribute keys `name`, `description`, `variables`, `created-at` and `updated-at` and the `inventory`
  (`ansible-inventories`), `hosts` (`ansible-hosts`), `children` (`ansible-groups`) and, for a nested
  group, `parent` (`ansible-groups`) relationships. Checked against `internal/stackweaver/ansible_group.go`, the API's `GroupAttributes` and `GroupRelationships` in `backend/internal/api/v2/handlers/ansible/job_types.go`, `formatGroupResponse` in `groups.go` at `70610744d` (`groupResourceType`)
  (R-26 F-04, R-27 F-03).

## Acceptance criteria (these ARE the test)

1. `apply` of `{inventory_id, name}` creates the group; `id`, `inventory_id`, `name`, `variables`
   round-trip into state.
2. Re-`plan` after apply shows **no drift** - `variables` settles to `{}`, and computed
   `source_id`/`created_at`/`updated_at` must not cause a perpetual diff.
3. Updating `name`/`description`/`variables`, or changing `parent_id` to another group that is not the group itself or one of its descendants, applies **in place**.
4. Changing `inventory_id` to another eligible inventory forces **recreate** (ForceNew). A move into
   a VCS or constructed inventory fails at plan and keeps the original group and its links.
5. Nested groups round-trip: a child group with `parent_id` set to a sibling group's `id` reads back
   that parent and re-`plan`s clean; removing `parent_id` from an existing child fails at plan with
   "Stackweaver cannot detach a group from its parent in place", and the API still reads the parent.
   This holds for an in-place update. Moving an attached group with a host member and a child group to
   another inventory with `parent_id` resolving to `""` only at apply is refused at create, after the
   old group was destroyed: the host remains without that membership, the child group is top-level,
   and the old group's parent remains.
   Moving an attached group to another inventory with `parent_id` left out replaces it with a
   top-level group there. With `create_before_destroy`, a refused replacement keeps the old group,
   deposed, with its membership and its child's parent link, until the next apply deletes it.
6. `source_id` always reads back null, since the API returns no source ownership, never appears in the
   create request, and never causes drift (#71).
7. `destroy` removes it; a subsequent `GET /ansible/groups/:id` returns 404.
8. `variables` holding a number, a boolean, a null, a list and a nested object round-trips with each JSON type, read back through the API and in state, and a value another client stored reads with its type; `variables = { big = 9007199254740993 }` fails at plan. State at schema version 0 (a string map) upgrades to version 1, keeping each stored string, and the next refresh reads the types Stackweaver holds (`TestAnsibleVariablesUpgrade`, `TestAccStackweaverAnsibleVariables_types`, `_otherWriter`, `_inexactNumber`, `_upgrade`, #55).

## Runtime criterion

The group shapes the rendered inventory a job runs against: hosts assigned to the group inherit its
`variables`, and nested groups compose their parents. Verified: create a group with a var, assign a
host to it, launch (or dry-run) a job template bound to the parent inventory, and confirm the group
and its group-vars appear in the rendered inventory.

## Docs + example

- Provider docs page: `docs/resources/ansible_group.md`.
- Example: `examples/resources/stackweaver_ansible_group/resource.tf` - an inventory, a parent group,
  and a child group referencing it via `parent_id`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent. Host↔group membership (the `ansible_inventory_host_groups`
many-to-many) is **not** managed by this resource - it is out of scope here (no membership endpoint on
the group CRUD routes; assignment happens elsewhere). `source_id` is Computed and always null: the API does
not return source ownership (#71). Wire uses the JSON:API envelope with `parent` as a relationship.
