---
status: complete
status_description: "Complete on feat/level-settings: acceptance passed on a slot and every criterion met in implementation review R-4, 2026-12-09; waiting for the owner's merge."
branch: feat/level-settings
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/29
goal: "The native settings Stackweaver keeps on an organization, project and workspace can be managed with the provider, while configurations written for Terraform Enterprise plan no change."
covers:
  - internal/stackweaver/
  - internal/provider/resource_tfe_organization.go
  - internal/provider/resource_tfe_project.go
  - internal/provider/resource_tfe_workspace.go
  - internal/provider/native_seam.go
  - internal/provider/native_seam_test.go
  - internal/provider/resource_tfe_organization_test.go
  - internal/provider/resource_tfe_project_test.go
  - internal/provider/resource_tfe_workspace_test.go
  - internal/provider/testdata/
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
workspace or template, project, organization, deployment. Today the provider sets only one link of
it, a workspace's OpenTofu version; the Ansible feature adds templates and inventory sources. A
customer cannot express workspace, project or organization defaults in code. The organization also
holds settings with no provider surface at all: the default OpenTofu version (provider #29), the
stored VCS credential switch for agent pools (provider #32), the cache size limit, Ansible job
retention and the ad hoc module allowlist.

The three resources are forked from the Terraform Enterprise provider and shared with existing TFE
configurations. Their TFE requests stay exactly as they are. The native settings go in a second,
native request after the TFE one and are read with a native read, through a small helper this
feature defines and the runner resources feature shares. An organization update that changes only
native settings skips the TFE request. A failed native request after a create never taints the new
object: the apply reports it as a warning and the next plan shows only the native settings to
retry, because recreating an organization would lose its name for good.

Every native setting is Optional and Computed: leaving it out of configuration leaves the server
value alone, so a TFE configuration, or one that never mentions a setting, plans no change. To
return a setting to inheriting, a configuration sets its reset value: 0 for a timeout or the cache
limit, `""` for a run image, identity binding, version or the ad hoc module list. The default
OpenTofu version follows the same rule (owner decision); provider #29 records it.

Every organization setting needs permission to manage the organization, and a cache size limit
above the deployment's ceiling also needs a platform administrator token. The provider passes the
API's refusal through. The feature needs Stackweaver 5.130.0 or later.

Planned proof: unit tests on the native request documents, on go-tfe's requests against goldens
captured before the change, and on the warning path after a failed create; acceptance tests that
set, change, reset, remove and import each setting against a Stackweaver worktree slot, plus the #32
tests for the stored credential switch. Nothing is executed yet. Acceptance authorizes implementing
this document on a feature branch; merging and releasing still need the owner.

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

In scope, with the wire contract in D2:

- `stackweaver_organization` (alias `tfe_organization`): `default_terraform_version`,
  `allow_stored_vcs_credentials_on_agent_pools`, `run_timeout`, `tofu_run_image_id`,
  `ansible_run_image_id`, `identity_binding_id`, `cache_size_limit`, `ansible_job_retention_days`,
  `ansible_adhoc_modules`.
- `stackweaver_project` (alias `tfe_project`): `tofu_version`, `run_timeout`, `tofu_run_image_id`,
  `ansible_run_image_id`, `identity_binding_id`.
- `stackweaver_workspace` (alias `tfe_workspace`): `run_timeout`, `run_image_id`,
  `identity_binding_id`.
- The native seam helper in D1.
- Registry docs, `spec/` files and the README compatibility section, which names Stackweaver
  5.130.0 as the minimum for these attributes.

Out of scope:

- These attributes on the organization, project and workspace data sources: a later feature.
- Audit retention (michielvha/stackweaver#1127, not on main) and team `sso_provider_id` (#1173, not
  on main).
- `default_execution_mode`, which the TFE `tfe_organization_default_settings` and
  `tfe_project_settings` resources already manage.

## Design

### D1. Native seam on forked resources

Each resource keeps the bytes of its go-tfe calls. The organization update makes its go-tfe call only
when a TFE attribute changed (today `resourceTFEOrganizationUpdate` calls it on every update,
`internal/provider/resource_tfe_organization.go:201-289`), so an update that changes only native
settings sends only the native PATCH; when the go-tfe call is made, its request is unchanged. A
helper in `internal/provider/native_seam.go` does the native part, with one contract for SDKv2 and
framework resources:

- `nativeRead(ctx, path) (attributes map[string]any, err)` reads the native attributes with a
  native GET of `path` through the `internal/stackweaver` client.
- `nativePatch(ctx, path, jsonapiType, changed map[string]any) error` sends one PATCH with only the
  `changed` attributes; it sends nothing when `changed` is empty.

The resources build `changed` from the attributes the configuration sets whose planned value differs
from state. Paths: `/organizations/<name>`, `/projects/<id>`, `/workspaces/<id>`. The organization
uses the name the go-tfe create or update returned, so an in-place rename in the same apply targets
the new name.

After a go-tfe create succeeds, a failed native PATCH does not fail the create; it returns the API's
error as a warning diagnostic naming the settings it could not apply. The two SDKv2 resources move
their create to `CreateContext`, returning `diag.Diagnostics`, inside the marked seam, so they can
return a warning. What the create saves differs by plugin type:

- The SDKv2 organization and workspace read the native attributes back from the server and save
  them; the legacy type system logs, rather than refuses, a value that differs from the plan.
- The framework project saves the planned native values, because Terraform core refuses a framework
  create whose state differs from a known planned value ("Provider produced inconsistent result
  after apply"), which is an error and would taint the project. The next refresh reads the server's
  values and shows the difference.

Either way the next plan shows only the settings that were not applied as an in-place update. Returning an error from create would taint the new object, and
recreating an organization fails for good because the API reserves a deleted organization's name
(`core/repository/organization.go:16-18`). On update, a failed native PATCH is an error, which does
not taint. Whichever of this feature and the runner resources feature lands first adds the helper;
the other reuses it unchanged.

### D2. Attributes and wire contract

Every attribute is Optional and Computed with no default, and none is ForceNew. An attribute absent
from configuration is never sent, so the server keeps its value and the read puts it in state.

The SDKv2 plugin discards a planned change from a set value to `""` on a Computed string attribute,
treating `""` as unset (`helper/schema/schema.go`, `finalizeDiff`), so a configured `""` reset would
plan nothing. The organization and workspace therefore add a `CustomizeDiff` step (the workspace
extends its existing one, `resource_tfe_workspace.go:50`): when the raw configuration
(`d.GetRawConfig()`) holds a known `""` for one of their string settings and the state value is not
empty, it calls `SetNew("")`, so the plan shows the reset as an in-place update. The framework
project needs no such step.

| Attribute | Resource | Wire key | Type | Reset value | Read mapping |
| --- | --- | --- | --- | --- | --- |
| `default_terraform_version` | organization | `default-terraform-version` | string | `""`, sent as JSON null (D3) | stored as read; empty when unset |
| `allow_stored_vcs_credentials_on_agent_pools` | organization | `allow-stored-vcs-credentials-on-agent-pools` | bool | none (false is the default) | as read |
| `run_timeout` | organization, project, workspace | `run-timeout` | int, 0 to 86400 | 0 | as read; absent (the workspace omits 0, `workspace_types.go:102`) is 0 |
| `tofu_run_image_id`, `ansible_run_image_id` | organization, project | `tofu-run-image-id`, `ansible-run-image-id` | string | `""` | null is `""` |
| `run_image_id` | workspace | `run-image-id` | string | `""` | null is `""` |
| `identity_binding_id` | organization, project, workspace | `identity-binding-id` | string | `""` | null is `""` |
| `tofu_version` | project | `tofu-version` | string | `""` | as read |
| `cache_size_limit` | organization | `cache-size-limit` | int64 bytes, 0 or more | 0 (the deployment's) | as read |
| `ansible_job_retention_days` | organization | `ansible-job-retention-days` | int, 0 or more | none (0 keeps forever; a new organization gets 90) | as read |
| `ansible_adhoc_modules` | organization | `ansible-adhoc-modules` | string, comma-separated as on the wire | `""` (the built-in list) | as read |

`ansible_adhoc_modules` stays the API's comma-separated string, so a configured value round-trips
byte for byte; the existing `stackweaver_ansible_adhoc_modules` data source, which lists the modules
an organization may use, is unchanged. Plan-time validators enforce the ranges in the table; every
other rule stays with the API.

The API's refusals reach the diagnostic unchanged, among them "You do not have permission to update
this organization" (`organizations.go:789`), "cache-size-limit above the deployment's <n> bytes is
set by a platform administrator only" (`organizations.go:179-180`), "run-timeout must be zero
(inherit) or a number of seconds up to 86400 (24 hours)" (`core/settings/timeout.go:28`), and the
run image and binding refusals of `backend/internal/api/v2/levelrefs/levelrefs.go:43-85`.

### D3. Default OpenTofu version

`default_terraform_version` follows D2: leaving it out keeps the server value, and a configured `""`
is sent as JSON null, the API's clear, because the API keeps the value on `""`. Removing the attribute
does not clear it (owner, 2026-12-08, through the orchestrator): with the read value in state, a
removal rule would let any configuration that omits the attribute, every TFE configuration included,
wipe a default set in the UI on an unrelated update. Provider #29 records the same rule.

### D4. Permissions

Every organization PATCH needs permission to manage the organization
(`organizations.go:783-790`): an owner, or a member of a team with delegated membership management.
A `cache_size_limit` above the deployment ceiling also needs a platform administrator token carrying
the `platform:admin` scope (`organizations.go:156-180`). A refusal on update fails the apply with the
API's sentence; on create it is the warning of D1.

### Compatibility and rollback

The attributes need Stackweaver 5.130.0 or later: `allow-stored-vcs-credentials-on-agent-pools`
first ships there (`git tag --contains 4fc5e317e`), the nullable default version in 5.116.0
(`c474b7185`), and the run images, identity bindings and cache limit in 5.109.0 (`288785854`).
Rolling the provider back leaves the values on the server; the older provider ignores them.

## Acceptance Criteria

- [x] AC-01: Each organization setting in Scope can be set, changed and imported; each with a reset
      value in D2 can be set back to it, and the API then reports it inheriting or at its default;
      removing any of them from configuration leaves the API value unchanged and plans no change.
      Evidence: At `428a222` on 2026-12-09, `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` on worktree slot 11 (Stackweaver `f55ab24b2`: main with the #1112, #1165 and #1261 branches merged, behind a TLS terminator, `STACKWEAVER_ACC_MEMBER_TOKEN` set to a member of the organization in no team) passed all 10 tests and every subtest, none skipped. `TestAccStackweaverOrganization_nativeSettings` passed.
- [x] AC-02: Each project setting in Scope can be set, changed, reset and imported, and removing it
      from configuration leaves the API value unchanged and plans no change.
      Evidence: Same run: `TestAccStackweaverProject_nativeSettings` passed.
- [x] AC-03: Each workspace setting in Scope can be set, changed, reset and imported, and removing it
      from configuration leaves the API value unchanged and plans no change.
      Evidence: Same run: `TestAccStackweaverWorkspace_nativeSettings` passed.
- [x] AC-04: A configuration written for Terraform Enterprise, using `tfe_organization`,
      `tfe_project` and `tfe_workspace` with none of the native settings, applies against an
      organization, project and workspace whose native settings were set through the API, plans no
      change, and leaves the settings as they were; go-tfe's requests are unchanged by the feature.
      Evidence: Same run: `TestAccStackweaverTFEConfig_noNativeDrift` passed; the go-tfe golden request tests pass in `make test`.
- [x] AC-05: The stored VCS credential switch reads false on a new organization; a caller who may not
      manage the organization gets "You do not have permission to update this organization"; a
      `cache_size_limit` above the deployment ceiling without a platform administrator token gets
      the cache limit sentence of D2.
      Evidence: Same run: `TestAccStackweaverOrganization_storedVCSCredentials` passed including its subtest `member_without_manage_permission` (refused with "You do not have permission to update this organization"), and `TestAccStackweaverOrganization_cacheLimitCeiling` passed.
- [x] AC-06: The default OpenTofu version can be set, changed and cleared back to the installation
      default by setting `""`, and removing it from configuration leaves it set.
      Evidence: Same run: `TestAccStackweaverOrganization_defaultTofuVersion` passed.
- [x] AC-07: A create whose native settings the API refuses leaves an untainted organization or
      project with its go-tfe attributes and a warning, and the next apply with a permitted value
      applies the native setting with an in-place update; an organization update that changes only
      native settings sends only the native PATCH.
      Evidence: Same run: `TestAccStackweaverOrganization_createNativeRefused` and `TestAccStackweaverProject_createNativeRefused` passed; the `httptest` create and native-only update cases pass in `make test`.
- [x] AC-08: Registry docs and `spec/` files describe every attribute above, and the README names
      Stackweaver 5.130.0 as the minimum.
      Evidence: At `428a222` on 2026-12-09, the written check: each of the nine organization, five project and three workspace attributes of D2 appears in backticks in its `website/docs/r/` page and `spec/resources/tfe_*.md` file, none missing; `grep -n '5.130.0' README.md` finds README.md:59.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests on the native PATCH document and the diff: a configured `""` over a set string setting on the organization and on the workspace plans an in-place update (the `CustomizeDiff` step); only configured, changed attributes; `""` ids sent as `""`; nothing sent when nothing changed; a rename followed by a native PATCH to the new name. Acceptance `TestAccStackweaverOrganization_nativeSettings` on a slot, with an Ansible and an OpenTofu run image and a binding created through the Stackweaver API by the test's setup (the `internal/stackweaver` client), never through resources of another unmerged feature: set every setting, change each, set the reset values and read them through the API, `ImportStateVerify`, then remove them from configuration and check `plancheck.ExpectEmptyPlan` and the API values unchanged. |
| AC-02 | Acceptance `TestAccStackweaverProject_nativeSettings`: the same steps for the project settings, fixtures created the same way. |
| AC-03 | Acceptance `TestAccStackweaverWorkspace_nativeSettings`: the same steps for the workspace settings, including `run_timeout = 0` read back as 0 when the API omits it, and `run_image_id = ""` over a set value planning an in-place update (`plancheck.ResourceActionUpdate`) and reading null through the API. |
| AC-04 | Unit test: golden request bodies for the go-tfe create and update of the three resources, captured from the resources at `2238b26` and committed with the test, equal the requests the changed resources send (captured with `httptest`). Acceptance `TestAccStackweaverTFEConfig_noNativeDrift`: set organization, project and workspace native settings through the API, apply a `tfe_*` configuration without them, `plancheck.ExpectEmptyPlan`, read the settings unchanged through the API. |
| AC-05 | Acceptance `TestAccStackweaverOrganization_storedVCSCredentials`: a new organization reads false; true and back to false apply; removal leaves the value and plans no change; import reads it; a token of a member without manage permission (`STACKWEAVER_ACC_MEMBER_TOKEN`, skipped with a message when unset, run when recording evidence) expects "You do not have permission to update this organization". `TestAccStackweaverOrganization_cacheLimitCeiling`: an owner token setting a limit above the slot's `CACHE_SIZE_LIMIT` on an existing organization expects the cache limit sentence. |
| AC-06 | Unit test: configured `""` sends `"default-terraform-version": null`. Acceptance `TestAccStackweaverOrganization_defaultTofuVersion`: set a version, change it, remove it from configuration and read it unchanged with an empty plan, then set `""` and read the installation default through a workspace's effective version. |
| AC-07 | Unit tests with `httptest`: the organization's go-tfe create succeeds and the native PATCH answers 403; the result is a warning, state holds the read-back values, and no error is returned; the project's create in the same situation returns a warning and saves the planned native values; an organization update whose plan changes only `run_timeout` sends one request, the native PATCH, and no go-tfe PATCH. Acceptance `TestAccStackweaverOrganization_createNativeRefused`: create a new organization with `cache_size_limit` above the ceiling using an owner token; the apply succeeds with the warning, `terraform state show` shows no taint, and the next apply with a permitted limit plans an in-place update (`plancheck.ResourceActionUpdate`) and reads the limit back through the API. `TestAccStackweaverProject_createNativeRefused`: create a project with a `tofu_run_image_id` naming an Ansible run image (refused with 422); the apply succeeds with the warning and no taint, and the next apply with an OpenTofu image plans an in-place update and reads it back. |
| AC-08 | Written check: each attribute in Scope appears in its `website/docs/r/` page and `spec/resources/` file (`grep` per name), and `grep '5.130.0' README.md` finds the compatibility line. |

## Tasks

- [x] T1 `internal/provider/native_seam_test.go` - failing tests for the seam helper: `nativePatch` sends one PATCH with only the changed attributes and nothing when there are none, `nativeRead` decodes the native attributes; they fail because the helper does not exist. Uses the acceptance harness the Ansible parity feature adds (`internal/provider/acceptance_helpers_test.go`), so this feature's implementation starts after that one lands (AC-01, AC-02, AC-03)
      Evidence: copied byte-identical from feat/runner-resources at a5db0bf (with acceptance_helpers_test.go byte-identical from feat/ansible-runner-settings at 3e2c7d4 and the provider_test.go native client hunk); the contract is implemented as ConfiguredClient methods because the native client's do() is unexported. `go test ./internal/provider -run 'TestNative'` with only the test copied failed to build (`c.nativePatch undefined`, `undefined: nativeInt`); after T2 the four TestNative* tests pass.
- [x] T2 `internal/provider/native_seam.go` - `nativeRead` and `nativePatch` (D1), unless the runner resources feature landed them first, in which case this task records that and changes nothing; T1 passes (AC-01, AC-02, AC-03)
      Evidence: copied byte-identical from feat/runner-resources at a5db0bf (native_seam.go and internal/stackweaver/native_attributes.go, `cmp` reports no difference); the contract is implemented as ConfiguredClient methods because the native client's do() is unexported, and native_attributes.go needs no change to client.go. `go test ./internal/provider -run 'TestNative|TestAccStackweaverHarness' -v -count=1`: TestNativePatchSendsOnlyChanged, TestNativePatchReturnsTheAPISentence, TestNativeReadDecodesAttributes and TestNativeSeamWithoutClient pass; the harness test skips without TF_ACC.
- [x] T3 `internal/provider/testdata/` - golden request bodies of the go-tfe create and update of the organization, project and workspace, captured from the resources at `2238b26`; a test comparing the current resources' go-tfe requests with them passes before any resource change (AC-04)
      Evidence: `go test ./internal/provider -run TestLevelSettingsGoTFERequestsMatchGolden -count=1` failed first on all three subtests (`open testdata/organization_gotfe_create.golden: no such file or directory`, likewise project and workspace); the goldens were then written with `LEVEL_SETTINGS_WRITE_GOLDEN=1` from the resource files as they are at 2238b26 (`git diff --stat 2238b26 HEAD -- internal/provider/resource_tfe_*.go` empty) through a fake API and the SDKv2 and framework drivers in level_settings_test.go, and the same command passes with `-count=5`; changing the project create's description to its name makes it fail with `go-tfe requests differ from testdata/project_gotfe_create.golden`.
- [x] T4 `internal/provider/resource_tfe_organization_test.go` - failing unit tests: the native PATCH carries only configured, changed attributes and uses the name go-tfe returned after a rename; a configured `""` over a set string plans an in-place update (CustomizeDiff) and the update takes `""` from the raw configuration (D-04); `default_terraform_version = ""` sends JSON null; an update changing only `run_timeout` sends one PATCH, the native one, and no go-tfe PATCH, reads not counted (D-02); a create whose native PATCH answers 403 returns a warning with read-back state; plus `TestAccStackweaverOrganization_nativeSettings`, `_storedVCSCredentials`, `_cacheLimitCeiling`, `_defaultTofuVersion`, `_createNativeRefused`; they fail because the attributes do not exist (AC-01, AC-05, AC-06, AC-07)
      Evidence: `go test ./internal/provider -run 'TestOrganization|TestLevelSettings|TestAccStackweaverOrganization' -count=1 -v` failed before T5: TestOrganizationNativeSchema reported each of the nine attributes missing and no CreateContext, the other unit tests (create, only-changed PATCH, D-02 PATCH count, rename, the D-04 CustomizeDiff reset per string setting, `""` as null, removal, 403 warning) and the golden test, now configuring native settings, failed with `the resource has no attribute run_timeout` (or another native key); the five TestAccStackweaverOrganization_* tests skip without TF_ACC (the member-token part also skips without STACKWEAVER_ACC_MEMBER_TOKEN).
- [x] T5 `internal/provider/resource_tfe_organization.go` - the nine native settings in a marked seam: `CreateContext`, the CustomizeDiff reset, the go-tfe update skipped when no TFE attribute changed, the D1 warning path; T4's unit tests pass and the T3 goldens still match (AC-01, AC-04, AC-05, AC-06, AC-07)
      Evidence: the same command passes: all nine TestOrganization* unit tests and TestLevelSettingsGoTFERequestsMatchGolden pass, the acceptance tests skip. Removing the CustomizeDiff makes TestOrganizationConfiguredEmptyPlansUpdate fail (`a configured "" over "1.9.0" planned no change`); calling go-tfe on every update makes the native-only update tests fail with a go-tfe PATCH. `gofmt -l` on the changed files prints nothing, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T6 `internal/provider/resource_tfe_project_test.go` - failing unit tests for the five project settings and the create path that saves planned values for configured settings and known values for unconfigured ones (D-01), plus `TestAccStackweaverProject_nativeSettings` and `TestAccStackweaverProject_createNativeRefused`; they fail because the attributes do not exist (AC-02, AC-07)
      Evidence: `go test ./internal/provider -run 'TestProject|TestLevelSettings|TestAccStackweaverProject' -count=1 -v` failed before T7: TestProjectNativeSchema reported the five attributes missing, the create (all, one and no settings configured), only-changed update, removal, and D-01 refused-create tests and the golden test, now configuring native settings, failed with `the project has no attribute ...`; TestAccStackweaverProject_nativeSettings and _createNativeRefused skip without TF_ACC.
- [x] T7 `internal/provider/resource_tfe_project.go` - the project settings in a marked seam with the framework create path; T6's unit tests pass and the T3 goldens still match (AC-02, AC-04, AC-07)
      Evidence: the same command passes: the five TestProject* unit tests and the golden test pass, the acceptance tests skip. TestProjectCreateNativeRefusedWarns checks the D-01 rule: the configured tofu_run_image_id keeps its planned value, the unconfigured run_timeout, tofu_version and ids hold the values read back, and no value is unknown; it fails when the refusal is an error (`returned an error, which taints the project`) and when the configured setting takes the read-back value (`state tofu_run_image_id = , want ri-ansible-1`). `gofmt -l` on the changed files prints nothing, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T8 `internal/provider/resource_tfe_workspace_test.go` - failing unit tests for the three workspace settings, the CustomizeDiff reset of `run_image_id`, `run_timeout` 0 when the API omits it, and a refused native PATCH after a workspace create giving a warning, no error and read-back state (D-03), plus `TestAccStackweaverWorkspace_nativeSettings` and `TestAccStackweaverTFEConfig_noNativeDrift`; they fail because the attributes do not exist (AC-03, AC-04, AC-07)
      Evidence: `go test ./internal/provider -run 'TestWorkspaceNative|TestWorkspaceRunTimeout|TestWorkspaceConfigured|TestWorkspaceCreateNative|TestLevelSettings|TestAccStackweaverWorkspace|TestAccStackweaverTFEConfig' -count=1 -v` failed before T9: TestWorkspaceNativeSchema reported the three attributes missing and no CreateContext, the create, run_timeout-0-when-omitted, CustomizeDiff reset (run_image_id, identity_binding_id), removal and D-03 refused-create tests and the golden test, now configuring native settings, failed with `the resource has no attribute ...`; TestAccStackweaverWorkspace_nativeSettings and TestAccStackweaverTFEConfig_noNativeDrift skip without TF_ACC.
- [x] T9 `internal/provider/resource_tfe_workspace.go` - the workspace settings in a marked seam, extending its CustomizeDiff and moving create to `CreateContext`; T8's unit tests pass and the T3 goldens still match (AC-03, AC-04, AC-07)
      Evidence: the same command passes: the six TestWorkspace* unit tests and the golden test pass, the acceptance tests skip. Removing the CustomizeDiff call makes TestWorkspaceConfiguredEmptyPlansUpdate fail (`a configured "" over "ri-tofu-1" planned no change`); making the create refusal an error makes TestWorkspaceCreateNativeRefusedWarns fail (`returned an error, which taints the workspace`). `gofmt -l` on the changed files prints nothing, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass; in a full `go test ./internal/provider -count=1` only token-dependent upstream tests fail (TestAccTFE* and TestConfigureEnvOrganization, `required token could not be found`).
- [x] T10 `website/docs/r/organization.html.markdown`, `website/docs/r/project.html.markdown`, `website/docs/r/workspace.html.markdown`, `spec/resources/tfe_organization.md`, `spec/resources/tfe_project.md`, `spec/resources/tfe_workspace.md`, `README.md` - every attribute of D2 with its reset value and the minimum Stackweaver 5.130.0; the AC-08 `grep` checks pass (AC-08)
      Evidence: the AC-08 written check: `grep -c` of each D2 attribute name in backticks finds every one of the nine organization attributes in website/docs/r/organization.html.markdown and spec/resources/tfe_organization.md, the five project attributes in project.html.markdown and tfe_project.md, and the three workspace attributes in workspace.html.markdown and tfe_workspace.md (none was present before, the pages only listed TFE attributes); `grep -n '5.130.0' README.md` finds the compatibility line (README.md:59). Each entry gives the reset value and says leaving the attribute out keeps the server value; no en or em dash was added.
- [x] T11 acceptance run - every acceptance test above on a slot behind a TLS terminator, with `STACKWEAVER_ACC_MEMBER_TOKEN` set; all pass, and the command, Stackweaver commit and result are recorded under each criterion (AC-01 to AC-07)
      Evidence: `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `428a222` against slot 11 (Stackweaver `f55ab24b2`, TLS terminator on localhost:9411, `STACKWEAVER_ACC_MEMBER_TOKEN` set) on 2026-12-09: 10 passed, 0 failed, 0 skipped, the member subtest included; recorded under AC-01 to AC-07.

## Open Questions

None.

## Deferred

- D-01: On a refused native PATCH after a project create, save the planned value for each configured native setting and a known value (read back, or null) for each unconfigured one, and unit-test an unconfigured setting; implementation follow-up. From: R-3 F-01, deferred at acceptance. Verdict: drop, the merged project create keeps each configured setting's planned value and reads back the unconfigured ones on a refused native PATCH, and TestProjectCreateNativeRefusedWarns checks both.
- D-02: The AC-07 organization update test counts only PATCH requests (one native PATCH, no go-tfe PATCH), not the reads after update; implementation follow-up. From: R-3 F-02, deferred at acceptance. Verdict: drop, TestOrganizationNativeOnlyUpdateSendsNoGoTFEPatch counts PATCH requests only: no go-tfe PATCH and one native PATCH of run-timeout.
- D-03: Add a workspace case to AC-07: a refused native PATCH after a workspace create gives a warning, no taint and an in-place update on the next apply; implementation follow-up. From: R-3 F-03, deferred at acceptance. Verdict: drop, TestWorkspaceCreateNativeRefusedWarns covers the workspace create refusal with a warning and no error.
- D-04: A reset to `""` plans as an in-place update known after apply; the update takes `""` from the raw configuration when it builds the changed set; implementation follow-up. From: R-3 F-04, deferred at acceptance. Verdict: drop, TestOrganizationConfiguredEmptyPlansUpdate and TestWorkspaceConfiguredEmptyPlansUpdate plan a reset to "" as an in-place update and send "" from the raw configuration.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-08 | R-1 | spec | `3ba83d7` | claude-opus-5-5 | procedural | 2 blocking, 6 should-fix, 1 nit; revised |
| 2026-12-08 | R-2 | spec | `e64ac1a` | claude-opus-5-5 | procedural | 2 blocking, 1 should-fix, 1 nit; convergence trigger, proportionality question to the owner |
| 2026-12-08 | R-3 | spec | `216ecc6` | claude-opus-5-5 | procedural | 0 blocking, 3 should-fix, 1 nit; last agreed round, findings sent to the owner |
| 2026-12-09 | R-3 | spec | `216ecc6` | n/a | n/a | accepted by owner |
| 2026-12-09 | R-4 | implementation | `26ed991` | claude-opus-5-5 | procedural | 8 of 8 criteria met, 1 should-fix finding |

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

### R-2

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D2 (Reset value column and the line "Every attribute is Optional and Computed with no default"); Design D3; Owner summary; Acceptance Criteria AC-01, AC-03, AC-06; Test Plan rows AC-01, AC-03, AC-06
EVIDENCE: D2 makes every attribute plain Optional and Computed and gives `""` as the reset value for `default_terraform_version`, `tofu_run_image_id`, `ansible_run_image_id`, `identity_binding_id` and `ansible_adhoc_modules` on the organization, and for `run_image_id` and `identity_binding_id` on the workspace. Both resources are SDKv2: `resource_tfe_organization.go:17` and `resource_tfe_workspace.go` import `terraform-plugin-sdk/v2/helper/schema`, with `go.mod:19` at sdk v2.41.1. In SDKv2, `(*Schema).finalizeDiff` (`helper/schema/schema.go:582-592` in v2.40.1, the copy in the module cache) drops the diff for a Computed attribute when "d.Old != \"\" && d.New == \"\"" unless the diff was customized, logging "Interpreting the empty string as \"unset\" to align with legacy behavior". A configured `""` over a non-empty state value therefore plans no change, and no PATCH is ever sent. That makes the reset step of AC-01 and AC-03, and the clear in AC-06 (`default_terraform_version = ""` sent as JSON null, D3), impossible to meet with the schema D2 specifies. The integer and bool resets (`0`, `false`) are not affected, and neither is the framework `stackweaver_project`. The organization has no CustomizeDiff today; the workspace has one (`resource_tfe_workspace.go:50`). This does not reopen the owner decision in D3. It is the mechanism that decision needs.
PROPOSAL: State in D1 or D2 that the SDKv2 organization and workspace use a CustomizeDiff. When the raw configuration (`d.GetRawConfig()`) holds a known `""` for one of these attributes and state is non-empty, it calls `SetNew("")`, so the plan shows the reset. Add a unit or acceptance step showing that `""` over a set value plans an in-place update.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Acceptance Criteria AC-07; Test Plan row AC-07; Design D1 ("Each resource keeps its go-tfe calls")
EVIDENCE: AC-07 requires that "the next apply with a permitted value sends only the native PATCH", and its acceptance proof creates an organization. `resourceTFEOrganizationUpdate` (`resource_tfe_organization.go:201-289`) builds `OrganizationUpdateOptions` and calls `config.Client.Organizations.Update` on every update with no HasChange guard. D1 keeps that call ("Each resource keeps its go-tfe calls"), so an implementation that follows D1 sends a go-tfe PATCH and then the native PATCH, and fails AC-07. The acceptance test also names no way to observe which requests an apply against a live slot sent.
PROPOSAL: Either state in D1 that the organization update skips the go-tfe call when no TFE attribute changed, keeping its bytes unchanged when it is sent, and prove "only the native PATCH" in the `httptest` unit test; or reword AC-07 so the retry applies the native setting, and drop "sends only the native PATCH" from the acceptance step.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D1 (create failure path); Owner summary ("A failed native request after a create never taints the new object"); Acceptance Criteria AC-07; Test Plan row AC-07
EVIDENCE: D1 says that after a failed native PATCH the create "reads the native attributes back from the server, saves that state, and returns the API's error as a warning". `stackweaver_project` is a plugin-framework resource (`resource_tfe_project.go` imports `terraform-plugin-framework/resource`). For a configured Optional and Computed attribute, the planned value is the configured value. A framework create that saves a different value fails Terraform core's "Provider produced inconsistent result after apply" check, which is an error, and an error on create taints the object. That is the exact outcome D1 promises to avoid. SDKv2 resources get a logged warning for the same inconsistency under the legacy type system, so the organization and workspace are not affected. AC-07 and its proofs exercise only the organization, so the project path is never proven. A plausible trigger is a project created with a run image or binding id that levelrefs refuses (`levelrefs.go:43-85`).
PROPOSAL: For the framework project, specify that a failed native PATCH on create keeps the planned native values in state with the warning, so the next plan's refresh shows the drift and retries. Alternatively, specify read-back only for the SDKv2 resources. Add an AC-07 unit or acceptance step for the project.

FINDING: F-04
KIND: judgement
SEVERITY: nit
WHERE: Design D1
EVIDENCE: D1 returns "the API's error as a warning diagnostic" from create. The organization and workspace wire the legacy `Create: resourceTFEOrganizationCreate` and `Create: resourceTFEWorkspaceCreate` (`resource_tfe_workspace.go:33`). Those signatures return a plain `error` and cannot carry a warning diagnostic.
PROPOSAL: Say in D1 that the two SDKv2 resources switch their create to `CreateContext` returning `diag.Diagnostics`, inside the marked seam.

### R-3

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Design D1 (framework project bullet: "The framework project saves the planned native values"); Test Plan row AC-07 ("the project's create in the same situation returns a warning and saves the planned native values")
EVIDENCE: This traces to the R-2 F-03 change. On a create, every Optional and Computed native attribute the configuration leaves out is unknown in the plan. The AC-07 project acceptance step is an example: it sets only `tofu_run_image_id`, so `tofu_version`, `run_timeout`, `ansible_run_image_id` and `identity_binding_id` are planned unknown. terraform-plugin-framework v1.19.0 does not turn unknowns into nulls after Create: `internal/fwserver/server_createresource.go` passes `createResp.State` through with only semantic-equality and write-only transforms. Terraform core rejects an apply result that still holds unknown values ("Provider returned invalid result object after apply") as an error, and an error on create taints the object. That is the outcome D1 is written to avoid. An implementer who follows "saves the planned native values" literally builds that taint. The project acceptance step would catch it, so the criterion can still be proven.
PROPOSAL: Say that on a failed native PATCH the project saves the planned value for each configured native attribute, and a known value (read back from the server, or null) for each attribute that is unknown in the plan. Have the project unit test include an unconfigured native attribute.

FINDING: F-02
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-07 ("sends only the native PATCH"); Test Plan row AC-07 ("an organization update whose plan changes only `run_timeout` sends one request, the native PATCH, and no go-tfe PATCH")
EVIDENCE: Added by the R-2 F-02 revision. `resourceTFEOrganizationUpdate` ends with `return resourceTFEOrganizationRead(d, meta)` (`internal/provider/resource_tfe_organization.go:286-289`). That makes a go-tfe GET, and under D1 also a native GET of `/organizations/<name>`. A correct implementation that keeps the read after update therefore sends three requests to the `httptest` server. Read literally, "sends one request" fails that implementation. An implementer who wants the test to pass that way would drop the post-update read. Read more loosely, the test counts only PATCHes. Two implementers would write different tests, and one of them would change the read behavior.
PROPOSAL: Say "sends one PATCH, the native PATCH, and no go-tfe PATCH; reads are not counted", and word AC-07 the same way ("sends no go-tfe PATCH").

FINDING: F-03
KIND: judgement
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-07; Test Plan row AC-07; Design D1 (SDKv2 bullet "The SDKv2 organization and workspace read the native attributes back")
EVIDENCE: The revision narrowed AC-07 to "an untainted organization or project". D1 still promises the same no-taint create path for the workspace, which is rewired to `CreateContext` (`resource_tfe_workspace.go:33` uses the legacy `Create` today). No criterion or proof covers the workspace path. A workspace created with a `run_image_id` of the wrong kind or an identity binding `levelrefs.go:43-85` refuses is as plausible a trigger as the project case. A workspace create that returns an error, or saves state that fails core's checks, would pass every listed proof and be tainted and replaced on the next apply.
PROPOSAL: Extend AC-07 to the workspace and add a unit test, or an acceptance step, that shows a refused native PATCH after a workspace create gives a warning, no taint, and an in-place update on the next apply.

FINDING: F-04
KIND: factual
SEVERITY: nit
WHERE: Design D2 (CustomizeDiff paragraph: "calls `SetNew(\"\")`, so the plan shows the reset as an in-place update"); Design D1 ("planned value differs from state"); Test Plan row AC-01 (CustomizeDiff unit test)
EVIDENCE: In terraform-plugin-sdk v2.40.1, `(*Schema).finalizeDiff` sets `d.NewComputed = true` when "s.Computed && !d.NewRemoved && d.New == \"\"" (`helper/schema/schema.go:561-564`) before its `customized` check. A `SetNew("")` on these Computed strings therefore keeps the diff, but the planned value is unknown ("known after apply"), not `""`. The reset still plans an in-place update and applies. However, a unit test that asserts a planned `New == ""`, or an update that builds `changed` by comparing a known planned value with state, would not see what D2 implies.
PROPOSAL: Say that the reset plans as an in-place update with the value known after apply. Say that the update takes the `""` from the raw configuration when it builds `changed`.

### R-4

CRITERION: AC-01 Each organization setting in Scope can be set, changed and imported; each with a reset value in D2 can be set back to it, and the API then reports it inheriting or at its default; removing any of them from configuration leaves the API value unchanged and plans no change.
VERDICT: met
EVIDENCE: `/home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver(Organization|Project|Workspace|TFEConfig)_' -count=1 -v` at 26ed991 against slot 11 (Stackweaver f55ab24b2), 2026-12-09: TestAccStackweaverOrganization_nativeSettings PASS (18.81s). It sets all nine settings, changes each, checks ImportStateVerify, checks that removal gives an empty plan with the API values unchanged, and checks the seven reset values through the API. Retention and the switch keep their values, which matches D2. `make test` passes, including TestOrganizationConfiguredEmptyPlansUpdate (five string resets planned as in-place updates and sent from the raw configuration) and TestOrganizationNativePatchCarriesOnlyConfiguredChanges. Limitation: the test sets the settings on an organization it adopts with an import block, not on one it creates.
CRITERION: AC-02 Each project setting in Scope can be set, changed, reset and imported, and removing it from configuration leaves the API value unchanged and plans no change.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverProject_nativeSettings PASS (10.39s). It covers set, change, ImportStateVerify, removal with ExpectEmptyPlan and the API values unchanged, and the reset to "" or 0 read through the API as "" or 0 or null. The project GET returns the five keys (slot source backend/internal/api/v2/handlers/projects.go formatProjectResponse). Unit tests TestProjectNative* pass in `make test`.
CRITERION: AC-03 Each workspace setting in Scope can be set, changed, reset and imported, and removing it from configuration leaves the API value unchanged and plans no change.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverWorkspace_nativeSettings PASS (12.51s). It covers set, change, ImportStateVerify, removal with ExpectEmptyPlan, the reset with ResourceActionUpdate and the API reading run-timeout omitted and the ids null, and a final empty plan with run_timeout = 0 while the API omits it. Unit tests TestWorkspaceRunTimeoutZeroWhenOmitted and TestWorkspaceConfiguredEmptyPlansUpdate (run_image_id, identity_binding_id) pass.
CRITERION: AC-04 A configuration written for Terraform Enterprise, using `tfe_organization`, `tfe_project` and `tfe_workspace` with none of the native settings, applies against an organization, project and workspace whose native settings were set through the API, plans no change, and leaves the settings as they were; go-tfe's requests are unchanged by the feature.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverTFEConfig_noNativeDrift PASS (7.97s). It sets the native settings through the API on an organization (eight settings), a project (four) and a workspace (run-timeout, run-image-id), applies a tfe_* configuration, then gets ExpectEmptyPlan and finds the API values unchanged after both steps. `go test ./internal/provider/ -run TestLevelSettings -v`: TestLevelSettingsGoTFERequestsMatchGolden/organization, /project and /workspace PASS. The goldens were committed in 4e21cc5 and are unchanged since. `git diff --stat 2238b26 4e21cc5` over the three resource files is empty, so the goldens come from the resources before the change. Limitation: the workspace part of the acceptance test does not set identity-binding-id through the API, so that one key is covered only by the shared mechanism.
CRITERION: AC-05 The stored VCS credential switch reads false on a new organization; a caller who may not manage the organization gets "You do not have permission to update this organization"; a `cache_size_limit` above the deployment ceiling without a platform administrator token gets the cache limit sentence of D2.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverOrganization_storedVCSCredentials PASS. Its first step reads false in state and in the API. The subtest member_without_manage_permission PASS (0.67s, not skipped; the wrapper sets STACKWEAVER_ACC_MEMBER_TOKEN) and asserts the diagnostic contains "You do not have permission to update this organization". TestAccStackweaverOrganization_cacheLimitCeiling PASS: an owner token with cache_size_limit = 2^62 gets ExpectError matching "cache-size-limit above the deployment's \d+ bytes is set by a platform administrator only". This matches slot source organizations.go:180.
CRITERION: AC-06 The default OpenTofu version can be set, changed and cleared back to the installation default by setting `""`, and removing it from configuration leaves it set.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverOrganization_defaultTofuVersion PASS (8.40s). It sets 1.9.0 and the workspace's effective-settings report level organization. It changes to 1.10.0. Removal gives an empty plan and the API still reads 1.10.0. Setting "" plans an update, the API reads "" and the workspace's effective tofu-version level is deployment. TestOrganizationDefaultVersionEmptySendsNull PASS in `make test` (the body carries "default-terraform-version":null).
CRITERION: AC-07 A create whose native settings the API refuses leaves an untainted organization or project with its go-tfe attributes and a warning, and the next apply with a permitted value applies the native setting with an in-place update; an organization update that changes only native settings sends only the native PATCH.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverOrganization_createNativeRefused PASS (cache_size_limit 2^62 on create: not tainted, cache_size_limit 0 in state, post-refresh plan ResourceActionUpdate, then a permitted 1048576 applies in place and the API reads it). TestAccStackweaverProject_createNativeRefused PASS (an Ansible image as tofu_run_image_id: not tainted, the API reads null, post-refresh plan Update, then the OpenTofu image applies in place). In `make test`: TestOrganizationCreateNativeRefusedWarns checks one warning naming cache_size_limit and the 403 sentence, plus state with email and read-back values. TestProjectCreateNativeRefusedWarns and TestWorkspaceCreateNativeRefusedWarns pass. TestOrganizationNativeOnlyUpdateSendsNoGoTFEPatch checks zero go-tfe PATCHes and one native PATCH of run-timeout. All PASS.
CRITERION: AC-08 Registry docs and `spec/` files describe every attribute above, and the README names Stackweaver 5.130.0 as the minimum.
VERDICT: met
EVIDENCE: At 26ed991 I ran a backticked grep for each name: all nine organization attributes are in website/docs/r/organization.html.markdown and spec/resources/tfe_organization.md, the five project attributes in project.html.markdown and tfe_project.md, and the three workspace attributes in workspace.html.markdown and tfe_workspace.md. None is missing. `grep -n '5.130.0' README.md` prints line 59, "need Stackweaver 5.130.0 or later.". I found no em or en dash in the changed docs.
FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: internal/provider/provider.go newNativeClient; internal/provider/resource_tfe_organization.go resourceTFEOrganizationCreate and resourceTFEOrganizationRead; internal/provider/resource_tfe_project.go Read; internal/provider/resource_tfe_workspace.go resourceTFEWorkspaceRead
EVIDENCE: This feature makes every read of the shared tfe_organization, tfe_project and tfe_workspace resources depend on the native client. newNativeClient builds that client as `stackweaver.NewClient(stackweaver.Config{BaseURL: "https://" + host, Token: tok})`, and NewClient falls back to `&http.Client{Timeout: 30 * time.Second}` (internal/stackweaver/client.go:99-102). That client ignores the provider's `ssl_skip_verify` argument and `TFE_SSL_SKIP_VERIFY`, which go-tfe honours (internal/client/config.go:203-235, `InsecureSkipVerify = insecure`). Consider a self-hoster with a self-signed certificate who relies on ssl_skip_verify. After upgrading, every refresh of these three resources fails, which breaks the TFE configurations AC-04 is meant to protect. A new organization is worse. The go-tfe create succeeds, then `resourceTFEOrganizationRead`, called at the end of create, fails in organizationNativeRead even when no native setting is configured. Create returns an error, Terraform taints the organization, and the next apply plans to replace it. That destroys whatever it holds, and the API reserves the deleted name (D1). The acceptance wrapper uses SSL_CERT_DIR, so the slot run cannot show this.
PROPOSAL: Build the native client's transport with the same TLS settings as go-tfe, honouring ssl_skip_verify and TFE_SSL_SKIP_VERIFY, for example by passing go-tfe's configured HTTP client through Config.HTTPClient. Add a unit test that runs an organization create and read against an httptest TLS server with ssl_skip_verify set.
