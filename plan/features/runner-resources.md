---
status: draft
status_description: "Being written; not yet reviewed."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/26
goal: "An organization's agent pools, identity bindings, pull Secrets, run images, launcher registration tokens and hosted capacity can be managed and read with the provider, matching the Stackweaver API."
covers:
  - internal/stackweaver/
  - internal/provider/resource_tfe_agent_pool.go
  - internal/provider/data_source_agent_pool.go
  - internal/provider/resource_tfe_workspace.go
  - internal/provider/provider.go
  - internal/provider/provider_next.go
  - website/docs/
  - spec/
  - README.md
---

# Plan: Runner resources

The provider gains the Stackweaver runner surface: identity bindings, pull Secrets and run images as
resources and data sources, the agent pool's native settings, a just-in-time launcher registration
token, hosted capacity, and the effective-settings lookup.

## Context

### Owner summary

A customer running Ansible or OpenTofu on their own launchers configures most of the runner setup in
Stackweaver today: which identity a job pod runs as, which registry Secret a pool pulls images with,
which run image a template uses, the pool's resource limits and failed-job retention. None of it can
be managed with the provider. The client Ansible pilot runs on its own agent pools with Azure
workload identity, so it needs this surface in code.

The feature adds five native resources (`stackweaver_identity_binding`, `stackweaver_pull_secret`,
`stackweaver_run_image`, `stackweaver_hosted_capacity` and the ephemeral
`stackweaver_agent_pool_jit_token`), data sources for bindings, pull Secrets, run images, hosted
capacity and effective settings, and native settings on the existing agent pool resource and data
source. The identity binding data source looks a binding up by name across the organization, the
way the pilot's configurations refer to a binding.

The agent pool is a resource the provider shares with Terraform Enterprise configurations
(`tfe_agent_pool`). Its TFE requests stay exactly as they are. The native settings travel in a
second, native request after the TFE one, and are read with a native read, so a TFE configuration
sees no difference.

Two API changes still on a branch, the agent pool policy rules (michielvha/stackweaver#1261), shape
how the provider sends pool relationships and workspace pool assignment. The provider sends typed
entries, `[]` to clear, and the pool only with execution mode `agent`. This PR merges after #1261's
API merges and publishes.

Hosted capacity's limit and placement group are per organization and set by a platform
administrator. The API exposes them only through the hosted pool, which the TFE routes do not list.
The design gives them their own resource, which needs a platform administrator token.

Planned proof: unit tests on every request document, and acceptance tests that create, change,
import and destroy each resource against a Stackweaver worktree slot. Nothing is executed yet. One
open question remains, on the hosted capacity resource. Acceptance authorizes implementing this
document on a feature branch; merging and releasing still need the owner.

### Background

Harm: without this surface the pilot keeps its identity, registry and pool settings outside Terraform,
and a rebuilt environment has to be reconfigured by hand. The simplest alternative without
machinery is a runbook of UI steps, which the Stackweaver repository's "API first, then UI and
provider" rule rules out for capabilities an organization owns. The design follows the provider's
existing native-resource pattern (`internal/stackweaver/` services and framework resources), which
is in proportion.

Current API (Stackweaver `d3c04fd82`, origin/main on 2026-12-08), routes in
`backend/internal/api/v2/routes/routes.go:305-326`, `:966-994`:

- Identity bindings: `GET/POST /agent-pools/:id/identity-bindings`, `GET/PATCH/DELETE
  /identity-bindings/:id`, and `GET /organizations/:name/identity-bindings`, paged with at most 100
  per page (`backend/internal/api/v2/handlers/identity_bindings.go:151-155`). Attributes `name`,
  `mechanism`, `service-account`, `annotations`, `per-job-sa`, `reference`, read-only
  `declared-externally`, `external-manager`, `object-present`, and on the organization list
  `agent-pool-name`, `hosted`, `deployment-managed` (`identity_bindings.go:27-66`). Mechanisms are
  `aws-irsa`, `aws-pod-identity`, `azure-workload-identity`, `gcp-workload-identity`
  (`core/models/identity_binding.go:14-24`); validation sentences at `identity_bindings.go:322-345`;
  a duplicate name is 409; a binding whose ServiceAccount another manager declares refuses changes
  and deletion with 409 (`identity_bindings.go:494`, `:523`).
- Pull Secrets: `GET/POST /agent-pools/:id/pull-secrets`, `GET/PATCH/DELETE /pull-secrets/:id`.
  Attributes `name`, `secret-name`, `registry`, `registry-credential-id`, `reference`, read-only
  `declared-externally`, `external-manager`, `object-present` (`pull_secrets.go:26-51`). A Secret
  Stackweaver creates needs a registry credential of the pool's organization (`pull_secrets.go:148-165`);
  an externally declared Secret refuses changes and deletion with 409 (`pull_secrets.go:299`, `:331`).
- Run images: `GET/POST /organizations/:name/run-images`, `GET/PATCH/DELETE /run-images/:id`.
  Attributes `name`, `kind`, `image`, `digest`, `registry-credential-id`, `description`
  (`run_images.go:25-49`), validation at `run_images.go:132-158`, and a kind change answers 422 "a run
  image's kind cannot change; create another" (`run_images.go:275`).
- Agent pools: `PATCH /agent-pools/:id` takes the native attributes `keep-failed-jobs-for`,
  `cpu-limit`, `memory-limit`, `limits-required`, `local-readthrough`, and on hosted capacity only
  `max-concurrent-jobs` and `placement-group` (`agent_pools.go:81-97`), writable by a platform
  administrator only (`agent_pools.go:925-948`). `GET /agent-pools/:id/queue-depth` returns pending
  counts, `pending-by-engine`, `capacity`, `in-flight` and `headroom`
  (`organization_membership_types.go:196-217`). `POST /agent-pools/:id/jit-token` takes an optional
  `expires-in` up to 3600 seconds and returns `token` and `expires-at` (`agent_pools.go:709-717`,
  `:760-765`).
- Hosted capacity: `GET /organizations/:name/hosted-capacity` returns `pool-id`,
  `max-concurrent-jobs`, `placement-group`, `in-flight`, `queued`, `launchers-online`,
  `queue-reason` (`hosted_capacity.go:24-30`).
- Effective settings: `GET` on `/workspaces/:id`, `/ansible/job-templates/:id`,
  `/ansible/inventory-sources/:source_id` and `/ansible/inventories/:id` plus `/effective-settings`
  (`routes.go:477-480`); each setting is `{value, level}` (`effective_settings.go:26-41`).
- Agent pool policy (michielvha/stackweaver#1261, branch `feat/agent-pool-policy-consistency` at
  `0da7f8173`, spec `docs/internal/plans/infrastructure/runners/agent-pool-policy-consistency.md`):
  `allowed-workspaces`, `allowed-projects` and `excluded-workspaces` must carry a `data` array of
  typed entries, `[]` clears a set and an omitted relationship keeps it; anything else is 422.
  Workspace updates: `execution-mode: remote` clears `agent-pool-id`; a non-empty `agent-pool-id`
  with a mode other than `agent` is 422 "agent-pool-id needs execution-mode agent".

Current provider (`2238b26`): none of these native resources or data sources is registered
(`grep -c 'identity_binding\|pull_secret\|run_image\|hosted_capacity\|effective_settings\|jit_token'
internal/provider/provider*.go` prints 0); `stackweaver_agent_pool` is the forked SDKv2
`tfe_agent_pool` with only `name`, `organization` and `organization_scoped`
(`internal/provider/resource_tfe_agent_pool.go:49-66`). The ephemeral agent token shows the
framework pattern for ephemeral resources (`internal/provider/ephemeral_resource_agent_token.go`).

## Scope

In scope:

- Resources `stackweaver_identity_binding`, `stackweaver_pull_secret`, `stackweaver_run_image`,
  `stackweaver_hosted_capacity`; ephemeral resource `stackweaver_agent_pool_jit_token`.
- Data sources `stackweaver_identity_binding` (lookup by organization and name, narrowed by
  `agent_pool_id` or `hosted`), `stackweaver_pull_secret`, `stackweaver_run_image` (lookup by name),
  `stackweaver_hosted_capacity`, `stackweaver_effective_settings`.
- `stackweaver_agent_pool` (and alias `tfe_agent_pool`): native `keep_failed_jobs_for`,
  `cpu_limit`, `memory_limit`, `limits_required`, `local_readthrough`, read-only `kind`; the data
  source gains the same plus the queue depth.
- The #1261 rules on the agent pool relationship resources and the workspace pool assignment,
  proven against the #1261 API.
- Registry docs, `spec/` files and the README compatibility section.

Out of scope:

- The `registry` credential type: the Ansible parity feature
  (`plan/features/ansible-resources-api-parity.md` on `feat/ansible-runner-settings`).
- Run image and identity binding attributes on organizations, projects and workspaces: the
  settings feature that follows.
- Work items, run placement and the launcher (runner) list: the platform and discovery feature.
- Draining a launcher, an operational action, and the launcher's own deployment settings, which
  are chart configuration.

## Design

### D1. Native resources

Each resource follows the existing native pattern: an `internal/stackweaver/` service with List,
Create, Read, Update and Delete speaking JSON:API, and a framework resource. Import is by id. A
404 on read removes the resource from state. The API's 409 and 422 sentences reach the diagnostic
unchanged.

- `stackweaver_identity_binding`: `agent_pool_id` (Required, ForceNew), `name`, `mechanism`
  (validated against the four mechanisms at plan time), `service_account`, `annotations` (map of
  strings), `per_job_sa`, `reference` (Optional, Computed, default false); read-only
  `declared_externally`, `external_manager`, `object_present`.
- `stackweaver_pull_secret`: `agent_pool_id` (Required, ForceNew), `name`, `secret_name`,
  `registry`, `registry_credential_id` (Optional), `reference` (Optional, Computed, default false);
  the same read-only trio. Update sends `""` for `registry_credential_id` when it is removed.
- `stackweaver_run_image`: `organization` (Required, ForceNew), `name`, `kind` (Required, ForceNew,
  `tofu` or `ansible`), `image`, `digest` (Optional), `registry_credential_id` (Optional, `""` on
  removal), `description`.

Updates send only changed attributes. Plan-time validators cover only enumerations (mechanism,
kind); every other rule stays with the API so the two cannot drift.

### D2. Agent pool native settings

The forked SDKv2 resource keeps its go-tfe calls unchanged. In a marked Stackweaver seam, after the
go-tfe create or update succeeds, the resource sends one native `PATCH /agent-pools/:id` with only
the native attributes the configuration sets or changed, and after every read it reads the native
attributes with a native `GET /agent-pools/:id`. All five settings are Optional and Computed, so a
configuration that does not name them, a TFE configuration included, plans no change. If the native
PATCH fails after a create, the pool exists with its go-tfe attributes; the resource is saved to state
with the error, so the next apply retries only the native settings rather than creating a second
pool. `kind` is read-only. The data source adds the settings and the queue depth from
`GET /agent-pools/:id/queue-depth` as `pending_by_engine` (`tofu`, `ansible`, `any`), `capacity`,
`in_flight` and `headroom`.

### D3. Agent pool policy rules (#1261)

The relationship resources (`tfe_agent_pool_allowed_workspaces`, `_allowed_projects`,
`_excluded_workspaces`) keep go-tfe's requests. Unit tests capture the bytes go-tfe sends for a set,
a change and an empty set; if go-tfe sends anything other than a `data` array of typed entries, or
omits the relationship when clearing, the seam replaces that single call with a native PATCH sending
the same relationship as `{"data": []}`. The workspace resource keeps go-tfe's request; a test proves
that `execution_mode = "remote"` with no `agent_pool_id` applies and reads back no pool, and that a
configuration with both `remote` and a pool fails with the API's 422 sentence.

### D4. Identity binding lookup

The data source takes `organization`, `name`, and optionally `agent_pool_id` or `hosted = true`
(mutually exclusive). It reads every page of `GET /organizations/:name/identity-bindings` with
`page[size]=100`, following the pagination meta until the last page, then filters by name and the
narrowing argument. No match is an error naming the organization and name. More than one match is an
error listing each candidate's `agent-pool-name` (or "hosted") and asking for `agent_pool_id` or
`hosted`. It exposes the resource's attributes plus `hosted` and `deployment_managed`.

The pull Secret and run image data sources take an id, or a name with `agent_pool_id`
(pull Secret) or `organization` (run image), and read every page the same way.

### D5. Just-in-time registration token

`stackweaver_agent_pool_jit_token` is an ephemeral resource with `agent_pool_id` (Required) and
`expires_in` (Optional, 1 to 3600 seconds, validated at plan time), returning `token` (sensitive)
and `expires_at`. Each open mints a new token; nothing is stored in state, as with the existing
ephemeral agent token.

### D6. Hosted capacity

The data source reads `GET /organizations/:name/hosted-capacity`. The resource
`stackweaver_hosted_capacity` takes `organization` (Required, ForceNew), `max_concurrent_jobs`
(Optional, Computed, 0 or more) and `placement_group` (Optional, Computed). Create and update read
the hosted pool id from the capacity endpoint and PATCH that pool with the two attributes. Delete
removes it from state and changes nothing on the server, because hosted capacity cannot be removed.
Import is by organization name. A token without platform administration gets the API's 403 sentence.

### D7. Effective settings

The data source takes `object` (`workspace`, `job_template`, `inventory_source` or `inventory`) and
`id`, and returns `settings`, a map from the API's setting name in snake case to an object of `value`
(string; numbers in decimal, null as empty) and `level`.

### Compatibility and rollback

Everything except D3's proof works against the current API. D3's relationship and workspace rules
need the #1261 API; against an older API, go-tfe's requests behave as they do today. Rolling the
provider back drops the new resources from its schema; their objects stay on the server and the
older provider reports them as unknown resource types in state, so the release notes say to remove
them from state first.

## Acceptance Criteria

- [ ] AC-01: An identity binding can be created on a pool, changed in place, imported and
      destroyed; changing `agent_pool_id` replaces it; an unknown mechanism fails at plan.
- [ ] AC-02: A pull Secret can be created with a registry credential, changed, imported and
      destroyed, and a `reference` Secret applies without a credential.
- [ ] AC-03: A run image can be created, changed, imported and destroyed; changing `kind` replaces it.
- [ ] AC-04: An agent pool can set, change and import every native setting, and a configuration that
      names none of them, using `tfe_agent_pool`, plans no change after apply.
- [ ] AC-05: The agent pool data source returns the native settings and the queue depth.
- [ ] AC-06: Setting, changing and clearing an agent pool's allowed workspaces, allowed projects and
      excluded workspaces applies against the #1261 API, clearing leaves the set empty, and a
      workspace with execution mode `remote` reads back no pool.
- [ ] AC-07: The identity binding data source finds a binding by name; it errors on no match and on
      a match in two pools, including when the two matches are on different pages, and
      `agent_pool_id` or `hosted` resolves the ambiguity, including a customer binding named like the
      hosted one.
- [ ] AC-08: The pull Secret and run image data sources find an object by id and by name.
- [ ] AC-09: Opening the JIT token ephemeral resource returns a token that registers a launcher once,
      and nothing about it is stored in state.
- [ ] AC-10: The hosted capacity data source reads the organization's capacity; with a platform
      administrator token the resource sets and changes the limit and placement group, and without
      one the apply fails with the API's 403 sentence.
- [ ] AC-11: The effective settings data source returns each setting's value and level for each of
      the four object kinds.
- [ ] AC-12: Registry docs and `spec/` files describe every resource, data source and attribute
      above, `spec/README.md` lists the new surface, and the README names the minimum Stackweaver
      version.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests on the create and update documents. Acceptance `TestAccStackweaverIdentityBinding_basic` on a slot: create an `azure-workload-identity` binding with its client id annotation, change annotations, `ImportStateVerify`, change `agent_pool_id` and check a replacement is planned (`plancheck.ResourceActionReplace`), an `ExpectError` step with mechanism `bogus`. |
| AC-02 | Acceptance `TestAccStackweaverPullSecret_basic`: a registry credential, a Secret using it, change `registry`, import, then a `reference = true` Secret without a credential. |
| AC-03 | Acceptance `TestAccStackweaverRunImage_basic`: create an `ansible` image, change `image` and `digest`, import, change `kind` and check a replacement is planned. |
| AC-04 | Unit test: the native PATCH document carries only the native attributes and go-tfe's request is unchanged (captured with `httptest`). Acceptance `TestAccStackweaverAgentPool_nativeSettings`: set all five, change each, import; a `tfe_agent_pool` configuration without them applies, then `plancheck.ExpectEmptyPlan`. |
| AC-05 | Acceptance `TestAccStackweaverAgentPoolDataSource_native`: the data source reads the pool's settings and a queue depth with `capacity` and `headroom` present. |
| AC-06 | Unit tests capturing go-tfe's bytes for set, change and empty set on the three relationship resources. Acceptance `TestAccStackweaverAgentPoolPolicy_relationships` and `TestAccStackweaverWorkspace_remoteClearsPool` against a slot running the #1261 API: set two workspaces, change to one, clear, read through the API an empty set; a workspace moved from `agent` to `remote` reads `agent_pool_id` empty and a plan is empty. |
| AC-07 | Unit tests with an `httptest` server: two pools with the same binding name (error lists both pools), a customer binding named like the hosted one resolved by `hosted = true` and by `agent_pool_id`, and a collision split across pages 1 and 2 of 100 (both pages requested, error raised). Acceptance `TestAccStackweaverIdentityBindingDataSource_lookup`: a binding found by name on a slot. |
| AC-08 | Acceptance `TestAccStackweaverPullSecretDataSource_basic` and `TestAccStackweaverRunImageDataSource_basic`: lookup by id and by name equals the resource's attributes. |
| AC-09 | Acceptance `TestAccStackweaverAgentPoolJITToken_basic`: an `echo` resource receives the token through an ephemeral reference; a launcher started on the slot with it registers, and a second registration with the same token is refused; `terraform show -json` has no token. |
| AC-10 | Acceptance `TestAccStackweaverHostedCapacity_admin` with a platform administrator token on a slot: set `max_concurrent_jobs = 3` and a placement group, change both, read through the data source; `TestAccStackweaverHostedCapacity_forbidden` with an organization owner token expects the 403 sentence. |
| AC-11 | Acceptance `TestAccStackweaverEffectiveSettingsDataSource_kinds`: for a workspace, a job template, an inventory source and an inventory, an organization-level run timeout reads back with level `organization`. |
| AC-12 | Written check: each resource, data source and attribute named in D1 to D7 appears in its `website/docs/` page and `spec/` file (`grep` per name), `spec/README.md` lists them, and the README compatibility section names the Stackweaver version carrying #1261. |

## Tasks

None yet; written once the document is planned.

## Open Questions

### Q1: Should hosted capacity's limit and placement group be a dedicated resource?

**Recommendation:** A. A dedicated `stackweaver_hosted_capacity` resource, because the hosted pool
is not visible through the agent pool routes the existing resource uses, and it cannot be created or
deleted.

| Option | You get | It costs |
| --- | --- | --- |
| **A. Dedicated resource** | A platform administrator sets each organization's hosted limit in code, with import by organization name and a delete that leaves the server alone | One more resource than the Stackweaver provider plan names; the plan table is updated to match |
| **B. Read-only data source, as the plan says** | No new resource; the limit stays a UI and API setting | A per-organization setting the operator of the hosted offering cannot manage in code, against the "API first, then UI and provider" rule |

**Why this is yours:** it adds a public resource the Stackweaver provider plan does not list, and
it is the one setting in this feature only platform administrators manage.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
