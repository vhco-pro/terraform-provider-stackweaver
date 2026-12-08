---
status: draft
status_description: "Drafted; awaiting the first spec review."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/25
goal: "Platform administrators can be managed with the provider, and configurations can read the platform settings, the caller's platform role, a VCS connection by name, work items and where a run or job was placed."
covers:
  - internal/stackweaver/
  - internal/provider/data_source_current_user.go
  - internal/provider/resource_stackweaver_ansible_job.go
  - internal/provider/provider.go
  - internal/provider/provider_next.go
  - website/docs/
  - spec/
  - README.md
---

# Plan: Platform administration and discovery

The provider gains the platform administrator resource and data source, the platform settings data
source, the caller's platform role on the current user data source, a VCS connection lookup, work item
data sources, and the placement record of runs and jobs.

## Context

### Owner summary

Stackweaver has a platform administrator above the organization, and settings an operator configures
for the whole installation. Neither can be read or managed with the provider today, and a
configuration that needs a VCS connection's id (for a workspace, playbook or inventory) has to copy it
from the UI. This feature closes those gaps; none of it is on the client pilot's critical path, so it
ships after the runner and Ansible features.

It adds the `stackweaver_platform_admin` resource, which grants and revokes the role by email, and the
`stackweaver_platform_admins` data source. The current user data source gains `is_site_admin`, the TFE
attribute name, plus `platform_admin_declared` and `can_create_organizations`. A new
`stackweaver_platform_settings` data source reads the organization creation policy and the read-only
deployment block (allowed registries, default limits, mirrors without secrets). The
`stackweaver_vcs_connection` data source finds a connection by provider and account name or by
installation id (provider #31). Work item data sources and a run placement data source show what ran
where, and the Ansible job resource gains its placement record.

A platform administrator declared by the deployment cannot be revoked; the resource refuses to manage
one at plan time, as the API refuses the revoke. Managing administrators needs a token minted with the
platform administrator checkbox; the provider passes the API's refusal through otherwise.

Planned proof: unit tests on every request and lookup, and acceptance tests against a Stackweaver
worktree slot, including a platform administrator token. Nothing is executed yet. No owner question
is open. Acceptance authorizes implementing this document on a feature branch; merging and releasing
still need the owner.

### Background

Harm: an operator of the hosted offering grants administrators by hand, and configurations hard-code
VCS connection ids, which break when a connection is reinstalled. The simplest alternative without
machinery is documenting the UI, which the "API first, then UI and provider" rule rules out for the
administrator role. The design is reads plus one small resource.

Current API (Stackweaver `d3c04fd82`):

- Administrators: `GET /admin/users` with `filter[admin]=true` or `q=<full email>`, paged up to 100;
  `POST /admin/users/:id/actions/grant_admin` and `.../revoke_admin`
  (`backend/internal/api/v2/routes/routes.go:383-385`). Attributes include `email`, `username`,
  `is-admin` and `platform-admin-declared` (`backend/internal/api/v2/handlers/admin_users.go:44-52`).
  Granting an administrator answers 400 "User is already an administrator.", revoking a
  non-administrator 400 "User is not an administrator.", revoking a declared one 422, and a caller
  without the role 404 "User not found, or client is not an administrator."
  (`admin_users.go:154-169`).
- Account: `GET /account/details` carries `is-site-admin`, `platform-admin-declared` and
  `permissions.can-create-organizations` (`backend/internal/api/v2/handlers/account.go:197-200`).
- Platform settings: `GET /platform/settings` (`routes.go:390`) returns `organization-creation` and a
  `deployment` object (`platform_settings.go:31-33`, `platform_settings_deployment.go:17-58`) with
  `images-allowed-registries`, `hosted-default-max-concurrent-jobs`, `run-timeout-default`,
  `sync-timeout`, `job-log-max-bytes`, `cache-size-limit`, the runner and job rate budgets
  (`rps`, `burst`) and a mirror block whose secrets appear only as `has-token` and
  `has-ca-certificates`.
- VCS connections: `GET /organizations/:name/vcs-connections` returns every connection on one page
  (`vcs_connections.go:154`), with snake_case attributes `provider`, `account_name`, `account_type`,
  `installation_id` (`organization_membership_types.go:222-232`).
- Work items: `GET /organizations/:name/work-items` (paged, `work_items.go:98-108`) and
  `GET /work-items/:id` (`routes.go:308-309`): `kind`, `status`, `triggered-by`, `image`,
  `image-level`, `timeout-seconds`, `error-message`, timestamps, `placement`, and relationships to the
  pool, playbook, inventory, inventory source or run (`work_items.go:25-48`).
- Placement: `GET /runs/:id/placement` (`routes.go:651`); the placement record is `attempt`,
  `driver`, `placement-id`, `image`, `image-digest`, `image-level`, `identity-binding-id`, `node`,
  plus `queue-reason`, `queue-cap`, `queue-in-flight`
  (`backend/internal/api/v2/placement/placement.go:19-32`). Ansible jobs carry the same `placement`
  (`backend/internal/api/v2/handlers/ansible/job_types.go:65`).

Current provider (`2238b26`): the current user data source has `id`, `username`, `email` and
`is_service_account` only (`internal/provider/data_source_current_user.go:30-33`); none of the other
surfaces is registered.

## Scope

In scope:

- Resource `stackweaver_platform_admin`; data sources `stackweaver_platform_admins`,
  `stackweaver_platform_settings`, `stackweaver_vcs_connection`, `stackweaver_work_item`,
  `stackweaver_work_items`, `stackweaver_run_placement`.
- `stackweaver_current_user` (alias `tfe_current_user`): `is_site_admin`, `platform_admin_declared`,
  `can_create_organizations`.
- `stackweaver_ansible_job`: computed `placement` and `queue_reason`.
- A provider guide note that `tfe_terraform_version` and the admin listing of `stackweaver_organizations`
  need a token minted with the platform administrator checkbox.
- Registry docs, `spec/` files and the README compatibility section.

Out of scope:

- Minting a platform administrator token, which is interactive only.
- The launcher list's `drain_confirmed` (Stackweaver does not serve it on main) and draining a launcher.

## Design

### D1. Platform administrator resource

`stackweaver_platform_admin` takes `email` (Required, ForceNew) and exposes `user_id` and `declared`.
Create looks the user up with `q=<email>`; no user is an error naming the email. A user whose
`platform-admin-declared` is true is a plan-time error (a `ModifyPlan` check on create) saying the
deployment declares them and the resource cannot manage them. Otherwise create grants, and treats
the API's "User is already an administrator." as success, so adopting an existing administrator
works. Read looks the user up by email; a user who is no longer an administrator, or no longer
exists, is removed from state. Delete revokes and treats "User is not an administrator." as success.
Import by email. A token without the role gets the API's 404 sentence, which the error explains as a
missing platform administrator token.

### D2. Read-only data sources

- `stackweaver_platform_admins`: every page of `filter[admin]=true`, as a list of `email`,
  `username`, `declared`.
- `stackweaver_platform_settings`: `organization_creation` and a `deployment` block mirroring the API
  object in snake case, with mirror secrets only as the booleans the API returns.
- `stackweaver_vcs_connection`: arguments `organization`, then `provider` with `account_name`
  (compared case-insensitively), or `installation_id`; returns `id`, `provider`, `account_name`,
  `account_type`, `installation_id`. No match and more than one match are errors, the second listing
  the matches.
- `stackweaver_work_item` (by `id`) and `stackweaver_work_items` (by `organization`, every page),
  with the attributes and relationship ids above and the placement as a nested object.
- `stackweaver_run_placement`: argument `run_id`; the placement record and queue fields.

### D3. Current user and Ansible job

The current user data source keeps its go-tfe read and adds a native read of `/account/details` for
the three attributes, in a marked seam. The Ansible job resource maps `placement` and `queue-reason`
from its existing native read into computed attributes.

## Acceptance Criteria

- [ ] AC-01: With a platform administrator token, the resource grants a user the role, adopts an
      existing administrator, imports by email and revokes on destroy; a declared administrator fails
      at plan; without the role the apply fails with an explanation.
- [ ] AC-02: The platform admins data source lists every administrator with `declared`.
- [ ] AC-03: The current user data source reports `is_site_admin`, `platform_admin_declared` and
      `can_create_organizations` for an administrator and for an ordinary user.
- [ ] AC-04: The platform settings data source returns the organization creation policy and the
      deployment block, with no secret value in state.
- [ ] AC-05: The VCS connection data source finds a connection by provider and account name in any
      letter case and by installation id, and errors on no match and on several.
- [ ] AC-06: The work item data sources and the run placement data source return a finished sync's
      and a finished run's status and placement, and an Ansible job resource exposes its placement.
- [ ] AC-07: Registry docs and `spec/` files describe every surface above, and the provider guide
      states which surfaces need a platform administrator token.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests with `httptest`: create on an already-administrator user succeeds; delete on a non-administrator succeeds; a declared user fails at plan. Acceptance `TestAccStackweaverPlatformAdmin_basic` with a platform administrator token on a slot: grant a second user, import, destroy and read through the API that the role is gone; `TestAccStackweaverPlatformAdmin_declared` for the slot's declared administrator expects the plan error; `TestAccStackweaverPlatformAdmin_forbidden` with an ordinary token expects the error. |
| AC-02 | Acceptance `TestAccStackweaverPlatformAdminsDataSource_basic`: the list contains the granted user with `declared = false` and the declared one with `true`. |
| AC-03 | Acceptance `TestAccStackweaverCurrentUser_platformRole` with an administrator token and with an ordinary token. |
| AC-04 | Acceptance `TestAccStackweaverPlatformSettingsDataSource_basic`: `organization_creation` and `deployment.run_timeout_default` match the slot's configuration; `terraform show -json` contains no token or certificate text. |
| AC-05 | Unit tests: case-insensitive match, two connections with the same account name on different providers resolved by `provider`, and an ambiguous match listing both. Acceptance `TestAccStackweaverVCSConnectionDataSource_basic` on a slot with the fixture VCS connection (`STACKWEAVER_ACC_VCS_CONNECTION_ID`, skipped with a message when unset, run when recording evidence). |
| AC-06 | Acceptance `TestAccStackweaverWorkItemDataSources_basic` and `TestAccStackweaverRunPlacementDataSource_basic` on a slot with a launcher: after an inventory sync and an OpenTofu run finish, both read `status` and a placement with a `driver`; `TestAccStackweaverAnsibleJob_placement` reads the job's placement. |
| AC-07 | Written check: each surface named in D1 to D3 appears in its `website/docs/` page and `spec/` file (`grep` per name), and the guide names `tfe_terraform_version`, the `stackweaver_organizations` admin listing and `stackweaver_platform_admin` as needing a platform administrator token. |

## Tasks

None yet; written once the document is planned.

## Open Questions

None.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
