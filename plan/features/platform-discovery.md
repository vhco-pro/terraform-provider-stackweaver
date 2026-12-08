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
| 2026-12-08 | R-1 | spec | `2c7a311` | claude-opus-5-5 | procedural | 3 blocking, 8 should-fix, 2 nits; revised |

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
