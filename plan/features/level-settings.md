---
status: draft
status_description: "Being written; one owner question open."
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
limit, `""` for a run image, identity binding or version. Provider #29 asked for a different rule on
the default OpenTofu version; that choice is the one open question.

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

Pending Q1. Under the recommended option, `default_terraform_version` follows D2, and a configured
`""` is sent as JSON null, the API's clear, because the API keeps the value on `""`.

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
      default, as Q1 decides.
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
| AC-06 | Unit test: configured `""` sends `"default-terraform-version": null`. Acceptance `TestAccStackweaverOrganization_defaultTofuVersion`: set a version, change it, clear it per Q1 and read the installation default through a workspace's effective version. |
| AC-07 | Written check: each attribute in Scope appears in its `website/docs/r/` page and `spec/resources/` file (`grep` per name), and the README compatibility section names the Stackweaver version. |

## Tasks

None yet; written once the document is planned.

## Open Questions

### Q1: How should a configuration clear the organization's default OpenTofu version?

**Recommendation:** A. Clear it by setting `""`, like every other native setting, because removing the
attribute then never clears a value someone set in the UI.

| Option | You get | It costs |
| --- | --- | --- |
| **A. Set `""` to clear; leaving it out keeps the value** | One rule for every native setting; a TFE configuration that never names the attribute cannot clear a UI-set default on an unrelated update | Differs from provider #29, which asked for removal to clear; #29 is updated to match |
| **B. Removing it from configuration clears it (provider #29)** | Matches #29 as written | Any update of an organization whose configuration omits the attribute clears a default set in the UI, including every TFE configuration, because the state holds the read value |

**Why this is yours:** it changes the behaviour provider #29 records, and the two options differ in
what an existing TFE configuration does to a UI-set default.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
