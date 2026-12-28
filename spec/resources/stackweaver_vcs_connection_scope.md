<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_vcs_connection_scope
tfe_alias: n/a
kind: resource
family: vcs
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec)
---
# stackweaver_vcs_connection_scope

**Native resource - no TFE equivalent.** Manages the project scope of a VCS connection: whether the
connection is available to the whole organization or only to selected projects. Registered as
`stackweaver_vcs_connection_scope` only (no `tfe_` alias).

This resource owns a connection's project scope. `stackweaver_vcs_connection` never reads or writes
`organization_scoped` or `project_ids`, so the two resources do not fight over the same setting.
Declare at most one `stackweaver_vcs_connection_scope` per connection.

## Client approach

`native-client`. Served by `VCSConnectionScopeService` in
`internal/stackweaver/vcs_connection_scope.go` (`Read`, `Update`), a framework resource in
`internal/provider/resource_stackweaver_vcs_connection_scope.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | equals `vcs_connection_id` |
| `vcs_connection_id` | string | Required | yes | - | no | canonical lowercase UUID (plan-time) |
| `organization_scoped` | bool | Optional+Computed | no | server value | no | `true` serves every project and organization-wide users; `false` limits to `project_ids`; omitted preserves the server's value |
| `project_ids` | set(string) | Optional+Computed | no | server value | no | authoritative allowed project IDs; canonical lowercase UUIDs without null elements (plan-time); omitted preserves the server's allowed projects; `[]` clears them |

## Wire contract

- **Create and update:** `PATCH /vcs-connections/:id` with `data.type = "vcs-connections"` and only
  the configured (and on update, changed) fields: `data.attributes.organization-scoped` and/or
  `data.relationships.allowed-projects.data` (typed `projects` references, sorted by ID; `[]` only
  when `project_ids = []` is explicitly configured). Adopting a connection with only
  `vcs_connection_id` reads its current scope via `GET /vcs-connections/:id` without sending a
  `PATCH`. A no-op update sends no write. Null elements inside `project_ids` and any still-unknown
  configured write values are rejected with an attribute diagnostic before any write.
- **Read:** `GET /vcs-connections/:id`. A documented 404 removes the resource from state; an
  undocumented 404 is reported as an error and keeps the resource in state.
- **Delete:** `PATCH /vcs-connections/:id` with `data.attributes.organization-scoped = true` only,
  restoring organization scope and leaving the connection in place. A documented 404 counts as done.
- **Errors:** 403, 404 (on create and update), 409 (narrowing while a user outside the proposed
  projects still uses the connection, including counts and named affected users from `meta`) and
  422 (unknown or foreign project) surface their API text. 409 is not retried.
- **Older API:** a response that omits `organization-scoped` fails with a clear message naming the
  Stackweaver release after 5.192.0.
- **Import:** `<vcs_connection_id>`.

## Acceptance criteria (these ARE the test)

1. On a connection created in the isolated test slot, `stackweaver_vcs_connection_scope` limits
   access to one project, plans no change, widens to two projects, imports by connection ID,
   enables organization scope, rejects a missing project with 422, and matches the
   `stackweaver_vcs_connection` data source. The test applies limited scope again and checks
   through the API that destroying the scope restores organization access and keeps the same
   connection. Test cleanup deletes the connection and checks the result
   (`TestAccStackweaverVCSConnectionScope_basic`).
2. Unit tests against a fake API cover schema, registration, lifecycle, omitted arguments,
   replacement on `vcs_connection_id`, import, deleted projects on refresh and 422 on write, a gone
   connection on refresh and write, 409 conflict with counts and affected workspaces, 403 refusals,
   and an older API without `organization-scoped`.

## Docs + example

- Provider docs page: `website/docs/r/vcs_connection_scope.html.markdown`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
