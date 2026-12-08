---
status: draft
status_description: "Drafted; awaiting the first spec review."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/29
goal: "The native settings Stackweaver keeps on an organization, project and workspace can be managed with the provider, while configurations written for Terraform Enterprise plan no change."
covers:
  - internal/stackweaver/
  - internal/provider/resource_tfe_organization.go
  - internal/provider/resource_tfe_project.go
  - internal/provider/resource_tfe_workspace.go
  - website/docs/r/organization.html.markdown
  - website/docs/r/project.html.markdown
  - website/docs/r/workspace.html.markdown
  - spec/resources/tfe_organization.md
  - spec/resources/tfe_project.md
  - spec/resources/tfe_workspace.md
  - README.md
---

# Plan: Organization, project and workspace settings

The organization, project and workspace resources gain the native settings Stackweaver stores beside
the Terraform Enterprise attributes: default OpenTofu version, run timeout, run images, identity
binding, cache size limit, Ansible job retention and ad hoc modules, and the stored VCS credential
switch.

## Context

### Owner summary

Stackweaver resolves a run's OpenTofu version, timeout, run image and identity binding down a chain:
workspace or template, project, organization, deployment. The provider can set the bottom of that
chain (the Ansible feature adds templates and inventory sources) but not the project and
organization levels, so a customer cannot express their defaults in code. The organization also
holds settings with no provider surface at all: the default OpenTofu version (provider #29), the
stored VCS credential switch for agent pools (provider #32), the cache size limit, Ansible job
retention and the ad hoc module allowlist.

The three resources are forked from the Terraform Enterprise provider and shared with existing TFE
configurations. Their TFE requests stay exactly as they are. The native settings go in a second,
native request after the TFE one and are read with a native read, the pattern the runner resources
feature introduces for agent pools.

Every native setting is Optional and Computed: leaving it out of configuration leaves the server
value alone, so a TFE configuration, or one that never mentions a setting, plans no change. To
return a setting to inheriting, a configuration sets its inherit value: 0 for a timeout or the cache
limit, `""` for a run image, identity binding or version. The default OpenTofu version follows the
same rule (owner decision); provider #29 is updated to match.

A cache size limit above the deployment's ceiling needs a platform administrator, and the stored VCS
credential switch needs someone who may manage the organization; the provider passes the API's
refusal through.

Planned proof: unit tests on the native request documents and on go-tfe's unchanged requests, and
acceptance tests that set, change, return to inherit and import each setting against a Stackweaver
worktree slot, plus the #32 tests for the stored credential switch. Nothing is executed yet.
Acceptance authorizes implementing this document on a feature branch; merging and releasing still
need the owner.

### Background

Harm: a customer keeps project and organization defaults in the UI, so a rebuilt organization loses
them, and the pilot's agent pools cannot run VCS syncs with stored credentials without a manual
switch. The simplest alternative without machinery is documenting the UI steps, which the "API first,
then UI and provider" rule rules out for settings an organization owns. The design adds attributes
and one native request per resource, reusing the runner resources seam.

Current API (Stackweaver `d3c04fd82`):

- Organizations: `default-terraform-version` is nullable; on PATCH null clears it and an absent value
  or `""` keeps it (`backend/internal/api/v2/handlers/organizations.go:67-69`).
  `ansible-job-retention-days`: 0 keeps forever, absent or negative changes nothing
  (`organizations.go:134-141`). `ansible-adhoc-modules`: a comma-separated allowlist, empty means the
  built-in list (`core/models/organization.go:36-38`). `run-timeout`: 0 inherits, up to 86400
  (`organizations.go:144-154`, `core/settings/timeout.go:26-28`). `tofu-run-image-id`,
  `ansible-run-image-id`, `identity-binding-id`: absent unchanged, `""` clears
  (`organizations.go:81-84`, `backend/internal/api/v2/levelrefs/levelrefs.go:30-40`).
  `cache-size-limit`: 0 is the deployment's; above the deployment ceiling only a platform
  administrator, else 403 (`organizations.go:156-190`). `allow-stored-vcs-credentials-on-agent-pools`
  (`organizations.go:87`).
- Projects: `PATCH /projects/:id` (`backend/internal/api/v2/routes/routes.go:291`) takes
  `tofu-version`, `run-timeout`, `tofu-run-image-id`, `ansible-run-image-id`,
  `identity-binding-id`; empty or zero inherits (`backend/internal/api/v2/handlers/projects.go:224-229`).
- Workspaces: `run-timeout`, `run-image-id`, `identity-binding-id` on update
  (`backend/internal/api/v2/handlers/terraform/workspaces.go:475-477`), read back at
  `workspace_types.go:102-104`.

Current provider (`2238b26`): `stackweaver_organization` exposes only TFE attributes
(`internal/provider/resource_tfe_organization.go:31-130`); `stackweaver_project` and
`stackweaver_workspace` likewise; `grep -c 'run_timeout\|identity_binding_id\|default_terraform_version'`
over the three files prints 0.

## Scope

In scope:

- `stackweaver_organization` (alias `tfe_organization`): `default_terraform_version`,
  `allow_stored_vcs_credentials_on_agent_pools`, `run_timeout`, `tofu_run_image_id`,
  `ansible_run_image_id`, `identity_binding_id`, `cache_size_limit`, `ansible_job_retention_days`,
  `ansible_adhoc_modules`.
- `stackweaver_project` (alias `tfe_project`): `tofu_version`, `run_timeout`, `tofu_run_image_id`,
  `ansible_run_image_id`, `identity_binding_id`.
- `stackweaver_workspace` (alias `tfe_workspace`): `run_timeout`, `run_image_id`,
  `identity_binding_id`.
- Registry docs, `spec/` files and the README compatibility section.

Out of scope:

- These attributes on the organization, project and workspace data sources: a later feature.
- Audit retention (michielvha/stackweaver#1127, not on main) and team `sso_provider_id` (#1173, not
  on main).
- `default_execution_mode`, which the TFE `tfe_organization_default_settings` and
  `tfe_project_settings` resources already manage.

## Design

### D1. Native seam on forked resources

Each resource keeps its go-tfe calls. In a marked Stackweaver seam, after the go-tfe create or update
succeeds, it sends one native PATCH with only the native attributes the configuration sets and that
differ from state (`/organizations/:name`, `/projects/:id`, `/workspaces/:id`); after every read it
reads the native attributes with the matching native GET. If the native PATCH fails after a create,
the object is saved to state with the error, so the next apply retries only the native settings.
The seam is the same helper the runner resources feature adds for agent pools.

### D2. Optional and Computed, inherit by value

Every native attribute is Optional and Computed with no default. An attribute absent from
configuration is never sent, so the server keeps its value and the read puts it in state: a TFE
configuration plans no change. A configuration returns a setting to inheriting with its inherit
value: 0 for `run_timeout` and `cache_size_limit`, `""` for run image and identity binding ids and
for `tofu_version`. A null id from the API is stored as `""`, so `""` in configuration plans no
change once applied. Plan-time validators: timeouts 0 to 86400, `cache_size_limit` and
`ansible_job_retention_days` 0 or more. Every other rule stays with the API.

### D3. Default OpenTofu version

`default_terraform_version` follows D2: leaving it out keeps the server value, and a configured `""`
is sent as JSON null, the API's clear, because the API keeps the value on `""`. Removing the attribute
does not clear it (owner, 2026-12-08, through the orchestrator): with the read value in state, a
removal rule would let any configuration that omits the attribute, every TFE configuration included,
wipe a default set in the UI on an unrelated update. Provider #29 records the same rule.

### D4. Permissions

A `cache_size_limit` above the deployment ceiling without a platform administrator token, and the
stored credential switch without permission to manage the organization, fail with the API's 403
sentence. Nothing is written by the native PATCH in that case, and the go-tfe part of the same apply
has already been applied; the error says which.

### Compatibility and rollback

All attributes exist on the current API. Rolling the provider back leaves the values on the server;
the older provider ignores them.

## Acceptance Criteria

- [ ] AC-01: Each organization setting in Scope can be set, changed, returned to its inherit value
      and imported, and removing it from configuration leaves the API value unchanged and plans no
      change.
- [ ] AC-02: Each project setting in Scope can be set, changed, returned to inherit and imported.
- [ ] AC-03: Each workspace setting in Scope can be set, changed, returned to inherit and imported.
- [ ] AC-04: A configuration written for Terraform Enterprise, using `tfe_organization`,
      `tfe_project` and `tfe_workspace` with none of the native settings, applies against an
      organization whose native settings were set through the API and plans no change, and the
      settings keep their values.
- [ ] AC-05: The stored VCS credential switch reads false on a new organization; a caller who may not
      manage the organization gets the API's 403; a `cache_size_limit` above the deployment ceiling
      without a platform administrator token gets the API's 403.
- [ ] AC-06: The default OpenTofu version can be set, changed and cleared back to the installation
      default by setting `""`, and removing it from configuration leaves it set.
- [ ] AC-07: Registry docs and `spec/` files describe every attribute above, and the README names the
      minimum Stackweaver version.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests on the native PATCH document (only configured, changed attributes; `""` ids sent as `""`). Acceptance `TestAccStackweaverOrganization_nativeSettings` on a slot: set every setting (an Ansible and an OpenTofu run image and a binding created in the test), change each, set inherit values and read them through the API, `ImportStateVerify`, then remove them from configuration and check `plancheck.ExpectEmptyPlan` and the API values unchanged. |
| AC-02 | Acceptance `TestAccStackweaverProject_nativeSettings`: the same steps for the project settings. |
| AC-03 | Acceptance `TestAccStackweaverWorkspace_nativeSettings`: the same steps for the workspace settings. |
| AC-04 | Unit test: go-tfe's create and update requests for the three resources are byte-identical with and without the seam (captured with `httptest`). Acceptance `TestAccStackweaverTFEConfig_noNativeDrift`: set native settings through the API, apply a `tfe_*` configuration without them, `plancheck.ExpectEmptyPlan`, read the settings unchanged through the API. |
| AC-05 | Acceptance `TestAccStackweaverOrganization_storedVCSCredentials`: a new organization reads false; true and back to false apply; removal leaves the value and plans no change; import reads it; a member token without manage permission expects the 403 sentence. `TestAccStackweaverOrganization_cacheLimitCeiling`: an owner token setting a limit above the slot's `CACHE_SIZE_LIMIT` expects the 403 sentence. |
| AC-06 | Unit test: configured `""` sends `"default-terraform-version": null`. Acceptance `TestAccStackweaverOrganization_defaultTofuVersion`: set a version, change it, remove it from configuration and read it unchanged with an empty plan, then set `""` and read the installation default through a workspace's effective version. |
| AC-07 | Written check: each attribute in Scope appears in its `website/docs/r/` page and `spec/resources/` file (`grep` per name), and the README compatibility section names the Stackweaver version. |

## Tasks

None yet; written once the document is planned.

## Open Questions

None.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-08 | R-1 | spec | `3ba83d7` | claude-opus-5-5 | procedural | 2 blocking, 6 should-fix, 1 nit; revised |

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1; Design D4; Owner summary
EVIDENCE: D1 says "If the native PATCH fails after a create, the object is saved to state with the error, so the next apply retries only the native settings." Terraform core marks a resource tainted when its create returns an error together with a new state. This happens for SDKv2 (`resource_tfe_organization.go` and `resource_tfe_workspace.go` import `terraform-plugin-sdk/v2/helper/schema`) and for the framework `resource_tfe_project.go` alike. The next apply therefore destroys and recreates the object; it does not retry only the native settings. For an organization the recreate then fails for good: `core/repository/organization.go:16-18` (`ErrOrganizationNameReserved`, "organization name is reserved and cannot be reused") reserves every deleted name, and `organizations.go:651-655` turns that into a 422 on create. A plausible trigger is the case D4 and AC-05 name: a configuration that sets `cache_size_limit` above the ceiling with an owner token on a new organization. The operator loses the organization name permanently, and anything created in the org in the meantime is deleted with it.
PROPOSAL: Specify a create failure path that does not taint. For example, return the native failure as a warning with state holding the values the server read back, so the next plan shows a native-only update. Alternatively, refuse the configuration before the go-tfe create where the rule can be checked. Add a Test Plan step proving that a failed native PATCH after a create leaves no tainted resource and that the next apply sends only the native PATCH.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Scope; Design D2; Context Background
EVIDENCE: This is the api-parity lens. Scope names each attribute but not its provider type, nullability or ForceNew, and the API's refusal sentences are not quoted. Specific gaps: `ansible-adhoc-modules` is a comma-separated string on the wire (`organizations.go:72`, response `organizations.go:339`), while the existing `stackweaver_ansible_adhoc_modules` data source exposes the allowlist as a list (`internal/stackweaver/ansible_adhoc_modules.go:19-22`). An implementer could pick either shape. `cache-size-limit` is an int64 number of bytes (`organizations.go:84`). The workspace response omits `run-timeout` at 0 (`workspace_types.go:102`, `json:"run-timeout,omitempty"`), so the native read must map an absent value to 0. The refusal sentences AC-05 and D4 rely on are "cache-size-limit above the deployment's %d bytes is set by a platform administrator only" (`organizations.go:179-180`) and "You do not have permission to update this organization" (`organizations.go:789`).
PROPOSAL: Add a per-attribute table to Scope or D2 giving the wire key, provider type (string, int, int64, bool), whether it is ForceNew (none should be), the null and absent read mapping, and the exact refusal sentences. Make the AC-05 proof match those sentences.

FINDING: F-03
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-01; Design D2
EVIDENCE: AC-01 says "Each organization setting in Scope can be set, changed, returned to its inherit value". D2 defines inherit values only for `run_timeout`, `cache_size_limit`, the run image and identity binding ids and `tofu_version`, and D3 covers `default_terraform_version`. `ansible_job_retention_days` has no inherit value: 0 means keep forever and the create default is 90 (`organizations.go:132-141`). `ansible_adhoc_modules` uses "" for the built-in list (`core/models/organization.go:36-38`), which D2 does not list. `allow_stored_vcs_credentials_on_agent_pools` is a bool with no inherit state. AC-01 is therefore unobservable for three settings, and two implementers would test different values.
PROPOSAL: State in D2 the "reset" value for each organization setting: "" for `ansible_adhoc_modules` (built-in list), and none for `ansible_job_retention_days` and the stored credential switch. Reword AC-01 so "returned to its inherit value" applies only to the settings that have one.

FINDING: F-04
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-02, AC-03, AC-04; Test Plan rows AC-02, AC-03, AC-04
EVIDENCE: Only AC-01 requires that "removing it from configuration leaves the API value unchanged and plans no change". AC-02 and AC-03 omit that clause, and AC-04 sets only "an organization whose native settings were set through the API". The AC-04 proof (`TestAccStackweaverTFEConfig_noNativeDrift`) does not say that project and workspace settings are set through the API. A workspace or project attribute built as Optional without Computed would make a `tfe_project` or `tfe_workspace` configuration clear a value set in the UI, and every listed proof could still pass.
PROPOSAL: Add the removal and no-change clause to AC-02 and AC-03. Make AC-04 and its proof set project and workspace native settings through the API before the `tfe_*` apply and the empty-plan check.

FINDING: F-05
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan row AC-04
EVIDENCE: "go-tfe's create and update requests for the three resources are byte-identical with and without the seam (captured with `httptest`)". Once the seam is in the resource there is no "without the seam" build to compare against, so the check as written cannot be executed. Alternatively it compares go-tfe with itself and passes on any implementation.
PROPOSAL: Name the baseline: golden request bodies captured from the resources at the pre-feature commit (or from a direct go-tfe call with the same options) and committed with the test. The test compares the seamed resource's go-tfe requests against those goldens.

FINDING: F-06
KIND: judgement
SEVERITY: should-fix
WHERE: Design D1; Owner summary; Test Plan row AC-01
EVIDENCE: D1 says "The seam is the same helper the runner resources feature adds for agent pools", and the summary says the pattern "the runner resources feature introduces". At 3ba83d7 no such helper exists: `internal/stackweaver/` holds no seam helper, and `plan/features/` holds only `level-settings.md`. The runner resources document is on another branch (`ae97d21:plan/features/runner-resources.md`, D2), and it describes the pattern without defining a shared helper. The AC-01 proof also needs "an Ansible and an OpenTofu run image and a binding created in the test" but does not say whether they come from provider resources that feature adds or from direct API calls. If this feature lands first, its implementer has nothing to reuse and cannot tell which way to create the fixtures.
PROPOSAL: Either specify the seam helper here (its package, signature and create/read/update contract) or state an explicit ordering dependency on the runner resources feature. State that the AC-01 fixtures are created through the Stackweaver API in the test, not through resources from another unmerged feature.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary; Design D4
EVIDENCE: The summary says "The provider can set the bottom of that chain", yet Background reports that `grep -c 'run_timeout\|identity_binding_id\|default_terraform_version'` over the three resources prints 0, which I confirmed at `2238b26`. The workspace level of the run timeout, run image and identity binding is not settable today; only `terraform_version` is (`resource_tfe_workspace.go:289`), and that gap is why the workspace is in Scope. The summary and D4 also say the stored credential switch "needs someone who may manage the organization", as if only that switch did. In fact every organization PATCH is gated on `CheckOrgManageMembership` before the body is read (`organizations.go:783-790`), so every organization setting in Scope needs it.
PROPOSAL: Correct the summary so it says the provider sets only the workspace OpenTofu version today. State in the summary and D4 that every organization setting needs organization manage permission, and that `cache_size_limit` above the ceiling also needs a platform administrator token carrying the `platform:admin` scope (`platformadmin/service.go:106-133`).

FINDING: F-08
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-07; Test Plan row AC-07
EVIDENCE: AC-07 requires that "the README names the minimum Stackweaver version", but the document never says which version. The proof, "the README compatibility section names the Stackweaver version", passes with any number. The README already says "Provider v0.4.0 and later require Stackweaver 5.97.0 or later" (`README.md:48`), which this feature's attributes do not meet. `allow-stored-vcs-credentials-on-agent-pools` first appears in tag 5.130.0 (commit `4fc5e317e`), and the nullable `default-terraform-version` in 5.116.0 (commit `c474b7185`).
PROPOSAL: State the minimum Stackweaver release in Scope or Design: the earliest tag holding every attribute and rule used, established by `git tag --contains` per attribute. Make the AC-07 check look for that exact version.

FINDING: F-09
KIND: judgement
SEVERITY: nit
WHERE: Design D1
EVIDENCE: D1 sends the native PATCH to `/organizations/:name` after the go-tfe update, but `tfe_organization` renames in place, and the API applies a rename in the same PATCH (`organizations.go:820-829`). After a rename in the same apply, the native PATCH must target the new name or it gets "Organization not found".
PROPOSAL: Say in D1 that the native PATCH and GET use the organization name the go-tfe update returned.
