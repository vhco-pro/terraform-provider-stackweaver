---
status: complete
status_description: "Complete on feat/platform-discovery: acceptance passed on a slot and every criterion met in implementation review R-8, 2026-12-09; waiting for the owner's merge."
branch: feat/platform-discovery
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/25
goal: "Platform administrators can be managed with the provider, and configurations can read the platform settings, the caller's platform role, a VCS connection by name, work items and where a run or job was placed."
covers:
  - internal/stackweaver/
  - internal/provider/data_source_current_user.go
  - internal/provider/resource_stackweaver_ansible_job.go
  - internal/provider/resource_stackweaver_ansible_job_test.go
  - internal/provider/resource_stackweaver_platform_admin.go
  - internal/provider/resource_stackweaver_platform_admin_test.go
  - internal/provider/data_source_stackweaver_platform_admins.go
  - internal/provider/data_source_stackweaver_platform_settings.go
  - internal/provider/data_source_stackweaver_vcs_connection.go
  - internal/provider/data_source_stackweaver_work_item.go
  - internal/provider/data_source_stackweaver_work_items.go
  - internal/provider/data_source_stackweaver_run_placement.go
  - internal/provider/data_source_stackweaver_*_test.go
  - internal/provider/data_source_current_user_test.go
  - internal/provider/provider_test.go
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
one at plan time, as the API refuses the revoke. Managing administrators needs a user token minted
with the platform administrator checkbox. Without one the API answers a bare "Not Found", which the
provider turns into an error saying which token is needed. The work item list reads at most the
newest `limit` items and filters by kind within them, so an organization's growing history of syncs
is not read on every plan.

Change since acceptance at `4344b8b`: the VCS connection data source's provider argument and
attribute are named `vcs_provider`, because Terraform reserves `provider` as a meta-argument and the
plugin framework refuses it; the job placement acceptance test names the VCS fixture variables it
needs. Nothing else changes.

Proof: unit tests on every request and lookup, and acceptance tests against a Stackweaver worktree
slot (Stackweaver `f55ab24b2`), including a platform administrator token. Every acceptance test passed
on the slot, the mirror test in a separate run against the API restarted with the mirror variables, and
implementation review R-8 at `cbce981`, after merging main, returned every criterion as met. No owner
question is open. Merging and releasing still need the owner.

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
  non-administrator 400 "User is not an administrator.", revoking a declared one 422, and an unknown
  user id 404 "User not found, or client is not an administrator." (`admin_users.go:154-169`). A caller
  without the role gets a bare 404 "Not Found" with no detail on every admin route
  (`backend/internal/services/platformadmin/service.go:91-121`).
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
  `image-level`, `timeout-seconds`, `commit`, `error-message`, `output` (single read only),
  timestamps, `placement`, and relationships to the organization, pool, playbook, inventory,
  inventory source or run (`work_items.go:25-48`, `:106`, `:130`).
- Placement: `GET /runs/:id/placement` (`routes.go:651`); the placement record is `attempt`,
  `driver`, `placement-id`, `image`, `image-digest`, `image-level`, `identity-binding-id`, `node`,
  plus `queue-reason`, `queue-cap`, `queue-in-flight`, `queue-position`, the pointers nullable
  (`backend/internal/api/v2/placement/placement.go:19-35`). Ansible jobs carry the same `placement`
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
- `stackweaver_ansible_job`: a computed `placement` object.
- A note in `website/docs/index.html.markdown` that `tfe_terraform_version`, the admin listing of
  `stackweaver_organizations`, `stackweaver_platform_admin` and `stackweaver_platform_admins` need a
  user token minted with the platform administrator checkbox.
- `spec/README.md` lists every new resource and data source.
- Registry docs, `spec/` files and the README compatibility section.

Out of scope:

- Minting a platform administrator token, which is interactive only.
- The launcher list's `drain_confirmed` (Stackweaver does not serve it on main) and draining a launcher.

## Design

### D1. Platform administrator resource

`stackweaver_platform_admin` takes `email` (Required, ForceNew, validated as one full address at plan
time because the lookup refuses anything else) and exposes `user_id` and `declared`.

- **Lookup.** `GET /admin/users?q=<email>` matches case-insensitively. Read keeps the configured
  `email` in state and never writes the API's spelling back, and a plan modifier on `email` keeps the
  prior state value when the configured value matches it case-insensitively, so letter case never
  plans a replacement. A replacement would be unsafe as well as noisy: with
  `create_before_destroy`, the grant would succeed as "already an administrator" and the destroy
  would then revoke the role.
- **Plan.** On create, when `email` is known at plan time, `ModifyPlan` looks the user up. A
  declared user is a plan error saying the deployment declares them and the resource cannot manage
  them. An unknown user is a plan error naming the email. When `email` is unknown at plan time, the
  check is skipped and create performs the same checks.
- **Create.** Looks the user up, refuses a declared user as above, then grants. "User is already an
  administrator." counts as success, so adopting an existing administrator works.
- **Read.** A user who no longer exists or is no longer an administrator is removed from state. A
  managed user who has since become declared stays in state with `declared = true` and a warning that
  the deployment now manages them.
- **Delete.** Revokes. "User is not an administrator." counts as success. A 422 for a declared
  administrator removes the resource from state with a warning that the role stays because the
  deployment declares it.
- **Missing role.** Every admin route answers a caller without the role, an organization-bound token
  or a user token without the `platform:admin` scope with a bare 404 "Not Found" and no detail
  (`backend/internal/services/platformadmin/service.go:91-121`). The client maps a detail-less 404
  from `/admin/users` to an error saying the token must be a user token minted with the platform
  administrator checkbox. With a known email this error appears at plan, from the lookup; otherwise
  at apply. The 404 sentence "User not found, or client is not an administrator." is the
  administrator's answer for an unknown user id and is reported as such.

Import by email.

### D2. Read-only data sources

Null on the wire stays null in state for every attribute this section marks nullable; nothing maps
null to 0 or `""`.

- `stackweaver_platform_admins`: every page of `filter[admin]=true`, as a list of `email`,
  `username`, `declared`. It needs the same token as D1 and gives the same missing-token error.
- `stackweaver_platform_settings` (JSON:API type `platform-settings`): `organization_creation` and a
  `deployment` block mirroring the API object in snake case. `deployment.mirror` is null when no
  mirror is configured (`platform_settings_deployment.go:28-29`, `:87-99`); when present it carries
  URLs without user information and secrets only as `has_token` per Galaxy server and
  `has_ca_certificates`, as the API returns them.
- `stackweaver_vcs_connection`: arguments `organization`, then `vcs_provider` with `account_name`
  (compared case-insensitively), or `installation_id`; returns `id`, `vcs_provider`, `account_name`,
  `account_type`, `installation_id`. No match and more than one match are errors, the second listing
  the matches.
  The API's `provider` member (`github` or `azure_devops`) maps to `vcs_provider`: Terraform reserves
  `provider` as a meta-argument, and the plugin framework refuses a root attribute of that name
  (`ReservedResourceAttributeNames` in terraform-plugin-framework v1.19.0).
- `stackweaver_work_item` (by `id`, JSON:API type `work-items`): `kind`, `status`, `triggered_by`,
  `image`, `image_level`, `timeout_seconds`, `commit`, `error_message`, `output` (sent only by the
  single read, `work_items.go:130`), `queued_at`, `started_at`, `finished_at` (nullable until set,
  `work_items.go:34-36`), `created_at`, `placement`, and the relationship ids `organization_id`
  (always present), `agent_pool_id`, `playbook_id`, `inventory_id`, `inventory_source_id`, `run_id`
  (from the `organization`, `agent-pool`, `playbook`, `inventory`, `inventory-source` and `run`
  relationships, `work_items.go:43-48`; empty when absent).
- `stackweaver_work_items`: argument `organization`, optional `kind` and `limit` (default 100, at most
  1000). It reads the newest `limit` work items, in pages of 100 newest first as the API orders them
  (`core/repository/work_item.go:77`), and never more than `ceil(limit / 100)` pages, then applies the
  `kind` filter within that window, because the API has no kind filter (`work_items.go:98-99`). Items
  are de-duplicated by id across pages, since an item created between two page reads shifts the
  offsets and repeats the last item of the earlier page. The page bound wins: after
  de-duplication the window holds at most `limit` items and may hold fewer when an item arrived
  during the read. Each item has the single read's attributes except `output`, which the list does not
  send (`work_items.go:106`). The bound keeps an organization with years of syncs from fetching every
  item on each plan, whatever `kind` asks for.
- `stackweaver_run_placement` (argument `run_id`; JSON:API type `placements`): the placement record.

The placement record, wherever it appears, is an object of `attempt`, `driver`, `placement_id`,
`image`, `image_digest`, `image_level`, `identity_binding_id` (nullable), `node`, `queue_reason`,
`queue_cap`, `queue_in_flight` and `queue_position` (nullable; null off a hosted pool or when not
queued, `backend/internal/api/v2/placement/placement.go:19-35`). A null `queue_cap` stays null and
never reads as 0, which the API uses for "unlimited".

### D3. Current user and Ansible job

The current user data source takes `is_site_admin` and `can_create_organizations` from the go-tfe
user it already reads, which decodes `is-site-admin` and `permissions.can-create-organizations`, and
reads only `platform-admin-declared` natively from `/account/details`, in a marked seam.

The Ansible job resource's native client gains the `placement` object in its response struct
(`internal/stackweaver/ansible_job.go:90-103`), mapped to a computed `placement` attribute with the
record above. `queue_reason` exists only inside `placement`; there is no top-level copy.

## Acceptance Criteria

- [x] AC-01: With a platform administrator token, the resource grants a user the role, adopts an
      existing administrator, imports by email and revokes on destroy, and a configured email in
      another letter case plans no change; a declared administrator fails at plan; a token without
      the role fails at plan with the missing-token explanation; a managed user who becomes declared
      is kept with `declared = true` and destroy removes it from state with a warning.
      Evidence: At `80f537d` on 2026-12-09, `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -skip '^TestAccStackweaverRunPlacementDataSource_basic$' -count=1 -json` on worktree slot 11 (Stackweaver `f55ab24b2`: main with the #1112, #1165 and #1261 branches merged, behind a TLS terminator, with the admin, ordinary, second-user, declared-administrator and VCS fixtures and slot launchers) passed 10 tests; only the mirror test skipped (AC-04). `TestAccStackweaverPlatformAdmin_basic`, `TestAccStackweaverPlatformAdmin_declared` and `TestAccStackweaverPlatformAdmin_forbidden` passed. The first full run had found the case-only email change planning `declared` as unknown, fixed in `80f537d` with `UseStateForUnknown` and `TestPlatformAdminComputedAttributesKeepState`.
- [x] AC-02: The platform admins data source lists every administrator with `declared`.
      Evidence: Same run: `TestAccStackweaverPlatformAdminsDataSource_basic` passed.
- [x] AC-03: The current user data source reports `is_site_admin`, `platform_admin_declared` and
      `can_create_organizations` for an administrator and for an ordinary user.
      Evidence: Same run: `TestAccStackweaverCurrentUser_platformRole` passed, one test case per token (`80f537d`).
- [x] AC-04: The platform settings data source returns the organization creation policy and the
      deployment block, `mirror` null without a mirror, and with a mirror holding a Galaxy token,
      CA certificates and a proxy with credentials, no secret value in state.
      Evidence: Two runs at `0dc5770` on slot 11 (Stackweaver `f55ab24b2`), 2026-12-09. Without mirror variables, the full acceptance run passed `TestAccStackweaverPlatformSettingsDataSource_basic` (`mirror` null). With the API restarted with `STACKWEAVER_GALAXY_SERVERS`, its server token, `STACKWEAVER_JOB_CA_FILE` and `STACKWEAVER_JOB_HTTPS_PROXY=http://user:secret@proxy.example:3128`, `STACKWEAVER_ACC_MIRROR=1 go test ./internal/provider/ -run '^TestAccStackweaverPlatformSettingsDataSource_' -count=1 -v` passed both tests: `has_token` and `has_ca_certificates` true, and the state holds neither the Galaxy token, the PEM text nor `secret`. The API was restarted without the mirror variables afterwards.
      Evidence: R-6 at `6507f5d`: not verified. The reviewer observed the basic run but not the mirror run, which needs the slot API restarted with the mirror variables.
      Evidence: R-7 at `d88711d`: met. The reviewer ran the mirror check against the API restarted with the mirror variables and the basic test against the restored API.
- [x] AC-05: The VCS connection data source finds a connection by provider and account name in any
      letter case and by installation id, and errors on no match and on several.
      Evidence: Same run as AC-01: `TestAccStackweaverVCSConnectionDataSource_basic` passed (found by provider and upper-cased account name, keeping the configured spelling, and by installation id); the unit cases pass in `make test`.
- [x] AC-06: The work item data sources and the run placement data source return a finished sync's
      and a finished run's status and placement with nulls kept as null; the list reads at most the
      newest `limit` items, filters by `kind` within them and holds no duplicate; an Ansible job
      resource exposes its placement.
      Evidence: At `0dc5770` on 2026-12-09, `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` on slot 11 with its launchers passed `TestAccStackweaverWorkItemDataSources_basic`, `TestAccStackweaverRunPlacementDataSource_basic` and `TestAccStackweaverAnsibleJob_placement`. The run placement test had timed out in the first run because its API-created run waited at planned (Stackweaver applies a workspace's auto-apply only to VCS-triggered runs); the run now asks for auto-apply itself (`0dc5770`).
- [x] AC-07: Registry docs and `spec/` files describe every surface above, `spec/README.md` lists
      each new surface, and `website/docs/index.html.markdown` states which surfaces need a platform
      administrator token.
      Evidence: At `0dc5770` on 2026-12-09, the written check: each of the nine surfaces of D1 to D3 has its `website/docs/` page and `spec/` file and appears in `spec/README.md`; `website/docs/index.html.markdown` has a "Platform administrator token" section naming `tfe_terraform_version`, `stackweaver_organizations`, `stackweaver_platform_admin` and `stackweaver_platform_admins`.

## Test Plan

Acceptance tests use the muxed provider factory with the `stackweaver` provider name, read
`TFE_HOSTNAME` and `TFE_TOKEN` (an organization owner on the slot), and read the fixtures below. The
provider speaks HTTPS only, so `TFE_HOSTNAME` points at a TLS terminator in front of the slot's API
port, with its certificate trusted through `SSL_CERT_DIR`, as the Stackweaver repository's
`docs/internal/setup/worktree-parallel-dev.md` describes. A
test whose fixture variable is unset skips with a message naming it; every test runs when evidence
is recorded. `STACKWEAVER_ACC_ADMIN_TOKEN` is a user token, minted with the platform administrator
checkbox, of a third user who has signed in to the slot once and was granted the role through
`POST /api/v2/admin/users/:id/actions/grant_admin` by the declared administrator; that user is
neither the second user nor the declared administrator, so it reads `platform_admin_declared = false`.

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests with `httptest`: create on an already-administrator user succeeds; delete on a non-administrator succeeds; a declared user fails at plan and, with an email unknown at plan time, at create; a detail-less 404 maps to the missing-token error; a 422 on delete removes the resource with a warning; a read of a now-declared user keeps it with `declared = true`; an email in another case plans no change. Acceptance on a slot with `STACKWEAVER_ACC_ADMIN_TOKEN` (defined above), `STACKWEAVER_ACC_SECOND_USER_EMAIL` (a user who has signed in to the slot once) and `STACKWEAVER_ACC_DECLARED_ADMIN_EMAIL` (the slot's declared administrator, `ZITADEL_ADMIN_USERNAME` unless `STACKWEAVER_PLATFORM_ADMINS` is set): `TestAccStackweaverPlatformAdmin_basic` grants the second user, plans nothing with the email upper-cased, imports, destroys and reads through the API that the role is gone; `TestAccStackweaverPlatformAdmin_declared` expects the plan error; `TestAccStackweaverPlatformAdmin_forbidden` with `TFE_TOKEN` expects the missing-token error at plan. |
| AC-02 | Acceptance `TestAccStackweaverPlatformAdminsDataSource_basic` with the admin token: the list contains the declared administrator with `declared = true` and a granted user with `false`. |
| AC-03 | Acceptance `TestAccStackweaverCurrentUser_platformRole`: with `STACKWEAVER_ACC_ADMIN_TOKEN` it expects `is_site_admin = true`, `platform_admin_declared = false`, `can_create_organizations = true`; with `STACKWEAVER_ACC_ORDINARY_TOKEN` (a user token of a user who is not a platform administrator, such as the second user before the grant) it expects `is_site_admin = false` and `platform_admin_declared = false`, and `can_create_organizations` as the slot's `organization_creation` setting gives it |
| AC-04 | Acceptance `TestAccStackweaverPlatformSettingsDataSource_basic`: `deployment.run_timeout_default` matches the slot, and `mirror` is null unless `STACKWEAVER_ACC_MIRROR=1`, when that assertion is skipped. `TestAccStackweaverPlatformSettingsDataSource_mirror`, which runs only with `STACKWEAVER_ACC_MIRROR=1` against a slot API started with `STACKWEAVER_GALAXY_SERVERS` naming a server, its `STACKWEAVER_GALAXY_SERVER_<NAME>_TOKEN`, `STACKWEAVER_JOB_CA_FILE` pointing at a PEM file and `STACKWEAVER_JOB_HTTPS_PROXY=http://user:secret@proxy.example:3128` (`core/settings/mirror.go:15-66`): `has_token` and `has_ca_certificates` are true, and `terraform show -json` contains neither the Galaxy token, the PEM text nor `secret`. Evidence comes from two runs, one API without and one with the mirror variables |
| AC-05 | Unit tests: case-insensitive match, two connections with the same account name on different providers resolved by `vcs_provider`, and an ambiguous match listing both; the data source schema passes the framework's `ValidateImplementation` (no reserved attribute name). Acceptance `TestAccStackweaverVCSConnectionDataSource_basic` with `STACKWEAVER_ACC_VCS_CONNECTION_ID`. |
| AC-06 | Unit tests: with `limit = 150` the list requests exactly two pages and stops; a rare `kind` present only beyond the window is not returned and no further page is requested; with `limit = 200`, a page 2 that repeats the last item of page 1 yields 199 unique items and no third page request; the list omits `output`; null `queue_cap` and timestamps stay null. Acceptance `TestAccStackweaverWorkItemDataSources_basic` and `TestAccStackweaverRunPlacementDataSource_basic` on a slot with a launcher: after an inventory sync and an OpenTofu run finish, both read `status` and a placement with a `driver`, and `stackweaver_work_items` with `limit = 1` returns the item `GET /organizations/:name/work-items?page[size]=1` returns at the same moment, read through the API in the same step; `TestAccStackweaverAnsibleJob_placement`, with `STACKWEAVER_ACC_VCS_CONNECTION_ID` and `STACKWEAVER_ACC_VCS_REPOSITORY` (a repository holding `ping.yml`) for the playbook it launches, reads the job's placement |
| AC-07 | Written check: each surface named in D1 to D3 appears in its `website/docs/` page and `spec/` file and in `spec/README.md` (`grep` per name in each), and `website/docs/index.html.markdown` names `tfe_terraform_version`, the `stackweaver_organizations` admin listing, `stackweaver_platform_admin` and `stackweaver_platform_admins` as needing a platform administrator token |

## Tasks

- [x] T1 `internal/stackweaver/platform_test.go` - failing tests for the native client calls: the admin user lookup by `q`, grant and revoke (already-administrator and not-administrator answers as success), a detail-less 404 mapped to the missing-token error, the declared 422, the admins list over every page, platform settings with a null and a present `mirror`, the VCS connection list, the work item list with the `limit` window, de-duplication and the `kind` filter, the single work item with `output`, the run placement with nulls kept; they fail because the calls do not exist (AC-01, AC-02, AC-04, AC-05, AC-06)
      Evidence: failing: `go test ./internal/stackweaver/ -run TestPlatform -count=1` did not build (undefined: PlatformService, NewPlatformService, ErrPlatformAdminTokenRequired, ErrPlatformAdminDeclared); the acceptance harness `internal/provider/acceptance_helpers_test.go` was copied byte-identically from feat/ansible-runner-settings in this commit.
- [x] T2 `internal/stackweaver/platform.go` - those client calls; T1 passes (AC-01, AC-02, AC-04, AC-05, AC-06)
      Evidence: passing: `go test ./internal/stackweaver/ -run TestPlatform -count=1 -v` passed all ten tests (lookup by q, missing-token mapping on lookup, list, grant and revoke, grant and revoke idempotent answers, declared 422, the API sentence for an unknown user id, admins over two pages, settings with null and present mirror, VCS list, work item window of two pages at limit 150, rare kind beyond the window with one request, 199 unique items at limit 200 with no third request, single read with output and nulls kept, run placement with nulls kept); `gofmt -l` clean on the new files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed.
- [x] T3 `internal/provider/resource_stackweaver_platform_admin_test.go` - failing unit tests for the D1 plan and apply paths (declared user at plan and at create when the email is unknown at plan time, case-insensitive email keeping the prior value, a now-declared user kept with a warning, the 422 on delete removing with a warning, the missing-token error at plan) and the acceptance tests `TestAccStackweaverPlatformAdmin_basic`, `_declared` and `_forbidden`; they fail because the resource does not exist (AC-01)
      Evidence: failing: `go test ./internal/provider/ -run PlatformAdmin -count=1` did not build (undefined: resourceStackweaverPlatformAdmin, NewPlatformAdminResource, modelStackweaverPlatformAdmin). The acceptance tests skip cleanly: without TF_ACC with "set TF_ACC", and with TF_ACC=1 but no fixtures with a message naming TFE_HOSTNAME, TFE_TOKEN and the missing STACKWEAVER_ACC_* variables.
- [x] T4 `internal/provider/resource_stackweaver_platform_admin.go`, `internal/provider/provider_next.go` - the resource with its email plan modifier, `ModifyPlan` check and import by email; T3's unit tests pass (AC-01)
      Evidence: passing: `go test ./internal/provider/ -run PlatformAdmin -count=1 -v` passed eleven unit tests (declared user, unknown user and missing token fail at plan; an email unknown at plan sends no request and create refuses the declared user without a grant; create adopts an existing administrator; another letter case keeps the prior value with no replacement while another address replaces; email validation; a now-declared user kept with declared = true and a warning; a former administrator and a vanished user removed; delete revokes, succeeds on a non-administrator and removes a declared one with a warning; import by email); the three acceptance tests skipped. `gofmt -l`, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed.
- [x] T5 `internal/provider/data_source_stackweaver_platform_admins_test.go`, `internal/provider/data_source_stackweaver_platform_settings_test.go`, `internal/provider/data_source_stackweaver_vcs_connection_test.go`, `internal/provider/data_source_stackweaver_work_item_test.go`, `internal/provider/data_source_stackweaver_work_items_test.go`, `internal/provider/data_source_stackweaver_run_placement_test.go` - failing schema and mapping tests for the six data sources and their acceptance tests of AC-02, AC-04, AC-05 and AC-06; they fail because the data sources do not exist (AC-02, AC-04, AC-05, AC-06)
      Evidence: failing: `go test ./internal/provider/ -run 'TestPlatform|TestWorkItem|TestRunPlacement' -count=1` did not build (undefined: NewPlatformAdminsDataSource, NewPlatformSettingsDataSource, NewVCSConnectionDataSource, NewWorkItemDataSource, NewWorkItemsDataSource, NewRunPlacementDataSource). The three earlier drafts were kept; the VCS one was rewritten to `vcs_provider` with `github` and `azure_devops` fixtures and gained argument and schema tests. Every schema helper runs `ValidateImplementation`, and `TestPlatformDataSourcesValidateImplementation` builds all six schemas; with the attribute temporarily renamed to `provider` it failed with "\"provider\" is a reserved root attribute/block name".
- [x] T6 `internal/provider/data_source_stackweaver_platform_admins.go`, `internal/provider/data_source_stackweaver_platform_settings.go`, `internal/provider/data_source_stackweaver_vcs_connection.go`, `internal/provider/data_source_stackweaver_work_item.go`, `internal/provider/data_source_stackweaver_work_items.go`, `internal/provider/data_source_stackweaver_run_placement.go`, `internal/provider/provider_next.go` - the six data sources (D2); T5's unit tests pass (AC-02, AC-04, AC-05, AC-06)
      Evidence: passing: `go test ./internal/provider/ -run 'TestPlatform|TestWorkItem|TestRunPlacement' -count=1 -v` passed 21 new unit tests (all six schemas pass ValidateImplementation and are registered; admins over two pages with `declared` and the missing-token error; settings with `mirror` null and with a mirror holding only `has_token` and `has_ca_certificates`; VCS lookup in another letter case, the same account name resolved by `vcs_provider`, installation id, no match, an ambiguous match listing both, and argument errors with no request; the single work item with output, null timestamps and null `queue_cap`, `queue_in_flight`, `queue_position` and `identity_binding_id`, a present `queue_cap` of 0 kept as 0, absent output null; the list at limit 150 in exactly two requests, the default limit 100 in one, a rare kind beyond the window with one request and an empty list, 199 unique items at limit 200 with no third request, limits 0, -1 and 1001 refused with no request; the run placement with nulls kept) plus the T4 tests; the six acceptance tests skipped without TF_ACC. `gofmt -l` clean on the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed.
- [x] T7 `internal/provider/data_source_current_user_test.go`, `internal/provider/resource_stackweaver_ansible_job_test.go` - failing tests: the current user takes `is_site_admin` and `can_create_organizations` from go-tfe and `platform_admin_declared` from the native read; the Ansible job maps its `placement`; plus `TestAccStackweaverCurrentUser_platformRole` and `TestAccStackweaverAnsibleJob_placement`; they fail because the attributes do not exist (AC-03, AC-06)
      Evidence: failing: `go test ./internal/provider/ -run 'TestPlatformCurrentUser|TestPlatformAnsibleJob' -count=1` failed in all three tests: reading `is_site_admin` failed with "could not find attribute or block \"is_site_admin\" in schema" in the four current user cases, the job schema test found no `placement`, and reading `placement.driver` failed with "could not find attribute or block \"placement\"". The two acceptance tests skipped without TF_ACC.
- [x] T8 `internal/provider/data_source_current_user.go`, `internal/stackweaver/ansible_job.go`, `internal/provider/resource_stackweaver_ansible_job.go` - the D3 seam and the job's `placement`; T7's unit tests pass (AC-03, AC-06)
      Evidence: passing: `go test ./internal/provider/ -run 'TestPlatformCurrentUser|TestPlatformAnsibleJob' -count=1 -v` passed: a granted administrator, a declared administrator, an ordinary user and an `is-site-admin` null on the wire (kept null) map `is_site_admin` and `can_create_organizations` from the go-tfe user and `platform_admin_declared` from the native seam, with the account read exactly twice (go-tfe and the seam); the job schema passes ValidateImplementation, has a computed `placement` with all twelve members and no top-level `queue_reason`; a job read maps its placement with nulls kept and a `queue_cap` of 0 kept as 0. `gofmt -l` clean on the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed; the T5 and T6 tests still pass.
- [x] T9 `website/docs/`, `website/docs/index.html.markdown`, the new `spec/` files, `spec/README.md`, `README.md` - every surface of D1 to D3 and the platform administrator token note; the AC-07 `grep` checks pass (AC-07)
      Evidence: failing: the AC-07 `grep` checks against HEAD found no page or spec file for any new surface, no new name in `spec/README.md` and no platform administrator token note in `website/docs/index.html.markdown`. Passing: a `grep` per name found `stackweaver_platform_admin` in `website/docs/r/` and `spec/resources/`, each of the six data sources in its `website/docs/d/` page and `spec/data-sources/` file, `is_site_admin`, `platform_admin_declared` and `can_create_organizations` in the current user page and `tfe_current_user` spec, `placement` in the Ansible job page and spec, `vcs_provider` in the VCS connection page and spec, every one of those names in `spec/README.md`, and `tfe_terraform_version`, `stackweaver_organizations`, `stackweaver_platform_admin`, `stackweaver_platform_admins` and "platform administrator checkbox" in `website/docs/index.html.markdown`. The `stackweaver_organizations` page now describes `admin = true` as the platform administration listing, matching the note. `make test`, `go vet ./...` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed.
- [x] T10 acceptance run - every acceptance test above on a slot behind a TLS terminator with the admin, ordinary, second-user, declared-administrator and VCS fixtures, a launcher for AC-06, and two runs for AC-04 (with and without the mirror variables); all pass, and the command, Stackweaver commit and result are recorded under each criterion (AC-01 to AC-06)
      Evidence: At `0dc5770` against slot 11 (Stackweaver `f55ab24b2`, TLS terminator on localhost:9411, slot launchers, admin, ordinary, second-user, declared-administrator and VCS fixtures) on 2026-12-09: the full acceptance run passed 11 tests with only the mirror test skipped, and the mirror run against the API restarted with the mirror variables passed both platform settings tests; recorded under AC-01 to AC-06.

- [x] T11 `internal/provider/resource_stackweaver_platform_admin_test.go` - `TestAccStackweaverPlatformAdmin_forbidden` runs with `STACKWEAVER_ACC_ORDINARY_TOKEN`, skipping with a message naming it when unset; the test compiles and skips without `TF_ACC` (AC-01; D-02)
      Evidence: failing: `TF_ACC=1 go test ./internal/provider/ -run 'TestAccStackweaverPlatformAdmin_forbidden$' -count=1 -v` with no fixtures skipped with "set TFE_HOSTNAME, TFE_TOKEN, STACKWEAVER_ACC_SECOND_USER_EMAIL", not naming STACKWEAVER_ACC_ORDINARY_TOKEN, because the test planned with TFE_TOKEN. Passing: the same command skipped with "set TFE_HOSTNAME, TFE_TOKEN, STACKWEAVER_ACC_ORDINARY_TOKEN, STACKWEAVER_ACC_SECOND_USER_EMAIL", and without TF_ACC the test compiled and skipped with "set TF_ACC"; the test now plans with the ordinary token. `gofmt -l`, `go vet ./...`, `make test`, `go test ./internal/provider/ -run TestPlatformAdmin -count=1` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed.
- [x] T12 Stackweaver repository `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md` and `docs/internal/plans/features/vcs/multiple-vcs-connections-per-organization-plan.md` - the `stackweaver_vcs_connection` rows name `vcs_provider`, delivered as a docs-only Stackweaver commit; `grep vcs_provider` finds both rows (AC-07; D-01)
      Evidence: Stackweaver `b7c4fccfc` on main (docs-only, 2026-12-09): `grep -n vcs_provider` finds the `stackweaver_vcs_connection` row of `terraform-provider-stackweaver-plan.md` (line 179) and the provider-surface paragraph of `multiple-vcs-connections-per-organization-plan.md` (line 752).

## Open Questions

None.

## Deferred

- D-01: Update the `stackweaver_vcs_connection` row of the Stackweaver provider plan and the reference in the multiple VCS connections plan to `vcs_provider`, as a docs-only Stackweaver commit with this delivery; implementation follow-up. From: R-5 F-01, deferred at acceptance. Verdict: drop, delivered in Stackweaver b7c4fccfc on main, which names vcs_provider in both plan rows.
- D-02: Run `TestAccStackweaverPlatformAdmin_forbidden` with `STACKWEAVER_ACC_ORDINARY_TOKEN`, the fixture guaranteed to lack the platform administrator role; implementation follow-up. From: R-5 F-02, deferred at acceptance. Verdict: drop, TestAccStackweaverPlatformAdmin_forbidden already plans with STACKWEAVER_ACC_ORDINARY_TOKEN.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-08 | R-1 | spec | `2c7a311` | claude-opus-5-5 | procedural | 3 blocking, 8 should-fix, 2 nits; revised |
| 2026-12-08 | R-2 | spec | `9327fa6` | claude-opus-5-5 | procedural | 0 blocking, 9 should-fix, 1 nit; revised |
| 2026-12-08 | R-3 | spec | `d5c07e5` | claude-opus-5-5 | procedural | 0 blocking, 1 should-fix, 1 nit; revised |
| 2026-12-08 | R-4 | spec | `4344b8b` | claude-opus-5-5 | procedural | clean; acceptance requested |
| 2026-12-09 | R-4 | spec | `4344b8b` | n/a | n/a | accepted by owner |
| 2026-12-09 | R-5 | spec | `b993335` | claude-opus-5-5 | procedural | 0 blocking, 2 should-fix (deferred to implementation), 2 nits; renewed acceptance requested |
| 2026-12-09 | R-5 | spec | `b993335` | n/a | n/a | accepted by owner |
| 2026-12-09 | R-6 | implementation | `6507f5d` | claude-opus-5-5 | procedural | 6 of 7 criteria met; AC-04 not verified (the reviewer could not restart the slot API for the mirror half); 1 nit |
| 2026-12-09 | R-7 | implementation | `d88711d` | claude-opus-5-5 | procedural | re-check of AC-04 with the mirror run observed: 7 of 7 criteria met; 1 nit |
| 2026-12-09 | R-8 | implementation | `cbce981` | claude-opus-5-5 | procedural | after merging main: 7 of 7 criteria met; 1 nit |
| 2026-12-09 | R-9 | spec | `f0d179b` | claude-opus-5-5 | procedural | drift re-review after merging main: 0 blocking, 0 should-fix, 2 nits; accepted baseline intact, acceptance kept |

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context (Background, Administrators bullet); Context (Owner summary, "the provider passes the API's refusal through otherwise"); Design D1 (last two sentences); Test Plan AC-01 (TestAccStackweaverPlatformAdmin_forbidden)
EVIDENCE: Context says "a caller without the role 404 "User not found, or client is not an administrator." (admin_users.go:154-169)", and D1 says "A token without the role gets the API's 404 sentence, which the error explains as a missing platform administrator token." At Stackweaver d3c04fd82, every admin route calls platformadmin.Service.Require first (admin_users.go:86 and :148). A caller without the role gets `jsonapi.WriteErrorNoDetail(c, http.StatusNotFound, "Not Found")`, a 404 with no detail at all (backend/internal/services/platformadmin/service.go:91-100). The sentence at admin_users.go:154 and :160 is sent only to an administrator whose target id is malformed or unknown. Create's first call is the `GET /admin/users?q=` lookup, so a token without the role never sees that sentence. An implementer who keys the explanation on the sentence will never show it, and will show the "missing token" explanation for an unknown user id instead. Require also refuses an organization-bound token and a user token without the platform:admin scope in the same way (service.go:106-121). (api-parity lens)
PROPOSAL: State that a caller without the role gets a bare 404 "Not Found" with no detail on every admin route, including the lookup. Have D1 map a detail-less 404 from these routes to the missing-token explanation. Align the Owner summary with D1.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context (Background, Work items and Placement bullets); Design D2 (stackweaver_work_item, stackweaver_work_items, stackweaver_run_placement); Design D3; Scope
EVIDENCE: The placement record on the wire also carries `queue-position` (backend/internal/api/v2/placement/placement.go:33-35). The cited range placement.go:19-32 stops just before it, so the doc's queue field list ("queue-reason, queue-cap, queue-in-flight") and D2's "the placement record and queue fields" leave it out. The work item attributes also include `commit` and `output` (work_items.go:31, :33), and the doc's list omits both. `output` is sent only by `GET /work-items/:id`, never by the list (work_items.go:106 passes withOutput false, :130 passes true), so stackweaver_work_item and stackweaver_work_items differ on that attribute, and the doc decides neither whether to expose it nor how. The JSON:API types are also unnamed: `placements` (run_placement.go:15), `work-items` (work_items.go:166), `platform-settings` (platform_settings.go:45). The work item relationship types are unnamed too (agent-pools, ansible-playbooks, ansible-inventories, inventory-sources, runs, work_items.go:149-163), along with the always-present `organization` relationship (:146). (api-parity lens)
PROPOSAL: List the full placement record including `queue-position`, and add `commit` to the work item attributes. Decide whether `output` is exposed (on the single read only, or not at all) and say so. Name each resource's JSON:API type and each relationship key.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context (Background, Platform settings, Work items and Placement bullets); Design D2 (stackweaver_platform_settings, work item and placement data sources)
EVIDENCE: The doc names no nullability. On the wire, `deployment.mirror` is null when jobs use the public upstreams (platform_settings_deployment.go:28-29, set only at :87-99). `identity-binding-id`, `queue-cap`, `queue-in-flight` and `queue-position` are nullable pointers (placement.go:25, :31-35), and queue-cap and queue-in-flight are null off a hosted pool. Work item `queued-at`, `started-at` and `finished-at` are nullable (work_items.go:34-36). D2 says only "a `deployment` block mirroring the API object in snake case". An implementer could model `mirror` as a non-null nested block, or map null queue-cap to 0, and the doc's own comment at placement.go:27-29 says 0 means unlimited. A null cap would then read as "unlimited". (api-parity lens)
PROPOSAL: State per attribute which values can be null and that the provider keeps null as null: `mirror` is null when no mirror is configured, the placement pointers and queue fields are null off a hosted pool, and the work item timestamps are null until set.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Scope (stackweaver_ansible_job bullet); Design D3
EVIDENCE: Scope gives the job resource "computed `placement` and `queue_reason`", and D3 says it "maps `placement` and `queue-reason` from its existing native read". The job resource has no top-level `queue-reason`. The only one is inside `placement` (job_types.go:65 `Placement placement.Attributes json:"placement"`; placement.go:30), and the job handler fills it through placement.WithQueue (handlers/ansible/jobs.go:533). The provider's existing native client does not decode placement at all: jobResource lists status, extra-vars, started-at, finished-at, exit-code and host counts only (internal/stackweaver/ansible_job.go:90-103). So the client struct needs extending, which "existing native read" hides. Two implementers would differ on whether `queue_reason` is a top-level copy, part of the nested object, or both.
PROPOSAL: Say that D3 extends AnsibleJobsService's jobResource with the `placement` object, and state whether `queue_reason` is a top-level copy of `placement.queue-reason` or only a nested attribute.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter covers
EVIDENCE: covers lists internal/stackweaver/ and four named files under internal/provider/ (data_source_current_user.go, resource_stackweaver_ansible_job.go, provider.go, provider_next.go). The new resource and five new data sources in Scope will be new files under internal/provider/, for example a resource_stackweaver_platform_admin.go and its tests. No covers path matches them. A later change to them would not make this feature's reviews stale, and feature_tree_clean would not see uncommitted work in them. The convention says covers "lists every path whose change can affect the feature".
PROPOSAL: Add covers entries for the new provider files, for example name globs per new surface or internal/provider/ as a whole, plus their acceptance test files.

FINDING: F-06
KIND: judgement
SEVERITY: should-fix
WHERE: Design D1
EVIDENCE: D1 makes `email` Required and ForceNew, and Read "looks the user up by email". The lookup matches case-insensitively (admin_users.go:103 GetByEmailCaseInsensitive), and the API returns the stored address (admin_users.go:69). D1 does not say whether Read writes the API's email back into state. If it does, a config written as `Ops@Example.com` against a stored `ops@example.com` plans a replacement on every run, which revokes and regrants the role. D1 also makes the declared check "a `ModifyPlan` check on create" that needs an API lookup by email, but does not say what happens when `email` is unknown at plan time, for example taken from another resource. `q` must also be one full address or the API answers 400 (admin_users.go:94 with isFullEmail).
PROPOSAL: State that Read keeps the configured email (or compares case-insensitively and keeps state as configured), so case never causes a diff. Say that the ModifyPlan check is skipped when email is unknown and the declared refusal then comes from create. Validate the email format at plan time.

FINDING: F-07
KIND: judgement
SEVERITY: should-fix
WHERE: Design D1; Acceptance Criteria AC-01
EVIDENCE: The plan-time refusal applies only "on create". An operator who later adds a managed user's email to STACKWEAVER_PLATFORM_ADMINS makes them declared. Read then finds them still an administrator and keeps them in state, and destroy calls revoke_admin, which answers 422 (service.go:244-245, admin_users.go:165-166). D1's delete treats only "User is not an administrator." as success, so the destroy fails with no defined behavior. The reverse case is also undefined: a declared user dropped from the deployment list becomes a plain user or loses the role at startup reconcile (service.go:192-210).
PROPOSAL: Define the behavior for a managed user who becomes declared. One option: Read reports `declared = true` and plan shows an error or warning, and Delete treats the 422 as success after removing the resource from state with a warning. Add a unit test row for it.

FINDING: F-08
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-01; Design D1; Test Plan AC-01
EVIDENCE: AC-01 says "without the role the apply fails with an explanation". D1's create-time ModifyPlan check must call `GET /admin/users?q=` during plan, and a token without the role gets 404 there (service.go:91-100). A correct implementation therefore fails at plan, not at apply. TestAccStackweaverPlatformAdmin_forbidden only "expects the error". Two implementers would place the refusal differently: one swallows the lookup error at plan and fails at apply, the other fails at plan.
PROPOSAL: Say where the missing-token error appears, at plan from the ModifyPlan lookup or at apply, and word AC-01 and the forbidden test to match.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-01, AC-02, AC-03
EVIDENCE: These rows need a platform administrator token (minted interactively, out of scope per Scope), an ordinary token, an existing second user to grant, and the declared administrator's email. Only AC-05 names its fixture variable (`STACKWEAVER_ACC_VCS_CONNECTION_ID`) and its skip behavior. A user row exists only after that person has signed in, so "grant a second user" names no user the test can create. The rows say neither how the test gets the admin token or the second user's email nor what happens when they are unset. On a slot the declared administrator comes from ZITADEL_ADMIN_USERNAME when STACKWEAVER_PLATFORM_ADMINS is unset (backend/internal/services/platformadmin/declared.go:34-40; deploy/docker-compose.yml:288-292). Per the product profile, a proof-execution gap where the criterion can still be proven is should-fix.
PROPOSAL: Name the environment variables for the admin token, the ordinary token, the second user's email and the declared administrator's email, and say that each test skips with a message when they are unset and is run when evidence is recorded.

FINDING: F-10
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-04; Acceptance Criteria AC-04
EVIDENCE: The row checks that "`terraform show -json` contains no token or certificate text". The mirror block exists only when a mirror is configured (platform_settings_deployment.go:87-99), and the row does not require the slot to configure one with a Galaxy token, a CA bundle and a proxy URL with user information. On a slot without a mirror, the check passes for an implementation that copied secrets, because there are none to copy.
PROPOSAL: Require the slot to set a mirror with a Galaxy server token, CA certificates and a proxy URL with credentials, and assert that `has_token` and `has_ca_certificates` are true while none of those values appears in the JSON.

FINDING: F-11
KIND: judgement
SEVERITY: should-fix
WHERE: Design D2 (stackweaver_work_items); Scope
EVIDENCE: stackweaver_work_items reads "every page" of `GET /organizations/:name/work-items` (work_items.go:98-108; pages of at most 100). Every sync is a work item: playbook snapshots, inventory syncs, configuration snapshots for every run and module tag snapshots (core/models/work_item.go:22-29). The repository has no retention or pruning of work items (no prune function under core/repository or backend/internal). An organization with scheduled syncs therefore makes the data source fetch an ever-growing list on every plan and store it in state. The proportionate alternative is a bound: a `limit` (newest N) argument, or filtering client-side by kind or target id after reading a bounded number of pages.
PROPOSAL: Give stackweaver_work_items a bound, such as a `limit` argument with a default, and optional `kind` and target filters. State the bound in D2 and test it.

FINDING: F-12
KIND: judgement
SEVERITY: nit
WHERE: Design D3
EVIDENCE: D3 adds "a native read of `/account/details` for the three attributes" beside the go-tfe read. go-tfe v1.112.0 already decodes `is-site-admin` (User.IsSiteAdmin) and `permissions.can-create-organizations` (UserPermissions.CanCreateOrganizations) from the same response (go-tfe user.go). Only `platform-admin-declared` needs a native decode. The design makes two requests to the same endpoint where one would do.
PROPOSAL: Take `is_site_admin` and `can_create_organizations` from the go-tfe User, and read only `platform-admin-declared` natively. Alternatively, record why a second request is preferred.

FINDING: F-13
KIND: factual
SEVERITY: nit
WHERE: Scope ("A provider guide note"); Acceptance Criteria AC-07; Test Plan AC-07
EVIDENCE: The tree at 2c7a311 has no guides directory under website/docs/. The only provider-level page is website/docs/index.html.markdown. Scope, AC-07 and the AC-07 row all say "the provider guide" without naming the file the grep checks.
PROPOSAL: Name the page, for example website/docs/index.html.markdown, in Scope and the AC-07 row.

### R-2

FINDING: F-01
KIND: judgement
SEVERITY: should-fix
WHERE: Design D1 (Lookup bullet); Acceptance Criteria AC-01 ("a configured email in another letter case plans no change"); Test Plan AC-01 (TestAccStackweaverPlatformAdmin_basic "plans nothing with the email upper-cased"; unit "an email in another case plans no change")
EVIDENCE: D1 gets case stability only from "Read keeps the configured `email` in state and never writes the API's spelling back". That covers the API returning a different spelling. It does not cover the tested case. TestAccStackweaverPlatformAdmin_basic upper-cases the email in configuration after create, so configuration and state now differ. `email` is Required and ForceNew, so Terraform plans a replacement unless something marks the two values as equal, either a plan modifier that keeps the prior state value on a case-insensitive match or a case-insensitive custom type. D1 names neither. An implementer who follows D1 as written fails the AC-01 proof. A replacement is also unsafe, not only noisy. With `create_before_destroy`, the grant answers "User is already an administrator." (treated as success), then the destroy revokes, and the user loses the role (backend/internal/services/platformadmin/service.go:238-260). This traces to the R-1 revision of D1.
PROPOSAL: State in D1 that a plan modifier on `email` keeps the prior state value when the configured value matches it case-insensitively, so no replacement is planned. Keep the unit and acceptance rows as they are.

FINDING: F-02
KIND: judgement
SEVERITY: should-fix
WHERE: Design D2 (stackweaver_work_items); Context Owner summary ("The work item list is bounded by a `limit`"); Acceptance Criteria AC-06; Test Plan AC-06
EVIDENCE: D2 says it "reads pages of 100 ... until it has `limit` items after the `kind` filter or the list ends". The API has no kind filter. The list takes only paging (backend/internal/api/v2/handlers/work_items.go:98-99; core/repository/work_item.go:70-78). So the `limit` caps what the data source returns, not what it reads. With `kind` set to a rare kind, such as an inventory sync in an organization whose history is mostly configuration snapshots, the data source still pages through the whole unpruned history on every plan. That is the harm the R-1 F-11 revision says the bound removes ("keeps an organization with years of syncs from fetching every item on each plan"). This traces to the R-1 revision.
PROPOSAL: Bound the pages read as well as the items returned. For example, stop after `limit` items have been read before filtering, and say that `kind` filters within that window. Alternatively add a separate page cap. State the rule in D2 and the Owner summary, and add a unit test row for a rare kind.

FINDING: F-03
KIND: judgement
SEVERITY: should-fix
WHERE: Design D2 (stackweaver_work_items); Test Plan AC-06
EVIDENCE: The data source reads offset pages "newest first" (core/repository/work_item.go:77 `Order("created_at DESC").Limit(limit).Offset(offset)`). Every run with VCS configuration and every scheduled sync inserts a work item. If an item is created between reading page 1 and page 2, every offset shifts by one, and the last item of page 1 comes back as the first item of page 2. The list then holds a duplicate, which breaks a `for_each` keyed on work item ids with a duplicate key error. D2 does not say whether duplicates are dropped. Two implementers would differ, and the AC-06 unit tests do not cover it. This traces to the R-1 revision that introduced the paging rule.
PROPOSAL: State in D2 that items are de-duplicated by id across pages, and that the count toward `limit` is taken after de-duplication. Add a unit test where page 2 repeats the last item of page 1.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-03; Test Plan preamble (`TFE_TOKEN` "an organization owner on the slot"); Acceptance Criteria AC-03
EVIDENCE: AC-03 requires the attributes "for an administrator and for an ordinary user". The row proves the ordinary case "with `TFE_TOKEN`", defined only as an organization owner. `is-site-admin` and `platform-admin-declared` come from the user row, not from the token's scope (backend/internal/api/v2/handlers/account.go:199 `platformadmin.Status(user)`). On a slot, the declared administrator is the `ZITADEL_ADMIN_USERNAME` bootstrap user (backend/internal/services/platformadmin/declared.go:34-40). That user is normally the person who signs in and owns the organizations, and so owns `TFE_TOKEN`. In that setup the "ordinary user" read reports `is_site_admin = true`. A test that asserts false fails a correct implementation, and a test that asserts true leaves the ordinary-user half unproven. The row also states no expected values. This traces to the R-1 F-09 revision.
PROPOSAL: Add a fixture token for a user who is not a platform administrator, for example `STACKWEAVER_ACC_ORDINARY_TOKEN` for the second user, or require that `TFE_TOKEN` belongs to such a user. State the expected values for each token in the row.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-04; Test Plan preamble ("every test runs when evidence is recorded")
EVIDENCE: `TestAccStackweaverPlatformSettingsDataSource_basic` asserts that `mirror` is null on "a slot without mirror variables". `TestAccStackweaverPlatformSettingsDataSource_mirror` needs a slot API started with `STACKWEAVER_GALAXY_SERVERS`, `STACKWEAVER_JOB_CA_FILE` and `STACKWEAVER_JOB_HTTPS_PROXY`. The mirror is read from the API process environment (backend/internal/api/v2/handlers/platform_settings.go:48, core/settings/mirror.go:33-66), so one API cannot satisfy both tests, and one of them fails in any single run. The preamble says that a test skips only when "its fixture variable is unset", and the mirror test names no fixture variable that tells it the slot has a mirror. The row also says `STACKWEAVER_GALAXY_SERVERS` names "a server with a token". The token comes from a separate `STACKWEAVER_GALAXY_SERVER_<NAME>_TOKEN` variable (mirror.go:18-20, :52), which the row does not name.
PROPOSAL: Give the mirror test a fixture variable, for example `STACKWEAVER_ACC_MIRROR=1`, and have `_basic` skip its null-mirror assertion when that variable is set. Say that evidence is recorded from two runs. Name `STACKWEAVER_GALAXY_SERVER_<NAME>_TOKEN` in the row.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Scope (index.html.markdown note bullet); Acceptance Criteria AC-07; Test Plan AC-07; Context Owner summary
EVIDENCE: The note lists `tfe_terraform_version`, the admin listing of `stackweaver_organizations` and `stackweaver_platform_admin` as needing a platform administrator token. The `stackweaver_platform_admins` data source reads `GET /admin/users?filter[admin]=true` (D2). That route calls `platformadmin.Service.Require` first and gives every other caller a detail-less 404 (backend/internal/api/v2/handlers/admin_users.go:86-88; service.go:91-100), and the AC-02 row uses "the admin token". So the data source needs the same token, but the guide note and the AC-07 check leave it out. This traces to the R-1 F-13 revision of this bullet.
PROPOSAL: Add `stackweaver_platform_admins` to the Scope note, AC-07 and the AC-07 row, and say in D2 that the data source gets the same missing-token error as D1.

FINDING: F-07
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-07; Test Plan AC-07; Scope ("Registry docs, `spec/` files and the README compatibility section")
EVIDENCE: The per-resource-spec lens requires that spec/README.md lists any new surface. spec/README.md indexes surfaces in tables, for example `stackweaver_ansible_playbook` at spec/README.md:203 and `tfe_current_user` at :105. The feature adds one resource and six data sources. AC-07 and its row check only that "each surface ... appears in its `website/docs/` page and `spec/` file (`grep` per name)". A tree with new spec files that spec/README.md does not list passes. (per-resource-spec lens)
PROPOSAL: Extend AC-07 and its row to require each new surface in the spec/README.md index, with a grep per name in that file.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter covers
EVIDENCE: The revised covers list adds named source files and `data_source_stackweaver_*_test.go`, but not the test file for the Ansible job resource. The AC-06 proof `TestAccStackweaverAnsibleJob_placement` and any unit test of the new `placement` attribute will live beside `resource_stackweaver_ansible_job.go`, in internal/provider/resource_stackweaver_ansible_job_test.go. No covers entry matches that file. A change to it would not make reviews stale, and feature_tree_clean would not see uncommitted work in it. This traces to the R-1 F-05 revision.
PROPOSAL: Add internal/provider/resource_stackweaver_ansible_job_test.go to covers.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-06
EVIDENCE: The row says that after "an inventory sync and an OpenTofu run finish", `stackweaver_work_items` with `limit = 1` "returns the newest item", without saying which item that is. A run whose configuration comes from VCS creates a `configuration_snapshot` work item (core/models/work_item.go:17-29), which is newer than the inventory sync. A test that expects the inventory sync's id then fails a correct implementation. The row neither fixes the order nor names the expected item.
PROPOSAL: Name the expected item, for example the work item with the latest `created_at` among those the test created, read back through `GET /organizations/:name/work-items?page[size]=1`, or make the inventory sync the last thing the test creates.

FINDING: F-10
KIND: factual
SEVERITY: nit
WHERE: Test Plan AC-01 (unit tests, "a declared user fails at plan and, with an unknown email, at create")
EVIDENCE: D1 uses "unknown user" for an email with no account, which fails at plan, and "`email` is unknown at plan time" for a value Terraform does not know yet, which moves the checks to create. The row's "with an unknown email" can be read as the first meaning, which would contradict D1.
PROPOSAL: Write "with an email unknown at plan time, at create".

### R-3

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-03 (`STACKWEAVER_ACC_ADMIN_TOKEN` "a granted, non-declared administrator"); Test Plan AC-01 (the same variable defined only as "a user token minted with the platform administrator checkbox"); Test Plan AC-02 ("with the admin token")
EVIDENCE: The R-2 revision of the AC-03 row asserts `platform_admin_declared = false` for the owner of `STACKWEAVER_ACC_ADMIN_TOKEN`. The AC-01 row, which first defines that variable, only says the token is minted with the platform administrator checkbox. On a fresh slot the only platform administrator is the declared bootstrap user from `ZITADEL_ADMIN_USERNAME` (backend/internal/services/platformadmin/declared.go:34-40), so an operator who follows the AC-01 definition mints the token as that user. `platformadmin.Status` then returns declared true for that user (backend/internal/services/platformadmin/service.go:77-81; account.go:199). The AC-03 test fails against a correct implementation, and AC-01 and AC-03 define one fixture in two different ways. A non-declared administrator token needs a third user who has signed in and has been granted the role. The AC-01 basic test grants and then revokes the second user, and AC-03 uses the second user, before the grant, as the ordinary token. This traces to the R-2 revision of the AC-03 row.
PROPOSAL: Define `STACKWEAVER_ACC_ADMIN_TOKEN` once, in the Test Plan preamble or the AC-01 row, as a token of a granted, non-declared administrator who is neither the second user nor the declared administrator, and say how that user gets the role. The alternative is to have the AC-03 test assert `platform_admin_declared` against the value `GET /account/details` returns for that token in the same step.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: Design D2 (stackweaver_work_items: "never more than `ceil(limit / 100)` pages" and "the window counts items after de-duplication"); Test Plan AC-06 (unit "the window counts after de-duplication"); Acceptance Criteria AC-06
EVIDENCE: The R-2 revision added two rules that conflict when `limit` is a multiple of 100 and a duplicate occurs. With `limit = 200`, page 2 repeats the last item of page 1, so two pages give 199 unique items. "The window counts items after de-duplication" then needs a third page, which "never more than `ceil(limit / 100)` pages" forbids. One implementer returns 199 items and another reads a third page, and the AC-06 unit row does not settle which. The window stays bounded either way, and a user would rarely notice the one missing item.
PROPOSAL: Say which rule wins, for example "at most `ceil(limit / 100)` pages; after de-duplication the window holds at most `limit` items and may hold fewer when an item arrived during the read", and word the unit row to match.

### R-4

NO FINDINGS

### R-5

FINDING: F-01
KIND: judgement
SEVERITY: should-fix
WHERE: Scope (In scope list); Context (Owner summary, "Change since acceptance at `4344b8b` ... Nothing else changes."); Design D2 (stackweaver_vcs_connection)
EVIDENCE: The provider repository's AGENTS.md at X says each native surface is recorded by the Stackweaver repository "in its provider plan (`docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md`)". That record still describes the old contract: line 179 of that plan in the Stackweaver checkout says `stackweaver_vcs_connection` "Looks up one connection by `provider` plus `account_name` ... returns `id`, `provider`, `account_name`, `account_type` and `installation_id`". `docs/internal/plans/features/vcs/multiple-vcs-connections-per-organization-plan.md:752` says the same. This revision renames the argument and attribute to `vcs_provider` (D2), and Scope has no item to update the record. One implementer would leave the monorepo plan describing an attribute that does not exist, and another would update it. This traces to the R-5 revision, which renamed the attribute.
PROPOSAL: Add a Scope item, plus a task, to update the `stackweaver_vcs_connection` row in the Stackweaver provider plan (and the multiple VCS connections plan reference) to `vcs_provider`, or state in Scope why the record stays as it is. Mention it in the Owner summary's change note.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-01 (`TestAccStackweaverPlatformAdmin_forbidden` "with `TFE_TOKEN`"); Test Plan preamble (`TFE_TOKEN` "an organization owner on the slot")
EVIDENCE: The forbidden test expects the missing-token error from a plan run with `TFE_TOKEN` (see also `internal/provider/resource_stackweaver_platform_admin_test.go`, which passes `os.Getenv("TFE_TOKEN")` and expects `platform\s+administrator\s+checkbox`). The preamble defines `TFE_TOKEN` only as an organization owner. `platformadmin.Service.Check` accepts any user token that carries `platform:admin` while the user row holds the flag (backend/internal/services/platformadmin/service.go:107-125 at d3c04fd82). On a slot the organization owner is normally the declared bootstrap administrator (R-2 F-04). If `TFE_TOKEN` is that user's token minted with the platform administrator checkbox, the lookup succeeds and the test fails a correct implementation. The fixture that is guaranteed to lack the role is `STACKWEAVER_ACC_ORDINARY_TOKEN`, which the AC-03 row already defines. The criterion can still be proven, so this is a proof-execution gap.
PROPOSAL: Run the forbidden test with `STACKWEAVER_ACC_ORDINARY_TOKEN`, or state in the preamble that `TFE_TOKEN` must not carry the `platform:admin` scope.

FINDING: F-03
KIND: factual
SEVERITY: nit
WHERE: Context (Owner summary, "Planned proof: ... Nothing is executed yet.")
EVIDENCE: Tasks T1 to T4 are ticked, and their evidence lines record executed unit tests: T2 says `go test ./internal/stackweaver/ -run TestPlatform` passed and T4 says `go test ./internal/provider/ -run PlatformAdmin` passed eleven unit tests. I reran both at X and both passed. The Owner summary says nothing has been executed, which contradicts the Tasks section. The convention asks the summary to distinguish planned checks from observed proof. No acceptance test has run, and no criterion is ticked.
PROPOSAL: Say that the T2 and T4 unit tests have run and passed on the branch, and that no acceptance test or criterion has been evidenced yet.

FINDING: F-04
KIND: factual
SEVERITY: nit
WHERE: Test Plan preamble ("read `TFE_HOSTNAME` and `TFE_TOKEN` ... and read the fixtures below")
EVIDENCE: The shared harness copied in T1, `internal/provider/acceptance_helpers_test.go`, has `testAccStackweaverPreCheck` require `STACKWEAVER_ACC_ORGANIZATION` as well, and `testAccOrganization` supplies the organization for organization-scoped tests. The VCS connection, work item, run placement and Ansible job tests need an organization, but neither the preamble nor any row names that variable. The harness skips with a message naming it, so the proof can still run.
PROPOSAL: Name `STACKWEAVER_ACC_ORGANIZATION` in the preamble as the organization the organization-scoped tests use.

### R-6

CRITERION: AC-01 With a platform administrator token, the resource grants a user the role, adopts an existing administrator, imports by email and revokes on destroy, and a configured email in another letter case plans no change; a declared administrator fails at plan; a token without the role fails at plan with the missing-token explanation; a managed user who becomes declared is kept with `declared = true` and destroy removes it from state with a warning.
VERDICT: met
EVIDENCE: Ran `make test` at 6507f5d82e10257ca9eb7e3e8568ace6dc30f2ab: both packages passed, including the platform admin unit tests. They cover adopting an existing administrator, the declared user refused at plan and at create, the detail-less 404 mapped to the missing-token error, a now-declared user kept with declared = true and a warning (TestPlatformAdminDelete and the read cases), the 422 on delete removing the resource with a warning, case-insensitive email keeping state, and import by email. Then ran `/home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver(PlatformAdmin|...)' -count=1 -v` on slot 11 (Stackweaver f55ab24b2). TestAccStackweaverPlatformAdmin_basic passed: it grants, checks through the API, plans nothing with the email upper-cased, imports by email, and CheckDestroy confirms the role is gone. TestAccStackweaverPlatformAdmin_declared passed (plan error). TestAccStackweaverPlatformAdmin_forbidden passed with STACKWEAVER_ACC_ORDINARY_TOKEN (missing-token error at plan). Limitation: becoming declared later and adopting an existing administrator are proven by httptest unit tests only, since a slot cannot declare a user mid-test.
CRITERION: AC-02 The platform admins data source lists every administrator with `declared`.
VERDICT: met
EVIDENCE: Same acceptance run on slot 11 at 6507f5d: TestAccStackweaverPlatformAdminsDataSource_basic passed. The `make test` unit tests also passed, including the listing over two pages and the missing-token error.
CRITERION: AC-03 The current user data source reports `is_site_admin`, `platform_admin_declared` and `can_create_organizations` for an administrator and for an ordinary user.
VERDICT: met
EVIDENCE: Same acceptance run at 6507f5d: TestAccStackweaverCurrentUser_platformRole passed, one case each with the admin token and the ordinary token. The unit tests in `make test` passed. I inspected data_source_current_user.go: it takes is_site_admin and can_create_organizations from the go-tfe User and reads only platform-admin-declared natively.
CRITERION: AC-04 The platform settings data source returns the organization creation policy and the deployment block, `mirror` null without a mirror, and with a mirror holding a Galaxy token, CA certificates and a proxy with credentials, no secret value in state.
VERDICT: not verified
EVIDENCE: At 6507f5d on slot 11, TestAccStackweaverPlatformSettingsDataSource_basic passed in my run: run_timeout_default matches the API and mirror is null. TestAccStackweaverPlatformSettingsDataSource_mirror skipped, because it needs the slot API restarted with the mirror variables and the dispatch forbids that restart. I judged the mirror half from the test code and /home/m/code/provider-acc/state/mirror.env, which sets a Galaxy server and its token, STACKWEAVER_JOB_CA_FILE and an HTTPS proxy with user:secret credentials. The test asserts has_ca_certificates and galaxy_servers.0.has_token are true, and that the state JSON contains neither the token, a PEM line nor "secret". The unit tests for null and present mirror passed in `make test`. I did not observe the mirror run, and a passing subset does not upgrade the composite criterion.
CRITERION: AC-05 The VCS connection data source finds a connection by provider and account name in any letter case and by installation id, and errors on no match and on several.
VERDICT: met
EVIDENCE: Same acceptance run at 6507f5d: TestAccStackweaverVCSConnectionDataSource_basic passed, finding the connection by vcs_provider and the upper-cased account name and, when the fixture has an installation id, by installation id. The `make test` unit cases passed: case-insensitive match, the same account name on two providers resolved by vcs_provider, installation id, no match, an ambiguous match listing both, and ValidateImplementation. The API attributes match the slot source (organization_membership_types.go VCSConnectionAttributes: provider, account_name, account_type, installation_id).
CRITERION: AC-06 The work item data sources and the run placement data source return a finished sync's and a finished run's status and placement with nulls kept as null; the list reads at most the newest `limit` items, filters by `kind` within them and holds no duplicate; an Ansible job resource exposes its placement.
VERDICT: met
EVIDENCE: Same acceptance run at 6507f5d, with the slot launchers. TestAccStackweaverWorkItemDataSources_basic passed: finished constructed_rebuild sync, status matching the API, placement.driver set, and limit = 1 returning the API's first item. TestAccStackweaverRunPlacementDataSource_basic passed, with the driver matching the API. TestAccStackweaverAnsibleJob_placement passed (placement.driver matches the API, no top-level queue_reason). The `make test` unit tests passed: two pages at limit 150, a rare kind beyond the window with no extra request, 199 unique items at limit 200 with no third request, no output on the list, and null queue_cap, queue_in_flight, queue_position, identity_binding_id and timestamps kept null. The client structs match placement.go:18-36 and work_items.go:24-49 at the slot source. Limitation: nulls are proven by unit tests, not on the slot.
CRITERION: AC-07 Registry docs and `spec/` files describe every surface above, `spec/README.md` lists each new surface, and `website/docs/index.html.markdown` states which surfaces need a platform administrator token.
VERDICT: met
EVIDENCE: Written check at 6507f5d. Each of stackweaver_platform_admin, _platform_admins, _platform_settings, _vcs_connection, _work_item, _work_items and _run_placement has its website/docs/r or d page and its spec/resources or spec/data-sources file, and each name appears in spec/README.md (grep count 1 each). The current user page and spec/data-sources/tfe_current_user.md describe is_site_admin, platform_admin_declared and can_create_organizations. The Ansible job page and spec describe placement. website/docs/index.html.markdown has a "Platform administrator token" section naming tfe_terraform_version, the stackweaver_organizations admin listing, stackweaver_platform_admin and stackweaver_platform_admins. The T12 Stackweaver commit b7c4fccfc exists and touches both plan files.
FINDING: F-01
KIND: judgement
SEVERITY: nit
WHERE: Test Plan AC-04; internal/provider/data_source_stackweaver_platform_settings_test.go (TestAccStackweaverPlatformSettingsDataSource_mirror)
EVIDENCE: The test hard-codes "secret" as the proxy credential to look for, and it never checks that the API reports a configured HTTPS proxy. Against an API started without STACKWEAVER_JOB_HTTPS_PROXY, the proxy half of the no-secret check passes without testing anything. The recorded run used the proxy variable (mirror.env), so the evidence holds. A misconfigured rerun would not show the gap.
PROPOSAL: Also assert that deployment.mirror.https_proxy equals the configured proxy URL without its user information, for example derived from STACKWEAVER_JOB_HTTPS_PROXY, so the check fails when no proxy is configured.

### R-7

CRITERION: AC-01 With a platform administrator token, the resource grants a user the role, adopts an existing administrator, imports by email and revokes on destroy, and a configured email in another letter case plans no change; a declared administrator fails at plan; a token without the role fails at plan with the missing-token explanation; a managed user who becomes declared is kept with `declared = true` and destroy removes it from state with a warning.
VERDICT: met
EVIDENCE: At d88711dc2ccb1facfb78c839377a44f1096b7bf7, the only change since 6507f5d is the plan document, so the code is the same as at R-6. `make test` passed in both packages, including the platform admin unit tests: adopting an existing administrator, the declared user refused at plan and at create, the detail-less 404 mapped to the missing-token error, a now-declared user kept with declared = true and a warning, the 422 on delete removing the resource with a warning, a case-insensitive email keeping state, and import by email. Ran `/home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver(PlatformAdmin|PlatformAdminsDataSource|CurrentUser_platformRole|PlatformSettingsDataSource|VCSConnectionDataSource|WorkItemDataSources|RunPlacementDataSource|AnsibleJob_placement)' -count=1 -v` on slot 11 (Stackweaver f55ab24b2). TestAccStackweaverPlatformAdmin_basic, _declared and _forbidden passed. Limitation: becoming declared later and adopting an existing administrator are proven only by the httptest unit tests.
CRITERION: AC-02 The platform admins data source lists every administrator with `declared`.
VERDICT: met
EVIDENCE: Same acceptance run on slot 11 at d88711d: TestAccStackweaverPlatformAdminsDataSource_basic passed. The `make test` unit tests also passed, including the listing over two pages and the missing-token error.
CRITERION: AC-03 The current user data source reports `is_site_admin`, `platform_admin_declared` and `can_create_organizations` for an administrator and for an ordinary user.
VERDICT: met
EVIDENCE: Same acceptance run at d88711d: TestAccStackweaverCurrentUser_platformRole passed both subtests, admin and ordinary. The current user unit tests in `make test` passed.
CRITERION: AC-04 The platform settings data source returns the organization creation policy and the deployment block, `mirror` null without a mirror, and with a mirror holding a Galaxy token, CA certificates and a proxy with credentials, no secret value in state.
VERDICT: met
EVIDENCE: Two runs on slot 11 (Stackweaver f55ab24b2) at d88711d. First run: `cd /home/m/code/tps-wt-g4 && /home/m/code/provider-acc/mirror-check.sh`, after I read the script. It reported "count in its environment: 3" for the restarted API, meaning STACKWEAVER_GALAXY_SERVERS, STACKWEAVER_JOB_CA_FILE and STACKWEAVER_JOB_HTTPS_PROXY (user:secret credentials) were all set. With STACKWEAVER_ACC_MIRROR=1, TestAccStackweaverPlatformSettingsDataSource_basic and TestAccStackweaverPlatformSettingsDataSource_mirror both passed. The mirror test asserts that deployment.mirror.has_ca_certificates and galaxy_servers.0.has_token are true, and that the state JSON contains neither the Galaxy token, a line of the PEM bundle nor "secret". The script then printed "API restored without mirror variables (mirror variables now: 0)". Second run: the acceptance run against the restored API passed TestAccStackweaverPlatformSettingsDataSource_basic, with organization_creation set, run_timeout_default matching GET /platform/settings, and no mirror. The mirror test skipped in that run, as expected. I compared the client's mirror fields in internal/stackweaver/platform.go with DeploymentMirror in the slot's platform_settings_deployment.go, and they match, including has-token and has-ca-certificates. The unit tests for a null and a present mirror passed in `make test`.
CRITERION: AC-05 The VCS connection data source finds a connection by provider and account name in any letter case and by installation id, and errors on no match and on several.
VERDICT: met
EVIDENCE: Same acceptance run at d88711d: TestAccStackweaverVCSConnectionDataSource_basic passed. The `make test` unit cases passed: a case-insensitive match, the same account name on two providers resolved by vcs_provider, a match by installation id, no match, an ambiguous match listing both, and ValidateImplementation.
CRITERION: AC-06 The work item data sources and the run placement data source return a finished sync's and a finished run's status and placement with nulls kept as null; the list reads at most the newest `limit` items, filters by `kind` within them and holds no duplicate; an Ansible job resource exposes its placement.
VERDICT: met
EVIDENCE: Same acceptance run at d88711d, with the slot launchers: TestAccStackweaverWorkItemDataSources_basic, TestAccStackweaverRunPlacementDataSource_basic and TestAccStackweaverAnsibleJob_placement passed. The `make test` unit tests passed: two pages at limit 150, a rare kind beyond the window with no extra request, 199 unique items at limit 200 with no third request, no output on the list, and null queue_cap, queue_in_flight, queue_position, identity_binding_id and timestamps kept null. Limitation: the nulls are proven by unit tests, not on the slot.
CRITERION: AC-07 Registry docs and `spec/` files describe every surface above, `spec/README.md` lists each new surface, and `website/docs/index.html.markdown` states which surfaces need a platform administrator token.
VERDICT: met
EVIDENCE: Written check at d88711d. Each of stackweaver_platform_admin, _platform_admins, _platform_settings, _vcs_connection, _work_item, _work_items and _run_placement has its website/docs/r or d page and its spec/resources or spec/data-sources file, and grep finds each name once in spec/README.md. website/docs/d/current_user.html.markdown and spec/data-sources/tfe_current_user.md describe the new attributes. website/docs/r/ansible_job.html.markdown and spec/resources/stackweaver_ansible_job.md describe placement. website/docs/index.html.markdown has a "Platform administrator token" section naming tfe_terraform_version, stackweaver_organizations with admin = true, stackweaver_platform_admin and stackweaver_platform_admins.
FINDING: F-01
KIND: judgement
SEVERITY: nit
WHERE: Test Plan AC-04; internal/provider/data_source_stackweaver_platform_settings_test.go (TestAccStackweaverPlatformSettingsDataSource_mirror)
EVIDENCE: This is R-6 F-01, still present because the code has not changed since 6507f5d. The test searches for the hard-coded string "secret" and never checks that the API reports a configured HTTPS proxy. If the API were started without STACKWEAVER_JOB_HTTPS_PROXY, the proxy half of the check would pass without testing anything. In this review the mirror-check.sh output showed all three mirror variables in the API's environment, so the observed run did exercise the proxy.
PROPOSAL: Also assert that deployment.mirror.https_proxy equals the configured proxy URL without its user information, derived from STACKWEAVER_JOB_HTTPS_PROXY.

### R-8

CRITERION: AC-01 With a platform administrator token, the resource grants a user the role, adopts an existing administrator, imports by email and revokes on destroy, and a configured email in another letter case plans no change; a declared administrator fails at plan; a token without the role fails at plan with the missing-token explanation; a managed user who becomes declared is kept with `declared = true` and destroy removes it from state with a warning.
VERDICT: met
EVIDENCE: At cbce981ece861e0e77d8fb5d14f110820b3ca740 (tree clean). I examined the diff since d88711d. Apart from the plan document, it is the origin/main merge: #44 changes only the make test target, #37 changes only the ansible host and group descriptions and pages, and #45 renames client.ResolvedHostToken to ResolvedNativeConfig, which also returns the HTTP client built by configure() with the ssl_skip_verify and TFE_SSL_SKIP_VERIFY TLS setting. newNativeClient now takes an insecure argument and uses a copy of that client with a 30 second timeout. Both provider.go and provider_next.go pass ssl_skip_verify. The platform admin code is unchanged. `make test` passed in both packages. `go test ./internal/provider/ -run 'TestNativeClientHonoursSSLSkipVerify|TestPlatform|TestWorkItem|TestRunPlacement' -count=1 -v` passed every test, including TestNativeClientHonoursSSLSkipVerify and all twelve TestPlatformAdmin* unit tests: declared, unknown and missing-token at plan, the declared user refused at create when the email is unknown at plan, adopting an administrator, an email in another case keeping the prior value, now-declared kept with a warning, a former administrator removed, delete including the 422, import by email, and computed attributes keeping state. I ran `/home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver(PlatformAdmin|PlatformAdminsDataSource|CurrentUser_platformRole|PlatformSettingsDataSource|VCSConnectionDataSource|WorkItemDataSources|RunPlacementDataSource|AnsibleJob_placement)' -count=1 -v` on slot 11 (Stackweaver f55ab24b2), and the native client went through the new shared-TLS HTTP client. TestAccStackweaverPlatformAdmin_basic, _declared and _forbidden passed. Limitation: adopting an existing administrator and becoming declared later are proven only by the httptest unit tests.
CRITERION: AC-02 The platform admins data source lists every administrator with `declared`.
VERDICT: met
EVIDENCE: Same acceptance run on slot 11 at cbce981: TestAccStackweaverPlatformAdminsDataSource_basic passed. TestPlatformAdminsDataSource (two pages with declared) and TestPlatformAdminsDataSourceMissingToken passed in the unit run. The client sends GET /admin/users with filter[admin]=true, which matches routes.go:383 in the slot source.
CRITERION: AC-03 The current user data source reports `is_site_admin`, `platform_admin_declared` and `can_create_organizations` for an administrator and for an ordinary user.
VERDICT: met
EVIDENCE: Same acceptance run at cbce981: TestAccStackweaverCurrentUser_platformRole passed both subtests, admin and ordinary. TestPlatformCurrentUserRole passed in the unit run.
CRITERION: AC-04 The platform settings data source returns the organization creation policy and the deployment block, `mirror` null without a mirror, and with a mirror holding a Galaxy token, CA certificates and a proxy with credentials, no secret value in state.
VERDICT: met
EVIDENCE: Two runs on slot 11 (Stackweaver f55ab24b2) at cbce981. First, the acceptance run above against the normal API passed TestAccStackweaverPlatformSettingsDataSource_basic, with mirror null. The mirror test skipped there, naming STACKWEAVER_ACC_MIRROR, as expected. Second, after reading the script, I ran `cd /home/m/code/tps-wt-g4 && /home/m/code/provider-acc/mirror-check.sh` once. It printed "API restarted with mirror variables (count in its environment: 3)". With STACKWEAVER_ACC_MIRROR=1, TestAccStackweaverPlatformSettingsDataSource_basic and TestAccStackweaverPlatformSettingsDataSource_mirror passed. The mirror test checks that has_ca_certificates and galaxy_servers.0.has_token are true and that the state contains neither the Galaxy token, a PEM line nor "secret". The script then printed "API restored without mirror variables (mirror variables now: 0)". TestPlatformSettingsDataSourceRead and TestPlatformSettingsDataSourceSchema passed in the unit run.
CRITERION: AC-05 The VCS connection data source finds a connection by provider and account name in any letter case and by installation id, and errors on no match and on several.
VERDICT: met
EVIDENCE: Same acceptance run at cbce981: TestAccStackweaverVCSConnectionDataSource_basic passed. These unit tests passed: TestPlatformFindVCSConnection, TestPlatformVCSConnectionDataSourceRead, TestPlatformVCSConnectionDataSourceArguments, TestPlatformVCSConnectionDataSourceSchema, TestPlatformVCSConnectionStateKeepsConfiguredName and TestPlatformDataSourcesValidateImplementation.
CRITERION: AC-06 The work item data sources and the run placement data source return a finished sync's and a finished run's status and placement with nulls kept as null; the list reads at most the newest `limit` items, filters by `kind` within them and holds no duplicate; an Ansible job resource exposes its placement.
VERDICT: met
EVIDENCE: Same acceptance run at cbce981, with the slot launchers: TestAccStackweaverWorkItemDataSources_basic, TestAccStackweaverRunPlacementDataSource_basic and TestAccStackweaverAnsibleJob_placement passed. These unit tests passed: TestWorkItemsDataSourceWindow, DefaultLimit, KindWithinWindow, Deduplicates and LimitBounds, TestWorkItemDataSourceRead, TestWorkItemDataSourceQueuedPlacementAndAbsentOutput, TestRunPlacementDataSourceRead, TestPlatformAnsibleJobPlacement and TestPlatformAnsibleJobPlacementSchema. The placement JSON keys in internal/stackweaver/platform.go match backend/internal/api/v2/placement/placement.go in the slot source, including the nullable identity-binding-id, queue-cap, queue-in-flight and queue-position. Limitation: the nulls are proven by unit tests, not on the slot.
CRITERION: AC-07 Registry docs and `spec/` files describe every surface above, `spec/README.md` lists each new surface, and `website/docs/index.html.markdown` states which surfaces need a platform administrator token.
VERDICT: met
EVIDENCE: Written check at cbce981. Each of platform_admin, platform_admins, platform_settings, vcs_connection, work_item, work_items and run_placement has its website/docs/r or d page and its spec/resources or spec/data-sources file, and grep finds each stackweaver_ name once in spec/README.md. The current user page and spec/data-sources/tfe_current_user.md name the three new attributes. The ansible job page and spec name placement. The "Platform administrator token" section of website/docs/index.html.markdown names tfe_terraform_version, stackweaver_organizations with admin = true, stackweaver_platform_admin and stackweaver_platform_admins. The merge changed no file of this feature's docs.
FINDING: F-01
KIND: judgement
SEVERITY: nit
WHERE: Test Plan AC-04; internal/provider/data_source_stackweaver_platform_settings_test.go (TestAccStackweaverPlatformSettingsDataSource_mirror)
EVIDENCE: This is R-7 F-01 (and R-6 F-01), still present at cbce981. The acceptance mirror test checks has_ca_certificates and has_token, and searches the state for a hard-coded "secret". It never checks that the API reports the configured HTTPS proxy. The https_proxy assertion at line 119 is in a unit test only. Against an API started without STACKWEAVER_JOB_HTTPS_PROXY, the proxy half would pass without testing anything. In this review, mirror-check.sh showed all three mirror variables in the API's environment, so the observed run exercised the proxy.
PROPOSAL: In the acceptance mirror test, also assert that deployment.mirror.https_proxy equals the configured proxy URL without its user information, derived from STACKWEAVER_JOB_HTTPS_PROXY.

### R-9


FINDING: F-01
KIND: factual
SEVERITY: nit
WHERE: Context (Owner summary, "Planned proof" paragraph); Acceptance Criteria AC-01 to AC-07 (Evidence lines); Review Log (R-6, R-7, R-8 rows)
EVIDENCE: At f0d179b the Owner summary still says "The client and platform admin unit tests of T2 and T4 have run and pass on the branch; no acceptance test has run and no criterion has evidence yet." The same document ticks AC-01 to AC-07 with acceptance evidence from slot 11 at `80f537d` and `0dc5770`, ticks T1 to T12, and records implementation reviews R-6, R-7 and R-8 (R-8 at `cbce981`, "7 of 7 criteria met"). The standard asks the summary to tell planned checks apart from observed proof and to be refreshed when proof changes. As written, an owner reading only the summary before merging would think nothing has been proven. Context is outside the normative baseline, so fixing this does not make the review stale.
PROPOSAL: Rewrite the Planned proof paragraph to give the observed state: the acceptance runs on slot 11 (Stackweaver `f55ab24b2`), including the separate mirror run for AC-04, and R-8 at `cbce981` with every criterion met after merging main. Keep the sentence that merging and releasing still need the owner.

FINDING: F-02
KIND: judgement
SEVERITY: nit
WHERE: Frontmatter (covers)
EVIDENCE: Every native surface in D1 to D3 goes through the client that `newNativeClient` builds. At f0d179b that client's hostname, token and HTTP client come from `client.ResolvedNativeConfig` in `internal/client/config.go:181-188`, which PR #45 (`40c64b2`) introduced, and `internal/provider/provider.go` calls it. `covers` lists `provider.go` and `provider_next.go` but not `internal/client/config.go`. A later change to how that file resolves the host, token or TLS settings would therefore not mark this document stale. I checked the PR #45 change itself: it only adds the go-tfe TLS settings and keeps a 30-second timeout on a copy of the client, and BaseURL stays `"https://" + host`. So the Test Plan's "The provider speaks HTTPS only ... trusted through SSL_CERT_DIR" still holds. `go build ./...`, `go test ./internal/stackweaver/ -count=1` and `go test ./internal/provider/ -skip '^TestAcc|^TestConfigureEnvOrganization$' -count=1` (the `make test` target at this commit) pass at f0d179b. The Stackweaver API files cited at `d3c04fd82` (admin_users.go, account.go, platform_settings*.go, work_items.go, placement/, platformadmin/, vcs_connections.go, organization_membership_types.go, ansible/job_types.go, core/repository/work_item.go) show no diff against Stackweaver origin/main `2be7f9c67`. The accepted design still holds against the tree.
PROPOSAL: Add `internal/client/config.go` to `covers` the next time the baseline changes for another reason, because the native client every surface here uses now gets its configuration from that file.
