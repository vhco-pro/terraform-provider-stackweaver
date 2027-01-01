<!--
Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0
This is the spec matrix INDEX for terraform-provider-stackweaver. It is generated/maintained by the
`/provider-fork spec` pass and reviewed before any implementation. Per-resource formal specs live in
sibling files (spec/<name>.md); this file classifies the surface and records the client-fork verdict.
-->
# terraform-provider-stackweaver - spec matrix

Spec-first index of the provider surface. Every row is classified by **client approach**; the tally
of that column is the objective answer to "do we need to fork `go-tfe`?". Per-resource formal specs
(schema, wire contract, acceptance criteria) live in `spec/resources/<name>.md`, `spec/data-sources/<name>.md` and
`spec/ephemeral-resources/<name>.md`. Nothing is implemented until
the spec is reviewed and approved.

- **Baseline:** upstream `terraform-provider-tfe` **v0.79.0** (the tracked watermark, and the latest
  upstream release as of 2026-08-05).
- **Repository strategy - clean split, not a mirror.** The repo has **its own git history** (a single
  initial commit at the v0.79.0 baseline), so it is a first-class Stackweaver provider rather than "a
  copy of the tfe provider with HashiCorp's history". `upstream` is a **fetch-only** remote; upstream
  changes are synced by **targeted diff of the supported files between release tags**, applied as
  native commits - **not** git merge. This is viable because our backport was always agent-driven
  per-file diff (not merge), and upstream churn is dominated by new resources we `drop` - the few
  changes to our supported resources are usually small/additive. MPL headers + this notice preserve
  attribution independent of git history.
- **Naming:** native `stackweaver_*` with `tfe_*` aliases (drop-in migration).
- **Derived from:** the compat matrix `docs/internal/tfe-compatibility/README.md` and its per-resource
  detail docs (the private source of divergence facts).

## Client-fork verdict

**No `go-tfe` fork. No wrappers. Dependency-only.** Of the 39 implemented resources, only 5 carry a
wire divergence, and **every one is value-level, not struct-shape** - stock `go-tfe` structs parse
them unchanged (bare-UUID ids that round-trip, email-as-id, an omitted optional relation, empty
metadata fields). None require a patched `go-tfe` call, so the `go-tfe + wrapper` count is **0**. Each
divergence is captured as a documented usage/migration note in its per-resource spec, not client code.

| Client approach | Resources | Data sources |
|---|---|---|
| `go-tfe (clean)` | 39 (5 with a documented value-level divergence note) | 22 (3 with a note) |
| `go-tfe + wrapper` | **0** | **0** |
| `native client` | 22 (the Stackweaver-native Ansible/AWX, runner, platform and Git credential surface), plus 1 ephemeral resource | 21 |

This verdict is provisional on each per-resource spec confirming its wire contract; the signal (0
struct-shape divergences across 39 resources) is overwhelming, but each `spec/<name>.md` re-checks it.

> **Counting note:** the compat matrix Quick-Status header says 37 implemented resources and its OIDC
> rollup row says 2, but the detailed per-family tables mark all **4** OIDC configs implemented - so
> the true count is **39**. This spec uses 39. `State Locking` is an implemented API surface, not a
> `tfe_*` resource, and is excluded.

## v0.1 scope

All 39 implemented resources + 22 implemented data sources. Partial/blocked rows (below) wait on their
backing API and are **not** in v0.1.

## Resources (39 - all `origin: forked`, `backing_api: implemented`, `client: go-tfe (clean)`)

| Resource (`tfe_*`) | Family | Wire divergence (→ documented note) | Status |
|---|---|---|---|
| `tfe_organization_membership` | Organizations | none | spec'd |
| `tfe_organization_default_settings` | Organizations | none | spec'd |
| `tfe_workspace` | Workspaces | none; `execution-mode: remote` clears the pool, and a pool without `agent` mode fails at plan ([spec](./resources/tfe_workspace.md)) | spec'd |
| `tfe_workspace_settings` | Workspaces | none | spec'd |
| `tfe_team` | Teams | none (wire); **backing caveat** - `sso_team_id` + some org-access booleans accepted-but-not-enforced (see spec) | spec'd |
| `tfe_team_access` | Teams | none | spec'd |
| `tfe_team_project_access` | Teams | none | spec'd |
| `tfe_team_organization_member` | Teams | none | spec'd |
| `tfe_team_organization_members` | Teams | none | spec'd |
| `tfe_team_members` | Teams | **YES** - users relationship carries **email as `id`** (not username); `usernames` resolved by email | spec'd |
| `tfe_team_token` | Teams/Tokens | none (descriptioned BETA path out of scope) | spec'd |
| `tfe_team_notification_configuration` | Notifications | none | spec'd |
| `tfe_project` | Projects | none | spec'd |
| `tfe_project_settings` | Projects | none | spec'd |
| `tfe_variable` | Variables | none | spec'd |
| `tfe_variable_set` | Variables | none | spec'd |
| `tfe_workspace_variable_set` | Variables | none | spec'd |
| `tfe_project_variable_set` | Variables | **YES** - returns **bare UUID** project ids (not `prj-`), round-tripped verbatim; rejects attaching a project-owned set | spec'd |
| `tfe_run_trigger` | Runs | none | spec'd |
| `tfe_workspace_run` | Runs | The native client sends non-default `target_addrs`, `replace_addrs`, `refresh`, `refresh_only` and sensitive `variables` using the `go-tfe` `RunCreateOptions` document type ([spec](./resources/tfe_workspace_run.md)) | spec'd |
| `tfe_agent_pool` | Agent Pools | none for go-tfe; five native settings travel in a second, native request ([spec](./resources/tfe_agent_pool.md)) | spec'd |
| `tfe_agent_pool_allowed_workspaces` | Agent Pools | none; go-tfe's typed `data` array meets the agent pool policy rules ([spec](./resources/tfe_agent_pool_allowed_workspaces.md)) | spec'd |
| `tfe_agent_pool_allowed_projects` | Agent Pools | none; go-tfe's typed `data` array meets the agent pool policy rules ([spec](./resources/tfe_agent_pool_allowed_projects.md)) | spec'd |
| `tfe_agent_pool_excluded_workspaces` | Agent Pools | none; go-tfe's typed `data` array meets the agent pool policy rules ([spec](./resources/tfe_agent_pool_excluded_workspaces.md)) | spec'd |
| `tfe_agent_token` | Agent Pools/Tokens | **YES** - `created-by` relation omitted (provider Read consumes `description` only) | spec'd |
| `tfe_azure_oidc_configuration` | OIDC | none | spec'd |
| `tfe_aws_oidc_configuration` | OIDC | none (token-from-file is runtime, not wire) | spec'd |
| `tfe_gcp_oidc_configuration` | OIDC | none (runtime delta only) | spec'd |
| `tfe_vault_oidc_configuration` | OIDC | none (wire field is `role`, matches go-tfe) | spec'd |
| `tfe_registry_provider` | Registry | **YES** - `registry-provider-versions` / `tag-bindings` relations omitted; v1 install returns package-metadata JSON, not a 302 | spec'd |
| `tfe_registry_gpg_key` | Registry | **YES** - `source` / `source-url` / `trust-signature` returned empty/default | spec'd |
| `tfe_organization_run_task` | Run Tasks | none (always-emitted `global-configuration` matches a go-tfe decode quirk) | spec'd |
| `tfe_organization_run_task_global_settings` | Run Tasks | none | spec'd |
| `tfe_workspace_run_task` | Run Tasks | none (`stage`+`stages` both emitted, wire-compat) | spec'd |
| `tfe_notification_configuration` | Notifications | none (email delivery deferred is behavioral, bytes round-trip) | spec'd |
| `tfe_project_notification_configuration` | Notifications | none | spec'd |
| `tfe_organization_token` | Tokens | none | spec'd |
| `tfe_audit_trail_token` | Tokens | none (`?token=audit-trails` is TFE's own dispatch) | spec'd |
| `tfe_terraform_version` | Versions | none (`deprecated-reason` nil-handling matches go-tfe `*string,omitempty`) | spec'd |

## Data sources (22 - `client: go-tfe (clean)`)

| Data source (`tfe_*`) | Wire divergence (→ note) | Status |
|---|---|---|
| `tfe_organization_members` | none | spec'd |
| `tfe_organization_membership` | none | spec'd |
| `tfe_current_user` | **YES** - `is_service_account` always `false` (no service-account kind yet); Stackweaver adds the platform role `is_site_admin`, `platform_admin_declared` and `can_create_organizations` | spec'd |
| `tfe_workspace` | none for the upstream read; `auto_apply_policy` and `plan_expiry_hours` read natively ([spec](./data-sources/tfe_workspace.md)) | spec'd |
| `tfe_workspace_ids` | **YES** - `tag_names`/`exclude_tags` match on effective-tag **key** (any value) | spec'd |
| `tfe_project` | none | spec'd |
| `tfe_projects` | none | spec'd |
| `tfe_team` | **YES** - SCIM attrs (`scim_*`) not populated (Zitadel concern) | spec'd |
| `tfe_teams` | none | spec'd |
| `tfe_team_access` | none | spec'd |
| `tfe_team_project_access` | none | spec'd |
| `tfe_variable_set` | none | spec'd |
| `tfe_variables` | none | spec'd |
| `tfe_outputs` | none | spec'd |
| `tfe_agent_pool` | none for the upstream read; native settings and queue depth read natively ([spec](./data-sources/tfe_agent_pool.md)) | spec'd |
| `tfe_organization_run_task` | none | spec'd |
| `tfe_organization_run_task_global_settings` | none | spec'd |
| `tfe_workspace_run_task` | none | spec'd |
| `tfe_registry_provider` | none | spec'd |
| `tfe_registry_gpg_key` | none | spec'd |
| `tfe_registry_providers` | none | spec'd |
| `tfe_registry_gpg_keys` | none | spec'd |

## Added after v0.1 (backing API completed later)

The organization family was blocked in v0.1: its list response was not JSON:API and about ten
settings were hardcoded. The Stackweaver API closed both on 2026-08-26 (monorepo #709) and proved the
surface end to end with the stock provider, so these are now spec'd from the same forked code. Each
passed its acceptance fixture (`test/fixtures/organization/run.sh`) against the dev stack.

`tfe_ssh_key` was stripped in v0.1 because Stackweaver had no `ssh-keys` API. Stackweaver now serves it
over the `ssh-key` kind of organization Git credentials, with workspace assignment through
`tfe_workspace.ssh_key_id`, so the forked resource and data source are registered again. Both passed
their acceptance fixture (`test/fixtures/tfe_ssh_key/run.sh`) against a worktree slot.

| Name | Kind | Wire divergence (→ spec) | Status |
|---|---|---|---|
| `tfe_organization` | resource | none on the wire; declined attributes echoed null/empty/false, user token required to create ([spec](./resources/tfe_organization.md)) | implemented (v0.3.0) |
| `tfe_organization` | data source | none; `two_factor_conformant` always false ([spec](./data-sources/tfe_organization.md)) | implemented (v0.3.0) |
| `tfe_organizations` | data source | none; `admin = true` needs a platform administrator token ([spec](./data-sources/tfe_organizations.md)) | implemented (v0.3.0) |
| `tfe_ssh_key` | resource | none on the wire; a value that is not an unencrypted private key is refused with 422; import by id or `<organization>/<id>` and an in-place rename with the provider's organization are Stackweaver deltas ([spec](./resources/tfe_ssh_key.md)) | implemented |
| `tfe_ssh_key` | data source | none ([spec](./data-sources/tfe_ssh_key.md)) | implemented |

## Native endpoints on JSON:API documents (v0.4.0)

Stackweaver 5.97.0 (monorepo #858) moved every native endpoint that still took or returned plain
JSON onto JSON:API documents and refuses a plain body on them. v0.4.0 moves the native client to
match: `stackweaver_ansible_schedule`, `stackweaver_ansible_notification_template`,
`stackweaver_ansible_notification_attachment` and `stackweaver_ansible_job_template_credential` send
and read documents, and `stackweaver_vcs_repositories`, `stackweaver_vcs_repository_branches`,
`stackweaver_vcs_yaml_files` and `stackweaver_ansible_vcs_playbook_files` read typed resources. Each
spec's envelope section describes the shape. v0.4.0 therefore needs Stackweaver 5.97.0 or later,
and v0.3.0 and earlier do not work with those resources against it. All eight passed an apply,
update, refresh and destroy procedure against a 5.97.0 server.

## Partial / blocked (NOT in v0.1 - backing API not fully green)

| Resource | Backing API | Wire divergence | Disposition |
|---|---|---|---|
| `tfe_team_member` | partial | YES - identifies member by org-membership id, not username | `blocked` |
| `tfe_registry_module` | partial (internal registry only) | none | `later` - CRUD-shippable, scope TBD |
| `tfe_github_app_installation` | partial (UI flow) | YES - different API surface (`/github-app/...`), constructed/omitted urls | `blocked` - likely stays a divergence |
| State Versions API (surface) | partial | YES - workspace-scoped only, `state_data` create body, `commit_hash` snake_case | not a `tfe_*` resource |

## Spec review notes (from the Phase 1 fan-out)

Surfaced while writing the per-resource specs; worth an eyeball before `implement`:

- **`tfe_team` backing caveat.** Wire shape is clean, but `sso_team_id` and the
  `manage_teams` / `manage_organization_access` / `access_secret_teams` org-access booleans are
  accepted-but-not-enforced by the backend (its spec is `backing_api: partial`). It still ships in
  v0.1 (CRUD + the enforced fields work); the unenforced fields are documented, not silently passed.
- **Two notification resources** (`tfe_notification_configuration`,
  `tfe_project_notification_configuration`) round-trip all bytes, but email delivery /
  `email_user_ids` / `delivery_responses` are behavioral deferrals (not wire divergences) - noted in
  their specs.
- **Cosmetic:** a few data-source specs set `compat_doc: n/a` (the sub-agent looked for the compat
  tree inside the provider repo rather than the monorepo). Source of record for those is the spec
  itself; harmless, normalize opportunistically.

## Native surface (`origin: native`, `client: native-client`)

Stackweaver-only resources with **no** TFE equivalent - mostly a full AWX-style Ansible subsystem plus
runner/VCS observability and platform administration. **Spec'd (22 resources + 21 data sources + 1 ephemeral resource); 3 workflow resources DEFERRED (engine unused/unverified) → 19 native resources in build scope.** Unlike the forked resources
these are real codegen against a new `internal/stackweaver` client. Built after the forked v0.1 waves
(they depend on the native client existing). See `plan/tasks.md` for the native waves.

**Envelope (VERIFY before implement):** the platform contract is JSON:API and most native endpoints
conform (`data.attributes`). The sub-agent envelope assessments proved **unreliable** - notifications
were mis-flagged as plain-JSON but are actually JSON:API (`type: ansible-notification-templates`,
`attributes`). So each spec's wire-contract envelope is **provisional** and must be re-verified per
endpoint at implement time. Confirmed genuine deviations from strict JSON:API:
- `ansible_config` returns `{data:{type, config_content}}` with attributes **flat** (not under
  `data.attributes`) - a real inconsistency worth normalizing (tracked in monorepo issue #608). Non-blocking for the provider.
- The **list/discovery helper** endpoints (VCS repositories/branches/yaml-files, playbook-file
  discovery, collections, adhoc-modules) return `{data:[...]}` of ad-hoc objects (repo names, file
  paths), not typed resources - fine as read-only data-source helpers (they back the UI pickers).

The native client handles both shapes, but the envelope column across the native specs needs a clean
per-endpoint audit before native implement (it must be right - fixtures depend on it). Both
deviations are gone as of Stackweaver 5.97.0, which answers typed resources on every native
endpoint; see the v0.4.0 section above.

### Native resources (23)

| Resource | Family | Notes / backing caveats |
|---|---|---|
| `stackweaver_ansible_playbook` | ansible | VCS-backed source pointer + `sync` action |
| `stackweaver_ansible_inventory` | ansible | static/dynamic/vcs/constructed; `type` ForceNew |
| `stackweaver_ansible_host` | ansible | static-inventory member; `source_id` computed |
| `stackweaver_ansible_group` | ansible | nested groups via `parent_id` |
| `stackweaver_ansible_inventory_source` | ansible | dynamic source; `source_type` immutable (update gap) |
| `stackweaver_ansible_credential` | ansible | 8 built-in types and `custom`; secrets are sensitive: Terraform keeps them (the registry `password` included, `ssh_passphrase` and `secret_inputs` excepted) in state, and credential responses omit them, so only 5 `has_*` echoes read back; `vault_id` labels a `vault` credential and forces a new one when it changes |
| `stackweaver_ansible_credential_type` | ansible | custom credential type in the format of AWX; `inputs` and `injectors` are JSON objects; import by `<organization>/<id>` ([spec](./resources/stackweaver_ansible_credential_type.md)) |
| `stackweaver_ansible_config` | ansible | PUT-upsert singleton per org/project scope; workspace scope has no route |
| `stackweaver_ansible_job_template` | ansible | central AWX template; create/update asymmetries; `galaxy_requirements` not wired (API gap) |
| `stackweaver_ansible_job_template_variable` | ansible | template-scoped var; sensitive write-only; no single-row GET |
| `stackweaver_ansible_job_template_credential` | ansible | attach link (create/delete); synthesized composite id |
| `stackweaver_ansible_workflow` | ansible | **DEFERRED** - workflow engine unused/unverified (not built) |
| `stackweaver_ansible_workflow_node` | ansible | **DEFERRED** - with the workflow engine |
| `stackweaver_ansible_workflow_edge` | ansible | **DEFERRED** - with the workflow engine |
| `stackweaver_ansible_schedule` | ansible | cron; 5 target types (`job_template`, `inventory_source`, `playbook_sync`, `workflow`, `inventory_sync`); organization from the provider |
| `stackweaver_ansible_notification_template` | ansible | webhook/email/teams; write-only `secret`; **no GET-by-id** → Read = list+filter |
| `stackweaver_ansible_notification_attachment` | ansible | attach link (create/delete) |
| `stackweaver_platform_admin` | platform | grants and revokes the platform administrator role by email; a declared administrator fails at plan; needs a platform administrator token ([spec](./resources/stackweaver_platform_admin.md)) |
| `stackweaver_admin_organization_settings` | platform | manages organization settings (`registry_storage_limit` and `storage_quota`) as a platform administrator without organization membership; manages an attribute only while set in configuration ([spec](./resources/stackweaver_admin_organization_settings.md)) |
| `stackweaver_ansible_job` | ansible | **trigger** (mirrors `tfe_workspace_run`); `backing_api: partial` - `LaunchFromTemplate` accepts only `extra_vars` today, so limit/tags/inventory overrides need a small backend extension (route to `/tfe-compat`); computed `placement` record, with `queue_reason` only inside it |
| `stackweaver_identity_binding` | runners | ServiceAccount and workload identity of a customer pool; import by id ([spec](./resources/stackweaver_identity_binding.md)) |
| `stackweaver_pull_secret` | runners | registry Secret of a customer pool; import by id ([spec](./resources/stackweaver_pull_secret.md)) |
| `stackweaver_run_image` | runners | organization run image; `kind` ForceNew; import by `<organization>/<id>` ([spec](./resources/stackweaver_run_image.md)) |
| `stackweaver_git_credential` | vcs | private Git module credential (`github-app`, `https-token`, `ssh-key`); `kind` ForceNew; write-only `token` and `private_key`; grants as `global`, `workspace_ids`, `project_ids`; import by id ([spec](./resources/stackweaver_git_credential.md)) |
| `stackweaver_vcs_connection` | vcs | Generic Git connection (`vcs_provider = "git"`): `token`, `ssh_key` or `none`; write-only credential with `credential_version`; `generate_key`; import by organization and id ([spec](./resources/stackweaver_vcs_connection.md)) |
| `stackweaver_vcs_connection_scope` | vcs | project scope of one VCS connection (`organization_scoped`, `project_ids`) via `PATCH /vcs-connections/:id`; destroy restores organization scope; import by connection id ([spec](./resources/stackweaver_vcs_connection_scope.md)) |
| `stackweaver_workspace_preparation` | workspaces | generator tool of one workspace (`tool`, `directory`, `command`, `run_image_id`) via `PATCH /workspaces/:id/preparation`; destroy sends an empty tool; a workspace without a tool leaves the state; import by workspace id ([spec](./resources/stackweaver_workspace_preparation.md)) |

### Native data sources (21)

| Data source | Notes |
|---|---|
| `stackweaver_runners` | self-hosted runner fleet + stats (runners self-register → no resource) |
| `stackweaver_vcs_repositories` / `_repository_branches` / `_yaml_files` | VCS browse/discovery (`_yaml_files` folds in inventory-files via `file_type`) |
| `stackweaver_ansible_vcs_playbook_files` | playbook discovery in a repo |
| `stackweaver_ansible_inventory` | one inventory by id, with `sync_schedulable` ([spec](./data-sources/stackweaver_ansible_inventory.md)) |
| `stackweaver_ansible_inventory_syncs` | inventory sync history |
| `stackweaver_ansible_workflow_job` | one run of a workflow with its steps and the names of the values each was given ([spec](./data-sources/stackweaver_ansible_workflow_job.md)) |
| `stackweaver_ansible_collections` | pre-installed Galaxy collections (search is a backend stub) |
| `stackweaver_ansible_adhoc_modules` | effective org ad-hoc allowlist |
| `stackweaver_webhook_events` | VCS webhook delivery log |
| `stackweaver_platform_admins` | every platform administrator with `declared`; needs a platform administrator token ([spec](./data-sources/stackweaver_platform_admins.md)) |
| `stackweaver_platform_settings` | organization creation policy and the read-only deployment block; `mirror` null without a mirror, secrets only as `has_*` ([spec](./data-sources/stackweaver_platform_settings.md)) |
| `stackweaver_vcs_connection` | one VCS connection by `vcs_provider` and `account_name` or by `installation_id` ([spec](./data-sources/stackweaver_vcs_connection.md)) |
| `stackweaver_vcs_connection_health` | the health of one VCS connection ([spec](./data-sources/stackweaver_vcs_connection_health.md)) |
| `stackweaver_work_item` | one work item with output and placement ([spec](./data-sources/stackweaver_work_item.md)) |
| `stackweaver_work_items` | newest `limit` work items, filtered by `kind` within that window ([spec](./data-sources/stackweaver_work_items.md)) |
| `stackweaver_run_placement` | where a run's latest attempt was placed ([spec](./data-sources/stackweaver_run_placement.md)) |
| `stackweaver_identity_binding` | binding lookup by name across the organization, narrowed by `agent_pool_id` or `hosted` ([spec](./data-sources/stackweaver_identity_binding.md)) |
| `stackweaver_pull_secret` | pull Secret by id, or by name within a pool ([spec](./data-sources/stackweaver_pull_secret.md)) |
| `stackweaver_run_image` | run image by id or name within an organization ([spec](./data-sources/stackweaver_run_image.md)) |
| `stackweaver_git_credential` | Git credential by name within an organization, never its secret ([spec](./data-sources/stackweaver_git_credential.md)) |
| `stackweaver_ansible_credential_type` | custom Ansible credential type by name within an organization ([spec](./data-sources/stackweaver_ansible_credential_type.md)) |
| `stackweaver_hosted_capacity` | the organization's hosted capacity, for members ([spec](./data-sources/stackweaver_hosted_capacity.md)) |
| `stackweaver_organization_storage` | stored bytes of an organization by kind and the storage quota in effect ([spec](./data-sources/stackweaver_organization_storage.md)) |
| `stackweaver_organization_usage` | monthly execution usage and member count for an organization ([spec](./data-sources/stackweaver_organization_usage.md)) |
| `stackweaver_effective_settings` | resolved settings and their levels for a workspace, job template, inventory source or inventory ([spec](./data-sources/stackweaver_effective_settings.md)) |
| `stackweaver_registry_storage` | organization private registry storage usage and effective limit ([spec](./data-sources/stackweaver_registry_storage.md)) |
| `stackweaver_registry_provider_versions` | published versions of a registry provider with their stored sizes ([spec](./data-sources/stackweaver_registry_provider_versions.md)) |

### Native ephemeral resources (1)

| Ephemeral resource | Notes |
|---|---|
| `stackweaver_agent_pool_jit_token` | just-in-time launcher registration token; registers one launcher once, never stored in state ([spec](./ephemeral-resources/stackweaver_agent_pool_jit_token.md)) |

### Native backing gaps (route to `/tfe-compat` before those parts ship)

Model fields present but not wired in the API today:
`job_template.galaxy_requirements`; `workflow.survey_spec`; `workflow_node` nested-workflow /
inventory-sync targets; `ansible_job` non-`extra_vars` launch overrides. Each is flagged in its spec;
the resource still ships without the unwired field.

### Overlaps handled in the forked spec (not native-new)

VCS Connection → the `tfe_github_app_installation` family (its listing endpoints became the native VCS
data sources above). Runner → `tfe_agent_pool` + `tfe_agent_token` (its listing became
`stackweaver_runners`). `tfe_ssh_key` → served over the `ssh-key` kind of
`stackweaver_git_credential`, not the Ansible SSH credential (see Added after v0.1).
