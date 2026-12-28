---
status: complete
status_description: "Complete on feat/runner-resources: 12 of 13 criteria met in implementation review R-23, AC-02 residual #65 (owner-deferred); deferred follow-ups #57, #58, #59, #64, #65, #66; awaiting merge."
branch: feat/runner-resources
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/26
goal: "An organization's agent pools, identity bindings, pull Secrets, run images and launcher registration tokens can be managed, and its hosted capacity and effective settings read, with the provider, matching the Stackweaver API."
covers:
  - internal/stackweaver/
  - internal/provider/resource_tfe_agent_pool.go
  - internal/provider/resource_tfe_agent_pool_allowed_workspaces.go
  - internal/provider/resource_tfe_agent_pool_allowed_projects.go
  - internal/provider/resource_tfe_agent_pool_excluded_workspaces.go
  - internal/provider/agent_pool_helpers.go
  - internal/provider/native_seam.go
  - internal/provider/resource_stackweaver_identity_binding.go
  - internal/provider/resource_stackweaver_pull_secret.go
  - internal/provider/resource_stackweaver_run_image.go
  - internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token.go
  - internal/provider/data_source_stackweaver_identity_binding.go
  - internal/provider/data_source_stackweaver_pull_secret.go
  - internal/provider/data_source_stackweaver_run_image.go
  - internal/provider/data_source_stackweaver_hosted_capacity.go
  - internal/provider/data_source_stackweaver_effective_settings.go
  - internal/provider/stackweaver_trimmed_values.go
  - internal/provider/*_test.go
  - internal/provider/testdata/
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

The feature adds four native resources (`stackweaver_identity_binding`, `stackweaver_pull_secret`,
`stackweaver_run_image` and the ephemeral `stackweaver_agent_pool_jit_token`), data sources for
bindings, pull Secrets, run images, hosted capacity and effective settings, and native settings on
the existing agent pool resource and data source. The identity binding data source looks a binding
up by name across the organization, the way the pilot's configurations refer to a binding.

The agent pool is a resource the provider shares with Terraform Enterprise configurations
(`tfe_agent_pool`). Its TFE requests stay exactly as they are. The native settings travel in a
native request, through the helper the organization settings feature defines: a create sends the
go-tfe create, then one native PATCH with every native setting the configuration sets; an update
that changes the name or `organization_scoped` sends the go-tfe update, then one native PATCH with
the native settings that changed; an update of native settings alone sends only the native PATCH; and a failed native request after a create is a warning rather than an error, so the new
pool is never tainted and recreated. Removing a native pool setting from the configuration keeps the
server value; clearing it means setting its reset value.

The agent pool policy rules (michielvha/stackweaver#1261, published in Stackweaver 5.142.1, API image
0.17.150) shape how pool relationships and workspace pool assignment reach the API. go-tfe already
sends what #1261 requires, so the provider's requests do not change; tests guard the bytes.

Hosted capacity is read-only here. The owner chose a dedicated resource for its limit and placement
group, but the API serves hosted capacity only to members of the organization, and a platform
administrator of the hosted offering is usually not a member of a tenant's organization. So the
resource moves to a follow-up feature that waits for a Stackweaver administrator route (owner,
2026-12-08), and this feature keeps the members' data source.

Proof: unit tests on every request document, and acceptance tests that create, change, import and
destroy each resource against a Stackweaver worktree slot, with fixtures created through the
Stackweaver API. Observed on worktree slot 4 against Stackweaver main `70610744d`: the full
`TestAccStackweaver` suite at `dbe14eb`, before the revisions (T17: 35 passed, 0 failed, 1 skipped),
and at `8e69bdb` (T35: 39 passed, 0 failed, 1 skipped); the skip each time is the released platform
mirror test, which needs mirror variables. T36 is a later targeted run of the workspace and identity
binding tests (8 passed) at `b239429`, and the R-12 to R-19 and R-21 revisions each end with another full run (T40, T45, T51, T57, T61, T65, T68, T72, T76). The queue-depth refusal is proven
with a mocked API; the scoped-key acceptance case exercises JIT minting. Pending: owner acceptance of
this revision, then an implementation review.

Changes since the accepted baseline (R-4): values the API trims are refused at plan; deleting an
identity binding or a run image is documented with its cascade and a move order; a created agent pool
survives a failed read-back; the agent pool limits refuse surrounding whitespace; a pull Secret
Stackweaver creates needs its credential at plan; the JIT token docs state the permission rule; the
proofs check destroys and the persisted JIT state; a provider downgrade is a stated limit. After R-10: pool and credential ids must be canonical lowercase UUIDs; the queue-depth warning keeps the API's reason; access to the queue depth and the JIT token is stated per credential type, with the queue-depth refusal proven against a mocked API and the scoped-key JIT refusal proven live; a workspace moves to another pool's binding in one apply, because the provider sends the pool and the binding in one request before the unchanged go-tfe update (AC-13), with the inherited-binding caveat documented and proven on two pools; a hosted binding's pool id is documented. The coordinator settled the earlier owner question under the recorded rules: the API already accepts the move in one request, so the proper fix ships and no option without it is offered. After R-11: when the go-tfe update fails after the pool and binding moved, the error says so and the saved state holds what Stackweaver has, so a refresh and retry converge in place. After R-12: the pool move leads with the workspace-level change, and the docs warn against moving a shared binding before every inheriting consumer has moved and say how to check them; direct Ansible selections are moved in the UI or API, which the docs name; every failure after a committed move names it, and a failed read-back asks for a refresh instead of claiming the state matches; clearing the last limit needs `limits_required = false`; the release packaging check is deferred as D-06 with #57. After R-13: a pull Secret destroy is documented as deleting the Stackweaver record only, leaving a launcher-created Kubernetes Secret for the operator; the direct Ansible route and attribute pairs are exact; a move whose own outcome is unknown keeps the prior state and asks for a refresh when the read-back fails; the effective settings tests no longer change the shared organization; the Stackweaver plan table no longer claims a pool `kind`. After R-14: move recovery saves the prior state with only what Stackweaver confirms, so a planned `force_delete` never survives a failed move; the docs describe the provider's configured-mode check and the API's stored-mode check, proven with pool-only updates; replacement procedures read project and organization selections directly; the pull Secret criterion names the record a destroy removes; and AC-05's credential path is proven on the slot with a scoped read key. After R-15: a move needs the workspace's own execution mode to be agent or set in the same apply, proven from inherited agent execution; replacements record each selection and require the new id before deletion; an unavailable queue depth no longer fails a pool lookup; a pool create returns one warning that matches the saved state; `hosted` left out, true and false are specified, with the hosted = false collision; and the Stackweaver plan table names the lookup routes. After R-16: the replacement procedures change a selection where its level says it is made and verify inherited ones after the parent changes, proven with a static inventory that only inherits; a refresh or lookup keeps a pool whose settings read fails; a 404 right after a create keeps the id; and the Stackweaver plan table gives the `hosted` forms. After R-17: a parent binding change is documented as moving inheriting VCS inventories' syncs, with the pool and stored credential checks, and proven across two pools; a runner acceptance test fails instead of skipping when a fixture is missing; the stale rule that a failed settings read fails a lookup is gone; AC-07 succeeds only with exactly one candidate; and the plan table names the relationship resources. After R-18: the identity binding docs cover the deletion cascade, the record-and-verify replacement and the one-request workspace move only; moving Ansible consumers and inherited VCS inventory syncs to another pool is a stated limit tracked in michielvha/stackweaver#1328, with no placement claim; and a refused agent pool update that cannot be read back keeps the prior settings. After R-19: the docs make no claim about where Ansible work runs; and a refused go-tfe update keeps the prior state. After R-20: preparing a replacement binding's ServiceAccount and cloud trust is left to Stackweaver's identity bindings guide, with a step to confirm a job authenticates before consumers switch, a stated limit; and the workspace page states the stored-mode prerequisite. After R-21: a replacement binding gets its own `service_account` name so both identities coexist until cutover; the agent pool's three request sequences are stated alike everywhere; the pull Secret's Kubernetes cleanup is evidenced by the API code, not a live run; and a stock create's warning lists no applied settings.

Merging follows the repository's contract-verified merge rules in `.vh-adlc/loop.yaml`, or the owner
where those do not apply. A merge to main runs CI, and a successful main build can tag and publish a
provider release automatically (`AGENTS.md`, `.github/workflows/ci.yml`).

### Background

Harm: without this surface the pilot keeps its identity, registry and pool settings outside Terraform,
and a rebuilt environment has to be reconfigured by hand. The simplest alternative without
machinery is a runbook of UI steps, which the Stackweaver repository's "API first, then UI and
provider" rule rules out for capabilities an organization owns. The design follows the provider's
existing native-resource pattern (`internal/stackweaver/` services and framework resources), which
is in proportion.

Current API (Stackweaver `d3c04fd82`, origin/main on 2026-12-08), routes in
`backend/internal/api/v2/routes/routes.go:305-326`, `:966-987`:

- Identity bindings: `GET/POST /agent-pools/:id/identity-bindings`, `GET/PATCH/DELETE
  /identity-bindings/:id`, and `GET /organizations/:name/identity-bindings`, paged with at most 100
  per page (`backend/internal/api/v2/handlers/identity_bindings.go:151-155`). Attributes `name`,
  `mechanism`, `service-account`, `annotations`, `per-job-sa`, `reference`, read-only
  `declared-externally`, `external-manager`, `object-present`, and on the organization list
  `agent-pool-name`, `hosted`, `deployment-managed` (`identity_bindings.go:27-66`). Mechanisms are
  `aws-irsa`, `aws-pod-identity`, `azure-workload-identity`, `gcp-workload-identity`
  (`core/models/identity_binding.go:14-24`); validation sentences at `identity_bindings.go:322-345`;
  a duplicate name on create is 409 (a rename onto an existing name answers 500,
  `identity_bindings.go:506-508`); a binding declared outside Stackweaver, reference or not, refuses
  with 409 any request carrying `mechanism`, `service-account`, `annotations`, `per-job-sa` or
  `reference`, changed or not, while a rename is accepted; only deletion depends on create mode, a
  reference binding being deletable (`identity_bindings.go:493-494`, `:522-523`).
- Pull Secrets: `GET/POST /agent-pools/:id/pull-secrets`, `GET/PATCH/DELETE /pull-secrets/:id`.
  Attributes `name`, `secret-name`, `registry`, `registry-credential-id`, `reference`, read-only
  `declared-externally`, `external-manager`, `object-present` (`pull_secrets.go:26-51`). A Secret
  Stackweaver creates needs a registry credential of the pool's organization (`pull_secrets.go:148-165`);
  a Secret declared outside Stackweaver refuses with 409 any request carrying its Kubernetes fields,
  and only a create-mode one refuses deletion (`pull_secrets.go:298-299`, `:330-331`), and a rename onto
  an existing name answers 500 (`pull_secrets.go:314-316`). A field absent from a PATCH is kept
  (`run_images.go:171-176`, `identity_bindings.go:433-438`).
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
  `:760-765`). Both routes authorize by credential type, as D2 and D5 state (R-10 F-06).
- Hosted capacity: `GET /organizations/:name/hosted-capacity` returns `pool-id`,
  `max-concurrent-jobs`, `placement-group`, `in-flight`, `queued`, `launchers-online`,
  `queue-reason` (`hosted_capacity.go:24-30`). It answers 403 "You are not a member of this
  organization" to anyone outside the organization, platform administrators included
  (`hosted_capacity.go:61-63`), and 404 "the organization has no hosted capacity" when there is none
  (`hosted_capacity.go:67-69`). Platform administration is a user token carrying the
  `platform:admin` scope, or a session (`backend/internal/services/platformadmin/service.go:106-135`).
- Effective settings: `GET` on `/workspaces/:id`, `/ansible/job-templates/:id`,
  `/ansible/inventory-sources/:source_id` and `/ansible/inventories/:id` plus `/effective-settings`
  (`routes.go:477-480`); each setting is `{value, level}` (`effective_settings.go:26-41`), and an
  inventory reports only `identity-binding-id` (`effective_settings.go:113-117`).
- Agent pool policy (michielvha/stackweaver#1261, branch `feat/agent-pool-policy-consistency` at
  `0da7f8173`, spec `docs/internal/plans/infrastructure/runners/agent-pool-policy-consistency.md`):
  `allowed-workspaces`, `allowed-projects` and `excluded-workspaces` must carry a `data` array of
  typed entries, `[]` clears a set and an omitted relationship keeps it; anything else is 422.
  Workspace updates: `execution-mode: remote` clears `agent-pool-id`; a non-empty `agent-pool-id`
  with a mode other than `agent` is 422 "agent-pool-id needs execution-mode agent". go-tfe v1.112.0
  already sends `"relationships":{"allowed-workspaces":{"data":[]}}` for an empty set and typed
  `{"type":"workspaces","id":...}` entries otherwise, and the provider sends an empty slice on clear
  (`internal/provider/resource_tfe_agent_pool_allowed_workspaces.go:55`, `:104`, `:134`). The API
  checks a pool against the resulting mode, the stored one when a request omits `execution-mode`
  (`applyPoolAssignment`, `backend/internal/api/v2/handlers/terraform/workspaces.go:124-132` at
  `70610744d`). The forked workspace resource checks only a configured `execution_mode`: a pool with a
  configured mode other than `agent` fails at plan with "execution_mode must be set to 'agent' to
  assign agent_pool_id" (`validateAgentExecution`, `internal/provider/resource_tfe_workspace.go`),
  and a pool-only configuration reaches the API (R-14 F-02).

Current provider (`2238b26`): none of these native resources or data sources is registered
(`grep -c 'identity_binding\|pull_secret\|run_image\|hosted_capacity\|effective_settings\|jit_token'
internal/provider/provider*.go` prints 0 for each file); the `registry` credential type is not yet
documented on `stackweaver_ansible_credential` (`resource_stackweaver_ansible_credential.go:146-147`); `stackweaver_agent_pool` is the forked SDKv2
`tfe_agent_pool` with only `name`, `organization` and `organization_scoped`
(`internal/provider/resource_tfe_agent_pool.go:49-66`). The ephemeral agent token shows the
framework pattern for ephemeral resources (`internal/provider/ephemeral_resource_agent_token.go`).

## Scope

In scope:

- Resources `stackweaver_identity_binding`, `stackweaver_pull_secret`, `stackweaver_run_image`;
  ephemeral resource `stackweaver_agent_pool_jit_token`.
- Data sources `stackweaver_identity_binding` (lookup by organization and name, narrowed by
  `agent_pool_id` or `hosted`), `stackweaver_pull_secret`, `stackweaver_run_image` (lookup by name),
  `stackweaver_hosted_capacity`, `stackweaver_effective_settings`.
- `stackweaver_agent_pool` (and alias `tfe_agent_pool`): native `keep_failed_jobs_for`,
  `cpu_limit`, `memory_limit`, `limits_required`, `local_readthrough`; the data source gains the
  same plus the queue depth.
- Regression tests that the agent pool relationship resources and the workspace pool assignment
  send what #1261 requires, proven against the #1261 API.
- Registry docs and these `spec/` files: new `spec/resources/stackweaver_identity_binding.md`,
  `stackweaver_pull_secret.md`, `stackweaver_run_image.md`; new
  `spec/data-sources/stackweaver_identity_binding.md`, `stackweaver_pull_secret.md`,
  `stackweaver_run_image.md`, `stackweaver_hosted_capacity.md`, `stackweaver_effective_settings.md`;
  new `spec/ephemeral-resources/stackweaver_agent_pool_jit_token.md`, a new section of
  `spec/README.md`; updated `spec/resources/tfe_agent_pool.md`, `spec/data-sources/tfe_agent_pool.md`,
  `spec/resources/tfe_agent_pool_allowed_workspaces.md`, `tfe_agent_pool_allowed_projects.md`,
  `tfe_agent_pool_excluded_workspaces.md` and `tfe_workspace.md` with the #1261 wire contract; and
  `spec/README.md` listing every new surface. The README compatibility section names the Stackweaver
  release carrying #1261.
- The Stackweaver repository's provider plan table
  (`docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md`, runner
  architecture): the hosted `max_concurrent_jobs` and `placement_group` leave the `stackweaver_agent_pool`
  row, and the `stackweaver_hosted_capacity` row keeps the data source and names the follow-up
  resource and the Stackweaver administrator route it waits for.

Out of scope:

- The `registry` credential type on `stackweaver_ansible_credential`: the Ansible parity feature.
  This feature's tests create registry credentials through the Stackweaver API.
- Run image and identity binding attributes on organizations, projects and workspaces: the
  settings feature.
- Work items, run placement and the launcher (runner) list: the platform and discovery feature.
- Draining a launcher, an operational action, and the launcher's own deployment settings, which
  are chart configuration.
- Not handled: preparing a replacement binding's ServiceAccount and cloud trust; Stackweaver's
  identity bindings guide owns it ([Identity bindings and pull Secrets](https://stackweaver.sh/docs/user-guides/launchers/identity-bindings-and-pull-secrets)) (R-20 F-01 to
  F-03).
- Not handled: a procedure for moving Ansible consumers and inherited VCS inventory syncs to a
  binding on another pool; Stackweaver's documentation owns it, tracked in
  [michielvha/stackweaver#1328](https://github.com/michielvha/stackweaver/issues/1328) (R-18 F-01,
  F-02).
- Not handled: the `stackweaver_hosted_capacity` resource. It needs a Stackweaver route a platform
  administrator can use without organization membership, and moves to a follow-up feature (owner,
  2026-12-08, R-1 F-03).
- The agent pool's `kind`: these routes load customer pools only and always read `customer`
  (`agent_pools.go:152-154`, `:324`), so it is not exposed.

## Design

### D1. Native resources

Each resource follows the existing native pattern: an `internal/stackweaver/` service with List,
Create, Read, Update and Delete speaking JSON:API, and a framework resource. Import is by id. A
404 on read removes the resource from state. The API's 409 and 422 sentences reach the diagnostic
unchanged. These resources are not shared with TFE configurations, so an Optional attribute removed
from configuration is sent as its empty value, because the API keeps any field a PATCH omits; and a
read stores an unset value as null, so an attribute the configuration leaves out never plans a diff.

| Resource (JSON:API type) | Attribute | Wire key | Marker | Read mapping | Removal sends |
| --- | --- | --- | --- | --- | --- |
| `stackweaver_identity_binding` (`identity-bindings`) | `agent_pool_id` | the route's pool id | Required, ForceNew | from the `agent-pool` relationship | n/a |
| | `name` | `name` | Required | as read | n/a |
| | `mechanism` | `mechanism` | Required, one of the four mechanisms | as read | n/a |
| | `service_account` | `service-account` | Required | as read | n/a |
| | `annotations` | `annotations` | Optional map of strings, at least one entry when set | an empty map reads as null | `{}` |
| | `per_job_sa` | `per-job-sa` | Optional, Computed, default false | as read | false |
| | `reference` | `reference` | Optional, Computed, default false | as read | false |
| | `declared_externally`, `external_manager` | `declared-externally`, `external-manager` | Computed | as read; `""` manager is null | n/a |
| | `object_present` | `object-present` | Computed, nullable bool | null stays null | n/a |
| `stackweaver_pull_secret` (`pull-secrets`) | `agent_pool_id` | the route's pool id | Required, ForceNew | from the `agent-pool` relationship | n/a |
| | `name`, `secret_name`, `registry` | `name`, `secret-name`, `registry` | Required | as read | n/a |
| | `registry_credential_id` | `registry-credential-id` | Optional, non-empty when set | null stays null | `""` |
| | `reference` | `reference` | Optional, Computed, default false | as read | false |
| | `declared_externally`, `external_manager`, `object_present` | as above | Computed | as above | n/a |
| `stackweaver_run_image` (`run-images`) | `organization` | the route's organization name | Required, ForceNew | kept from configuration, prior state or the import ID; never taken from the `organization` relationship, which carries the organization's UUID (`run_images.go:82`) | n/a |
| | `name`, `image` | `name`, `image` | Required | as read | n/a |
| | `kind` | `kind` | Required, ForceNew, `tofu` or `ansible` | as read | n/a |
| | `digest`, `description` | `digest`, `description` | Optional, non-empty when set | `""` reads as null | `""` |
| | `registry_credential_id` | `registry-credential-id` | Optional, non-empty when set | null stays null | `""` |

Sources: `identity_bindings.go:27-55`, `:212`; `pull_secrets.go:26-51`; `run_images.go:25-49`. Updates
send only changed attributes, a removal counting as a change. Plan-time validators cover the
enumerations (mechanism, kind) and refuse an empty value for the Optional attributes marked
non-empty or "at least one entry": the API stores an explicit empty value as unset, so a configured
`""` or `{}` would read back null and fail the apply with Terraform's inconsistent-result error.
Removing the line is the way to clear them. The attributes the API trims (`name` and
`service_account` of a binding; `name`, `secret_name` and `registry` of a pull Secret; `name`,
`image` and `digest` of a run image) also refuse at plan a value that is empty or starts or ends with
whitespace: the read-back would differ from the configuration, and a whitespace-only `digest` would
reach the API as an empty one and clear the pin (R-8 F-01). Whitespace means what the API's `strings.TrimSpace` removes, Unicode
included (R-9 F-01). A pull Secret Stackweaver creates (`reference` false or unset) needs
`registry_credential_id` at plan, the API's rule, so removing the credential applies only together
with `reference = true` (R-9 F-08). `agent_pool_id` (identity binding, pull Secret) and
`registry_credential_id` (pull Secret, run image) must be UUIDs in the canonical lowercase form the
API returns (`pull_secrets.go:71-85,199-207`, `run_images.go:69-82,177-184`, the `agent-pool`
relationship of both): the API parses another spelling of a valid UUID and answers the canonical one,
which would fail the apply as inconsistent or, for the ForceNew `agent_pool_id`, plan a replacement on
every run (R-10 F-04). Every other rule stays with the API.

Import IDs: an identity binding and a pull Secret import by their id (the pool id is read from the
`agent-pool` relationship, which carries the pool's id); a run image imports by
`<organization>/<run image id>`, because its read cannot recover the organization name. A run image
replacement is never planned by a read, which matters because deleting a run image clears it from
every workspace, template, inventory source, project and organization that selected it
(`run_images.go:306-323`). Only a new image of the same kind in the same organization can take over
those selections, because the API refuses another organization's image and an image of the other kind
(`backend/internal/api/v2/levelrefs/levelrefs.go:44-62`). The registry page gives the move for that
case and names each consumer's selection attribute (`run_image_id` on a workspace,
`tofu_run_image_id` and `ansible_run_image_id` on a project or organization, and a job template's or
inventory source's selection); a change of `kind` or `organization` cannot keep them (R-10 F-05).

Deleting an identity binding, which a change of `agent_pool_id` does through its replacement, clears it
in the same way from every workspace, project, organization, job template, inventory source and
inventory that selected it, and each falls back to the next level (`IdentityBindingRepository.Delete`,
`core/repository/identity_binding.go`) (R-8 F-02). The resource and registry docs state this and give
the order that avoids the fallback: create the new binding in its own block, point the consumers at
it, apply, then remove the old block. That order works within a pool. A consumer selects only a
binding of the pool it runs on, so a workspace moving to a binding on another pool changes its
`agent_pool_id` and `identity_binding_id` in the same apply, which the provider sends as one request
(D3); it never passes through the fallback. A workspace that selects no binding of its own resolves
its project's, then its organization's (`core/settings/identity.go:13-28`), and the API checks the
resolved binding against the destination pool (`checkIdentityBindingOffered`,
`backend/internal/api/v2/handlers/terraform/workspaces.go:349-375`), so while an inherited binding is
on the old pool a change of the pool alone is refused; selecting the new pool's binding on the
workspace in the same apply moves it, and that workspace-level change is the documented move. The
move needs the workspace's stored `execution_mode` to be `agent`, or `execution_mode = "agent"` set in
the same apply: a workspace can run on an agent pool through project or organization defaults while
its stored mode is `remote` (`core/settings/agentpool.go:38-62`,
`backend/internal/api/v2/handlers/terraform/workspaces.go:338-346`), and the API refuses a pool for it
otherwise with "agent-pool-id needs execution-mode agent" (R-15 F-01). A
project's or organization's binding is not moved to another pool before the workspaces that inherit
it have moved: the API accepts it without checking their pools (`handlers/projects.go:147-153`,
`handlers/organizations.go:223-232`) and refuses their runs (`handlers/terraform/runs.go:779-792`)
(R-9 F-02, R-10 F-01, R-12 F-01).

Terraform changes the selections of workspaces (`identity_binding_id`, `run_image_id`), projects and
organizations (`identity_binding_id`, `tofu_run_image_id`, `ansible_run_image_id`) with this provider.
A job template's, inventory source's or VCS inventory's direct selection has no provider argument on
this branch (the Ansible resources API parity feature adds them) and changes in the Stackweaver UI or
API. The replacement procedure records every selection of the old binding or image before anything
changes: project and organization selections directly, through the resources' `identity_binding_id`,
`tofu_run_image_id` and `ansible_run_image_id` or the API's `GET /api/v2/projects/:id` and
`GET /api/v2/organizations/:name`, because `stackweaver_effective_settings` covers only workspaces,
job templates, inventory sources and inventories (D7, `routes/routes.go:552-555` at `70610744d`); those
four kinds through that data source, with the `level` it reports. Each selection is changed where its
level says it is made, and an inherited one (`project` or `organization`) is left to follow its
parent. Before the old object is deleted, each recorded selection is read again and must resolve to
the replacement's id, not merely to another value (R-12 F-02, R-13 F-02, R-14 F-03, R-15 F-02,
R-16 F-01).

Moving job templates, inventory sources and inventories to a binding on another pool depends on how
Stackweaver places Ansible work, which differs by kind of work: a job template's launch uses the
template's pool or its execution defaults (`core/services/ansible/job.go:1191-1198`), a dynamic
inventory sync the project's or organization's execution defaults or hosted capacity
(`core/services/ansible/work_items.go:603,715-724`), and a VCS inventory file sync the pool of the
binding it resolves (`work_items.go:354-416`, all at `70610744d`). The provider does not drive that
placement, so its docs make no placement claim and point to Stackweaver's documentation, and the
procedure is a stated limit in Scope (R-18 F-01, F-02, R-19 F-02).

The replacement procedure gives the new binding its own `service_account` name, never the old
binding's, so staging it cannot change the account jobs on the old binding use and both identities
coexist until cutover (R-21 F-01). It prepares the new binding's identity, its ServiceAccount and the
cloud trust for it, as Stackweaver's identity bindings guide describes (https://stackweaver.sh/docs/user-guides/launchers/identity-bindings-and-pull-secrets), and confirms a job using
it authenticates as intended before any consumer switches. The provider docs leave the ServiceAccount
and cloud identity mechanics to that guide, a stated limit in Scope (R-19 F-01, R-20 F-01 to F-03).

A pull Secret destroy deletes the Stackweaver record only: a Kubernetes Secret the launcher created
stays in the cluster for the operator to remove, as a reference-mode one always does
(`PullSecretRepository.Delete`, `core/repository/pull_secret.go:55-58` at `70610744d`), and the
provider never manages the Kubernetes Secret. A record declared outside Stackweaver that is not a
reference refuses the delete with the API's 409 (`handlers/pull_secrets.go:321-333`). The resource and
registry docs say so (R-13 F-01).

### D2. Agent pool native settings

The forked SDKv2 resource keeps its go-tfe calls unchanged. It uses the native seam helper
(`internal/provider/native_seam.go`, `nativeRead` and `nativePatch`, whose contract the organization
settings feature defines in its D1; whichever feature lands first adds it, and the other reuses it
unchanged). The requests follow three sequences (`resourceTFEAgentPoolCreate`,
`resourceTFEAgentPoolUpdate`, R-21 F-02): a create sends the go-tfe create, then one native
`PATCH /agent-pools/:id` with every native setting the configuration sets, and none when it sets
none; an update that changes `name` or `organization_scoped` sends the go-tfe update, then one native
PATCH with the native settings whose configured value differs from state; an update of native
settings alone sends only that native PATCH. After every read it reads them with a native `GET /agent-pools/:id`. go-tfe's `AgentPool`
has no fields for them, although the API's pool document includes them (`formatAgentPoolResponse`,
`agent_pools.go:224-264` at `70610744d`), so the second read stays without forking go-tfe. When go-tfe
reads the pool and that read fails (a 5xx, a transport error, or a 404 for a pool go-tfe found), a
refresh keeps the pool and its last known settings and warns "Agent pool settings not confirmed",
and a lookup keeps the pool with the settings and the queue depth null and warns "Agent pool settings
not read"; the next read tries again (R-16 F-02). A go-tfe 404 on an ordinary refresh removes the
pool from state; a failed go-tfe lookup still fails the data source. The update's own read-back
returns a settings read failure as an error, as before.

All five settings are Optional and Computed with no default, so a configuration that does not name
them, a TFE configuration included, plans no change. To clear one, a configuration sets its reset
value, which returns it to what a new pool has: `""` for `cpu_limit` and `memory_limit`, 0 for
`keep_failed_jobs_for`, false for `limits_required` and true for `local_readthrough` (a new pool
reads it on, `agent_pools.go:150`; false turns the cache off). Removing the line keeps the server
value. The API trims `cpu-limit` and `memory-limit` (`agent_pools.go:954-966` at `70610744d`), so a
configured limit that starts or ends with whitespace, Unicode included, fails at plan: a
whitespace-only one would clear a stored limit, and a padded one would never converge. `""` stays the
reset value (R-9 F-03). While `limits_required` is true the API refuses clearing the last limit with
"limits-required needs a cpu-limit or a memory-limit" (`agent_pools.go:949-975` at `70610744d`), so
clearing it needs `limits_required = false` in the same change or the other limit kept; the docs say
so and the refusal reaches the diagnostic unchanged (R-12 F-05). Not handled: removing a limit line does not clear
the limit, because the attribute is shared with TFE configurations that never name it (R-1 F-05).

After a create, neither a failed native PATCH nor a failed read-back fails the create: an error from
create would taint the new pool and replace it on the next apply (R-8 F-03). The create returns one
warning that agrees with the saved state (`agentPoolCreateDiagnostics`). A PATCH the API refused
(4xx) is reported with its sentence as refused; a 5xx or a transport error as having an unknown
outcome. With the read-back, the pool is saved with the values Stackweaver holds ("Agent pool created
without confirmed native settings"), so the next plan shows any setting that did not apply as an
in-place update. Without it, the pool id is kept and the state holds the configured values, which the
warning names as not confirmed ("Agent pool created with unconfirmed native settings", or "Agent pool
created but not read back" when the PATCH succeeded), and it asks for a refresh before the next apply
(R-15 F-04). A 404 on the read-back right after the confirmed create is not a deleted pool: the id is
kept and the failure reported as "agent pool <id> was not found when read back right after its
creation" in that same warning, and the next refresh, which removes a pool it does not find, decides
(R-16 F-03). On update a failed native PATCH is an error; the native settings go back to their prior
values before the read-back, so when the read-back fails too, a refused value is never saved as the
last known setting, and a later refresh that cannot read them keeps those prior values (R-18 F-03).
When go-tfe refuses the update (for example a rename onto a taken name, 409), no native PATCH is sent
and partial mode saves the prior state whole, so no native setting the update never attempted is
saved as applied (R-19 F-03).

The data source adds the settings and the queue depth from `GET /agent-pools/:id/queue-depth` (type
`queue-depths`, `agent_pools.go:627`) as `pending_by_engine` (`tofu`, `ansible`, `any`), `capacity`,
`in_flight` and `headroom`, all integers. That route authorizes differently from the pool read, by credential type: a user's credential (session or unrestricted API key) needs
permission to manage the organization's agent pools; a scoped organization API key needs
`runner:register` on the pool's organization and an owner who may manage its agent pools now; an
agent token must belong to the pool (`authorizeQueueDepth`, `agent_pools.go:716-770`,
`registrationKeyVerdict`, `runner_agent.go:245-265`, at `70610744d`). When the
queue-depth read is refused, the data source leaves the queue-depth attributes null and returns a
warning with the API's reason and that rule, never naming the scope as the cause when the refusal was
another check, so a lookup that works today keeps working (R-10 F-06). Any other queue-depth failure,
a 5xx such as the API's 500 when the queue depth cannot be computed (`agent_pools.go:684-691` at
`70610744d`) or a transport error, also keeps the pool and its settings, leaves the queue depth null
and returns the warning "Agent pool queue depth not read" with the reason, so a configuration that
uses only the pool's id still plans. A failed go-tfe pool lookup still fails the data source; a failed
native settings read is the warning described above (R-15 F-03, R-17 F-01).

### D3. Agent pool policy rules (#1261)

go-tfe's requests already meet #1261 (Background), so the relationship resources and the workspace
resource keep go-tfe unchanged. Unit tests pin the observed bytes for a set, a change and an empty set
on the three relationship resources as regression guards. For workspaces, the provider checks a pool
only against a configured `execution_mode`: `execution_mode = "remote"` with an `agent_pool_id` fails
at plan with the provider's existing "execution_mode must be set to 'agent' to assign agent_pool_id".
With `execution_mode` left out, a pool-only update reaches the API, which checks the pool against the
stored mode: an existing agent workspace moves to the pool, and a remote workspace is refused with
"agent-pool-id needs execution-mode agent" (R-14 F-02). A workspace moved from `agent` to `remote`
without a pool reaches the API and reads back no pool.

When an update whose planned `execution_mode` is `agent`, stored or set to `agent` in the same apply,
changes `agent_pool_id` and `identity_binding_id` together, the
provider sends one native `PATCH /workspaces/:id` first, with `execution-mode` `agent`, `agent-pool-id`
and `identity-binding-id` (`workspacePoolBindingMove` in `internal/provider/resource_tfe_workspace.go`).
The API accepts a pool and its binding in one save
(`backend/internal/api/v2/handlers/terraform/workspace_identity_binding_pool_test.go`, "Moving pool and
binding together is one consistent save", at `70610744d`), and refuses the pool change alone while the
workspace selects the old pool's binding, which is what the go-tfe update did when it came first.
The go-tfe update then follows unchanged: it repeats the same pool, so go-tfe's bytes are the ones
captured before this change (`testdata/workspace_gotfe_pool_move.golden`). On that save the API skips
the identity binding check, because neither the pool, the binding nor the mode changes
(`checkIdentityBindingOffered`, `workspaces.go:349-357`), but still checks the pool's eligibility under
the pool lock (`saveWorkspace` and `checkPoolLocked`, `workspaces.go:169-200`, with `CheckPoolAccess`,
`:212-236`, at `70610744d`), whose refusals are 422 "Workspace is not allowed to use this agent pool"
and "Workspace is excluded from this agent pool" (R-12 F-04).
The later native PATCH leaves out the binding the move already sent. A create needs no such move:
the go-tfe create sets the pool before the native PATCH sets the binding. A failed move is an error,
like any native update failure, returned after the workspace is read back.

The move can commit before a later write of the same update fails: a pool policy edit between the two
requests makes the API refuse the repeated pool, and a VCS detach or another later write can be
refused too. Every error after a committed move goes through `workspaceFailedAfterMove`. It names the
move ("<the error>. Stackweaver had already moved workspace <id> to agent pool <pool> with identity
binding "<binding>"; ..."). The update otherwise uses SDKv2's partial mode, which keeps the whole prior
state on an error (`ResourceData.State`), so it would record the old pool and binding while
Stackweaver holds the new ones. The helper turns it off, sets every attribute back to its prior state
value (`workspaceResetToPrior`), and reads the workspace back: the state then holds the prior state
with only the values Stackweaver confirms, and no planned value the read does not set, such as a
planned `force_delete = true`, which would otherwise make a later destroy force-delete (SDKv2 takes a
value the read does not set from the planned diff, `ResourceData.State`) (R-14 F-01). The state holds
what Stackweaver has, and the error says so ("the state holds what Stackweaver has, and a retry
applies the remaining changes"). A refresh reads the same, and the retry plans an in-place update of
the remaining changes and sends no second move. When the read-back fails too, the helper restores
partial mode, so the state keeps the prior values and no planned value that was not applied, and the
error says the state may not match Stackweaver and asks for a refresh (`terraform apply
-refresh-only`) before a retry; it never claims the state matches (R-11 F-03, R-12 F-03).

The move PATCH itself can have an unknown outcome: the API can commit it and its response be lost,
which the native client reports as a transport error (`internal/stackweaver/client.go:160-168`).
`workspaceMoveFailed` then sets every attribute back to its prior value and reads the workspace back,
so the state holds the prior state with only what Stackweaver confirms; when
that read fails too, it sets partial mode, so the state keeps the prior values and no planned value
that was not applied, and the error says the move may have been applied and asks for a refresh
before a retry (R-13 F-03).

### D4. Identity binding lookup

The data source takes `organization`, `name`, and optionally `agent_pool_id` or `hosted` (mutually
exclusive). `hosted` left out considers every binding of the name; `true` only the hosted capacity's
binding; `false` only customer pools' bindings (R-15 F-05). It reads every page of `GET /organizations/:name/identity-bindings` with
`page[size]=100`, following the pagination meta until the last page, then filters by name and the
narrowing argument. No match is an error naming the organization and name. More than one match is an
error listing each candidate's `agent-pool-name` (or "hosted") and asking for `agent_pool_id` or
`hosted`; when `hosted` is set and several customer bindings still match, it asks for `agent_pool_id`
in place of `hosted`, since the two conflict. It exposes the resource's attributes plus `hosted` and `deployment_managed`. A hosted
binding's `agent_pool_id` is the organization's hosted pool id, which the API assigns to the
synthesized binding and returns in its `agent-pool` relationship (`core/repository/identity_binding.go:247-272`,
`backend/internal/api/v2/handlers/identity_bindings.go:141-149,203-218`); it is never null
(R-10 F-03).

The pull Secret and run image data sources take an id, or a name with `agent_pool_id`
(pull Secret) or `organization` (run image), and read every page the same way.

### D5. Just-in-time registration token

`stackweaver_agent_pool_jit_token` is an ephemeral resource with `agent_pool_id` (Required) and
`expires_in` (Optional, 1 to 3600 seconds, validated at plan time), returning `token` (sensitive)
and `expires_at`, read from the `agent-jit-tokens` document `POST /agent-pools/:id/jit-token` answers
(`agent_pools.go:792`). Each open mints a new token; nothing is stored in state, as with the existing
ephemeral agent token. Minting first passes the queue-depth authorization above, then needs the
credential's owning user to manage the organization's agent pools, for every credential type
(`jitOwner` and `CheckOrgManageAgentPools`, `agent_pools.go:811-853` at `70610744d`), and refuses a
just-in-time token outright ("a just-in-time token cannot mint another"). The refusal sentences
differ by path: a user's credential gets "You do not have permission to manage agent pools", a scoped
key whose owner may not manage pools "the owner of this key may not manage the organization's agent
pools, ...". The API's 403 sentence reaches the diagnostic unchanged (R-9 F-05, R-10 F-06).

### D6. Hosted capacity

The data source reads `GET /organizations/:name/hosted-capacity` (type `hosted-capacities`) as a
member of the organization, with `pool_id`, `max_concurrent_jobs`, `placement_group`, `in_flight`,
`queued`, `launchers_online` and `queue_reason` (`""` reads as null), and surfaces the API's 403 and
404 sentences unchanged.

The resource that sets the limit and placement group is not part of this feature: it must work for a
platform administrator who is not a member of the organization, which needs a Stackweaver
administrator route that does not exist today, so it moves to a follow-up feature (owner,
2026-12-08).

### D7. Effective settings

The data source takes `object` (`workspace`, `job_template`, `inventory_source` or `inventory`) and
`id`, reads the `effective-settings` document (`effective_settings.go:20`), and returns `settings`, a map from the API's setting name in snake case to an object of `value`
(string; numbers in decimal, null as empty) and `level`. Only the settings the API returns for that
object appear; an inventory has only `identity_binding_id`.

### Compatibility and rollback

Everything except D3's proof works against the current API. D3's tests need the #1261 API; against an
older API, go-tfe's requests behave as they do today. Not handled: a provider downgrade after a
configuration uses the new resources, data sources or ephemeral resource. The provider is 0.x and
moves forward; an older provider has no schema for them, so such a configuration stays on this
release or later, and their objects stay on the server whatever the provider does (R-8 F-06).

## Acceptance Criteria

- [x] AC-01: An identity binding can be created on a pool, changed in place, imported and
      destroyed; removing the annotations of a binding whose mechanism needs none clears them;
      changing `agent_pool_id` replaces it; an unknown mechanism fails at plan.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverIdentityBinding_basic`, `_clearAnnotations`, `_crossPoolInheritedBlocks`, `_moveConsumer`; unit `TestTrimmedValuesRefusedAtPlan` and `TestCanonicalIDsRefusedAtPlan` passed (`go test ./internal/provider/ -run '<the row's unit tests>' -count=1 -v` at `b99aba6`: all named unit tests passed (27 across AC-01 to AC-13)). Limitations: preparing a replacement binding's ServiceAccount and cloud trust is a stated limit, not exercised.
- [ ] AC-02: A pull Secret can be created with a registry credential, changed and imported, and its
      Stackweaver record destroyed, leaving any Kubernetes Secret the launcher created to the
      operator; a `reference` Secret applies without a credential.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverPullSecret_basic`, whose `CheckDestroy` read 404 for every recorded pull Secret id; unit `TestPullSecretCredentialRule`, `TestTrimmedValuesRefusedAtPlan`, `TestCanonicalIDsRefusedAtPlan` passed. Limitations: that a launcher-created Kubernetes Secret stays in the cluster rests on the API code (`PullSecretRepository.Delete`, `core/repository/pull_secret.go:55-58` at `70610744d`); slot 4 runs the container driver, which creates no such Secret.
      Evidence: R-23 at `6562efb`: untested. The slot runs the container driver, so no check observes a launcher-created Kubernetes Secret surviving destroy; the rest of the criterion passed.
      Residual: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/65
- [x] AC-03: A run image can be created, changed, imported by `<organization>/<id>` and destroyed, and
      a refresh never plans its replacement; removing its digest clears it; changing `kind` replaces
      it; an empty `digest` fails at plan.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverRunImage_basic` (create, change, Unicode whitespace digest refused at plan with the pin kept, digest removal read empty through the API, import by `<organization>/<id>`, `kind` replacement, destroy 404 for both ids); unit `TestTrimmedValuesRefusedAtPlan`, `TestCanonicalIDsRefusedAtPlan` passed. Limitations: none.
- [x] AC-04: An agent pool can set, change and import every native setting, and setting every reset
      value leaves the pool reading like a new one; a configuration
      that names none of them, using `tfe_agent_pool`, plans no change after apply; a create whose
      native settings the API refuses leaves an untainted pool and a warning, and the next apply
      sends only the native PATCH.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverAgentPool_nativeSettings`, `TestAccStackweaverAgentPool_createNativeRefused`; unit `TestAgentPoolCreateNativeDiagnosticsAgreeWithState`, `TestAgentPoolCreateReadBack404KeepsID`, `TestAgentPoolCreateReadBackFailureKeepsPool`, `TestAgentPoolLimitsRefuseTrimmedValues`, `TestAgentPoolRefreshNativeReadFailureKeepsPool`, `TestAgentPoolStockCreateReadBackFails`, `TestAgentPoolUpdateRefusedThenReadFailsKeepsPrior`, `TestAgentPoolUpdateRenameRefusedKeepsPrior` passed, and `make test` passed with the go-tfe goldens. Limitations: the refused, unknown-outcome and read-back failure paths are proven against an `httptest` API, since a slot cannot fail on demand.
- [x] AC-05: The agent pool data source returns the native settings and the queue depth, and with a
      key that may read the pool but not its queue depth, or with the queue depth unavailable, it
      still returns the pool, with the queue depth null and a warning carrying the reason; when
      go-tfe finds the pool but its native settings read fails, it keeps the pool id, leaves the
      settings and the queue depth null and returns a warning.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverAgentPoolDataSource_native`, `TestAccStackweaverAgentPoolDataSource_scopedReadKey` (an owner key scoped to read: pool and settings read, queue depth refused for want of runner:register, attributes null, the API's reason in the warning); unit `TestAgentPoolDataSourceQueueDepthRefusalReason`, `TestAgentPoolDataSourceQueueDepthUnavailableWarns`, `TestAgentPoolDataSourceNativeReadFailureKeepsPool` passed. Limitations: the unavailable queue depth and failed settings read are proven against an `httptest` API.
- [x] AC-06: Setting, changing and clearing an agent pool's allowed workspaces, allowed projects and
      excluded workspaces applies against the #1261 API and clearing leaves the set empty; a workspace
      moved from `agent` to `remote` reads back no pool; a `remote` workspace with a pool fails at
      plan with the provider's sentence.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverAgentPoolPolicy_relationships`, `TestAccStackweaverWorkspace_remoteClearsPool`, `TestAccStackweaverWorkspace_poolOnlyUpdate`; the go-tfe byte tests passed in `make test`. Limitations: none.
- [x] AC-07: The identity binding data source finds a binding by name; it errors on no match and on
      a match in two pools, including when the two matches are on different pages, and a filter
      (`agent_pool_id`, or `hosted` true or false) succeeds only when exactly one candidate remains,
      including a customer binding named like the hosted one; otherwise it errors.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverIdentityBindingDataSource_lookup`; unit `TestIdentityBindingLookupHostedVersusCustomer`, `TestIdentityBindingLookupHostedFalseStillAmbiguous`, `TestIdentityBindingLookupNoMatch`, `TestIdentityBindingDataSourceMapping` passed with the two-pools and paging lookup tests. Limitations: the slot has no hosted binding, so the hosted mapping is proven with a representative API response.
- [x] AC-08: The pull Secret and run image data sources find an object by id and by name.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverPullSecretDataSource_basic`, `TestAccStackweaverRunImageDataSource_basic`. Limitations: none.
- [x] AC-09: Opening the JIT token ephemeral resource returns a token that registers a launcher once,
      and neither a `stackweaver_agent_pool_jit_token` entry nor the token value appears in state.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverAgentPoolJITToken_basic` (a launcher started with the token registered, a second registration was refused, and no state file holds the token or a stored resource of that type) and `TestAccStackweaverAgentPoolJITToken_refused` (the member's token and the member's runner:register key refused with their sentences). Limitations: the launcher binary runs with the container driver.
- [x] AC-10: The hosted capacity data source reads the organization's capacity for a member and
      surfaces the 403 for a non-member.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverHostedCapacityDataSource_basic`. Limitations: none.
- [x] AC-11: The effective settings data source returns each setting's value and level for each of
      the four object kinds.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverEffectiveSettingsDataSource_kinds` (a test-owned project) and `TestAccStackweaverEffectiveSettingsDataSource_organization` (a test-created organization, deleted afterwards); unit `TestEffectiveSettingsDataSourceKinds` passed. Limitations: none.
- [x] AC-12: Every spec file Scope names exists or is updated with the surface and wire contract it
      describes, registry docs describe every new and changed attribute, including the agent pool
      resource and data source pages and a `website/docs/ephemeral-resources/` page for the token, `spec/README.md` lists the
      new surface, the README names the Stackweaver release carrying #1261, and the Stackweaver
      provider plan table matches D6.
      Evidence: Written check at `b99aba6`: 73 of 73 greps over the spec files Scope names, the relationship specs' `data` and `[]` rules, the workspace spec's mode, pool and move rules, the agent pool, JIT, pull Secret, run image, identity binding and workspace registry pages and specs, `spec/README.md` and the README's 5.142.1 line passed; the Stackweaver plan table at Stackweaver `origin/main` `950753bcf` passed its 11 checks (no pool `kind`, hosted capacity row with #1285, queue-depth attributes, the organization-wide binding route, the inventory effective settings route, the `hosted` forms and diagnostic, the relationship resources, the stored-mode pool-only update, the pull Secret deletion rule). `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test); `TestAccStackweaverIdentityBinding_replaceInheritedOnInventory` passed. Limitations: a written check.
- [x] AC-13: A workspace's agent pool and identity binding change together in one apply, with no
      fallback in between, when its stored execution mode is agent or the same apply sets it to
      agent, and go-tfe's request bytes for that update are unchanged.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test). Passed: `TestAccStackweaverIdentityBinding_crossPoolMove`, `TestAccStackweaverIdentityBinding_inheritedAgentMove`; unit `TestWorkspacePoolAndBindingMoveTogether`, `TestWorkspaceMoveFromStoredRemote` (both with their go-tfe goldens), `TestWorkspaceMoveThenUpdateFailure`, `TestWorkspaceMoveThenVCSDetachFailure`, `TestWorkspaceMoveThenReadBackFailure`, `TestWorkspaceMoveLostResponseThenReadBackFailure`, `TestWorkspaceMoveRecoveryKeepsUnconfirmedValues` passed. Limitations: a pool policy edit between the move and the go-tfe update cannot be timed live, so the failure paths are proven against an `httptest` API.

## Test Plan

Acceptance tests use the muxed provider factory with the `stackweaver` provider name and read
`TFE_HOSTNAME` and `TFE_TOKEN` (an organization owner on the slot). Fixtures another unmerged feature
would provide (registry credentials, organization-level settings) are created through the Stackweaver
API with the `internal/stackweaver` client in a `PreConfig` step and deleted after the test; a test
that must change an object it did not create records the object's values first and restores exactly
those values afterwards. The provider speaks HTTPS only, so `TFE_HOSTNAME` points at a TLS terminator
in front of the slot's API port, with its certificate trusted through `SSL_CERT_DIR`, as the
Stackweaver repository's `docs/internal/setup/worktree-parallel-dev.md` describes. A test
whose fixture variable is unset skips with a message naming it when `TF_ACC` is not set, so an
ordinary unit run leaves the acceptance tests out. In an enabled acceptance run, a runner test (one
that calls `testAccRunnerPreCheck`) whose fixture is missing fails instead, naming it, so the run
cannot pass without exercising its criteria (`missingFixtureAction`, `TestRunnerFixtureMissingFails`)
(R-17 F-04); other acceptance tests, such as the platform mirror test, still skip.

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests on the create and update documents, including removal sending `"annotations": {}`. Acceptance `TestAccStackweaverIdentityBinding_basic` on a slot: create an `azure-workload-identity` binding with its client id annotation, change annotations, `ImportStateVerify`, change `agent_pool_id` and check a replacement is planned (`plancheck.ResourceActionReplace`), an `ExpectError` step with mechanism `bogus`. `TestAccStackweaverIdentityBinding_clearAnnotations`: a `gcp-workload-identity` binding with `reference = true` and one annotation, then the annotation removed, reads empty annotations through the API. Both tests record every binding id they held, the replaced one included, and their `CheckDestroy` reads each from the API and requires 404. `TestAccStackweaverIdentityBinding_moveConsumer`: a workspace on the pool selects an old binding, a new binding is added and the workspace moves to it, then the old one is removed; `stackweaver_effective_settings` reads the selected binding at level `workspace` at every step, and `CheckDestroy` requires 404 for both. Unit test `TestTrimmedValuesRefusedAtPlan`: `name` and `service_account` refuse `""`, `" "` and a value with leading or trailing ASCII or Unicode whitespace (U+00A0, U+2003, U+3000), and accept `a` U+00A0 `b`. Unit test `TestCanonicalIDsRefusedAtPlan`: `agent_pool_id` refuse an uppercase, braced, `urn:uuid:` or unhyphenated spelling of a valid UUID and accept its canonical lowercase form. `TestAccStackweaverIdentityBinding_crossPoolInheritedBlocks`: a workspace selecting no binding resolves its project's pool A binding (level `project`), its pool change alone to pool B fails with "belongs to another pool than the one the job runs on", and the same change with the workspace selecting pool B's binding applies (effective at level `workspace`). The inherited case proves the documented workspace-level move; the shared binding is never moved first, which the AC-12 check of the docs covers. |
| AC-02 | Acceptance `TestAccStackweaverPullSecret_basic`: a registry credential created through the API, a Secret using it, change `registry`, import, then a `reference = true` Secret without a credential; `CheckDestroy` reads both Secrets' ids from the API and requires 404. Unit test `TestTrimmedValuesRefusedAtPlan` covers `name`, `secret_name` and `registry`. Unit test `TestPullSecretCredentialRule`: a created Secret without a credential is refused with the API's sentence, a reference Secret is not. In the acceptance test, removing the credential with `reference` false fails at plan with "a pull Secret Stackweaver creates needs registry-credential-id", and with `reference = true` applies and the API holds no credential. Unit test `TestCanonicalIDsRefusedAtPlan`: `agent_pool_id` and `registry_credential_id` refuse an uppercase, braced, `urn:uuid:` or unhyphenated spelling of a valid UUID and accept its canonical lowercase form. In the acceptance test, the fixture credential's id in uppercase fails at plan with "must be a UUID in canonical lowercase form". `CheckDestroy` requires 404 for every recorded pull Secret id, which is the Stackweaver record AC-02 names; the Kubernetes Secret a launcher created is not managed by the provider and is left to the operator, which the per-resource spec's criterion 4 and the registry page state and the AC-12 check reconciles. No live proof covers the Secret staying in the cluster: only the Kubernetes driver creates it, and slot 4's launchers use the container driver. The evidence for the docs statement is the API code, `PullSecretRepository.Delete` in `core/repository/pull_secret.go:55-58` at `70610744d`, which deletes the record only and leaves the Kubernetes Secret for the operator. |
| AC-03 | Unit tests: removing `digest` sends `"digest": ""`; a read never overwrites `organization` from the relationship; `digest = ""` fails validation. Acceptance `TestAccStackweaverRunImage_basic`: create an `ansible` image, `plancheck.ExpectEmptyPlan` on the next plan, change `image` and `digest`, remove `digest` and read it empty through the API, import with ID `<organization>/<id>` and `ImportStateVerify`, change `kind` and check a replacement is planned; before the removal, a digest of a space, U+00A0 and U+2003 fails at plan and the API still holds the previous digest; `CheckDestroy` reads both image ids, the replaced one included, and requires 404. Unit test `TestTrimmedValuesRefusedAtPlan` covers `name`, `image` and `digest`. Unit test `TestCanonicalIDsRefusedAtPlan`: `registry_credential_id` refuse an uppercase, braced, `urn:uuid:` or unhyphenated spelling of a valid UUID and accept its canonical lowercase form. |
| AC-04 | Unit tests: the native PATCH document carries only the native attributes; go-tfe's request equals a golden captured from the resource at `2238b26`; a create whose native PATCH answers 422 returns a warning, no error, and state holding the read-back values; `TestAgentPoolCreateReadBackFailureKeepsPool`: a create whose native PATCH answers 422 and whose read-back then answers 503 returns warnings naming both, no error, and the created pool, and a refresh of that saved state with the API back reads the server's value, the real plan updates the same pool in place without `RequiresNew`, and the apply sends only the native PATCH. `TestAgentPoolLimitsRefuseTrimmedValues`: `cpu_limit` and `memory_limit` refuse whitespace-only and padded values, Unicode included, and accept `""`. In `TestAccStackweaverAgentPool_nativeSettings`, a `cpu_limit` of a space and U+00A0 fails at plan and the next step with the stored values plans no change. Acceptance `TestAccStackweaverAgentPool_nativeSettings`: set all five, change each, set the reset values and check through the API that the pool reads as a new pool does (`cpu-limit` and `memory-limit` empty, `keep-failed-jobs-for` 0, `limits-required` false, `local-readthrough` true), import; a `tfe_agent_pool` configuration without them applies, then `plancheck.ExpectEmptyPlan`; `TestAccStackweaverAgentPool_createNativeRefused`: a new pool with `cpu_limit = "1m"` applies with the warning and no taint, and the next apply with `cpu_limit = "500m"` plans an in-place update. In `TestAccStackweaverAgentPool_nativeSettings`, with `limits_required = true` and both limits set, clearing both limits while `limits_required` stays true fails with "limits-required needs a cpu-limit or a memory-limit", and the reset step that clears the limits and sets `limits_required = false` together applies. `TestAgentPoolCreateNativeDiagnosticsAgreeWithState`, for a refused (422) and an unknown-outcome (503) PATCH, each with and without a working read-back: the create returns exactly one warning, saying "refused" or "unknown" and naming `cpu_limit`; with the read-back it says the pool holds "values Stackweaver holds" and the state holds the server's `cpu_limit`; without it, it names the "configured values" as "not confirmed" and asks to "refresh", and the state holds the configured `cpu_limit`. `TestAgentPoolRefreshNativeReadFailureKeepsPool`: with go-tfe reading the pool and the native settings read answering 503 or 404, a refresh keeps the pool and its prior `cpu_limit` and `keep_failed_jobs_for`, with one warning carrying the reason and "not confirmed". `TestAgentPoolCreateReadBack404KeepsID`: go-tfe answers 404 on the read-back right after the create; the create returns one warning naming `apool-1`, "not found", the "configured values" and "refresh", and the state keeps the id and the configured `cpu_limit`; an ordinary refresh that then meets the 404 removes the pool. `TestAgentPoolUpdateRefusedThenReadFailsKeepsPrior`: an update to `cpu_limit = "1m"` is refused (422) and the read-back answers 503; the update returns an error, the saved `cpu_limit` is the prior `500m`, and a refresh with the read still failing keeps `500m`. `TestAgentPoolUpdateRenameRefusedKeepsPrior`: a mixed update of the name and `cpu_limit` whose rename go-tfe refuses with 409 sends no native write, saves the prior name and `cpu_limit`, and a refresh with the settings read failing keeps `500m`. `TestAgentPoolStockCreateReadBackFails`: a create with no native setting configured sends no native write, and when its read-back answers 503 it returns one warning that keeps `apool-1`, carries the reason, asks to "refresh" and lists no applied settings. |
| AC-05 | Unit test with `httptest`: a queue-depth read answered 403 leaves the queue-depth attributes null, returns a warning, and keeps the settings. `TestAgentPoolDataSourceQueueDepthRefusalReason`: a 403 for another reason ("the key owner may not manage the organization's agent pools") keeps that reason in the warning, states the rule by credential type (user credential, scoped key with `runner:register` and a permitted owner, agent token of the pool) and does not name the scope as the only requirement. Acceptance `TestAccStackweaverAgentPoolDataSource_native`: the data source reads the pool's settings and a queue depth with `capacity` and `headroom` present. Acceptance `TestAccStackweaverAgentPoolDataSource_scopedReadKey` on the slot: the owner's organization key scoped to `org:<id>:read` (`STACKWEAVER_ACC_OWNER_READ_TOKEN`, written by `/home/m/code/provider-acc/seed.py` and inserted into slot 4's `sw_wt_4` the same way) reads the pool and its native settings with no error, the queue-depth attributes are absent from state, and the one warning carries "API key does not have the launcher registration scope (runner:register) for this organization". `TestAgentPoolDataSourceQueueDepthUnavailableWarns`, replacing the test that required a hard error: a queue-depth read answered 500 and one whose response is lost each keep the pool id and settings, leave every queue-depth attribute null and return one warning carrying the reason; the lookup by name, which a configuration that uses only the pool's id depends on, does not fail. `TestAgentPoolDataSourceNativeReadFailureKeepsPool`: go-tfe finds the pool and the native settings read answers 503; the lookup keeps the pool id, leaves the settings and the queue depth null, and returns one warning with the reason. |
| AC-06 | Unit tests pinning go-tfe's bytes for set, change and empty set on the three relationship resources. Acceptance `TestAccStackweaverAgentPoolPolicy_relationships` and `TestAccStackweaverWorkspace_remoteClearsPool` against a slot running the #1261 API: set two workspaces, change to one, clear, read through the API an empty set; a workspace moved from `agent` to `remote` reads `agent_pool_id` empty and a plan is empty; an `ExpectError` step for `remote` with a pool matching "execution_mode must be set to 'agent' to assign agent_pool_id". `TestAccStackweaverWorkspace_poolOnlyUpdate`: with `execution_mode` left out, an existing agent workspace moves from pool A to pool B (the API's `agent-pool` relationship reads pool B), and a remote workspace given a pool is refused with "agent-pool-id needs execution-mode agent". |
| AC-07 | Unit tests with an `httptest` server: two pools with the same binding name (error lists both pools), a customer binding named like the hosted one resolved by `hosted = true` and by `agent_pool_id`, and a collision split across pages 1 and 2 of 100 (both pages requested, error raised). Acceptance `TestAccStackweaverIdentityBindingDataSource_lookup`: a binding found by name on a slot. `TestIdentityBindingDataSourceMapping`: a hosted, deployment-managed binding maps `hosted` and `deployment_managed` true and `agent_pool_id` to the hosted pool id from the `agent-pool` relationship; a slot has no hosted binding to look up live. `TestIdentityBindingLookupHostedVersusCustomer` also resolves the customer binding with `hosted = false`. `TestIdentityBindingLookupHostedFalseStillAmbiguous`: with a hosted binding and two customer bindings of the same name, `hosted = false` is an error naming both pools and ending "set agent_pool_id instead of hosted to choose one", and `agent_pool_id` alone resolves one. `TestIdentityBindingLookupNoMatch`: no binding of the name is an error naming the organization and the name. |
| AC-08 | Acceptance `TestAccStackweaverPullSecretDataSource_basic` and `TestAccStackweaverRunImageDataSource_basic`: lookup by id and by name equals the resource's attributes. |
| AC-09 | Acceptance `TestAccStackweaverAgentPoolJITToken_basic`: a `terraform_data` resource's `local-exec` provisioner receives the token through an ephemeral reference, writes it to a file in the test's temporary directory and starts `stackweaver-launcher --single` with it detached under a 120-second timeout. The test then reads the file, waits (bounded) until the launcher appears in `GET /organizations/:name/runners`, starts a second launcher with the same token and expects its registration to be refused, stops the first launcher, and checks that `terraform show -json` holds no `stackweaver_agent_pool_jit_token` entry and does not contain the token value, and that no state file in the test's Terraform working directory contains the token, in its text or in any instance's base64-decoded provider-private state, or stores a resource of that type. The test never prints the token. `TestAccStackweaverAgentPoolJITToken_refused`: a member's token that may not manage agent pools fails to open the token with "You do not have permission to manage agent pools", and the same member's organization key scoped to `runner:register` (`STACKWEAVER_ACC_MEMBER_RUNNER_TOKEN`, seeded into the slot) passes the scope check and fails with "the owner of this key may not manage the organization's agent pools". |
| AC-10 | Acceptance `TestAccStackweaverHostedCapacityDataSource_basic` with `TFE_TOKEN`: the data source reads `max_concurrent_jobs` and `launchers_online`; with `STACKWEAVER_ACC_OTHER_ORG_TOKEN` (an owner of another organization) it expects "You are not a member of this organization". |
| AC-11 | Unit test `TestEffectiveSettingsDataSourceKinds`: for each of the four object kinds, the complete returned map of settings, values and levels reaches state. Acceptance `TestAccStackweaverEffectiveSettingsDataSource_kinds`: a project the test owns sets `run_timeout` and, in a second step, `identity_binding_id`; for a workspace, a job template and an inventory source under it the run timeout reads back with level `project`, and for an inventory the identity binding does. `TestAccStackweaverEffectiveSettingsDataSource_organization`: an organization the test creates with the platform administrator fixture token, with its own pool, binding and workspace, sets its run timeout and identity binding; the workspace reads both at level `organization`, and the organization is deleted afterwards. Neither test changes the shared fixture organization. |
| AC-12 | Written check: each spec file Scope names exists at the feature head and names its surface's attributes and, for the three agent pool relationship specs (`tfe_agent_pool_allowed_workspaces`, `_allowed_projects`, `_excluded_workspaces`), the typed `data` array and `[]` clearing rule (`grep` per file), and for `spec/resources/tfe_workspace.md` the mode and pool assignment rules (`execution-mode` `remote` clearing the pool, the provider's "execution_mode must be set to 'agent' to assign agent_pool_id" for a configured mode and the API's check against the stored mode for a pool-only update, and the one-request pool and binding move); each new or changed attribute appears in its `website/docs/` page (`grep` per name, including `website/docs/r/agent_pool.html.markdown` and `website/docs/d/agent_pool.html.markdown`), and `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown` exists; `spec/README.md` lists the new names; the README compatibility section names the Stackweaver release carrying #1261; the Stackweaver plan table's agent pool rows publish only the attributes Scope gives the pool (no `kind`, which Scope excludes; the data source's `pending_by_engine`, `capacity`, `in_flight` and `headroom`), its agent pool row no longer lists hosted settings and its hosted capacity row lists the data source and names the follow-up resource. The registry pages and spec files of the identity binding and the run image state the deletion cascade and the move order (`grep -n 'Replacing a'` on both pages), and the pull Secret page states that removing the credential needs `reference = true`. The identity binding page gives the cross-pool move as `agent_pool_id` and `identity_binding_id` changed in the same apply and the inherited-binding caveat with its check through `stackweaver_effective_settings`; the identity binding, pull Secret and run image pages and spec files state that `agent_pool_id` and `registry_credential_id` must be canonical lowercase UUIDs; and the data source page states the hosted binding's pool id; the run image page limits the move to the same `kind` and `organization` and names `run_image_id`, `tofu_run_image_id` and `ansible_run_image_id`; the agent pool resource page and spec state that `cpu_limit` and `memory_limit` refuse surrounding whitespace and reset with `""`; the agent pool data source and JIT pages state access per credential type (`grep` per phrase). The identity binding page leads its pool move with the workspace-level change, warns against moving a project's or organization's binding to another pool before the workspaces that inherit it have moved, and names `stackweaver_effective_settings` for recording and checking selections. The check for `website/docs/r/identity_binding.html.markdown` requires `identity_binding_id` on workspaces, projects, organizations, job templates, inventory sources and each VCS inventory, a final sweep of all consumers immediately before deletion, and a rule that only the operator performing the migration may change selections from the first check until deletion succeeds. The check for `website/docs/r/run_image.html.markdown` requires `run_image_id` on workspaces, job templates and inventory sources, and `tofu_run_image_id` and `ansible_run_image_id` on projects and organizations. It also requires a final sweep of all consumers immediately before deletion and a rule that only the operator performing the migration may change selections from the first check until deletion succeeds. Both specs name the same selection attributes as their pages. The identity binding page and spec give the replacement binding its own `service_account` name, never the old binding's, and have a step that prepares the replacement binding's identity as Stackweaver's identity bindings guide describes, naming or linking that guide (`https://stackweaver.sh/docs/user-guides/launchers/identity-bindings-and-pull-secrets`), and confirms a job using the new binding authenticates as intended before consumers switch, with no ServiceAccount mechanics of their own; the agent pool page and spec state that clearing the last limit needs `limits_required = false` or the other limit kept. The pull Secret page and spec state that a destroy deletes the Stackweaver record only and leaves a Kubernetes Secret the launcher created for the operator. The identity binding and run image pages and spec files check project and organization selections directly (the resources' attributes or `GET /api/v2/projects/:id` and `GET /api/v2/organizations/:name`) and use `stackweaver_effective_settings` only for workspaces, job templates, inventory sources and inventories. The pull Secret spec's criterion 4 names the Stackweaver record a destroy removes and agrees with its Delete contract and the registry page on the operator's cleanup of a launcher-created Kubernetes Secret. The binding and run image procedures record every selection of the old object before the change, require each to read the replacement's ID before deletion, and explain that the final sweep must confirm nothing selects the old object because deleting it clears every selection that exists at that moment; the binding page and specs state that the move needs the workspace's stored `execution_mode` to be `agent` or set in the same apply. The Stackweaver plan table names `GET /api/v2/organizations/:name/identity-bindings` on the identity binding data source row and `/ansible/inventories/:id/effective-settings` with the four object kinds on the effective settings row. The binding and run image procedures use the reported `level` to change a direct selection where it is made and to verify an inherited one after its parent changes. The Stackweaver plan table's identity binding data source row gives `hosted` left out, true and false, and the error asking for `agent_pool_id` in place of `hosted` when several customer bindings still match. Acceptance `TestAccStackweaverIdentityBinding_replaceInheritedOnInventory`: a static inventory resolves its project's old binding at level `project`, a direct `identity-binding-id` on it is refused by the API with "identity-binding-id is set only on an inventory of type vcs" (so it can only inherit), and after the project points at the replacement the inventory resolves the replacement's id at level `project` before the old binding is removed. The identity binding page and spec make no claim about where Ansible work runs: they say moving job templates, inventory sources and inventories to a binding on another pool depends on Stackweaver's placement of Ansible work, which the provider does not drive, and the page links michielvha/stackweaver#1328. The Stackweaver plan table's #1261 rows name `stackweaver_agent_pool_allowed_workspaces`, `_allowed_projects` and `_excluded_workspaces` (with their `tfe_` names) for the policy relationships, and the workspace row says a configured non-agent `execution_mode` with a pool fails at plan while a pool-only update is checked by the API against the stored mode. The Stackweaver plan table's pull Secret row says deletion is refused (409) only for an externally declared Secret that is not a reference, so an externally declared reference Secret deletes, and that a destroy removes the Stackweaver record only. `website/docs/r/workspace.html.markdown` says to set `execution_mode = "agent"` in the same apply as the pool and binding change when the workspace's own `execution_mode` is `remote`. |
| AC-13 | Unit test `TestWorkspacePoolAndBindingMoveTogether`: with the `levelAPI` capture, an update from pool `apool-a` and binding `ib-a` to `apool-b` and `ib-b` sends first a native `PATCH /api/v2/workspaces/ws-1` with `{"data":{"attributes":{"agent-pool-id":"apool-b","execution-mode":"agent","identity-binding-id":"ib-b"},"type":"workspaces"}}`, no other native write, and go-tfe writes equal to `testdata/workspace_gotfe_pool_move.golden`, captured from the resource before the change. Acceptance `TestAccStackweaverIdentityBinding_crossPoolMove` on two pools: a workspace on pool A with pool A's binding moves to pool B and pool B's binding in one apply, planned as an in-place update, and `stackweaver_effective_settings` reads pool B's binding at level `workspace`. `TestWorkspaceMoveThenUpdateFailure`: the move commits and go-tfe's update is refused with the API's "Workspace is not allowed to use this agent pool"; the error contains that reason, "already moved", `apool-b` and `ib-b`; the saved state holds `apool-b`, `ib-b` and the server's unchanged description; a refresh reads the same; the retry with the refusal lifted plans an in-place update (no `RequiresNew`), sends no native write and saves the new description. `TestWorkspaceMoveThenVCSDetachFailure`: after the move, the VCS detach is refused; the error carries the refusal, "already moved", `apool-b`, `ib-b` and "the state holds what Stackweaver has", and the saved state holds `apool-b`, `ib-b` and the VCS connection Stackweaver still has. `TestWorkspaceMoveThenReadBackFailure`: after the move, the update is refused with "Workspace is excluded from this agent pool" and the read-back answers 503; the error carries both, "already moved", the pool, the binding and "refresh", and not "the state holds what Stackweaver has"; the saved state holds no unapplied planned value; a refresh with the API back reads `apool-b` and `ib-b`, and the retry succeeds with no native write. `TestWorkspaceMoveLostResponseThenReadBackFailure`: the fake API applies the move and closes the connection without answering, and the read-back answers 503; the error names the pool and binding, says the move "may have" been applied and asks for a refresh, and does not claim "the state holds what Stackweaver has"; the saved state keeps `apool-a`, `ib-a` and no unapplied value; a refresh with the API back reads `apool-b` and `ib-b`, and the retry succeeds with no native write. `TestWorkspaceMoveRecoveryKeepsUnconfirmedValues`, for a refused move and for an update refused after the move, each with a successful read-back while `force_delete` changes from false to true in the same plan: the saved `force_delete` stays false, and a destroy from that state, with the caller allowed to force delete, sends the safe-delete request and no DELETE. `TestWorkspaceMoveFromStoredRemote`: from a stored `remote` mode, an update to `execution_mode = "agent"`, pool `apool-b` and binding `ib-b` sends first the native move PATCH with all three and no other native write, and go-tfe's writes equal `testdata/workspace_gotfe_mode_move.golden`. Acceptance `TestAccStackweaverIdentityBinding_inheritedAgentMove` on two pools: the workspace runs on pool A through its project's default execution settings (stored mode `remote`, effective `agent_pool_id` pool A at level `project`); a pool and binding change without the mode is refused with "agent-pool-id needs execution-mode agent"; the same change with `execution_mode = "agent"` applies and the effective binding is pool B's at level `workspace`. |

## Tasks

- [x] T1 `internal/provider/acceptance_helpers_test.go` - the acceptance harness as the Ansible parity feature defines it (factory under `stackweaver`, environment reading, skip helper, API fixture helpers that record and restore what they change); reused unchanged if that feature lands first; `go test ./internal/provider/ -run TestAccStackweaver` without `TF_ACC` skips cleanly (AC-01 to AC-11)
      Evidence: the harness file is the one the Ansible parity feature added (`c53cbdd` on feat/ansible-runner-settings), copied unchanged; `go test ./internal/provider/ -run TestAccStackweaver -count=1 -v` skips `TestAccStackweaverHarness` cleanly without `TF_ACC`; task rungs build, unit and lint exit 0. Restoring changed objects is done per test (T13's AC-11 test records and restores the organization values).
- [x] T2 `internal/stackweaver/identity_binding_test.go`, `internal/stackweaver/pull_secret_test.go`, `internal/stackweaver/run_image_test.go` - failing request and response tests for the three services: create and update documents with removal sending `{}` or `""`, the D1 read mappings (empty map and `""` to null, null stays null), JSON:API types, and the paged organization list; they fail because the services do not exist (AC-01, AC-02, AC-03, AC-07, AC-08)
      Evidence: before T3, `go vet ./internal/stackweaver/` failed with "undefined: NewIdentityBindingsService": the services did not exist. The tests are `TestIdentityBindingDocuments`, `TestIdentityBindingListOrganizationReadsEveryPage`, `TestPullSecretDocuments` and `TestRunImageDocuments`, with this feature's own capture helpers in `runner_resources_capture_test.go`. Committed with T3 because the failing tests alone fail the build rung.
- [x] T3 `internal/stackweaver/identity_binding.go`, `internal/stackweaver/pull_secret.go`, `internal/stackweaver/run_image.go` - the three native services; T2 passes (AC-01, AC-02, AC-03, AC-07, AC-08)
      Evidence: `go test ./internal/stackweaver/ -count=1` passes: the create documents carry the attributes, empty annotations and `""` digest or credential are sent to clear, null `registry-credential-id` and `object-present` decode as empty and nil, and the organization binding list requests pages 1 and 2 at size 100 and returns both; task rungs build, unit and lint exit 0 at this commit.
- [x] T4 `internal/provider/resource_stackweaver_identity_binding_test.go`, `internal/provider/resource_stackweaver_pull_secret_test.go`, `internal/provider/resource_stackweaver_run_image_test.go` - failing schema and plan tests (Required/Optional markers, mechanism and kind enumerations, empty values refused, run image `organization` never read from the relationship) and the acceptance tests `TestAccStackweaverIdentityBinding_basic`, `TestAccStackweaverIdentityBinding_clearAnnotations`, `TestAccStackweaverPullSecret_basic`, `TestAccStackweaverRunImage_basic`; they fail because the resources are not registered (AC-01, AC-02, AC-03)
      Evidence: before T5, `go test ./internal/provider/ -run 'TestIdentityBindingResource|TestIdentityBindingCreateDocument|TestIdentityBindingUpdateDocument|TestIdentityBindingReadMapping|TestPullSecretResourceSchema|TestPullSecretDocuments|TestPullSecretReadMapping|TestRunImage' -count=1` failed to build with "undefined: NewIdentityBindingResource", "undefined: modelStackweaverIdentityBinding", "undefined: identityBindingCreateOptions", "undefined: modelStackweaverPullSecret" and "undefined: modelStackweaverRunImage": the resources did not exist. The four acceptance tests skip without `TF_ACC` and, with it, name the unset `TFE_HOSTNAME`, `TFE_TOKEN` and `STACKWEAVER_ACC_ORGANIZATION`; their pool and registry credential fixtures are created with `testAccCreate`. Committed with T5 because the failing tests alone fail the build rung.
- [x] T5 `internal/provider/resource_stackweaver_identity_binding.go`, `internal/provider/resource_stackweaver_pull_secret.go`, `internal/provider/resource_stackweaver_run_image.go`, `internal/provider/provider_next.go` - the three resources with the D1 import IDs; T4's unit tests pass (AC-01, AC-02, AC-03)
      Evidence: the same `go test` command passes all 13 unit tests (markers, ForceNew on `agent_pool_id`, `organization` and `kind`, the mechanism and kind enumerations, empty values refused, create documents, removal sending `"annotations":{}` and `""`, updates sending only changed attributes, the null read mappings, `organization` kept on read, the `<organization>/<id>` import ID checked against the organization's list); `gofmt -l` lists none of the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T6 `internal/provider/data_source_stackweaver_identity_binding_test.go`, `internal/provider/data_source_stackweaver_pull_secret_test.go`, `internal/provider/data_source_stackweaver_run_image_test.go` - failing `httptest` tests for the D4 lookup (same name in two pools listing both, hosted versus customer name, a collision split across pages 1 and 2, no match) and the id and name lookups, plus the acceptance tests of AC-07 and AC-08; they fail because the data sources do not exist (AC-07, AC-08)
      Evidence: before T7, `go test ./internal/provider/ -run 'TestIdentityBindingDataSource|TestIdentityBindingLookup|TestPullSecretDataSource|TestPullSecretLookup|TestRunImageDataSource|TestRunImageLookup' -count=1` failed to build with "undefined: NewIdentityBindingDataSource" and "undefined: findIdentityBinding": the data sources did not exist. The three acceptance tests skip without `TF_ACC` and, with it, name the unset `TFE_HOSTNAME`, `TFE_TOKEN` and `STACKWEAVER_ACC_ORGANIZATION`; their pool and registry credential fixtures are created with `testAccCreate`. Committed with T7 because the failing tests alone fail the build rung.
- [x] T7 `internal/provider/data_source_stackweaver_identity_binding.go`, `internal/provider/data_source_stackweaver_pull_secret.go`, `internal/provider/data_source_stackweaver_run_image.go`, `internal/provider/provider_next.go` - the three data sources; T6's unit tests pass (AC-07, AC-08)
      Evidence: the same `go test` command passes all 12 unit tests (two pools listing both pool names and asking for `agent_pool_id` or `hosted`, a hosted and a customer binding of one name resolved by `hosted` and by `agent_pool_id`, a collision across pages 1 and 2 at size 100 with both pages requested, no match naming organization and name, `agent_pool_id` conflicting with `hosted`, the pull Secret id and name forms, the run image id and name forms within the required organization, and the null read mappings); `gofmt -l` lists none of the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T8 `internal/provider/native_seam_test.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go` - failing tests: `nativePatch` sends only changed attributes and nothing when empty; the agent pool's go-tfe request equals a golden captured at `2238b26`; a create whose native PATCH answers 422 returns a warning, no error, and read-back state; the reset values read like a new pool; plus `TestAccStackweaverAgentPool_nativeSettings` and `TestAccStackweaverAgentPool_createNativeRefused`; they fail because the seam does not exist (AC-04)
      Evidence: before T9, `go test ./internal/provider/ -run 'TestNative|TestAgentPool|TestAccStackweaverAgentPool_' -count=1` failed to build with "c.nativePatch undefined", "c.nativeRead undefined" and "undefined: nativeInt"; with the seam tests set aside, the agent pool tests failed on behaviour: "attribute cpu_limit is missing" (all five), "the agent pool create must be a CreateContext", no native PATCH after create, "diagnostics = [], want one warning" for the refused create, and no PATCH for the reset values. `TestAgentPoolGoTFERequestsMatchGolden` passed on the unchanged resource; its goldens `internal/provider/testdata/agent_pool_gotfe_create.golden` and `agent_pool_gotfe_update.golden` were captured from the resource as it is at `2238b26` (unchanged at the branch head) through `schema.Resource.Diff` and `Apply` against an `httptest` API. The two acceptance tests skip without `TF_ACC` and name the unset `TFE_HOSTNAME`, `TFE_TOKEN` and `STACKWEAVER_ACC_ORGANIZATION`. Committed with T9 because the failing tests alone fail the build rung.
- [x] T9 `internal/provider/native_seam.go`, `internal/provider/resource_tfe_agent_pool.go` - the seam helper (added here unless the organization settings feature landed it first) and the five native pool settings in a marked seam, create as `CreateContext`; T8's unit tests pass (AC-04)
      Evidence: the same `go test` command passes all 10 unit tests: `nativePatch` sends one PATCH with only the given attributes and nothing for an empty map, keeps the API's 422 sentence, `nativeRead` decodes the attributes; go-tfe's create and update bodies equal the `2238b26` goldens byte for byte with all five native settings configured; a create sends one native PATCH with exactly the five wire keys, none when the configuration names none, and an update of one setting sends only the native PATCH (go-tfe is skipped when no TFE attribute changed); a create whose native PATCH answers 422 returns one warning naming `cpu_limit` and the API sentence, no error, and state holding the read-back `""`, while the same refusal on update is an error; the reset values reach the API (a configured `""` is planned through the CustomizeDiff) and the pool reads like a new pool; removing the settings plans nothing. The seam needed generic native requests, added as `Client.ReadAttributes` and `Client.PatchAttributes` in `internal/stackweaver/native_attributes.go`, and `nativeRead` and `nativePatch` are methods of `ConfiguredClient`, so SDKv2 and framework resources call them as `config.nativeRead(ctx, path)`; the test factory in `provider_test.go` now gives the SDKv2 side the native client. `gofmt -l` lists none of the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass. Outside the gate, `go test ./internal/provider/` without credentials still fails only the upstream `TestAcc*` tests and `TestConfigureEnvOrganization`, which need a token.
- [x] T10 `internal/provider/data_source_agent_pool_native_test.go` - failing tests: the data source returns the native settings and the queue depth, and a 403 on the queue-depth read leaves it null with a warning naming `runner:register`; plus `TestAccStackweaverAgentPoolDataSource_native` (AC-05)
      Evidence: before T11, `go test ./internal/provider/ -run 'TestAgentPoolDataSource|TestAccStackweaverAgentPoolDataSource_native' -count=1` failed: the nine native and queue-depth attributes were missing, the read was not a `ReadContext`, the lookup requested only `GET /api/v2/organizations/acme/agent-pools` and left every setting and queue-depth value empty, a 403 on the queue depth gave "diagnostics = [], want one warning", and a 500 on it returned no error. `TestAccStackweaverAgentPoolDataSource_native` skips without `TF_ACC` and, with it, names the unset connection variables; its pool is created with `testAccCreate` and only that pool is patched. Committed with T11 because the failing tests are on behaviour the unchanged data source lacks.
- [x] T11 `internal/provider/data_source_agent_pool.go` - native settings and queue depth in a marked seam; T10's unit tests pass (AC-05)
      Evidence: the same `go test` command passes all 4 unit tests: the data source reads `keep_failed_jobs_for`, `cpu_limit`, `memory_limit`, `limits_required`, `local_readthrough`, `pending_by_engine` (`tofu`, `ansible`, `any`), `capacity`, `in_flight` and `headroom` from the native pool and queue-depth reads; a 403 on the queue depth returns one warning naming `runner:register`, keeps the pool and its settings and leaves the queue-depth attributes absent from state (null); any other queue-depth error fails the lookup. The upstream read is unchanged and runs first inside the marked seam. `gofmt -l` lists none of the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T12 `internal/provider/resource_tfe_agent_pool_policy_test.go`, `internal/provider/resource_tfe_workspace_pool_test.go` - regression tests pinning go-tfe's bytes for set, change and empty set on the three relationship resources, and `TestAccStackweaverAgentPoolPolicy_relationships` and `TestAccStackweaverWorkspace_remoteClearsPool` against the #1261 API; the unit tests pass on the unchanged resources (AC-06)
      Evidence: `go test ./internal/provider/ -run 'TestAgentPoolPolicy|TestWorkspaceRemoteWithPool|TestAccStackweaverAgentPoolPolicy|TestAccStackweaverWorkspace_remoteClearsPool' -count=1 -v` passes on the unchanged relationship and workspace resources (`git diff 2238b26 HEAD` on the four resource files is empty). `TestAgentPoolPolicyRelationshipBytes` drives each relationship resource through `schema.DiffFromValues` and `Apply`, as the SDK's apply does, against an `httptest` API and pins go-tfe's PATCH bodies: a set sends `{"data":{"type":"agent-pools","relationships":{"allowed-workspaces":{"data":[{"type":"workspaces","id":"ws-1"},{"type":"workspaces","id":"ws-2"}]}}}}` (likewise `allowed-projects` with `projects` entries and `excluded-workspaces`), a change sends the one remaining typed entry, and a configured empty set and a destroy both send `"data":[]`. `TestWorkspaceRemoteWithPoolFailsAtPlan` gets "execution_mode must be set to 'agent' to assign agent_pool_id" from the plan of a remote workspace with a pool, and an agent workspace with a pool plans. The two acceptance tests skip without `TF_ACC` and, with it, name the unset connection variables; their pool, workspace and project fixtures are created with `testAccCreate`. `gofmt -l` lists neither new file, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass. A first draft that built the update diff with `Resource.Diff` from a hand-written state sent an extra empty workspace entry; that was the test's set state, not the resource, and the `DiffFromValues` path the SDK uses sends the bytes above.
- [x] T13 `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token_test.go`, `internal/provider/data_source_stackweaver_hosted_capacity_test.go`, `internal/provider/data_source_stackweaver_effective_settings_test.go` - failing unit tests (`expires_in` bounds; hosted capacity mapping and 403/404 sentences; effective settings map per object kind, an inventory with only `identity_binding_id`) and the acceptance tests of AC-09, AC-10 and AC-11; they fail because the surfaces do not exist (AC-09, AC-10, AC-11)
      Evidence: before T14, `go test ./internal/provider/ -run 'TestAgentPoolJITToken|TestHostedCapacity|TestEffectiveSettings|TestAccStackweaverAgentPoolJITToken|TestAccStackweaverHostedCapacity|TestAccStackweaverEffectiveSettings' -count=1` failed to build with "undefined: NewEffectiveSettingsDataSource", "undefined: NewHostedCapacityDataSource" and "undefined: NewAgentPoolJITTokenEphemeralResource": the surfaces did not exist. The three acceptance tests skip without `TF_ACC` and, with it, name what is unset: the connection variables, `STACKWEAVER_ACC_LAUNCHER` (AC-09), `STACKWEAVER_ACC_OTHER_ORG_TOKEN` (AC-10) and `STACKWEAVER_ACC_VCS_CONNECTION_ID` with `STACKWEAVER_ACC_VCS_REPOSITORY` (AC-11). AC-09 starts the launcher with `STACKWEAVER_SERVER`, `STACKWEAVER_TOKEN` and `RUNNER_AGENT_POOL_ID`, stops only the process whose pid its provisioner recorded, and checks the state the test framework reads from `terraform show -json`; AC-11 records the organization's `run-timeout` and `identity-binding-id` in its `PreConfig` step and restores exactly those with `t.Cleanup`, and builds the workspace, project, playbook, inventory, template and source with the provider's existing resources. Committed with T14 because the failing tests alone fail the build rung.
- [x] T14 `internal/stackweaver/runner_settings.go`, `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token.go`, `internal/provider/data_source_stackweaver_hosted_capacity.go`, `internal/provider/data_source_stackweaver_effective_settings.go`, `internal/provider/provider_next.go` - the JIT token, hosted capacity and effective settings client calls and surfaces (D5, D6, D7); T13's unit tests pass (AC-09, AC-10, AC-11)
      Evidence: the same `go test` command passes all 9 unit tests: `expires_in` accepts 1, 600 and 3600 and refuses 0, -5 and 3601, `token` is Sensitive, an open sends `POST /api/v2/agent-pools/apool-1/jit-token` with `{"data":{"attributes":{"expires-in":600},"type":"agent-jit-tokens"}}` (no body without `expires_in`) and returns `token` and `expires_at`, and a 403 keeps its sentence; the hosted capacity data source maps every attribute with an empty `queue_reason` as null and carries "You are not a member of this organization" (403) and "the organization has no hosted capacity" (404) unchanged, the 404 sentence kept by a `Client.send` split out of `Client.do` in `internal/stackweaver/client.go` without changing `do`; the effective settings data source requests each of the four object paths and maps every returned setting to snake case with numbers in decimal and null as `""`, an inventory holding only `identity_binding_id`, and refuses an unknown `object`. The three surfaces are registered in `provider_next.go` as `stackweaver_*` only. `gofmt -l` lists none of the changed files, `go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T15 `website/docs/r/`, `website/docs/d/`, `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown`, the `spec/` files Scope names, `spec/ephemeral-resources/stackweaver_agent_pool_jit_token.md`, `spec/README.md`, `README.md` - every surface and attribute, the #1261 wire contract on the relationship and workspace specs, and the minimum Stackweaver release carrying #1261; the AC-12 `grep` checks pass (AC-12)
      Evidence: `4f3872a` added every spec, website and `spec/README.md` change (R-5 F-02, confirmed by R-6), and `6c373d0` adds the README compatibility paragraph naming Stackweaver 5.142.1 (API image 0.17.150), the first release carrying #1261 (merged as Stackweaver `e4bbfbd59`, tag 5.142.1, synced to stackweaver-api 0.17.150). AC-12 written check at `6c373d0`: every spec file Scope names exists, the three relationship specs state the `[]` clearing rule, `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown` exists, `spec/README.md` names all six new surfaces after the merge of provider main (`4eeb663`), and `grep -n '5.142.1' README.md` finds line 73.
- [x] T16 Stackweaver repository `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md` - the runner architecture table: hosted settings off the agent pool row, no `kind` on the agent pool rows (Scope excludes it), the hosted capacity row listing the data source and naming the follow-up resource and #1285; delivered as a docs-only Stackweaver commit; the AC-12 plan check passes (AC-12)
      Evidence: Stackweaver `b7c4fccfc` on main (docs-only, 2026-12-09): in `terraform-provider-stackweaver-plan.md` the `stackweaver_agent_pool` resource row no longer lists `max_concurrent_jobs` or `placement_group`, and the `stackweaver_hosted_capacity` row reads as a member, lists `pool_id` and the other attributes of D6, and names the follow-up resource and #1285; `git show b7c4fccfc` shows the three changed rows.
      Evidence: Stackweaver `5b366d531` on main (docs-only, 2026-12-13, "docs(plan): drop the agent pool kind from the provider table"): the `stackweaver_agent_pool` resource row no longer lists a read-only `kind` and says `kind` is not exposed because the routes serve customer pools only, and the data source row names `pending_by_engine`, `capacity`, `in_flight` and `headroom` (R-13 F-05).
      Evidence: Stackweaver `47c79e0a9` on main (docs-only, "docs(plan): add the missing lookup routes to the provider table"): the `stackweaver_effective_settings` row lists `/ansible/inventories/:id/effective-settings` and the four object kinds, and the `stackweaver_identity_binding` row names `GET /api/v2/organizations/:name/identity-bindings` for the data source's organization-wide lookup (R-15 F-06).
      Evidence: Stackweaver `7a6eb4b29` on main (docs-only, "docs(plan): state the hosted filter forms in the provider table"): the identity binding data source row gives `hosted` left out, true and false, and the error asking for `agent_pool_id` in place of `hosted` when several customer bindings still match (R-16 F-04).
      Evidence: Stackweaver `f60bade30` on main (docs-only, "docs(plan): name the agent pool relationship resources in the #1261 table"): the #1261 table puts the policy relationships on `stackweaver_agent_pool_allowed_workspaces`, `_allowed_projects` and `_excluded_workspaces` (with their `tfe_` names) via `PATCH /api/v2/agent-pools/:id`, and the workspace row says a configured non-agent `execution_mode` with a pool fails at plan while a pool-only update is checked by the API against the stored mode (R-17 F-03).
      Evidence: Stackweaver `34f1f803b` on main (docs-only, "docs(plan): correct the pull Secret deletion rule in the provider table"): the pull Secret row says deletion is refused (409) only for an externally declared Secret that is not a reference Secret, and that a destroy removes the Stackweaver record only (R-18 F-04).
- [x] T17 acceptance run - every acceptance test above on a slot running the #1261 API behind a TLS terminator, with a launcher for AC-09; all pass, and the command, Stackweaver commit and result are recorded under each criterion (AC-01 to AC-11)
      Evidence: `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `d890f6f` against slot 11 (Stackweaver `f55ab24b2`, TLS terminator on localhost:9411, slot launchers, launcher binary for AC-09) on 2026-12-09: 16 passed, 0 failed, 0 skipped; recorded under AC-01 to AC-11. The first full run failed two tests on test defects (missing provider organization block, a step order that left a failed step before destroy) and skipped the hosted capacity test for want of an other-organization token; fixed in `5110f8b`, `c7dadcf` and `d890f6f`.
      Evidence (completion, 2026-12-13): `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `dbe14eb` (provider main merged) against worktree slot 4 built from Stackweaver main `70610744d`, which contains #1261 as merged (`e4bbfbd59`, release 5.142.1, API image 0.17.150), behind a TLS terminator with the slot's launchers and the launcher binary for AC-09: 35 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, a released platform test from main that needs mirror variables). Every runner test passed, including `TestAccStackweaverAgentPoolPolicy_relationships`, `TestAccStackweaverWorkspace_remoteClearsPool` and `TestAccStackweaverAgentPoolJITToken_basic`.
- [x] T18 `internal/provider/stackweaver_trimmed_values_test.go`, `internal/provider/stackweaver_trimmed_values.go`, `internal/provider/resource_stackweaver_identity_binding.go`, `internal/provider/resource_stackweaver_pull_secret.go`, `internal/provider/resource_stackweaver_run_image.go`, `internal/provider/resource_stackweaver_run_image_test.go` - R-8 F-01: failing `TestTrimmedValuesRefusedAtPlan`, then the `trimmedValue` validator on every attribute the API trims, and the whitespace digest step in `TestAccStackweaverRunImage_basic` (D1, AC-01, AC-02, AC-03)
      Evidence: `TestTrimmedValuesRefusedAtPlan` failed with 47 accepted values before the validator, then passed after `cded6e9`; `TestAccStackweaverRunImage_basic` passed on slot 4 (Stackweaver `70610744d`) with the whitespace digest step failing at plan and the API still holding the previous digest. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T19 `internal/provider/resource_stackweaver_agent_pool_native_test.go`, `internal/provider/resource_tfe_agent_pool.go` - R-8 F-03: failing `TestAgentPoolCreateReadBackFailureKeepsPool`, then a failed read-back after create returned as a warning (D2, AC-04)
      Evidence: `TestAgentPoolCreateReadBackFailureKeepsPool` failed before the change (the create returned "reading the native settings of agent pool apool-1: stackweaver: API error 503" as an error), then passed after `b03b5a4`; the other `TestAgentPool*` unit tests pass.
- [x] T20 `internal/provider/acceptance_helpers_test.go`, `internal/provider/resource_stackweaver_identity_binding_test.go`, `internal/provider/resource_stackweaver_pull_secret_test.go`, `internal/provider/resource_stackweaver_run_image_test.go`, `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token_test.go` - R-8 F-02, F-04, F-05: `CheckDestroy` with every recorded id answering 404, `TestAccStackweaverIdentityBinding_moveConsumer`, and the JIT token check of the persisted state files (AC-01, AC-02, AC-03, AC-09)
      Evidence: `30a37d3`; `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver(IdentityBinding|PullSecret|RunImage|AgentPoolJITToken|AgentPool_)' -count=1 -v` on slot 4 passed all 11 tests, including `TestAccStackweaverIdentityBinding_moveConsumer` and the destroy checks. The JIT token test's first run failed because the state check rejected any mention of the type, which `terraform_data` carries in its dependencies; the check now rejects only a stored resource of that type, and the test passed.
- [x] T21 `website/docs/r/identity_binding.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `website/docs/r/run_image.html.markdown`, `website/docs/r/pull_secret.html.markdown`, `spec/resources/stackweaver_run_image.md`, `spec/resources/stackweaver_pull_secret.md`, `spec/resources/tfe_agent_pool.md` - the binding deletion cascade and the order that avoids it, the trimmed-value rule, and the warning on a failed read-back after create (AC-12)
      Evidence: `f48aa64` adds the deletion cascade and the move order to `website/docs/r/identity_binding.html.markdown` and `spec/resources/stackweaver_identity_binding.md`, the trimmed-value rule to the run image and pull Secret pages and specs, and the read-back warning to `website/docs/r/agent_pool.html.markdown` and `spec/resources/tfe_agent_pool.md`.
- [x] T22 completion acceptance rerun - every acceptance test above on slot 4 (Stackweaver main with #1261); all pass, recorded under each criterion (AC-01 to AC-11)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `8ec0934` on slot 4 (Stackweaver main `70610744d`, with #1261), 2026-12-13: 39 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, a released platform test that needs mirror variables). The criteria stay unticked until the owner accepts this draft.
- [x] T23 `internal/provider/stackweaver_trimmed_values.go`, `internal/provider/stackweaver_trimmed_values_test.go`, `internal/provider/resource_stackweaver_run_image_test.go` - R-9 F-01: Unicode cases in `TestTrimmedValuesRefusedAtPlan` failing, then a `strings.TrimSpace`-exact validator, and the Unicode digest step (D1, AC-01, AC-02, AC-03)
      Evidence: the Unicode cases made `TestTrimmedValuesRefusedAtPlan` fail with 32 accepted values under the regex validator, and it passes after `0bb64bf`; `TestAccStackweaverRunImage_basic` passed on slot 4 with the Unicode digest step.
- [x] T24 `internal/provider/resource_tfe_agent_pool.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go` - R-9 F-03 and F-06: failing `TestAgentPoolLimitsRefuseTrimmedValues`, then `validateAgentPoolLimit`; the whitespace limit steps in `TestAccStackweaverAgentPool_nativeSettings`; `TestAgentPoolCreateReadBackFailureKeepsPool` refreshing the saved state and checking the real plan (D2, AC-04)
      Evidence: `TestAgentPoolLimitsRefuseTrimmedValues` failed (no ValidateFunc on either limit), then passed after `e9ac819`; the rewritten `TestAgentPoolCreateReadBackFailureKeepsPool` passes; `TestAccStackweaverAgentPool_nativeSettings` passed on slot 4 with the whitespace limit and convergence steps.
- [x] T25 `internal/provider/resource_stackweaver_pull_secret.go`, `internal/provider/resource_stackweaver_pull_secret_test.go` - R-9 F-08: failing `TestPullSecretCredentialRule`, then `ValidateConfig`, and the credential removal steps (D1, AC-02)
      Evidence: `TestPullSecretCredentialRule` failed to build before the rule existed, then passed after `49468eb`; `TestAccStackweaverPullSecret_basic` passed on slot 4 with the refused removal and the removal with `reference = true`.
- [x] T26 `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token_test.go` - R-9 F-05: `TestAccStackweaverAgentPoolJITToken_refused` (D5, AC-09)
      Evidence: `ed6c81b`; `TestAccStackweaverAgentPoolJITToken_refused` passed on slot 4 with the member token refused with "You do not have permission to manage agent pools".
- [x] T27 `website/docs/r/identity_binding.html.markdown`, `website/docs/r/run_image.html.markdown`, `website/docs/r/pull_secret.html.markdown`, `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `spec/resources/stackweaver_run_image.md`, `spec/resources/stackweaver_pull_secret.md`, `spec/ephemeral-resources/stackweaver_agent_pool_jit_token.md` - R-9 F-02, F-05, F-07, F-08: the cross-pool restriction, the run image cascade and move order, the credential removal rule, and the JIT permission rule (AC-12)
      Evidence: `688ce13` adds the cross-pool restriction, the run image cascade and move order, the credential removal rule and the JIT permission rule to the registry pages and spec files Scope names.
- [x] T28 `internal/provider/stackweaver_trimmed_values.go`, `internal/provider/stackweaver_trimmed_values_test.go`, `internal/provider/resource_stackweaver_identity_binding.go`, `internal/provider/resource_stackweaver_pull_secret.go`, `internal/provider/resource_stackweaver_run_image.go`, their tests - R-10 F-04: failing `TestCanonicalIDsRefusedAtPlan`, then `canonicalID` on `agent_pool_id` and `registry_credential_id`, and the uppercase credential step (D1, AC-01, AC-02, AC-03)
      Evidence: `TestCanonicalIDsRefusedAtPlan` failed with 22 accepted spellings before the validator, then passed after `2f37f39` (the older schema tests now use a canonical UUID as their valid id); `TestAccStackweaverPullSecret_basic` passed on slot 4 with the uppercase credential step failing at plan.
- [x] T29 `internal/provider/data_source_agent_pool.go`, `internal/provider/data_source_agent_pool_native_test.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go`, `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token_test.go` - R-10 F-06: failing `TestAgentPoolDataSourceQueueDepthRefusalReason`, then the warning with the API's reason and the rule by credential type; the scoped-key JIT refusal step (D2, D5, AC-05, AC-09)
      Evidence: `TestAgentPoolDataSourceQueueDepthRefusalReason` failed (the warning named only the scope and lacked the rule), then passed after `8fe5493`; `TestAccStackweaverAgentPoolJITToken_refused` passed on slot 4 with both the member token and the member's runner:register key refused with their sentences (`8013101`). The key was seeded into slot 4's `sw_wt_4` the way `/home/m/code/provider-acc/seed.py` does, which now also writes it.
- [x] T30 `internal/provider/resource_stackweaver_identity_binding_test.go` - R-10 F-01: `TestAccStackweaverIdentityBinding_crossPoolMove` and `TestAccStackweaverIdentityBinding_crossPoolInheritedBlocks` on two pools (D1, AC-01)
      Evidence: `8013101`; both tests passed on slot 4 (Stackweaver `70610744d`). The inherited test's first version failed twice on test defects: clearing the project and moving the pool in one apply raced (the API refused the move), and removing the project's argument kept its stored binding; the test now clears the project with `""` in its own apply and the effective settings data source depends on the project.
- [x] T31 `website/docs/r/identity_binding.html.markdown`, `website/docs/d/identity_binding.html.markdown`, `website/docs/r/run_image.html.markdown`, `website/docs/r/agent_pool.html.markdown`, `website/docs/d/agent_pool.html.markdown`, `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown`, and their `spec/` files - R-10 F-01, F-03, F-05, F-06, F-08: the cross-pool order, the hosted pool id, the run image move limits and attribute names, access per credential type, and the limit whitespace rule (AC-07, AC-12)
      Evidence: `4b016c9`; the AC-12 phrase checks find the cross-pool order with `identity_binding_id = ""` and `stackweaver_effective_settings`, the hosted pool id, the same-`kind` move with `run_image_id`, `tofu_run_image_id` and `ansible_run_image_id`, the limit whitespace rule with the `""` reset, and the per-credential access lists on the agent pool and JIT pages.
- [x] T32 `internal/provider/resource_tfe_workspace_test.go`, `internal/provider/testdata/workspace_gotfe_pool_move.golden`, `internal/provider/resource_tfe_workspace.go` - the one-request move: `TestWorkspacePoolAndBindingMoveTogether` failing, the golden captured from the resource before the change, then `workspacePoolBindingMove` and `workspaceNativeUpdate` leaving out the binding the move sent (D3, AC-13)
      Evidence: before the change the test failed (the first write was go-tfe's tag-bindings PATCH, and the binding went in a later native PATCH); the golden was written from the unchanged resource with `LEVEL_SETTINGS_WRITE_GOLDEN=1` and holds go-tfe's update with `agent-pool-id` `apool-b`; after `a18cf96` the test passes with go-tfe's writes equal to that golden and one native write, and the existing go-tfe goldens still pass. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T33 `internal/provider/resource_stackweaver_identity_binding_test.go` - `TestAccStackweaverIdentityBinding_crossPoolMove` as a one-apply move and `TestAccStackweaverIdentityBinding_crossPoolInheritedBlocks` with the same-apply way out (D1, AC-01, AC-13)
      Evidence: with `workspacePoolBindingMove` switched off, both failed on slot 4 (Stackweaver `70610744d`) with the API's "identity binding ... belongs to another pool than the one the job runs on" on the go-tfe update; with it (`0e50e95`), both passed, as did `TestAccStackweaverIdentityBinding_moveConsumer`, `TestAccStackweaverWorkspace_remoteClearsPool` and `TestAccStackweaverWorkspace_nativeSettings`.
- [x] T34 `website/docs/r/identity_binding.html.markdown`, `website/docs/r/workspace.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `spec/resources/tfe_workspace.md` - the one-apply move, the request sequence and the inherited-binding caveat (AC-12, AC-13)
      Evidence: `4e00cf1`; the identity binding and workspace pages say to change `agent_pool_id` and `identity_binding_id` in the same apply, the workspace spec records the native PATCH document and the golden, and no page still gives the multi-apply procedure (`grep -rn 'own apply' website/docs spec` finds none).
- [x] T35 completion acceptance rerun after the one-request move - every acceptance test on slot 4 (Stackweaver main with #1261); all pass (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `8e69bdb` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 39 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, a released platform test that needs mirror variables). The criteria stay unticked until the owner accepts this draft.
- [x] T36 `internal/provider/resource_tfe_workspace.go`, `internal/provider/resource_tfe_workspace_test.go`, `internal/provider/resource_tfe_organization_test.go`, `spec/resources/tfe_workspace.md` - R-11 F-03: `TestWorkspaceMoveThenUpdateFailure` failing, then the read-back with partial mode off and the error naming the move (D3, AC-13)
      Evidence: the fake API gained a go-tfe update refusal and the workspace's `agent-pool` relationship. Before the change the test failed: the error lacked "already moved" and the binding, and SDKv2's partial mode saved `apool-a` and `ib-a` while the fake held `apool-b` and `ib-b`. After `1db9609` it passes, with `TestWorkspacePoolAndBindingMoveTogether` and the go-tfe goldens. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass. The workspace and identity binding acceptance tests (`^TestAccStackweaver(Workspace_|IdentityBinding)`, 8 tests) passed on slot 4 (Stackweaver `70610744d`) at `b239429`; the failure path itself is proven by the unit test, since a policy edit between the two requests cannot be timed live.
- [x] T37 `internal/provider/resource_tfe_workspace.go`, `internal/provider/resource_tfe_workspace_test.go`, `internal/provider/resource_tfe_organization_test.go` - R-12 F-03 and F-04: `TestWorkspaceMoveThenVCSDetachFailure` and `TestWorkspaceMoveThenReadBackFailure` failing, the fixture refusing with `CheckPoolAccess`'s sentences, then `resourceTFEWorkspaceUpdateRest` and `workspaceFailedAfterMove` (D3, AC-13)
      Evidence: before `0d0a2a7` the VCS detach test failed (the error lacked the move and the state kept `apool-a` and `ib-a`) and the read-back test failed (the error claimed "the state holds what Stackweaver has" after a failed read, and the state recorded the unapplied description); after it both pass with `TestWorkspaceMoveThenUpdateFailure` (now refused with "Workspace is not allowed to use this agent pool"), `TestWorkspacePoolAndBindingMoveTogether` and the go-tfe goldens. The harness cannot configure nested blocks, so the VCS test puts the connection on the fake server and refreshes it into state. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T38 `internal/provider/resource_stackweaver_agent_pool_native_test.go` - R-12 F-05: the limits-required steps in `TestAccStackweaverAgentPool_nativeSettings` (D2, AC-04)
      Evidence: `5107bcf`; the test passed on slot 4 (Stackweaver `70610744d`): with `limits_required = true`, clearing both limits failed with "limits-required needs a cpu-limit or a memory-limit", and the reset step that also sets `limits_required = false` applied.
- [x] T39 `website/docs/r/identity_binding.html.markdown`, `website/docs/r/run_image.html.markdown`, `website/docs/r/agent_pool.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `spec/resources/stackweaver_run_image.md`, `spec/resources/tfe_agent_pool.md`, `spec/resources/tfe_workspace.md` - R-12 F-01, F-02, F-04, F-05: the workspace-level move first and the shared binding check, direct Ansible selections, the repeated pool check and failures after a move, the limits-required reset (AC-12)
      Evidence: `ff883a8`; the AC-12 written checks find the relationship specs' typed `data` and `[]` rules, the workspace spec's mode and pool rules and its move, `stackweaver_effective_settings` and the Ansible PATCH routes on the binding and run image pages and specs, "Do not move the shared binding first", and `limits_required = false` on the agent pool page and spec.
- [x] T40 full acceptance run after the R-12 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `3d362fa` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 39 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables). The criteria stay unticked until the owner accepts this draft.
- [x] T41 `internal/provider/resource_tfe_workspace.go`, `internal/provider/resource_tfe_workspace_test.go`, `internal/provider/resource_tfe_organization_test.go`, `spec/resources/tfe_workspace.md` - R-13 F-03: `TestWorkspaceMoveLostResponseThenReadBackFailure` failing, then `workspaceMoveFailed` (D3, AC-13)
      Evidence: the fake API gained a mode that applies the move and closes the connection without answering. Before `44df154` the test failed: the error had no refresh request and the state held the planned `apool-b`, `ib-b` and description; after it the test passes with the other move tests and the go-tfe goldens. `b32b0e8` adds the case to the workspace spec. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T42 `internal/provider/data_source_stackweaver_effective_settings_test.go` - R-13 F-04: the kinds test on a test-owned project and `TestAccStackweaverEffectiveSettingsDataSource_organization` in a test-created organization (D7, AC-11)
      Evidence: `91537af`; both passed on slot 4 (Stackweaver `70610744d`). The organization test creates its organization with `STACKWEAVER_ACC_ADMIN_TOKEN` (checked first with a create, read and delete on the slot) and deletes it in cleanup; neither test patches the fixture organization.
- [x] T43 `website/docs/r/pull_secret.html.markdown`, `spec/resources/stackweaver_pull_secret.md` - R-13 F-01: a destroy deletes the record only and leaves a launcher-created Kubernetes Secret for the operator (D1, AC-02, AC-12)
      Evidence: `b32b0e8`; both documents state it, with the 409 for a record declared outside Stackweaver that is not a reference, verified at `core/repository/pull_secret.go:55-58` and `handlers/pull_secrets.go:321-333`.
- [x] T44 this document - R-13 F-02 and F-05: the exact route and attribute pairs in D1 and AC-12, and the AC-12 check of the published pool attributes against Scope (AC-12)
      Evidence: the identity binding page and spec name all three routes with `identity-binding-id`, the run image page and spec name the job template and inventory source routes with `run-image-id` and no inventory route; T16 cites Stackweaver `5b366d531`.
- [x] T45 full acceptance run after the R-13 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `aaf2e94` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 40 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables); the new organization-level effective settings test is the fortieth. The criteria stay unticked until the owner accepts this draft.
- [x] T46 `internal/provider/resource_tfe_workspace.go`, `internal/provider/resource_tfe_workspace_test.go` - R-14 F-01: `TestWorkspaceMoveRecoveryKeepsUnconfirmedValues` failing, then `workspaceResetToPrior` in both recovery helpers (D3, AC-13)
      Evidence: before `ea3c3fe` both subtests failed with the saved `force_delete` "true"; after it both pass, and the destroy from the saved state sends `POST /workspaces/ws-1/actions/safe-delete` and no DELETE. The reset covers every attribute of the schema, so any other value the read does not set is restored the same way. The other move tests and the go-tfe goldens pass; `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T47 `internal/provider/resource_tfe_workspace_pool_test.go`, `spec/resources/tfe_workspace.md` - R-14 F-02: `TestAccStackweaverWorkspace_poolOnlyUpdate` and the configured-mode and stored-mode checks in Background, D3 and the spec (D3, AC-06, AC-12)
      Evidence: `a92485e`; both subtests passed on slot 4 (Stackweaver `70610744d`): the agent workspace moved to pool B with `execution_mode` left out, and the remote one was refused with "agent-pool-id needs execution-mode agent". go-tfe's update validation lets a pool through without a mode, so the API decides. `45211e8` updates the spec.
- [x] T48 `website/docs/r/identity_binding.html.markdown`, `website/docs/r/run_image.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `spec/resources/stackweaver_run_image.md` - R-14 F-03: project and organization selections checked directly, the data source only for the four kinds it covers (D1, AC-12)
      Evidence: `45211e8`; both procedures read project and organization selections through the resources or `GET /api/v2/projects/:id` and `GET /api/v2/organizations/:name` (attributes `identity-binding-id`, `tofu-run-image-id`, `ansible-run-image-id`, verified in `ProjectAttributes` and the organization attributes at `70610744d`).
- [x] T49 `spec/resources/stackweaver_pull_secret.md` - R-14 F-04: criterion 4 names the Stackweaver record and the operator's cleanup (AC-02, AC-12)
      Evidence: `45211e8`.
- [x] T50 `internal/provider/data_source_agent_pool_native_test.go`, `/home/m/code/provider-acc/seed.py` (outside the repository) - R-14 F-05: `TestAccStackweaverAgentPoolDataSource_scopedReadKey` (D2, AC-05)
      Evidence: a probe on slot 4 first showed an owner key scoped to `org:<id>:read` reading `GET /organizations/provider-acc/agent-pools` and `GET /agent-pools/:id` (200) and refused `GET /agent-pools/:id/queue-depth` (403 "API key does not have the launcher registration scope (runner:register) for this organization"). The key was inserted into `sw_wt_4` and `fixtures.env` as `STACKWEAVER_ACC_OWNER_READ_TOKEN`, and `seed.py` now writes it. `04e5967`; the test passed on slot 4.
- [x] T51 full acceptance run after the R-14 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `8c12485` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 42 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables); the scoped read key and pool-only update tests are the two new ones. The criteria stay unticked until the owner accepts this draft.
- [x] T52 `internal/provider/resource_tfe_workspace_test.go`, `internal/provider/testdata/workspace_gotfe_mode_move.golden`, `internal/provider/resource_stackweaver_identity_binding_test.go` - R-15 F-01: `TestWorkspaceMoveFromStoredRemote` and `TestAccStackweaverIdentityBinding_inheritedAgentMove` (D1, D3, AC-13)
      Evidence: `f22268c`. The unit test's sequence assertions passed on the unchanged code, because the move reads the planned `execution_mode`; the test pins that behaviour, and its golden was captured from the unchanged resource. The slot test passed on slot 4 (Stackweaver `70610744d`): stored mode `remote` with project-default agent execution on pool A, the pool-only change refused with "agent-pool-id needs execution-mode agent", and the change with `execution_mode = "agent"` applied.
- [x] T53 `internal/provider/data_source_agent_pool.go`, `internal/provider/data_source_agent_pool_native_test.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go` - R-15 F-03: `TestAgentPoolDataSourceQueueDepthUnavailableWarns` failing, replacing `TestAgentPoolDataSourceQueueDepthOtherErrorFails`, then the warning on any queue-depth failure (D2, AC-05)
      Evidence: before `5ac0254` both subtests failed with the lookup's hard error; after it both pass, with the 403 and scoped-key tests.
- [x] T54 `internal/provider/resource_tfe_agent_pool.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go` - R-15 F-04: `TestAgentPoolCreateNativeDiagnosticsAgreeWithState` failing, then `agentPoolCreateDiagnostics` (D2, AC-04)
      Evidence: before `b637101` all four subtests failed (no refused or unknown wording, and two warnings without a read-back); after it all pass with the earlier create tests.
- [x] T55 `internal/provider/data_source_stackweaver_identity_binding.go`, `internal/provider/data_source_stackweaver_identity_binding_test.go` - R-15 F-05: `TestIdentityBindingLookupHostedFalseStillAmbiguous` failing, then the error asking for `agent_pool_id` in place of `hosted` (D4, AC-07)
      Evidence: before `35be121` the test failed (the error offered hosted again); `63e634b` words it as a replacement, since the schema makes the two conflict; the lookup tests pass.
- [x] T56 `website/docs/r/identity_binding.html.markdown`, `website/docs/r/run_image.html.markdown`, `website/docs/r/agent_pool.html.markdown`, `website/docs/d/agent_pool.html.markdown`, `website/docs/d/identity_binding.html.markdown`, their `spec/` files and `spec/resources/tfe_workspace.md` - R-15 F-01 to F-05 in the docs (AC-12)
      Evidence: `b8ee7d6`.
- [x] T57 full acceptance run after the R-15 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `4bea39f` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 43 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables); the inherited agent move test is the new one. The criteria stay unticked until the owner accepts this draft.
- [x] T58 `internal/provider/resource_tfe_agent_pool.go`, `internal/provider/data_source_agent_pool.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go`, `internal/provider/data_source_agent_pool_native_test.go` - R-16 F-02 and F-03: `TestAgentPoolRefreshNativeReadFailureKeepsPool`, `TestAgentPoolDataSourceNativeReadFailureKeepsPool` and `TestAgentPoolCreateReadBack404KeepsID` failing, then `resourceTFEAgentPoolReadContext`, the lookup warning and the kept id (D2, AC-04, AC-05)
      Evidence: before `7afc7be` the refresh and lookup failed with the settings read's error, and the create returned no warning after a read-back 404; after it all three pass with the other agent pool tests. go-tfe v1.112.0's `AgentPool` struct has no fields for the settings, so they cannot come from go-tfe's response. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T59 `internal/provider/resource_stackweaver_identity_binding_test.go` - R-16 F-01: `TestAccStackweaverIdentityBinding_replaceInheritedOnInventory` (D1, AC-12)
      Evidence: `4b25767`; it passed on slot 4 (Stackweaver `70610744d`).
- [x] T60 `website/docs/r/identity_binding.html.markdown`, `website/docs/r/run_image.html.markdown`, `website/docs/r/agent_pool.html.markdown`, `website/docs/d/agent_pool.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `spec/resources/stackweaver_run_image.md`, `spec/resources/tfe_agent_pool.md`, `spec/data-sources/tfe_agent_pool.md` - R-16 F-01 to F-03 in the docs (AC-12)
      Evidence: `8f1328f`.
- [x] T61 full acceptance run after the R-16 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `2d7fed6` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables); the inherited inventory replacement test is the new one. The criteria stay unticked until the owner accepts this draft.
- [x] T62 `internal/provider/resource_stackweaver_identity_binding_test.go` - R-17 F-02: `TestAccStackweaverIdentityBinding_parentMoveVCSInventory` (D1, AC-12)
      Evidence: `65feb13` (helper renamed in `4802254`); it passed on slot 4 (Stackweaver `70610744d`) with the VCS fixture: the 422 on pool B before it allowed the project, then 202 and a work item on pool B.
- [x] T63 `internal/provider/acceptance_helpers_test.go`, `internal/provider/acceptance_fixture_rule_test.go`, `internal/provider/resource_stackweaver_identity_binding_test.go` - R-17 F-04: `TestRunnerFixtureMissingFails` failing, then `missingFixtureAction` and the runner registration in `testAccRunnerPreCheck` (Test Plan, all runner criteria)
      Evidence: before `a0488d5` the unit test failed to build; after it, it passes. With `TF_ACC` set and `STACKWEAVER_ACC_LAUNCHER` emptied, `TestAccStackweaverAgentPoolJITToken_basic` failed with "missing fixture: set STACKWEAVER_ACC_LAUNCHER; a runner acceptance run does not skip a test it selected"; without `TF_ACC` the acceptance tests are left out as before.
- [x] T64 `website/docs/r/identity_binding.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `spec/data-sources/tfe_agent_pool.md`, this document - R-17 F-01, F-02 and F-05 in the docs and criteria (AC-05, AC-07, AC-12)
      Evidence: `0854706`; D2 and the data source spec no longer say a failed settings read fails the lookup.
- [x] T65 full acceptance run after the R-17 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `f9126ce` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 45 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables and is not a runner test, so it still skips); the cross-pool VCS inventory test is the new one, and no runner test skipped. The criteria stay unticked until the owner accepts this draft.
- [x] T66 `internal/provider/resource_tfe_agent_pool.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go`, `spec/resources/tfe_agent_pool.md` - R-18 F-03: `TestAgentPoolUpdateRefusedThenReadFailsKeepsPrior` failing, then the prior native values restored before the update's read-back (D2, AC-04)
      Evidence: before `b20dc12` the saved `cpu_limit` was the refused `1m`; after it the test passes with the other agent pool tests.
- [x] T67 `website/docs/r/identity_binding.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, this document - R-18 F-01 and F-02: the identity binding docs narrowed to the deletion cascade, the record-and-verify replacement and the one-request workspace move; the cross-pool procedure for Ansible consumers and inherited VCS inventory syncs is a stated limit linked to michielvha/stackweaver#1328 (Scope, D1, AC-12)
      Evidence: `0631451` and this revision. `TestAccStackweaverIdentityBinding_parentMoveVCSInventory` stays: it proves the docs' remaining statement that newly queued work uses the new binding's pool. `TestAccStackweaverIdentityBinding_replaceInheritedOnInventory` stays: it proves that an inherited selection follows its parent, which the replacement procedure still states.
- [x] T68 full acceptance run after the R-18 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `26feff1` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 45 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables and is not a runner test). The criteria stay unticked until the owner accepts this draft.
- [x] T69 `internal/provider/resource_tfe_agent_pool.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go` - R-19 F-03: `TestAgentPoolUpdateRenameRefusedKeepsPrior` failing, then partial mode on a refused go-tfe update (D2, AC-04)
      Evidence: before `3b0f0fb` the saved state held the planned name and `cpu_limit`; after it the test passes with the other agent pool tests.
- [x] T70 `internal/provider/resource_stackweaver_identity_binding_test.go` - R-19 F-02: `TestAccStackweaverIdentityBinding_parentMoveVCSInventory` dropped, since the docs no longer state where Ansible work runs (AC-12)
      Evidence: `2f5a55b`; the T62 and T67 entries are history.
- [x] T71 `website/docs/r/identity_binding.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, this document - R-19 F-01, F-02 and F-04: the ServiceAccount rule for a launcher-managed replacement with the `object_present` check, no Ansible placement claim, and one AC-12 pass condition for direct selections (D1, AC-12)
      Evidence: `12f7714`. The slot's launchers use the container driver, which neither creates nor reports ServiceAccounts, so the proof of the ServiceAccount rule is the AC-12 written check.
- [x] T72 full acceptance run after the R-19 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `d28b48e` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables and is not a runner test); one fewer than T68 because the cross-pool VCS sync test was dropped. The criteria stay unticked until the owner accepts this draft.
- [x] T73 `website/docs/r/identity_binding.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `website/docs/r/workspace.html.markdown`, this document - R-20 F-01 to F-04: the separate-ServiceAccount rule and the `object_present` step replaced by a step that prepares the identity per Stackweaver's identity bindings guide and confirms a job authenticates; a Scope limit; the workspace page's stored-mode prerequisite (Scope, D1, AC-12)
      Evidence: docs only, so no code or test changed and the full acceptance run is not repeated; T72 remains the latest run. The guide's public URL answered 200 with the title "Identity bindings and pull Secrets | Stackweaver" on 2026-12-13.
- [x] T74 `internal/provider/resource_tfe_agent_pool.go`, `internal/provider/resource_stackweaver_agent_pool_native_test.go` - R-21 F-04: `TestAgentPoolStockCreateReadBackFails` failing, then a read-back warning that lists only the writes that ran (D2, AC-04)
      Evidence: before `88e110c` the warning read "applied , but reading it back failed"; after it the test passes with the other agent pool tests.
- [x] T75 `website/docs/r/identity_binding.html.markdown`, `spec/resources/stackweaver_identity_binding.md`, `website/docs/r/agent_pool.html.markdown`, `spec/resources/tfe_agent_pool.md`, this document - R-21 F-01 to F-03: the replacement's own `service_account` name, the three agent pool sequences in D2, the owner summary, the registry page and the spec, and the AC-02 proof scope (D1, D2, AC-02, AC-12)
      Evidence: `eb36ca6`.
- [x] T76 full acceptance run after the R-21 revision - every acceptance test on slot 4 (Stackweaver main with #1261) (AC-01 to AC-11, AC-13)
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `0a439ed` on slot 4 (Stackweaver main `70610744d`), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, which needs mirror variables and is not a runner test). The criteria stay unticked until the owner accepts this draft.
- [x] T77 completion run at the accepted revision - the rungs and every acceptance test on slot 4 (Stackweaver main with #1261), recorded under AC-01 to AC-13 (AC-01 to AC-13)
      Evidence: at `b99aba6`: `go build ./... && go vet ./...`, `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) passed, and the plan lint passed; `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b99aba6` on worktree slot 4 (Stackweaver main `70610744d`, TLS terminator, slot launchers on the container driver, the VCS fixture and the `STACKWEAVER_ACC_*` fixtures), 2026-12-13: 44 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, not a runner test); the 24 acceptance tests and 27 unit tests the Test Plan names all passed; the AC-12 written check passed 73 of 73 provider greps and 11 of 11 Stackweaver plan table checks at `950753bcf`.

## Open Questions

None.

## Deferred

- D-01: The `stackweaver_hosted_capacity` resource, waiting for a Stackweaver route a platform administrator can use without organization membership, tracked in [michielvha/stackweaver#1285](https://github.com/michielvha/stackweaver/issues/1285). From: owner cut on 2026-12-08. Verdict: follow-up [michielvha/stackweaver#1285](https://github.com/michielvha/stackweaver/issues/1285).
- D-02: The run image data source requires `organization` for both lookup forms and finds an id within that organization's list, so its `organization` equals the resource's; AC-08 compares all attributes; implementation follow-up. From: R-4 F-01, deferred at acceptance. Verdict: drop, the merged data source requires `organization` and looks the id up in that organization's list (`data_source_stackweaver_run_image.go`).
- D-03: A run image import lists the named organization's run images and fails, naming both values, when the id is not among them; implementation follow-up. From: R-4 F-02, deferred at acceptance. Verdict: drop, the merged import checks the id against the organization's run images and names both values (`runImageInOrganization`).
- D-04: Moving an agent workspace to `remote` while clearing its customer identity binding in the same apply is refused, because the go-tfe mode change reaches the API before the native binding reset; tracked in [vhco-pro/terraform-provider-stackweaver#58](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/58). From: R-11 F-01, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#58](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/58).
- D-05: Creating a workspace on one pool with its own binding on that pool is refused when its project or organization supplies a binding on another pool, because the go-tfe create reaches the API before the native binding is set; tracked in [vhco-pro/terraform-provider-stackweaver#59](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/59). From: R-11 F-02, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#59](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/59).
- D-06: No pre-merge check builds the signed provider packages (the Terraform Registry ZIPs, manifest and checksums of `.github/workflows/release.yml` and `.goreleaser.yml`) through the release configuration without publishing; the same item the owner deferred for the Ansible resources API parity feature, tracked in [vhco-pro/terraform-provider-stackweaver#57](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/57). From: R-12 F-07, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#57](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/57).
- D-07: The binding and run image replacement procedures confirm that no consumer still selects the old object right before deleting it, and coordinate selection changes during cutover; tracked in [vhco-pro/terraform-provider-stackweaver#64](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/64). From: R-22 F-01, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#64](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/64).
- D-08: A Kubernetes-backed check that a launcher-created Kubernetes Secret stays after a pull Secret destroy; tracked in [vhco-pro/terraform-provider-stackweaver#65](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/65). From: R-22 F-02, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#65](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/65).
- D-09: A test that a stock-field update of a pool with non-default native settings sends no native PATCH and leaves those settings as they are; tracked in [vhco-pro/terraform-provider-stackweaver#66](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/66). From: R-22 F-03, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#66](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/66).

The owner accepted this feature at `1cc6b9c` on 2026-12-13 with D-07 to D-09 deferred, in their words: "accept G2 at 1cc6b9c with F-01 to F-03 deferred" (relayed by the orchestrating session).

The owner deferred D-04 and D-05 to follow-ups on 2026-12-13, in their words: "those providers things
can be defered to follow ups but fix them sooner then later thanks" (relayed by the orchestrating
session). Each has its own issue, marked as next up.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-08 | R-1 | spec | `ae97d21` | claude-opus-5-5 | procedural | 3 blocking, 6 should-fix, 5 nits; revised |
| 2026-12-08 | R-2 | spec | `b5bd930` | claude-opus-5-5 | procedural | 2 blocking, 5 should-fix, 2 nits; revised |
| 2026-12-08 | R-3 | spec | `6dafa35` | claude-opus-5-5 | procedural | 1 blocking, 3 should-fix, 1 nit; revised |
| 2026-12-08 | R-4 | spec | `8e6bdae` | claude-opus-5-5 | procedural | 0 blocking, 1 should-fix, 1 nit; deferred to implementation, acceptance requested |
| 2026-12-09 | R-4 | spec | `8e6bdae` | n/a | n/a | accepted by owner |
| 2026-12-09 | R-5 | implementation | `c32ad41` | claude-opus-5-5 | procedural | 11 of 12 criteria met; AC-12 not met (README release line and Stackweaver plan table); 1 should-fix, 1 nit |
| 2026-12-09 | R-6 | implementation | `44f3d41` | claude-opus-5-5 | procedural | re-check of AC-09 and AC-12: 11 of 12 criteria met, R-5 F-01 resolved; AC-12 waits for the README release line; 2 nits |
| 2026-12-13 | R-7 | implementation | `7c14af9` | gpt-6.2-sol | procedural | all 12 criteria met after merging provider main and adding the README release line; 2 nits |
| 2026-12-13 | R-8 | spec | `683742c` | gpt-6.2-sol | procedural | full pass after merging provider main: 3 blocking, 4 should-fix; revising |
| 2026-12-13 | R-9 | spec | `6b9602c` | gpt-6.2-sol | procedural | re-review of the R-8 revision: 5 blocking, 5 should-fix; revising as draft |
| 2026-12-13 | R-10 | spec | `d051f91` | gpt-6.2-sol | procedural | re-review of the R-9 revision: 6 blocking, 2 should-fix; revising |
| 2026-12-13 | R-11 | spec | `b9ebd6b` | gpt-6.2-sol | procedural | re-review of the R-10 revision: 3 blocking, 3 should-fix; F-01 and F-02 are pre-existing workspace sequencing limits put to the owner for deferral |
| 2026-12-13 | R-12 | spec | `78592b3` | gpt-6.2-sol | procedural | scoped re-review of the R-11 revision: 5 blocking, 2 should-fix, 1 nit; revising |
| 2026-12-13 | R-13 | spec | `12e58c6` | gpt-6.2-sol | procedural | scoped re-review of the R-12 revision: 2 blocking, 3 should-fix; revising |
| 2026-12-13 | R-14 | spec | `c961f1e` | gpt-6.2-sol | procedural | scoped re-review of the R-13 revision: 4 blocking, 1 should-fix; revising |
| 2026-12-13 | R-15 | spec | `08be726` | gpt-6.2-sol | procedural | scoped re-review of the R-14 revision: 2 blocking, 4 should-fix; revising |
| 2026-12-13 | R-16 | spec | `4dae9fa` | gpt-6.2-sol | procedural | scoped re-review of the R-15 revision: 1 blocking, 3 should-fix; revising |
| 2026-12-13 | R-17 | spec | `d32ef11` | gpt-6.2-sol | procedural | scoped re-review of the R-16 revision: 3 blocking, 2 should-fix; revising |
| 2026-12-13 | R-18 | spec | `8724575` | gpt-6.2-sol | procedural | scoped re-review of the R-17 revision: 3 blocking, 1 should-fix; revising, with the cross-pool guide for non-Terraform consumers narrowed to a stated limit |
| 2026-12-13 | R-19 | spec | `bd16a28` | gpt-6.2-sol | procedural | scoped re-review of the R-18 revision: 2 blocking, 2 should-fix; revising |
| 2026-12-13 | R-20 | spec | `3a2deb3` | gpt-6.2-sol | procedural | scoped re-review of the R-19 revision: 3 blocking, 1 should-fix; identity readiness guidance narrowed to Stackweaver's guide |
| 2026-12-13 | R-21 | spec | `2d892db` | gpt-6.2-sol | procedural | scoped re-review of the R-20 revision: 2 blocking, 2 should-fix; revising |
| 2026-12-13 | R-22 | spec | `d8bd9ae` | gpt-6.2-sol | procedural | scoped re-review of the R-21 revision: 0 blocking, 3 should-fix, 1 nit; acceptance requested |
| 2026-12-13 | R-22 | spec | `1cc6b9c` | n/a | n/a | accepted by owner |
| 2026-12-13 | R-23 | implementation | `6562efb` | gpt-6.2-sol | procedural | 12 of 13 criteria met; AC-02 untested for the Kubernetes Secret clause, residual #65 (owner-deferred D-08); 1 nit |

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Test Plan (AC-11 row); Acceptance Criteria (AC-11); Design D7
EVIDENCE: Test Plan AC-11 says: "for a workspace, a job template, an inventory source and an inventory, an organization-level run timeout reads back with level `organization`". At d3c04fd82, `backend/internal/api/v2/handlers/effective_settings.go:113-117` (inventoryEffectiveSettings) returns only `IdentityBindingID` for an inventory. It has no `run-timeout`, and `RunTimeout` is `omitempty` (`effective_settings.go:36`). A correct implementation of the inventory case can never return a run timeout, so the proof fails. The row also does not say how the test sets an organization-level run timeout. The provider at ae97d21 has no `run_timeout` attribute anywhere under `internal/` (grep finds none), and Scope moves organization settings to a later feature.
PROPOSAL: Prove the inventory case on a setting it actually has: an organization-level `identity_binding_id` read back with level `organization`. Keep run timeout for the other three kinds. Say how the test sets the organization-level values, for example a direct API call in a PreConfig step.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D3; Background (Agent pool policy bullet, workspace updates)
EVIDENCE: D3 says "a configuration with both `remote` and a pool fails with the API's 422 sentence". At ae97d21, `internal/provider/resource_tfe_workspace.go:50-51` runs `validateAgentExecution` in CustomizeDiff, and `:1124-1126` returns "execution_mode must be set to 'agent' to assign agent_pool_id" at plan time. The request never reaches the API, so a test that expects the API's "agent-pool-id needs execution-mode agent" sentence fails a correct implementation.
PROPOSAL: Change D3 to expect the provider's existing plan-time error for that configuration, or name a configuration that does reach the API. Either way, state which sentence the test asserts.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D6; Acceptance Criteria AC-10; Test Plan AC-10; Context Owner summary (hosted capacity paragraph); Background (Hosted capacity bullet)
EVIDENCE: D6 says create and update "read the hosted pool id from the capacity endpoint and PATCH that pool", and that the resource "needs a platform administrator token". `backend/internal/api/v2/handlers/hosted_capacity.go:61-63` refuses with 403 "You are not a member of this organization" to anyone not in the organization, platform administrators included (`rbac/subject.go:125-136` checks membership only). Platform administration is a user token that carries the `platform:admin` scope, or a session (`platformadmin/service.go:106-135`). A token that only carries `platform:admin` is judged as a plain user token (`apikey/scopes_platform_test.go:38`). So on the managed SaaS, a platform administrator who is not a member of the tenant organization fails at the first read with a sentence the document never names. A user token without the scope gets the 403 even with the administrator flag. The AC-10 proof passes only because the slot's administrator is also a member. Under the api-parity lens, the document leaves out a refusal the resource will meet.
PROPOSAL: State the contract in D6 and AC-10: a user token carrying `platform:admin` whose user is a member of the organization. Then either add a Scope `Not handled:` line for non-member administrators or raise an Open Question about an API route the administrator can read. Add a proof row for the non-member and no-scope refusals.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D2
EVIDENCE: D2 says "If the native PATCH fails after a create ... the resource is saved to state with the error, so the next apply retries only the native settings rather than creating a second pool." `stackweaver_agent_pool` is the SDKv2 resource (`internal/provider/resource_tfe_agent_pool.go`). When Create returns an error after setting the ID, Terraform marks the new object tainted. The next apply then destroys and re-creates the pool; it does not retry only the native PATCH. The design describes behaviour the implementation will not have, and no criterion checks it.
PROPOSAL: Either state the taint and replacement honestly, or return a warning instead of an error and keep the read-back native values in state so the next plan shows the diff and retries the PATCH. Add a unit test for whichever is chosen.

FINDING: F-05
KIND: judgement
SEVERITY: should-fix
WHERE: Design D1 (run image `digest`, `description`; identity binding `annotations`; "Updates send only changed attributes"); Design D2 ("All five settings are Optional and Computed")
EVIDENCE: D1 defines removal only for `registry_credential_id` (send `""`). The API keeps a field it is not sent: `run_images.go:171-176` changes digest and description only when present, and `identity_bindings.go:433-438` replaces annotations only when present. An implementer following "send only changed attributes" could leave out a removed `digest` or `annotations`. The server would then keep the old value and every plan would show a diff. In D2, Optional and Computed means removing `cpu_limit` or `memory_limit` from the configuration plans no change, so a user who deletes a limit line silently keeps the limit.
PROPOSAL: For each Optional attribute, state what removal sends (`""` for digest and description, `{}` for annotations). For D2, either state the limit as a Scope line (clear by setting `""` or `0`) or send the API's empty value when a previously configured setting is removed.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter covers
EVIDENCE: covers lists `internal/stackweaver/`, five named `internal/provider/` files, `website/docs/`, `spec/` and `README.md`. Native framework resources in this repository live in `internal/provider/` as `resource_stackweaver_*.go`, `data_source_stackweaver_*.go` and `ephemeral_resource_*.go` (`ls internal/provider`). The D3 relationship resources are `internal/provider/resource_tfe_agent_pool_allowed_workspaces.go`, `_allowed_projects.go` and `_excluded_workspaces.go`, and there is also `agent_pool_helpers.go`. None of these is covered, so staleness checks and `feature_tree_clean` would miss changes to most of the feature's code.
PROPOSAL: Add the new file paths, or the matching globs, and the three relationship resource files and their tests to covers.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan (AC-02 row); Acceptance Criteria AC-02; Scope (Out of scope, `registry` credential type)
EVIDENCE: AC-02 needs a pull Secret "created with a registry credential", and the API requires a credential of type `registry` (`pull_secrets.go:156-163`). At ae97d21, `stackweaver_ansible_credential` accepts only "ssh, scm, vault, machine-ssh, aws, azure, gcp, vmware" (`internal/provider/resource_stackweaver_ansible_credential.go:146-147`). Scope places the `registry` type in another feature on `feat/ansible-runner-settings`. The proof does not say how the test gets a registry credential, and the document does not state any dependency on that feature.
PROPOSAL: Either make this feature depend on the Ansible parity feature merging first (state it in Scope and the Owner summary), or have the test create the registry credential through the API in a PreConfig step and say so in the row.

FINDING: F-08
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan (AC-10 row); Design D6 (Delete)
EVIDENCE: The AC-10 test sets `max_concurrent_jobs = 3` and a placement group on the slot organization's existing hosted pool, then changes both. D6 says Delete "changes nothing on the server", so after the test the slot's hosted capacity keeps a placement group that may have no online launchers (`reservation.go` sets QueueReasonNoHostedCapacity). Later hosted runs on the slot would then wait. The test changes an object it did not create, which goes against AGENTS.md: "A test cleans up only the objects it created."
PROPOSAL: Have the test record the original cap and group and restore them in a final step or a CheckDestroy, and say so in the row.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-12; Test Plan (AC-12 row); Scope (Registry docs, `spec/` files)
EVIDENCE: Per-resource-spec lens. `spec/` has only `resources/` and `data-sources/` (`ls spec`), and `spec/README.md` lists no ephemeral resource, so `stackweaver_agent_pool_jit_token` has no defined spec file location. D3 changes the request contract of `tfe_agent_pool_allowed_workspaces`, `_allowed_projects` and `_excluded_workspaces`, and of `tfe_workspace` pool assignment, under #1261. D2 extends `tfe_agent_pool`, which has `spec/resources/tfe_agent_pool.md` and `spec/data-sources/tfe_agent_pool.md`. AC-12's per-name grep would pass without those existing spec files recording the #1261 wire contract.
PROPOSAL: Name each spec file the feature creates or updates, including the relationship resources, `tfe_workspace` and both `tfe_agent_pool` files. Choose a home for the ephemeral resource's spec, such as `spec/ephemeral-resources/`, listed in `spec/README.md`.

FINDING: F-10
KIND: factual
SEVERITY: nit
WHERE: Design D6
EVIDENCE: Both D6 attributes are Optional. A configuration that names neither sends a PATCH without cap or group, which `agent_pools.go:917-922` answers with 404 "Agent pool not found". An organization without hosted capacity answers 404 "the organization has no hosted capacity" (`hosted_capacity.go:67-69`). D6 states neither outcome.
PROPOSAL: Require at least one of the two attributes at plan time, and state the no-hosted-capacity 404 sentence the resource surfaces.

FINDING: F-11
KIND: factual
SEVERITY: nit
WHERE: Context Background (Identity bindings, Pull Secrets, routes and provider grep citations)
EVIDENCE: "a binding whose ServiceAccount another manager declares refuses changes and deletion with 409": a name change is accepted (`identity_bindings.go:493`), and a reference binding can still be deleted (`:522`, `b.DeclaredExternally && !b.Reference`). The same holds for pull Secrets (`pull_secrets.go:298`, `:330`). "a duplicate name is 409" holds only on create: a rename onto an existing name falls to 500 in both handlers (`identity_bindings.go:506-508`, `pull_secrets.go:314-316`). The routes range `:966-994` ends at `:987`. The provider grep `-c` prints one 0 per file rather than a single 0.
PROPOSAL: Narrow the sentences to what the handlers do and fix the line range.

FINDING: F-12
KIND: judgement
SEVERITY: nit
WHERE: Design D3
EVIDENCE: D3 keeps a conditional path that replaces a go-tfe call in a forked `tfe_*` resource with a native PATCH. A scratch marshal of go-tfe v1.112.0 `AgentPoolAllowedWorkspacesUpdateOptions` and `AgentPoolAllowedProjectsUpdateOptions` with empty slices gave `"relationships":{"allowed-workspaces":{"data":[]}}` and `{"allowed-projects":{"data":[]}}`. A one-entry set gave typed `{"type":"workspaces","id":...}` entries. The provider sends empty slices on clear (`resource_tfe_agent_pool_allowed_workspaces.go:55,104,134`). The fallback is never needed.
PROPOSAL: Record the observed bytes and drop the fallback, keeping the unit tests as regression guards, so the forked resources stay on go-tfe's bytes.

FINDING: F-13
KIND: factual
SEVERITY: nit
WHERE: Design D2; Scope (`kind` read-only)
EVIDENCE: `GET /agent-pools/:id` loads with `GetCustomerByID` (`agent_pools.go:324`), and `agentPoolAttributes` defaults an empty kind to customer (`:152-154`). So the read-only `kind` the resource and data source read is always the customer value.
PROPOSAL: Say that `kind` always reads as customer through these routes, or drop it.

FINDING: F-14
KIND: factual
SEVERITY: nit
WHERE: Scope (Stackweaver provider plan table); Acceptance Criteria AC-12
EVIDENCE: The Stackweaver plan's runner architecture table at d3c04fd82 (`docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:251`) still says the `stackweaver_agent_pool` resource sets hosted `max_concurrent_jobs` and `placement_group`. Its `stackweaver_hosted_capacity` row (`:253`) lists only a data source. Scope and AC-12 only add a resource row, which leaves the plan contradicting D6.
PROPOSAL: Have the plan update also move the hosted settings off the agent pool row and change the hosted capacity row to resource and data source.

### R-2

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Test Plan (AC-09 row); Acceptance Criteria AC-09
EVIDENCE: This is outside the scoped diff: the AC-09 row and criterion are unchanged since R-1. It is reported because the proof fails a correct implementation. The row says "an `echo` resource receives the token through an ephemeral reference ... `terraform show -json` has no token", and AC-09 says "nothing about it is stored in state". The echo provider in terraform-plugin-testing v1.16.0 (go.mod:20) writes what it receives into state. `echoprovider/server.go:46` says it "stores that data into state during ApplyResourceChange", and `:124-138` copies the provider's `data` verbatim into the resource's new state. Once the token goes through `echo`, it is in state and appears in `terraform show -json`. A correct ephemeral resource therefore fails the row's last check, and AC-09 as worded cannot be observed this way.
PROPOSAL: Hand the token to the launcher through a channel that keeps nothing in state. For example, use a `local-exec` provisioner on a `terraform_data` resource, since provisioner blocks accept ephemeral values, or restate the check as "no `stackweaver_agent_pool_jit_token` entry and no token value anywhere in state" and drop `echo`. Name which in the row.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D2 (reset values); Acceptance Criteria AC-04 ("reset every native setting"); Test Plan (AC-04 row, "set the reset values")
EVIDENCE: This revision added the line in D2: "To clear one, a configuration sets its reset value: ... false for the two booleans." For `local_readthrough` the server default is on. `core/models/agent_pool.go:47` stores `LocalReadthroughDisabled bool ... default:false`, and `agent_pools.go:150` renders `LocalReadthrough: !p.LocalReadthroughDisabled`, so a new pool reads true. Sending false (`applyPoolSettings`, `agent_pools.go:902-903`) turns read-through off; it does not reset it. A user who follows D2 to "clear" the setting ends up with the cache disabled on every launcher of the pool. The AC-04 acceptance step "set the reset values" would prove that wrong state. The sibling level-settings D2 table gives a per-attribute reset value and marks a boolean whose default is false as "none (false is the default)".
PROPOSAL: Give each setting its own reset value: `""`, `""`, 0, false for `limits_required` and true for `local_readthrough`. Have the AC-04 reset step assert a pool that reads like a new one.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D1 (all three resources); Design D5; Design D7
EVIDENCE: api-parity lens. D1 names attribute keys but not the JSON:API type of any resource: `identity-bindings` (`identity_bindings.go:212`), `pull-secrets`, `run-images`, `agent-jit-tokens` (`agent_pools.go:775`), `queue-depths` (`:631`). It also says nothing of nullability. On the wire, `registry-credential-id` is a nullable string on both pull Secrets and run images (`pull_secrets.go:30`, `run_images.go:29`). `object-present` is a nullable bool (`identity_bindings.go:35`). `digest` and `description` are always present as `""` when unset (`run_images.go:28-30`). D1 defines only what removal sends (`""` or `{}`), a rule this revision added for R-1 F-05, and never says how a null or `""` read maps to state. For an Optional, non-Computed framework attribute, a read that stores `""` while the configuration omits the line plans `"" -> null` on every run, and the removal PATCH then writes `""` again. Two careful implementers would differ here, and one ships a perpetual diff.
PROPOSAL: Add a wire table to D1 and D5, as level-settings D2 has, giving each attribute's wire key, JSON:API type, nullability and read mapping. For example: `registry_credential_id` null reads as null in state, `digest` and `description` `""` read as null when unset, `object_present` null stays null.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D1 (attribute lists for all three resources)
EVIDENCE: D1 marks only some attributes Required. It gives no marker for identity binding `name`, `mechanism`, `service_account` and `per_job_sa`, pull Secret `name`, `secret_name` and `registry`, or run image `name`. The run image line reads "`image`, `digest`, `registry_credential_id` and `description` (Optional; removal sends `""`)", which makes `image` Optional with removal sending `""`. The API rejects an empty value for each of these. `validateBinding` refuses an empty name or service account (`identity_bindings.go:324-329`). The pull Secret validate refuses an empty name, secret name or registry (`pull_secrets.go:150-155`). The run image validate refuses an empty name or an invalid image (`run_images.go:136-142`). Combined with D1's rule that "an Optional attribute removed from configuration is sent as its empty value", one implementer gets a plan-time "required" error and another gets an API 422 after apply.
PROPOSAL: Mark each attribute Required, Optional or Computed. Make `name`, `mechanism`, `service_account`, `secret_name`, `registry` and `image` Required, and state `per_job_sa`'s default.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-01 ("removing its annotations clears them"); Test Plan (AC-01 row)
EVIDENCE: This revision added the removal clause. The row proves it only with a unit test of the request document (`"annotations": {}`). Its acceptance test creates a create-mode `azure-workload-identity` binding, and the API refuses that binding without its client id annotation: `identity_bindings.go:343-346` returns "a azure-workload-identity binding whose ServiceAccount Stackweaver creates needs the annotation azure.workload.identity/client-id". So the cleared end state AC-01 promises cannot hold for the binding the row creates, and nothing observes it against the API. An implementation whose removal PATCH the server ignores would still pass.
PROPOSAL: Add an acceptance step that removes annotations from a binding whose mechanism allows none, for example `gcp-workload-identity` or a `reference = true` binding, and reads them empty through the API. Alternatively, narrow AC-01 to those bindings.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-12; Test Plan (AC-12 row); Scope (Registry docs)
EVIDENCE: The AC-12 row's docs check is "each resource and data source has a `website/docs/` page". `website/docs/r/agent_pool.html.markdown` and `website/docs/d/agent_pool.html.markdown` already exist at X, so the check passes without documenting the five native settings or the queue depth. `stackweaver_agent_pool_jit_token` is an ephemeral resource, which neither "resource" nor "data source" names; the existing ones have pages under `website/docs/ephemeral-resources/`. The check passes with it undocumented.
PROPOSAL: Have the row grep each new or changed attribute name in its `website/docs/` page, including the agent pool resource and data source pages, and require a `website/docs/ephemeral-resources/` page for the JIT token.

FINDING: F-07
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan (AC-11 row); Test Plan preamble (fixtures "deleted after the test")
EVIDENCE: This revision added the line "The organization values are reset to inherit afterwards." The test changes the run timeout and identity binding of the slot's organization, an object it did not create. If the organization had its own value before the test, resetting to inherit loses it. AGENTS.md at X says: "A test cleans up only the objects it created." This is the same pattern R-1 F-08 raised for hosted capacity.
PROPOSAL: Record the organization's run timeout and identity binding before the `PreConfig` change and restore those exact values afterwards, or run the test in an organization it creates and deletes.

FINDING: F-08
KIND: factual
SEVERITY: nit
WHERE: Context Background (Identity bindings and Pull Secrets bullets)
EVIDENCE: The previous revision's fix for R-1 F-11 wrote "a create-mode binding whose ServiceAccount another manager declares refuses Kubernetes field changes ... with 409". The Update check at `identity_bindings.go:493` does not test `Reference`. It refuses any declared-externally binding, reference ones included, whenever the request carries `mechanism`, `service-account`, `annotations`, `per-job-sa` or `reference`, whether or not the value changed. Pull Secrets behave the same way (`pull_secrets.go:298`). Only the delete refusal is limited to create mode (`:522`, `:330`).
PROPOSAL: Say that a declared-externally binding or Secret refuses any request carrying those fields, and that only deletion depends on create mode.

FINDING: F-09
KIND: judgement
SEVERITY: nit
WHERE: Context Owner summary; Design D2 (stated limit)
EVIDENCE: D2 sets a user-visible default and a stated limit: "Removing the line keeps the server value. Not handled: removing a limit line does not clear the limit". A setting is cleared only by writing its reset value. The Owner summary describes the agent pool settings but leaves out this trade-off, which an owner would weigh before accepting.
PROPOSAL: Add one sentence to the Owner summary: removing a native pool setting from the configuration keeps the server value, and clearing it means setting its reset value.

### R-3

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1 (wire table, `stackweaver_run_image` `organization` row); Test Plan (AC-03 row, import step); Acceptance Criteria AC-03
EVIDENCE: This revision added the D1 table, which maps the run image's `organization` (Required, ForceNew) "from the `organization` relationship". At d3c04fd82 that relationship carries the organization's UUID, not its name: `run_images.go:82` `Organization: jsonapi.ToOne(r.OrganizationID.String(), "organizations")`. The route the attribute feeds takes a name: `run_images.go:193` and `:226` call `h.orgRepo.GetByName(c.Param("name"))`. So after the first read, state holds a UUID while the configuration names the organization. Every plan then shows a ForceNew diff and replaces the image. The import step in the AC-03 row fails the same way. Replacing a run image is not harmless: `Delete` (`run_images.go:306-323`) clears `run_image_id` on every workspace, job template and inventory source and the run image selections on every project and organization that chose it, so each apply silently drops the customer's run image selections. The api-parity lens is blocking, and this also loses configuration users own.
PROPOSAL: Keep `organization` from prior state on read, take it from the import ID (for example `<organization>/<run image id>`), and never overwrite it from the relationship id. State the import ID format in D1 and have the AC-03 import step use it with `ImportStateVerify`.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D1 (wire table "Read mapping" column for `annotations`, `digest`, `description`, `registry_credential_id` on both pull Secret and run image; the sentence "a read stores an unset value as null")
EVIDENCE: This revision added the read mappings "an empty map reads as null", "`""` reads as null" and "null stays null" for Optional, non-Computed attributes. The server turns an explicit empty value into the unset one: `run_images.go` `applyRunImageAttributes` stores `""` for digest and description, and a `""` `registry-credential-id` becomes nil (same in `pull_secrets.go:199-201`). `identity_bindings.go` always renders `annotations` as `{}`. A configuration that writes `description = ""`, `digest = ""`, `registry_credential_id = ""` or `annotations = {}`, as a module with an empty-string default variable does, reads back null after apply. Terraform then fails the apply with "Provider produced inconsistent result after apply" for that attribute. Two careful implementers differ here: one adds a validator, another ships the error.
PROPOSAL: Refuse the empty value at plan time for each of these attributes (string length at least 1, map size at least 1), so that removing the line is the only way to clear, and say so in the D1 table. Alternatively, keep the configured empty value in state when the server value is unset.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan (AC-09 row)
EVIDENCE: This revision rewrote the row: a `terraform_data` resource with a `local-exec` provisioner "starts a launcher on the slot with it; the launcher registers, and a second registration with the same token is refused; `terraform show -json` ... the token value appears nowhere in it". A JIT token is meant for the `--single` launcher, which "runs one job, then deregisters and returns" (`backend/internal/launcher/launcher.go:34-36`, `main.go:91-92`). A provisioner that starts it in the foreground blocks the apply until a job arrives. The row does not say whether the launcher runs detached or how it is stopped. It also does not say how the test gets the token value to attempt the second registration and to search the state for it, since by design the value is in neither state nor test outputs. The criterion can still be proven, but the row as written leaves the procedure open to an implementation that hangs or checks nothing.
PROPOSAL: Name the mechanics in the row. For example, the provisioner writes the token to a file in the test's temporary directory and starts the launcher detached with a bounded timeout. The test then reads the file, observes the launcher row through the API, attempts the second registration with the same token and expects the refusal, and greps the `terraform show -json` output for that value.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D2 (data source paragraph); Acceptance Criteria AC-05; Test Plan (AC-05 row)
EVIDENCE: This revision restated the data source sentence, which adds the queue depth from `GET /agent-pools/:id/queue-depth` to every read of the existing `stackweaver_agent_pool` / `tfe_agent_pool` data source. That route is classified `agnostic()` in the org wall (`org_wall_registry.go:331`) and authorizes differently from the pool read. A restricted API key is refused unless it grants `runner:register` on the organization, with no fallback to the owner's RBAC (`agent_pools.go:647-677`). `GET /agent-pools/:id` goes through the org wall as `resource("id", rAgentPool)` (`org_wall_registry.go:151`) and then the owner's manage-agent-pools check (`agent_pools.go:339`). A caller using an organization-scoped key that can read the pool today would find the whole data source failing with "API key does not have the launcher registration scope (runner:register) for this organization" after this feature. D2 states no behaviour for that refusal, and the AC-05 proof runs only with the owner's `TFE_TOKEN`, so it cannot catch the problem.
PROPOSAL: State in D2 what a refused queue-depth read does, for example leave the queue-depth attributes null and return a warning naming the needed credential, so existing lookups keep working. Add a unit test with an `httptest` server that answers 403 on queue-depth.

FINDING: F-05
KIND: factual
SEVERITY: nit
WHERE: Design D2 (data source paragraph, `agent_pools.go:631`); Design D5 (`agent_pools.go:775`)
EVIDENCE: At d3c04fd82, `Type: "queue-depths"` is at `agent_pools.go:627` and `Type: "agent-jit-tokens"` at `:792` (`git show d3c04fd82:backend/internal/api/v2/handlers/agent_pools.go | grep -n`). The line numbers this revision added were copied from R-2 F-03's evidence, which cited them wrongly. The JSON:API type names are correct.
PROPOSAL: Change the citations to `agent_pools.go:627` and `:792`.

### R-4

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Design D4 (pull Secret and run image data sources, "take an id, or a name with ... `organization` (run image)"); Design D1 (`stackweaver_run_image` `organization` row and the Import IDs paragraph); Acceptance Criteria AC-08; Test Plan (AC-08 row)
EVIDENCE: The R-3 revision changed D1 so the run image's `organization` is "kept from configuration, prior state or the import ID; never taken from the `organization` relationship, which carries the organization's UUID (`run_images.go:82`)", and it added "its read cannot recover the organization name". D4 still lets the run image data source look up by id alone. A lookup by id has no configuration, prior state or import ID to keep the name from. At d3c04fd82 the only organization field in the run image document is `jsonapi.ToOne(r.OrganizationID.String(), "organizations")` (`run_images.go:82`), and `OrganizationRepository.GetByName` matches only `name = ?` (`core/repository/organization.go:62-69`), so the UUID cannot be turned into the route's name through the routes the document names. The AC-08 row requires "lookup by id and by name equals the resource's attributes". One implementer puts the UUID in `organization`, another leaves it null, and a third requires `organization` with `id`. The first two fail the row's equality check against the resource. The gap comes from the change the previous revision made to D1.
PROPOSAL: State what the run image data source's `organization` holds on an id lookup: make `organization` Required for both lookup forms and look the id up under that organization's list, or leave it null on an id lookup. Then say which attributes the AC-08 row compares.

FINDING: F-02
KIND: judgement
SEVERITY: nit
WHERE: Design D1 (Import IDs paragraph, run image `<organization>/<run image id>`); Test Plan (AC-03 row, import step)
EVIDENCE: The R-3 revision added the import ID `<organization>/<run image id>`, and the organization is never read back (D1 `organization` row). Nothing checks that the image belongs to the organization the ID names. With a mistyped organization, `ImportStateVerify` still passes on a correct import, but the next plan shows a ForceNew replacement of `organization`. Applying that replacement deletes the image, and `run_images.go:306-323` then clears it from every workspace, template, inventory source, project and organization that selected it. The plan shows the replacement before the user applies it.
PROPOSAL: On import, list `GET /organizations/:name/run-images` for the named organization and fail the import with a message naming both values when the id is missing from that list.

### R-5

TARGET: c32ad4101a40b2cd6cab403c8f60cad9f9a25192

CRITERION: AC-01 An identity binding can be created on a pool, changed in place, imported and destroyed; removing the annotations of a binding whose mechanism needs none clears them; changing `agent_pool_id` replaces it; an unknown mechanism fails at plan.
VERDICT: met
EVIDENCE: /home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -v, c32ad41 against slot 11 (Stackweaver f55ab24b2), TestAccStackweaverIdentityBinding_basic (ExpectError on mechanism bogus, create, in-place update plancheck, ImportStateVerify, replace plancheck on agent_pool_id) and TestAccStackweaverIdentityBinding_clearAnnotations (API GET shows no annotations after removal) PASS; make test passes TestIdentityBindingCreateDocument, TestIdentityBindingUpdateDocument and TestIdentityBindingResourceValidators, none

CRITERION: AC-02 A pull Secret can be created with a registry credential, changed, imported and destroyed, and a `reference` Secret applies without a credential.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverPullSecret_basic PASS; TestPullSecretDocuments and TestPullSecretReadMapping pass in make test, none

CRITERION: AC-03 A run image can be created, changed, imported by `<organization>/<id>` and destroyed, and a refresh never plans its replacement; removing its digest clears it; changing `kind` replaces it; an empty `digest` fails at plan.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverRunImage_basic PASS (ExpectEmptyPlan after refresh, update plancheck, digest removed and read empty through the API, import with <organization>/<id> and ImportStateVerify, replace plancheck on kind); TestRunImageResourceSchema (empty digest refused by the plan-time validator), TestRunImageDocuments, TestRunImageReadKeepsOrganization and TestRunImageImportChecksOrganization pass, none

CRITERION: AC-04 An agent pool can set, change and import every native setting, and setting every reset value leaves the pool reading like a new one; a configuration that names none of them, using `tfe_agent_pool`, plans no change after apply; a create whose native settings the API refuses leaves an untainted pool and a warning, and the next apply sends only the native PATCH.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverAgentPool_nativeSettings (set, change, import, reset values checked through the API, tfe_agent_pool ExpectEmptyPlan) and TestAccStackweaverAgentPool_createNativeRefused (untainted, in-place update of cpu_limit) PASS; unit TestAgentPoolCreateNativeRefusedWarns (one warning naming cpu_limit and the API sentence), TestAgentPoolNativePatchCarriesOnlyNative (native-only update sends one PATCH and no go-tfe request), TestAgentPoolResetValuesReadLikeANewPool and TestAgentPoolGoTFERequestsMatchGolden pass, warning text asserted only in the unit test

CRITERION: AC-05 The agent pool data source returns the native settings and the queue depth, and with a key that may read the pool but not its queue depth it still returns the pool, with the queue depth null and a warning.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverAgentPoolDataSource_native PASS; TestAgentPoolDataSourceQueueDepthForbidden (403 leaves queue depth null, one warning naming runner:register, settings kept) and TestAgentPoolDataSourceQueueDepthOtherErrorFails pass in go test -v, the 403 path is proven against httptest only

CRITERION: AC-06 Setting, changing and clearing an agent pool's allowed workspaces, allowed projects and excluded workspaces applies against the #1261 API and clearing leaves the set empty; a workspace moved from `agent` to `remote` reads back no pool; a `remote` workspace with a pool fails at plan with the provider's sentence.
VERDICT: met
EVIDENCE: same acceptance run against slot 11 running the #1261 branch merged at f55ab24b2, TestAccStackweaverAgentPoolPolicy_relationships (set, change, clear, each relationship read through the API) and TestAccStackweaverWorkspace_remoteClearsPool (API shows no agent-pool relationship, empty plan, ExpectError with the provider sentence) PASS; TestAgentPoolPolicyRelationshipBytes and TestWorkspaceRemoteWithPoolFailsAtPlan pass, #1261 is unmerged so proven on its branch only

CRITERION: AC-07 The identity binding data source finds a binding by name; it errors on no match and on a match in two pools, including when the two matches are on different pages, and `agent_pool_id` or `hosted` resolves the ambiguity, including a customer binding named like the hosted one.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverIdentityBindingDataSource_lookup PASS; go test -v passes TestIdentityBindingLookupTwoPools, TestIdentityBindingLookupAcrossPages, TestIdentityBindingLookupHostedVersusCustomer and TestIdentityBindingLookupNoMatch; the slot API's organization list emits next-page/total-pages from NewPaginationMeta (backend/internal/api/v2/jsonapi/document.go:90-120), which eachPage follows, ambiguity and paging proven against httptest

CRITERION: AC-08 The pull Secret and run image data sources find an object by id and by name.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverPullSecretDataSource_basic and TestAccStackweaverRunImageDataSource_basic PASS; TestPullSecretLookup and TestRunImageLookup pass, none

CRITERION: AC-09 Opening the JIT token ephemeral resource returns a token that registers a launcher once, and neither a `stackweaver_agent_pool_jit_token` entry nor the token value appears in state.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverAgentPoolJITToken_basic PASS (first launcher appears in /organizations/:name/runners, no jit_token entry and no token value in state). I reran it with RUNNER_HEALTH_ADDR=off and it failed with "a second launcher kept running with the same token", and the second launcher logged "registration failed (attempt 1), retrying: status 401 ... invalid or revoked API token". So the API does refuse reuse of the token, which establishes "once". The committed check does not establish it: see F-01

CRITERION: AC-10 The hosted capacity data source reads the organization's capacity for a member and surfaces the 403 for a non-member.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, STACKWEAVER_ACC_OTHER_ORG_TOKEN set, TestAccStackweaverHostedCapacityDataSource_basic PASS (member reads max_concurrent_jobs, launchers_online, pool_id; other organization's owner gets the case-insensitive "you are not a member of this organization"); TestHostedCapacityDataSourceRefusals passes the 403 and 404 sentences unchanged, the live refusal comes from the org wall, not the handler

CRITERION: AC-11 The effective settings data source returns each setting's value and level for each of the four object kinds.
VERDICT: met
EVIDENCE: same acceptance run, c32ad41, slot 11, TestAccStackweaverEffectiveSettingsDataSource_kinds PASS; TestEffectiveSettingsDataSourceKinds passes, none

CRITERION: AC-12 Every spec file Scope names exists or is updated with the surface and wire contract it describes, registry docs describe every new and changed attribute, including the agent pool resource and data source pages and a `website/docs/ephemeral-resources/` page for the token, `spec/README.md` lists the new surface, the README names the Stackweaver release carrying #1261, and the Stackweaver provider plan table matches D6.
VERDICT: not met
EVIDENCE: Checked at c32ad41. Every spec file named in Scope exists and was changed on the branch. The #1261 files state the data array and the [] clearing rule. Every native attribute appears in website/docs/r/agent_pool.html.markdown and website/docs/d/agent_pool.html.markdown, the ephemeral page exists, and spec/README.md lists all nine new names, all from 4f3872a. Two parts fail. First, README.md's Compatibility section (lines 46-58) names only Stackweaver 5.97.0 and no release carrying #1261. Second, in the Stackweaver repository, git show origin/main (866386a4e, 2026-12-09) of docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:251 still lists the hosted max_concurrent_jobs and placement_group on the stackweaver_agent_pool row, and :253 does not name the follow-up resource or #1285. T15 and T16 are unticked.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan (AC-09 row); internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token_test.go TestAccStackweaverAgentPoolJITToken_basic
EVIDENCE: The test counts the second launcher as refused when it exits non-zero within 60 seconds. Neither launcher sets RUNNER_HEALTH_ADDR, so both default to ":9090" (backend/internal/launcher/main.go:119, :138). serveHealth listens before Register (launcher.go:242-250), so the second launcher fails on the port held by the first, whatever happens to the token. A refused token does not make the launcher exit: with RUNNER_HEALTH_ADDR=off the same test failed after 65 s with "a second launcher kept running with the same token", and its log showed "registration failed (attempt 1), retrying: status 401 ... invalid or revoked API token". So the standing test passes on a port collision, would also pass if tokens were reusable, and fails a correct implementation on a host where the port does not collide.
PROPOSAL: Give each launcher its own health address (or RUNNER_HEALTH_ADDR=off). Count the second launcher as refused when its output shows the 401 "invalid or revoked API token" registration failure within a bounded wait, then stop it, rather than relying on a non-zero exit.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: Tasks T15; frontmatter status_description
EVIDENCE: 4f3872a "docs(provider): document the runner resources" adds every spec, website and spec/README.md change T15 lists. T15 is still unticked, and status_description says "docs tasks T15 and T16 open", without saying that only the README #1261 release line remains of T15.
PROPOSAL: When the README line lands, tick T15 with evidence covering 4f3872a.

### R-6

TARGET: 44f3d412ce8c32b1573b1d1b685aa1acb4b3f334

CRITERION: AC-01 An identity binding can be created on a pool, changed in place, imported and destroyed; removing the annotations of a binding whose mechanism needs none clears them; changing `agent_pool_id` replaces it; an unknown mechanism fails at plan.
VERDICT: met
EVIDENCE: /home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -v, 44f3d41 against slot 11 (Stackweaver f55ab24b2), 16 PASS, 0 FAIL, 0 SKIP, including TestAccStackweaverIdentityBinding_basic and TestAccStackweaverIdentityBinding_clearAnnotations; make test passes, including the identity binding document and validator unit tests, none

CRITERION: AC-02 A pull Secret can be created with a registry credential, changed, imported and destroyed, and a `reference` Secret applies without a credential.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverPullSecret_basic PASS; make test passes the pull Secret document and read mapping tests, none

CRITERION: AC-03 A run image can be created, changed, imported by `<organization>/<id>` and destroyed, and a refresh never plans its replacement; removing its digest clears it; changing `kind` replaces it; an empty `digest` fails at plan.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverRunImage_basic PASS; make test passes the run image schema (empty digest refused), document, organization-kept and import tests, none

CRITERION: AC-04 An agent pool can set, change and import every native setting, and setting every reset value leaves the pool reading like a new one; a configuration that names none of them, using `tfe_agent_pool`, plans no change after apply; a create whose native settings the API refuses leaves an untainted pool and a warning, and the next apply sends only the native PATCH.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverAgentPool_nativeSettings and TestAccStackweaverAgentPool_createNativeRefused PASS; make test passes the native PATCH, refused-create warning, reset-value and go-tfe golden tests, warning text asserted in the unit test only

CRITERION: AC-05 The agent pool data source returns the native settings and the queue depth, and with a key that may read the pool but not its queue depth it still returns the pool, with the queue depth null and a warning.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverAgentPoolDataSource_native PASS; make test passes the 403 queue-depth unit test (null queue depth, warning naming runner:register, settings kept), the 403 path is proven against httptest only

CRITERION: AC-06 Setting, changing and clearing an agent pool's allowed workspaces, allowed projects and excluded workspaces applies against the #1261 API and clearing leaves the set empty; a workspace moved from `agent` to `remote` reads back no pool; a `remote` workspace with a pool fails at plan with the provider's sentence.
VERDICT: met
EVIDENCE: same acceptance run against slot 11 running the #1261 branch merged at f55ab24b2, TestAccStackweaverAgentPoolPolicy_relationships and TestAccStackweaverWorkspace_remoteClearsPool PASS; make test passes the relationship byte and workspace plan tests, #1261 is proven on its branch only

CRITERION: AC-07 The identity binding data source finds a binding by name; it errors on no match and on a match in two pools, including when the two matches are on different pages, and `agent_pool_id` or `hosted` resolves the ambiguity, including a customer binding named like the hosted one.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverIdentityBindingDataSource_lookup PASS; make test passes the two-pool, cross-page, hosted-versus-customer and no-match httptest cases, ambiguity and paging proven against httptest

CRITERION: AC-08 The pull Secret and run image data sources find an object by id and by name.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverPullSecretDataSource_basic and TestAccStackweaverRunImageDataSource_basic PASS; make test passes the lookup unit tests, none

CRITERION: AC-09 Opening the JIT token ephemeral resource returns a token that registers a launcher once, and neither a `stackweaver_agent_pool_jit_token` entry nor the token value appears in state.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverAgentPoolJITToken_basic PASS in 7.27 s. Since c32ad41, 4e8bfce runs both launchers with RUNNER_HEALTH_ADDR=off, which the slot launcher honours (backend/internal/launcher/healthcheck.go:20), so no port collision is possible; the second launcher now counts as refused only when its own output contains "invalid or revoked API token", the slot API's 401 detail (backend/internal/services/auth/service.go:261, :280), within 60 s, and a launcher that registers or exits for any other reason fails the check. The test would fail if the token were reusable. The first launcher appears in /organizations/:name/runners, and state and the state document hold no jit_token entry and no token value. R-5 F-01 is resolved, none

CRITERION: AC-10 The hosted capacity data source reads the organization's capacity for a member and surfaces the 403 for a non-member.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, STACKWEAVER_ACC_OTHER_ORG_TOKEN set, TestAccStackweaverHostedCapacityDataSource_basic PASS; make test passes the 403 and 404 sentence unit test, the live refusal comes from the org wall, not the handler

CRITERION: AC-11 The effective settings data source returns each setting's value and level for each of the four object kinds.
VERDICT: met
EVIDENCE: same acceptance run, 44f3d41, slot 11, TestAccStackweaverEffectiveSettingsDataSource_kinds PASS; make test passes the per-kind unit test, none

CRITERION: AC-12 Every spec file Scope names exists or is updated with the surface and wire contract it describes, registry docs describe every new and changed attribute, including the agent pool resource and data source pages and a `website/docs/ephemeral-resources/` page for the token, `spec/README.md` lists the new surface, the README names the Stackweaver release carrying #1261, and the Stackweaver provider plan table matches D6.
VERDICT: not met
EVIDENCE: Written check at 44f3d41. All 15 spec files Scope names and spec/ephemeral-resources/stackweaver_agent_pool_jit_token.md exist; the three relationship specs state the [] clearing rule and spec/resources/tfe_workspace.md:105-108 states the #1261 workspace rules; all five native settings appear in website/docs/r/agent_pool.html.markdown and website/docs/d/agent_pool.html.markdown, and the queue-depth attributes in the data source page; website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown and the r/ and d/ pages exist; spec/README.md names all six new surface names. The Stackweaver plan part now passes: b7c4fccfc is on Stackweaver origin/main, and its plan file at :251 says the hosted limit and placement group are not set on stackweaver_agent_pool, and :253 lists the D6 attributes read as a member and names the follow-up resource and #1285. The README part still fails: README.md's Compatibility section names only Stackweaver 5.97.0, and grep for 1261 in README.md finds nothing. T15 is still unticked.

FINDING: F-01
KIND: factual
SEVERITY: nit
WHERE: frontmatter status_description; Tasks T15
EVIDENCE: status_description reads "docs tasks T15 and T16 open", but 44f3d41 ticks T16. Only the README #1261 release line of T15 remains: R-5 F-02 found the rest of T15 delivered in 4f3872a, and this pass confirms it.
PROPOSAL: When the README line lands, tick T15 with evidence that covers 4f3872a and the README commit, and update status_description.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: Stackweaver docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:251-252 (T16); Scope, out of scope (agent pool kind)
EVIDENCE: At Stackweaver origin/main the stackweaver_agent_pool resource row still lists "read-only `kind`". This feature's Scope says the pool's kind "is not exposed" because these routes always read customer (agent_pools.go:152-154, :324), and the provider adds no kind attribute. AC-12 checks only the hosted settings and the D6 row, so the criterion is unaffected.
PROPOSAL: Drop "read-only `kind`" from that row in the next docs-only Stackweaver plan edit, or note that the provider does not expose it.

### R-7

CRITERION: AC-01 An identity binding can be created on a pool, changed in place, imported and destroyed; removing the annotations of a binding whose mechanism needs none clears them; changing `agent_pool_id` replaces it; an unknown mechanism fails at plan.
VERDICT: met
EVIDENCE: `/home/m/code/provider-acc/acc-env-v2.sh go test -mod=readonly ./internal/provider/ -run '^TestAccStackweaver(IdentityBinding|PullSecret|RunImage|AgentPool|Workspace_remoteClearsPool|HostedCapacity|EffectiveSettings)' -count=1 -json` ran on slot 4 with Stackweaver `70610744d`. All 15 selected tests passed with no skips. `TestAccStackweaverIdentityBinding_basic` and `TestAccStackweaverIdentityBinding_clearAnnotations` passed the lifecycle, replacement, plan validation and annotation clearing checks. The slot API logged successful DELETE responses during the lifecycle test.

CRITERION: AC-02 A pull Secret can be created with a registry credential, changed, imported and destroyed, and a `reference` Secret applies without a credential.
VERDICT: met
EVIDENCE: In the slot 4 run, `TestAccStackweaverPullSecret_basic` passed credential-backed create, in-place update, import verification and reference create with no credential in state. The API logged HTTP 204 for both deletes.

CRITERION: AC-03 A run image can be created, changed, imported by `<organization>/<id>` and destroyed, and a refresh never plans its replacement; removing its digest clears it; changing `kind` replaces it; an empty `digest` fails at plan.
VERDICT: met
EVIDENCE: In the slot 4 run, `TestAccStackweaverRunImage_basic` passed create, empty refresh plan, in-place update, API read-back of the cleared digest, import and kind replacement. The API logged successful deletes. `go test -mod=readonly ./... -count=1 -json` passed, including `TestRunImageResourceSchema`, which exercises the plan validator with an empty digest.

CRITERION: AC-04 An agent pool can set, change and import every native setting, and setting every reset value leaves the pool reading like a new one; a configuration that names none of them, using `tfe_agent_pool`, plans no change after apply; a create whose native settings the API refuses leaves an untainted pool and a warning, and the next apply sends only the native PATCH.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPool_nativeSettings` and `TestAccStackweaverAgentPool_createNativeRefused` passed on slot 4. They checked the changed and reset values through API reads, verified import, checked the empty `tfe_agent_pool` plan and confirmed an untainted pool followed by an in-place update. The uncached unit run passed the refused-create warning, single native PATCH, reset value and go-tfe golden request checks.

CRITERION: AC-05 The agent pool data source returns the native settings and the queue depth, and with a key that may read the pool but not its queue depth it still returns the pool, with the queue depth null and a warning.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPoolDataSource_native` passed on slot 4. `TestAgentPoolDataSourceReadsNativeSettingsAndQueueDepth` checked all native settings and queue fields. `TestAgentPoolDataSourceQueueDepthForbidden` exercised the 403 with an HTTP fixture and verified that the pool remains in state, the queue fields are null and the warning names `runner:register`.

CRITERION: AC-06 Setting, changing and clearing an agent pool's allowed workspaces, allowed projects and excluded workspaces applies against the #1261 API and clearing leaves the set empty; a workspace moved from `agent` to `remote` reads back no pool; a `remote` workspace with a pool fails at plan with the provider's sentence.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPoolPolicy_relationships` and `TestAccStackweaverWorkspace_remoteClearsPool` passed on slot 4. The slot source contains the `5.142.1` pool policy merge. The tests read back all three cleared sets and the workspace without its pool, and matched the plan refusal sentence. `TestAgentPoolPolicyRelationshipBytes` and `TestWorkspaceRemoteWithPoolFailsAtPlan` also passed.

CRITERION: AC-07 The identity binding data source finds a binding by name; it errors on no match and on a match in two pools, including when the two matches are on different pages, and `agent_pool_id` or `hosted` resolves the ambiguity, including a customer binding named like the hosted one.
VERDICT: met
EVIDENCE: `TestAccStackweaverIdentityBindingDataSource_lookup` passed on slot 4. The uncached HTTP fixture tests passed for no match, duplicate names in two pools, duplicates across two pages, and pool or hosted selection when the customer binding shares the hosted binding's name.

CRITERION: AC-08 The pull Secret and run image data sources find an object by id and by name.
VERDICT: met
EVIDENCE: `TestAccStackweaverPullSecretDataSource_basic` and `TestAccStackweaverRunImageDataSource_basic` passed on slot 4. Both compared attributes from the ID and name lookups with the created resource. `TestPullSecretLookup` and `TestRunImageLookup` passed in the uncached unit run.

CRITERION: AC-09 Opening the JIT token ephemeral resource returns a token that registers a launcher once, and neither a `stackweaver_agent_pool_jit_token` entry nor the token value appears in state.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPoolJITToken_basic` passed on slot 4. During the test, the API logged HTTP 200 for the first registration and HTTP 401 for the second. The check matched the second launcher's refusal and searched the Terraform state for the ephemeral resource and token value.

CRITERION: AC-10 The hosted capacity data source reads the organization's capacity for a member and surfaces the 403 for a non-member.
VERDICT: met
EVIDENCE: `TestAccStackweaverHostedCapacityDataSource_basic` passed on slot 4, checking the member's capacity read and the non-member refusal sentence. The slot API logged HTTP 403 for the hosted-capacity request. `TestHostedCapacityDataSourceRefusals` also passed.

CRITERION: AC-11 The effective settings data source returns each setting's value and level for each of the four object kinds.
VERDICT: met
EVIDENCE: `TestAccStackweaverEffectiveSettingsDataSource_kinds` passed on slot 4 for workspace, job template, inventory source and inventory. `TestEffectiveSettingsDataSourceKinds` passed for the full set of fields the four handlers return at `70610744d`, including null values and the associated levels.

CRITERION: AC-12 Every spec file Scope names exists or is updated with the surface and wire contract it describes, registry docs describe every new and changed attribute, including the agent pool resource and data source pages and a `website/docs/ephemeral-resources/` page for the token, `spec/README.md` lists the new surface, the README names the Stackweaver release carrying #1261, and the Stackweaver provider plan table matches D6.
VERDICT: met
EVIDENCE: Checked the 15 scoped specs, their index links, and the corresponding registry pages and attributes, including the token page. The three relationship specs describe the typed `data` arrays and `[]` clearing rule. `spec/resources/tfe_workspace.md:126` documents the workspace rules. `README.md:73` names `5.142.1`, whose tag resolves to the pool policy merge `e4bbfbd59`. The Stackweaver provider plan at `93253dc03b0c4ae3b548896b28f4991b392be265`, lines 251 and 253, keeps the hosted settings off the agent pool resource and lists the member read, follow-up resource and administrator route dependency.

FINDING: F-01
KIND: factual
SEVERITY: nit
WHERE: Stackweaver provider plan table, agent pool resource row
EVIDENCE: The table at `93253dc03b0c4ae3b548896b28f4991b392be265`, line 251, lists a read-only `kind`. The provider's agent pool resource schema has no `kind` attribute.
PROPOSAL: Remove the `kind` entry from the provider plan row.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: `website/docs/d/agent_pool.html.markdown:26`
EVIDENCE: The registry page marks `organization` required. `internal/provider/data_source_agent_pool.go:34` makes it optional, and `internal/provider/provider.go:42` uses the provider's organization when the argument is omitted.
PROPOSAL: Mark `organization` optional and document the provider default.

### R-8

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, run image `digest` row and validation paragraph; Acceptance Criteria AC-03; Test Plan AC-03; Tasks T4 and T5
EVIDENCE: D1 leaves validation beyond a non-empty check to the API. At Stackweaver `d3c04fd82`, `backend/internal/api/v2/handlers/run_images.go:171-173` trims the digest, and `:141-142` accepts an empty result. The provider validator at `internal/provider/resource_stackweaver_run_image.go:139` and `:167-170` accepts whitespace. Updating a pinned image with a whitespace-only digest can therefore clear the pin on the server before Terraform rejects the null response as inconsistent with the plan. AC-03 checks literal `""` and intentional removal, so both checks can pass while this remains possible.
PROPOSAL: Reject a configured digest that becomes empty after trimming, and keep omission as the explicit way to clear a pin. Add a proof that a whitespace-only update fails before the existing pin changes.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, identity binding `agent_pool_id` row and deletion consequences; Acceptance Criteria AC-01; Test Plan AC-01; `spec/resources/stackweaver_identity_binding.md`; `website/docs/r/identity_binding.html.markdown:55`
EVIDENCE: D1 describes the selections lost when a run image is deleted and omits the corresponding effect for identity bindings. At Stackweaver `d3c04fd82`, `core/repository/identity_binding.go:89-103` clears the binding from workspaces, projects, organizations, job templates, inventory sources and inventories. Changing a binding's pool replaces it, so consumers configured outside the same Terraform state can silently fall back to another workload identity. A replacement test on a binding with no consumers passes without revealing that effect.
PROPOSAL: State the cascade in the feature and resource docs. Describe how to move consumers to a new binding before deleting the old one, and verify the resulting effective identity on a consumer.

FINDING: F-03
KIND: judgement
SEVERITY: blocking
WHERE: Context Owner summary, agent pool paragraph; Design D2, failed create PATCH; Acceptance Criteria AC-04; Test Plan AC-04; Tasks T8 and T9
EVIDENCE: D2 promises an untainted pool after a failed native PATCH but assumes the read-back succeeds. `internal/provider/resource_tfe_agent_pool.go:127-138` saves the ID and appends the read-back diagnostics to the create result. At `:165-166` and `:351-356`, a transient failure on the native GET can turn that result into a create error and taint the pool. The planned 422 case and `TestAgentPoolCreateNativeRefusedWarns` use a successful read-back, so they can pass while an API outage makes the next apply replace a pool the server already created.
PROPOSAL: Define how the provider retains the created pool ID and reconciles unconfirmed native settings on the next refresh. Test a successful create followed by a failed PATCH and a transient read-back failure, then verify the next plan retains the pool.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-09; Test Plan AC-09; Tasks T13 and T17; `spec/ephemeral-resources/stackweaver_agent_pool_jit_token.md:47`
EVIDENCE: AC-09 requires the token to be absent from persisted state. The proof checks `terraform show -json`, and `internal/provider/ephemeral_resource_stackweaver_agent_pool_jit_token_test.go:267-283` searches a re-encoded test state object. Terraform's JSON display is a projection of the state file. A token written into a provider's private state could survive both checks. [Terraform JSON output format](https://developer.hashicorp.com/terraform/internals/json-format)
PROPOSAL: Check the persisted state as well as the display output, including decoding any provider-private state before searching it. Keep the token out of test diagnostics.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-01, AC-02 and AC-03; Test Plan AC-01, AC-02 and AC-03; Tasks T4 and T17
EVIDENCE: The three criteria require destroy, but the proof rows end at import, update or replacement. The named acceptance tests in `internal/provider/resource_stackweaver_identity_binding_test.go`, `internal/provider/resource_stackweaver_pull_secret_test.go` and `internal/provider/resource_stackweaver_run_image_test.go` supply no `CheckDestroy`. The test harness calls destroy, but a provider that reports success without deleting the remote object can still pass that step.
PROPOSAL: After destroy, read each recorded resource ID directly from the API and require a 404. Include the old IDs from the replacement steps.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Compatibility and rollback; Acceptance Criteria AC-12; Test Plan AC-12; Tasks T15 and T17
EVIDENCE: The rollback paragraph tells operators to remove new resources from state before downgrading. Their resource, data source and ephemeral blocks can still be present in configuration, and the previous provider has no schema for those types. Leaving managed resource blocks in place after forgetting their state can also cause Terraform to plan recreation if the newer provider is used again. The release documentation proof only checks the Stackweaver version floor. [Terraform state rm documentation](https://developer.hashicorp.com/terraform/cli/commands/state/rm)
PROPOSAL: Document how to preserve the state and import IDs, remove the unsupported configuration and its references, and verify a downgrade plan leaves the server objects intact. Describe how to resume management after restoring the newer provider.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, agent pool policy and validation paragraphs; frontmatter `status_description`; Tasks T15 and T17
EVIDENCE: The unchanged summary says #1261 is still on a branch and that no validation has run. The later frontmatter and task entries describe completion-era validation, and the Stackweaver `5.142.1` tag resolves to the #1261 merge `e4bbfbd5981f3375ae0a07b7fb1d25581733a560`. The summary also gives blanket owner-only merge guidance, while the revised `AGENTS.md` assigns contract-verified merges to the agent when the configured conditions hold.
PROPOSAL: Update the summary with the confirmed API release, the evidence recorded for earlier provider commits, and the review still needed at the current commit. State the current conditional merge authority and the separate release boundary.

### R-9

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, trimmed-value rule and run image `digest` row. Test Plan AC-01, AC-02 and AC-03. Task T18. The identity binding, pull Secret and run image resource specs and registry pages.
EVIDENCE: `internal/provider/stackweaver_trimmed_values.go:15-17` uses Go's ASCII-only `\S`. It accepts a nonbreaking space (`U+00A0`), which `strings.TrimSpace` removes. At Stackweaver `d3c04fd82`, `backend/internal/api/v2/handlers/run_images.go:141-142,171-173` accepts the resulting empty digest and clears the pin. The R-8 revision's unit and acceptance tests use ASCII whitespace, so both can pass while a Unicode whitespace-only value still clears the pin.
PROPOSAL: Match the API's `strings.TrimSpace` behavior in the plan validator. Add Unicode boundary cases to the shared test and prove that a Unicode whitespace-only digest leaves an existing pin intact.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, binding replacement procedure. Acceptance Criteria AC-01. Test Plan AC-01. Tasks T20 and T21. `spec/resources/stackweaver_identity_binding.md:53-58` and `website/docs/r/identity_binding.html.markdown:78-86`.
EVIDENCE: The new procedure tells consumers to switch their binding before the old binding is deleted. Stackweaver `70610744d` refuses a workspace binding from a different pool and a pool move that leaves the old binding in place, as shown in `backend/internal/api/v2/handlers/terraform/workspace_identity_binding_pool_test.go:71-80`. Even if both values change in one Terraform apply, the provider sends the pool in the go-tfe update and the binding in a later native PATCH (`internal/provider/resource_tfe_workspace.go:804-819,938-944,1049-1055,1422-1427`). The new acceptance test puts both bindings on the same pool (`internal/provider/resource_stackweaver_identity_binding_test.go:546-571`), so it can pass while the documented procedure fails for the pool change that triggers replacement.
PROPOSAL: Document a cross-pool move the current API and provider can complete, and prove it with a workspace on two distinct pools. If a move without fallback requires a separate capability, state that restriction and bring it to the owner.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context Owner summary, agent pool settings. Design D2, reset values. Acceptance Criteria AC-04 and Test Plan AC-04. `spec/resources/tfe_agent_pool.md:49-59` and `website/docs/r/agent_pool.html.markdown:57-72`.
EVIDENCE: Stackweaver `70610744d` trims `cpu-limit` and `memory-limit` before validation and storage (`backend/internal/api/v2/handlers/agent_pools.go:954-966`). The provider sends configured strings verbatim and compares them verbatim with refreshed state (`internal/provider/resource_tfe_agent_pool.go:289-330,373-388,399-415`). A whitespace-only value can therefore clear a stored limit where the API permits a reset, and a padded valid quantity can keep planning an update after the server stores the trimmed value. The proof uses canonical quantities and literal `""`, so it misses both cases.
PROPOSAL: Define how the provider handles whitespace in both limits while preserving literal `""` as the reset value. Prove that a whitespace-only input cannot clear an existing limit and that a valid configured limit converges after refresh.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `status` and `status_description`. Acceptance Criteria AC-01 through AC-12. Review Log.
EVIDENCE: The R-8 revision at `6b9602c` changes Design and Test Plan while retaining `status: in-progress` and all twelve criterion ticks and evidence lines. The pinned `conventions/feature-documents.md`, Sections and Acceptance criteria, requires a move to `draft` before a normative revision and a reset of every criterion tick, evidence line and residual. The retained ticks present earlier results against a changed baseline.
PROPOSAL: Put the revised baseline in `draft` and reset the criteria. Keep historical evidence in the Review Log and return to `planned` after the owner accepts the revised baseline.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Context Owner summary, permissions. Design D5. Test Plan AC-09. `spec/ephemeral-resources/stackweaver_agent_pool_jit_token.md:43-45` and `website/docs/ephemeral-resources/agent_pool_jit_token.html.markdown`, minting permissions.
EVIDENCE: The JIT docs list a scoped organization key or a pool agent token as sufficient. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/agent_pools.go:811-853` also requires a user behind the credential who currently has permission to manage the organization's agent pools. The plan tests minting with the slot owner's credential, so a launcher operator following the scoped-credential guidance can still receive a 403 after the proof passes.
PROPOSAL: Document both the scope and current user-permission requirements. Include a scoped-credential refusal in the proof and verify that the provider preserves the API's explanation.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Design D2, failed create read-back. Acceptance Criteria AC-04. Test Plan AC-04. Task T19.
EVIDENCE: `TestAgentPoolCreateReadBackFailureKeepsPool` builds prior state by hand and applies a different CPU limit. Its helper plans and applies without a refresh and clears `RequiresNew` before apply (`internal/provider/resource_stackweaver_agent_pool_native_test.go:226-297,507-519`). This new check can pass even if a real refresh fails to reconcile the pool or the subsequent Terraform plan calls for replacement.
PROPOSAL: Refresh the actual state returned by the failed-read-back create. Assert that the refreshed state has the server's value and the real Terraform plan updates the same pool in place, then verify the apply sends only the native PATCH.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, run image deletion and replacement. Acceptance Criteria AC-12. Test Plan AC-12. Task T21. `spec/resources/stackweaver_run_image.md:44-55` and `website/docs/r/run_image.html.markdown:36-38`.
EVIDENCE: D1 records that deleting a run image clears its selections, and Stackweaver `70610744d` implements the cascade in `backend/internal/api/v2/handlers/run_images.go:297-323`. The registry page says changing `kind` or `organization` replaces the image and gives no warning that the old object's consumers fall back to another image. The resource spec also omits that consequence, and AC-12's attribute-name checks can pass with both omissions.
PROPOSAL: Explain the cascade in both resource documents and describe how to move compatible selections before removing the old image. Make AC-12 check that guidance.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, Optional attribute removal and `registry_credential_id` row. Test Plan AC-02. `spec/resources/stackweaver_pull_secret.md:35-55` and `website/docs/r/pull_secret.html.markdown:51-56`.
EVIDENCE: The general removal rule promises that removing an optional argument clears it. Stackweaver `d3c04fd82` interprets `registry-credential-id: ""` as a clear, then refuses the PATCH when `reference` is false (`backend/internal/api/v2/handlers/pull_secrets.go:148-157,199-212`). An externally declared Secret can also refuse the credential field outright (`:298-299`). Creating a reference Secret without a credential, as AC-02's proof does, does not exercise either update.
PROPOSAL: State the conditions under which removing the credential succeeds. Cover credential removal on update and the API's refusal when the Secret still requires it.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Design D7. Acceptance Criteria AC-11. Test Plan AC-11. Tasks T13 and T14.
EVIDENCE: AC-11 promises every returned value and level for four object kinds. Its Test Plan row names an acceptance test that checks one setting per kind (`internal/provider/data_source_stackweaver_effective_settings_test.go:251-274`). The same file's `TestEffectiveSettingsDataSourceKinds` at lines 83-129 checks the complete maps, but the row leaves it out. Running the named proof alone can pass while a workspace loses its run image or identity binding from the lookup.
PROPOSAL: Add the full-map unit test to the AC-11 proof and keep the live test for the inheritance and routing checks.

FINDING: F-10
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, validation and release paragraph. Frontmatter `status_description`. Tasks T17 through T22.
EVIDENCE: The revised summary reports passing acceptance without identifying the earlier provider commit. T17 records the full run at `dbe14eb`, T20 records a narrower rerun after later changes, and T22 is still open. The same summary says release stays with the owner, while `AGENTS.md:63-71` and `.github/workflows/ci.yml:65-76` describe tagging and publishing automatically after a successful main build.
PROPOSAL: Distinguish the earlier full run, the targeted rerun and the pending completion run. Explain that an authorized merge can trigger the automated provider release.

### R-10

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context Owner summary, changes since R-4. Design D1, binding move. Test Plan AC-01 and AC-12. Open Questions item 1. Tasks T20, T21 and T27. `spec/resources/stackweaver_identity_binding.md:53-60` and `website/docs/r/identity_binding.html.markdown:78-91`.
EVIDENCE: The R-9 revision tells operators to clear the workspace binding, move the pool, then set the new binding. At Stackweaver `70610744d`, `core/settings/identity.go:13-28` resolves a cleared workspace selection through the project and organization. `backend/internal/api/v2/handlers/terraform/workspaces.go:349-375` checks that inherited binding against the destination pool and returns 422 if the pool cannot offer it. A workspace whose project still selects a binding on the old pool can therefore clear its local selection and still be unable to move. The named acceptance test uses one pool throughout.
PROPOSAL: Specify `identity_binding_id = ""` for the workspace reset and explain how to check the inherited binding before moving the pool. Prove the documented procedure on two pools, including the refusal when an inherited binding still belongs to the old pool.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Open Questions item 1. Design D1, reference to Open Question 1.
EVIDENCE: The R-9 revision records an unanswered owner decision as a numbered list item at lines 499-502. The pinned `conventions/feature-documents.md` recognizes only headings matching `^### Q\d+: ` as open questions. Running `vh-adlc gate planned` at `d051f91c` reported `spec_review_fresh`, `spec_review_clean` and `accepted` as failing conditions. It did not report `no_open_questions`.
PROPOSAL: Use a `### Q1: ...` heading and the required option format until the owner decides. Fold the decision into Design when it is answered.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D4. Acceptance Criteria AC-07 and AC-12. Test Plan AC-07 and AC-12. Tasks T6, T7 and T15. `spec/data-sources/stackweaver_identity_binding.md:32` and `website/docs/d/identity_binding.html.markdown:62`.
EVIDENCE: The per-surface spec and registry page promise a null `agent_pool_id` for a hosted binding. At Stackweaver `70610744d`, `core/repository/identity_binding.go:247-272` assigns the organization's hosted pool ID to the synthesized binding, and `backend/internal/api/v2/handlers/identity_bindings.go:141-149,203-218` includes it in the `agent-pool` relationship. The provider copies it into state. `TestIdentityBindingDataSourceMapping` explicitly expects a non-null pool ID for a hosted binding, so the existing proof can pass while the published contract says the opposite.
PROPOSAL: Document the hosted pool ID returned by the API in D4 and both surface documents. Use a hosted lookup fixture that asserts the pool ID alongside `hosted` and `deployment_managed`.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D1, `registry_credential_id` rows and validation rules. Test Plan AC-02 and AC-03. Tasks T4, T5 and T25. Pull Secret and run image resource specs and registry pages.
EVIDENCE: D1 accepts any non-empty `registry_credential_id` and leaves other validation to the API. At Stackweaver `70610744d`, `pull_secrets.go:71-85,199-207` and `run_images.go:69-82,177-184` parse the credential UUID and return its canonical lowercase spelling. Both provider resources accept an uppercase spelling at plan and then write the lowercase response into state. A valid uppercase UUID can therefore mutate the server and cause Terraform to reject the result as inconsistent with the plan. The named proofs use IDs returned by the API in canonical form.
PROPOSAL: Require canonical UUID spelling at plan or make equivalent spellings compare equal in Terraform. Prove that a noncanonical spelling either fails before a write or applies and produces an empty follow-up plan.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D1, run image replacement and deletion cascade. Acceptance Criteria AC-12. Test Plan AC-12. Tasks T21 and T27. `spec/resources/stackweaver_run_image.md:50-54` and `website/docs/r/run_image.html.markdown:49-62`.
EVIDENCE: The R-9 registry guidance covers replacement after either `kind` or `organization` changes. Its move procedure says the new image needs the same kind and tells each consumer to set `run_image_id`. Stackweaver `70610744d`, `backend/internal/api/v2/levelrefs/levelrefs.go:44-62`, also refuses images from another organization. The provider's project and organization use `tofu_run_image_id` and `ansible_run_image_id`, as their registry pages show. The AC-12 heading search can pass while those operators still receive an invalid procedure.
PROPOSAL: Limit the no-fallback move procedure to an image of the same kind in the same organization. Name the selection attributes by consumer and check those instructions in AC-12.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Background, Agent pools. Design D2, queue-depth authorization. Design D5, token authorization. Test Plan AC-05 and AC-09. Tasks T10, T11 and T26. Agent pool data source and JIT ephemeral resource specs and registry pages.
EVIDENCE: Stackweaver `70610744d`, `agent_pools.go:716-769` and `runner_agent.go:245-265`, requires both the scope and current owner permission for an ordinary scoped key to read queue depth, and enforces pool binding for agent tokens. The AC-05 warning always points to `runner:register`, including when the key already has it and another check caused the refusal. For minting, `agent_pools.go:811-853` distinguishes the scoped-key path from the unrestricted user path and explicitly refuses to let a JIT token mint another. The new AC-09 acceptance case matches the unrestricted user's permission sentence, so it leaves the scoped-key refusal unproved.
PROPOSAL: State the scope, owner and pool checks by credential type, including the ban on minting with a JIT token. Preserve the refusal reason and add a scoped-key case that passes the scope check but fails the current-owner permission check.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter `covers`. Design D1, trimmed-value validation. Tasks T18 and T23.
EVIDENCE: Both tasks name `internal/provider/stackweaver_trimmed_values.go` as the implementation of the boundary-whitespace rule. The current `covers` includes provider test files and selected production files, but omits this production helper. A change to the validator alone can therefore bypass the feature's review freshness check, including a change that lets whitespace clear an image digest.
PROPOSAL: Add `internal/provider/stackweaver_trimmed_values.go` to `covers`.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design D2, limit validation. Test Plan AC-12. Tasks T21 and T24. `spec/resources/tfe_agent_pool.md:49-59` and `website/docs/r/agent_pool.html.markdown:57-72`.
EVIDENCE: The revised design rejects leading and trailing whitespace for both limits, including Unicode, while retaining literal `""` as the reset. The resource spec and registry page describe the quantity and reset rules but omit the new plan-time refusal. The AC-12 attribute-name check passes with that omission.
PROPOSAL: Add the whitespace rule to both resource documents and make AC-12 check the rule together with the reset value.

### R-11

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D3, workspace move to `remote`. Acceptance Criteria AC-06. Test Plan AC-06. `spec/resources/tfe_workspace.md:126-145`.
EVIDENCE: At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/terraform/workspaces.go:124-143,2571-2573,2664-2673` clears the pool for `remote` and validates the resulting workspace against its still-selected binding before saving. `core/repository/identity_binding.go:183-202` refuses a customer binding when the resulting pool is nil. In the provider, `internal/provider/resource_tfe_workspace.go:949-955,1060-1067,1440-1443` runs the go-tfe mode change before the native binding reset and excludes `remote` from the joint write. A workspace moving to `remote` and explicitly clearing its customer binding in the same apply therefore gets a 422 before the reset reaches the API. `internal/provider/resource_tfe_workspace_pool_test.go:46-103` never selects a binding, so the AC-06 proof passes with the failure intact.
PROPOSAL: Specify how a move to `remote` applies a compatible binding change before the API checks the resulting workspace, while preserving the go-tfe bytes. Prove the transition with a workspace that selects a customer binding and clears it in the same apply.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, inherited-binding caveat. Design D3, workspace create sequence. Test Plan AC-01 and AC-13. `spec/resources/tfe_workspace.md:97-123`.
EVIDENCE: The R-10 revision says the go-tfe create can set the pool before a native PATCH sets the binding. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/terraform/workspaces.go:1574-1605` checks the effective binding before inserting the workspace. Its project or organization can supply a binding on pool A while the new workspace is configured for pool B with its own valid pool B binding. In `internal/provider/resource_tfe_workspace.go:555-560,1383-1396`, the first request omits the workspace binding and a create refusal prevents the native PATCH. The two-pool acceptance tests create on pool A first, where the inherited binding is already compatible or absent.
PROPOSAL: State the create prerequisite and give operators a supported creation sequence that preserves the TFE contract. Add a proof for creating on pool B with a pool B binding while the project inherits or selects a pool A binding.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, one-apply move. Design D3. Acceptance Criteria AC-13. Test Plan AC-13. Task T32. `spec/resources/tfe_workspace.md:133-145`.
EVIDENCE: The R-10 sequence can commit the pool and binding before a later request fails. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/terraform/workspaces.go:169-193,2664-2673` checks pool eligibility again when the go-tfe request repeats the pool, even when the binding check can short-circuit. A policy edit between the two requests can therefore leave the move committed and the apply reporting an error. The provider returns a go-tfe update error directly at `internal/provider/resource_tfe_workspace.go:949-955`, and AC-13 checks only the successful sequence.
PROPOSAL: Define the diagnostic, state and retry behavior when the native move succeeds and a later write fails. Add a check that forces that failure and verifies the state after refresh and retry.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D1 and D3, workspace move. Test Plan AC-12. Tasks T31 and T34. `website/docs/r/identity_binding.html.markdown:78-97`.
EVIDENCE: The AC-12 row retains the pre-R-10 requirement to find the cross-pool order with `identity_binding_id = ""` on the identity binding page. The current design and page tell the operator to set the destination binding and pool together. The page has no `identity_binding_id = ""` instruction, so the written check fails the revised procedure that T34 calls for.
PROPOSAL: Replace the old phrase check with a check for setting the destination pool and binding in the same apply and for the inherited-binding caveat. Keep T31's historical evidence as recorded.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, canonical IDs. Design D1, validation rules. Test Plan AC-12. Task T28. The identity binding, pull Secret and run image resource specs and registry pages.
EVIDENCE: D1 and T28 add a plan-time canonical lowercase UUID requirement. The `agent_pool_id` entries in `spec/resources/stackweaver_identity_binding.md:34` and `spec/resources/stackweaver_pull_secret.md:33` omit it. The credential entries in `spec/resources/stackweaver_pull_secret.md:37` and `spec/resources/stackweaver_run_image.md:37` describe a non-empty ID, and the corresponding registry pages also omit the format requirement. AC-12 can pass by finding the attribute names while users with UUIDs copied in another valid spelling encounter an undocumented plan refusal.
PROPOSAL: Add the canonical lowercase UUID requirement to each affected schema row and registry argument. Include those statements in the AC-12 proof.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, proof and permissions. Test Plan AC-05 and AC-09. Tasks T22, T29 and T35.
EVIDENCE: The summary calls T22 pending even though T22 is checked and T35 records a later rerun at `8e69bdb`. It also says queue-depth and JIT access were proven with a scoped key. T29 and `internal/provider/data_source_agent_pool_native_test.go:122-178` describe a mocked queue-depth refusal and a live successful lookup with the normal acceptance credential. The scoped-key acceptance case covers JIT minting.
PROPOSAL: Bring the summary up to date with the recorded T35 run and its commit. State that the queue-depth refusal is covered by a mock and that the scoped-key acceptance case exercises JIT minting.

### R-12

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, inherited-binding move. Test Plan AC-01 and AC-12. `spec/resources/stackweaver_identity_binding.md:65-67`, `spec/resources/tfe_workspace.md:142-145` and `website/docs/r/identity_binding.html.markdown:92-97`.
EVIDENCE: The procedure offered under the no-fallback move says operators can “change that level first.” At Stackweaver `70610744d`, `handlers/projects.go:147-153` and `handlers/organizations.go:223-232` accept a binding in the same organization without checking every inheriting workspace's pool. If the operator points the shared setting at pool B's binding first, workspaces still on pool A immediately resolve that binding and new runs receive 422 (`handlers/terraform/runs.go:779-792`, `core/repository/identity_binding.go:183-202`). Clearing the shared setting first can instead make those workspaces fall back to another identity. The AC-01 proof leaves the shared setting alone, and AC-12 only checks that the caveat appears.
PROPOSAL: Give the workspace-level pool and binding change as the procedure that keeps the selected identity valid. Explain how to verify every inheriting consumer before changing a shared binding.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, binding and image replacement. Acceptance Criteria AC-12. Test Plan AC-12. `spec/resources/stackweaver_identity_binding.md:53-59`, `spec/resources/stackweaver_run_image.md:50-57`, `website/docs/r/identity_binding.html.markdown:78-87` and `website/docs/r/run_image.html.markdown:49-64`.
EVIDENCE: The replacement instructions tell readers to repoint every consumer and apply before deleting the old object. The exported `resource_stackweaver_ansible_job_template.go`, `resource_stackweaver_ansible_inventory_source.go` and `resource_stackweaver_ansible_inventory.go` schemas lack the arguments needed to change direct Ansible selections. Stackweaver `70610744d` accepts them through `handlers/ansible/playbooks.go:336-337`, `handlers/ansible/inventory_sources.go:165-166` and `handlers/ansible/job_types.go:425`. A reader can follow the Terraform steps for the other consumers and still clear a direct Ansible selection when deleting the old object. The AC-12 heading and attribute checks allow that procedure to pass.
PROPOSAL: Identify which selections Terraform can change and give a supported Stackweaver procedure for direct Ansible selections. Verify those selections point to the replacement before deleting the old object.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, recovery after the move. Design D3. Test Plan AC-13. Task T36. `spec/resources/tfe_workspace.md:145-149`.
EVIDENCE: The R-11 revision promises saved state that matches Stackweaver after the move and a later write failure. `internal/provider/resource_tfe_workspace.go:752-760,935-965` commits the move before VCS detachment, whose error path keeps the prior state and omits the move from the diagnostic. When `UpdateByID` fails, the provider disables partial mode before reading back. If that read also fails, the diagnostic still claims the state matches Stackweaver, and SDKv2 2.41.1 `helper/schema/resource_data.go:298-307,453-468` can retain unapplied planned values. `TestWorkspaceMoveThenUpdateFailure` only refuses `UpdateByID` and lets the read succeed.
PROPOSAL: Define state and diagnostics for failures after a confirmed move, including a failed read-back. Add checks for a refused VCS detach and an unavailable read-back, and require a successful refresh before retrying when the server state could not be confirmed.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D3, repeated pool assignment and refusal. Test Plan AC-13. Task T36. `spec/resources/tfe_workspace.md:137-149`.
EVIDENCE: The API-parity lens applies. D3 first says the repeated pool saves “without a new check,” then correctly says a policy change can cause the second request to fail. At Stackweaver `70610744d`, `handlers/terraform/workspaces.go:169-200,349-357,2664-2673` can skip the binding check while still checking pool eligibility. The AC-13 fake returns “agent pool apool-b does not allow this workspace,” but `CheckPoolAccess` at lines 212-236 returns “Workspace is not allowed to use this agent pool” or “Workspace is excluded from this agent pool.”
PROPOSAL: State which check can be skipped and which still runs. Use a refusal sentence from the selected API path in the fixture, and assert that it reaches the diagnostic alongside the destination pool and binding.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D2, reset values. Acceptance Criteria AC-04. Test Plan AC-04. `spec/resources/tfe_agent_pool.md:49-59` and `website/docs/r/agent_pool.html.markdown:57-75`.
EVIDENCE: The API-parity lens applies. D2 says a user clears an individual limit by setting it to `""` and can leave the other settings in place. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/agent_pools.go:949-975` refuses clearing the last limit while `limits-required` remains true, with “limits-required needs a cpu-limit or a memory-limit.” AC-04 resets the limits and the flag together, so its proof misses the individual reset refusal.
PROPOSAL: State that clearing the last limit requires setting `limits_required = false` in the same change or retaining another limit. Cover the refusal and the supported reset in AC-04.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Scope, #1261 spec files. Test Plan AC-12. Task T15.
EVIDENCE: Scope includes `tfe_workspace.md` among the updated #1261 contracts. The AC-12 written check requires the `data` array and `[]` clearing rule “for the #1261 files.” `spec/resources/tfe_workspace.md:126-132` correctly describes clearing a workspace pool through `execution-mode: remote`. The workspace operation has no relationship array to clear, so the written check fails a correct workspace spec.
PROPOSAL: Apply the typed-array and `[]` checks to the three agent pool relationship specs. Check the workspace spec for the mode and pool assignment rules.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, delivery. Test Plan AC-12. Tasks T15 and T17.
EVIDENCE: The pinned `conventions/delivery.md`, Feature delivery, requires the feature document to name the affected release artifacts and a pre-merge check that rebuilds them through the release path. The summary describes CI and automatic tagging. The plan checks the README version line and runs provider tests, but it does not name a packaging check for the Terraform Registry ZIPs, manifest and checksums built by `.github/workflows/release.yml:4-20` and `.goreleaser.yml:10-47`.
PROPOSAL: Name the Registry packaging workflow and add a pre-merge package build using its GoReleaser configuration.

FINDING: F-08
KIND: factual
SEVERITY: nit
WHERE: Frontmatter `status_description`. Context Owner summary, proof. Tasks T17, T35 and T36.
EVIDENCE: The frontmatter still describes revision after R-8 and R-9. The summary says “every `TestAccStackweaver` test passed” while T17 and T35 each record one skip. T36 records a later targeted workspace and identity binding run on a different commit.
PROPOSAL: Update the status description for this revision. Give the two suite runs with their pass and skip counts, and identify T36 as the later targeted run.

### R-13

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Scope, pull Secrets. Design D1. Acceptance Criteria AC-02 and AC-12. Test Plan AC-02 and AC-12. `spec/resources/stackweaver_pull_secret.md:17-19,52-70`. `website/docs/r/pull_secret.html.markdown:11-13,45-67`.
EVIDENCE: The per-resource spec defines the resource as the Kubernetes registry Secret and says `destroy` removes it. At Stackweaver `70610744d`, `core/repository/pull_secret.go:55-58` deletes the Stackweaver record and explicitly leaves the Kubernetes Secret for the operator to remove. The AC-02 proof checks only the API record's 404, so it passes while the cluster still holds the registry credential.
PROPOSAL: State that Terraform destroys the Stackweaver record and document the operator's responsibility for any launcher-created Secret left in Kubernetes. Make the AC-02 assertion explicit and include the deletion behavior in AC-12's documentation check.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, direct Ansible selections. Test Plan AC-12. Task T39.
EVIDENCE: The AC-12 check asks the run image and identity binding documentation to give all three Ansible PATCH routes, including `/ansible/inventories/:id`. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/ansible/inventories.go:174-194` accepts `identity-binding-id` and has no `run-image-id` field. The run image page and spec correctly give only the job template and inventory source routes (`website/docs/r/run_image.html.markdown:62-68`, `spec/resources/stackweaver_run_image.md:57-62`).
PROPOSAL: Spell out the route and attribute pairs in D1 and AC-12. Check all three routes for identity bindings and the two image-capable routes for run images.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, move recovery. Design D3. Test Plan AC-13. `spec/resources/tfe_workspace.md:153-160`.
EVIDENCE: The recovery rules cover a confirmed move followed by another failure. The first PATCH can commit and then lose its response, including when the HTTP client fails reading the response body (`internal/stackweaver/client.go:160-168`). If read-back also fails, `internal/provider/resource_tfe_workspace.go:753-758,1469-1473` returns both errors without enabling partial mode or asking for a refresh. SDKv2 2.41.1 `helper/schema/resource_data.go:298-307,453-468` can then save proposed values even though the later writes never ran. The AC-13 tests let the first PATCH return success before injecting a failure.
PROPOSAL: Define recovery when the first PATCH has an unknown outcome. If read-back fails, preserve prior state and ask for a refresh before retrying. Add an AC-13 case where the server commits the move, the response is lost, and read-back is unavailable.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan, acceptance fixture rules and AC-11. Tasks T1 and T13.
EVIDENCE: The pinned `conventions/testing.md`, Isolate tests, requires each test to create the shared state it asserts on. AC-11 changes the fixture organization's run timeout and identity binding. `internal/provider/data_source_stackweaver_effective_settings_test.go:140-181` snapshots those values and restores them in cleanup. A timed-out process can leave the organization defaults changed, and a concurrent run can overwrite another run's settings when it restores its snapshot.
PROPOSAL: Give the organization-level test an organization exclusive to that run. Use test-owned projects for inheritance checks that do not require the organization level.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Scope, agent pool `kind` and the Stackweaver provider plan table. Acceptance Criteria AC-12. Test Plan AC-12. Task T16.
EVIDENCE: Scope excludes `kind` from the provider. The Stackweaver plan table at the commit cited by T16, `b7c4fccfc`, advertises a read-only `kind` on `stackweaver_agent_pool` at `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:251-252`. AC-12 checks the hosted fields but allows this conflicting attribute claim to pass.
PROPOSAL: Include removal of the `kind` claim in T16's table correction and check the published pool attributes against Scope in AC-12.

### R-14

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context Owner summary, move recovery. Design D3. Test Plan AC-13. `spec/resources/tfe_workspace.md:153-165`.
EVIDENCE: Both move recovery handlers can save planned values after a successful read-back. `workspaceMoveFailed` leaves partial mode off and `workspaceFailedAfterMove` turns it off at `internal/provider/resource_tfe_workspace.go:1477-1502`. SDKv2 2.41.1 `helper/schema/resource_data.go:453-468,613-633` then takes values from the pending diff for fields the read does not set. For example, the read never sets `force_delete`, so a refused move can save a proposed `force_delete = true`. A subsequent destroy can then take the force-delete path at `resource_tfe_workspace.go:1109-1128`, bypassing the provider's managed-resource check. AC-13 tests read-back of fields the read explicitly sets, such as `description`, and miss this case.
PROPOSAL: Build recovery state from prior state and overlay values confirmed by the API. Test a refused move with a successful read-back and a simultaneous change to `force_delete`, and verify that the saved value still selects safe delete.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context Background, agent pool policy. Design D3. Test Plan AC-06 and AC-12. `spec/resources/tfe_workspace.md:126-132,180-183`.
EVIDENCE: The API-parity lens applies. Background says the provider rejects a pool whenever `execution_mode` is missing or is anything other than `agent`. `validateAgentExecution` at `internal/provider/resource_tfe_workspace.go:1153-1172` checks that combination only when the mode is explicitly configured. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/terraform/workspaces.go:124-132` uses the stored mode when a PATCH omits it, so a pool-only PATCH can succeed for an existing agent workspace. The AC-06 proof always sets the mode and misses the omitted case.
PROPOSAL: Describe the provider check for an explicitly configured mode and the API check against the resulting mode. Add a pool-only update case that distinguishes an existing agent workspace from a remote workspace.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D1, binding and run image replacement. Design D7. Test Plan AC-12. Tasks T21, T27 and T39. `spec/resources/stackweaver_identity_binding.md:53-79`, `spec/resources/stackweaver_run_image.md:50-62`, `website/docs/r/identity_binding.html.markdown:82-99` and `website/docs/r/run_image.html.markdown:55-69`.
EVIDENCE: The replacement instructions include project and organization selections, then tell the operator to check every consumer with `stackweaver_effective_settings` before deleting the old object. D7 and Stackweaver `70610744d` `backend/internal/api/v2/routes/routes.go:552-555` limit that lookup to workspaces, job templates, inventory sources and inventories. A descendant can show the new ID through a direct override while its project or organization still selects the old ID. Deleting the old object clears that shared selection, changing what future descendants inherit. The AC-12 check can pass with this verification gap.
PROPOSAL: Verify project and organization selections directly, then use `stackweaver_effective_settings` to verify the objects that inherit them. Add that distinction to both replacement procedures and the AC-12 check.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D1, pull Secret deletion. Acceptance Criteria AC-02 and AC-12. Test Plan AC-02 and AC-12. Task T43. `spec/resources/stackweaver_pull_secret.md:54-72`.
EVIDENCE: The R-13 revision corrects the deletion contract at lines 54-59, but the same spec still requires that "`destroy` removes the Secret" at line 72. At Stackweaver `70610744d`, `core/repository/pull_secret.go:55-58` removes the Stackweaver record and leaves the Kubernetes Secret holding the registry credential. The AC-02 proof checks the API record's 404, and AC-12 can pass by finding the corrected sentence while the per-resource criterion still gives the opposite expectation.
PROPOSAL: Name the Stackweaver record as the object destroyed in AC-02 and the per-resource criterion. Make the AC-12 check reconcile that criterion with the documented operator cleanup.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Context Owner summary, queue-depth proof. Design D2. Acceptance Criteria AC-05. Test Plan AC-05. Tasks T10, T11 and T29.
EVIDENCE: AC-05 promises that a key permitted to read the pool but denied queue depth still gets the pool. The refusal fixture at `internal/provider/data_source_agent_pool_native_test.go:160-163` accepts both pool reads and simulates a refusal because the key owner may not manage agent pools. At Stackweaver `70610744d`, `backend/internal/api/v2/handlers/agent_pools.go:299-308,420-445` requires that same permission for both pool reads. The fixture therefore proves warning handling without establishing the credential path named by AC-05.
PROPOSAL: Run the lookup on the isolated slot with a scoped read key owned by someone who may manage pools, without `runner:register`. Verify that the real pool reads succeed and that the queue-depth refusal yields null outputs and the API's reason.

### R-15

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, workspace moves. Design D1 and D3. Acceptance Criteria AC-13. Test Plan AC-06 and AC-13. `spec/resources/tfe_workspace.md:126-150`, `spec/resources/stackweaver_identity_binding.md:59-67` and `website/docs/r/identity_binding.html.markdown:106-115`.
EVIDENCE: The documented move tells operators to change `agent_pool_id` and `identity_binding_id` together. An existing workspace can run on a customer pool through project or organization defaults while its stored execution mode is `remote`. Stackweaver `70610744d` separates the stored mode from the effective mode in `core/settings/agentpool.go:38-62` and `backend/internal/api/v2/handlers/terraform/workspaces.go:338-346,1072`. With `execution_mode` omitted, `internal/provider/resource_tfe_workspace.go:646,1450-1453` uses the stored mode and skips the combined PATCH. The subsequent pool-only write is refused with `agent-pool-id needs execution-mode agent`. The AC-13 tests cover inherited identity with workspace-level agent execution, leaving this API-parity case untested.
PROPOSAL: State that the documented move requires the workspace's stored mode to be `agent` or the same apply to set `execution_mode = "agent"`. Add a slot case that starts with inherited agent execution and verifies the documented move.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, binding and run image replacement. Test Plan AC-12. `website/docs/r/identity_binding.html.markdown:91-104` and `website/docs/r/run_image.html.markdown:55-74`.
EVIDENCE: The replacement procedures promise to move consumers without fallback, but the verification accepts every value other than the old ID. An empty value, a deployment default or an unrelated third ID therefore passes after an incorrect change to a consumer that previously selected the old object. D7 explicitly maps null to an empty string. AC-12 checks that the procedures name the lookup methods, so it can pass with this gap.
PROPOSAL: Record which consumers and shared settings select the old object before the move. Require those selections to resolve to the intended replacement ID before deletion, and make AC-12 check that condition.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D2. Acceptance Criteria AC-05. Test Plan AC-05. `spec/data-sources/tfe_agent_pool.md:64-74,105-108`.
EVIDENCE: An existing agent pool lookup can now fail after the pool and its settings were read successfully. Stackweaver `70610744d` can return 500 from the separate queue-depth computation at `backend/internal/api/v2/handlers/agent_pools.go:684-691`. The provider turns that response into a hard error at `internal/provider/data_source_agent_pool.go:169-184`, and `TestAgentPoolDataSourceQueueDepthOtherErrorFails` requires it. A configuration that references only the pool ID can therefore fail its plan because the new queue-depth read failed.
PROPOSAL: Define how existing lookups behave when the queue-depth service is temporarily unavailable. Preserve the pool and its settings with a warning and null queue-depth values on that path, and test a configuration that uses only the pool ID.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Owner summary, pool create recovery. Design D2. Test Plan AC-04. Task T19. `spec/resources/tfe_agent_pool.md:80-86` and `website/docs/r/agent_pool.html.markdown:81-86`.
EVIDENCE: When the native PATCH and read-back both fail, the create emits two incompatible diagnostics. `internal/provider/resource_tfe_agent_pool.go:351-359` says the saved values are what Stackweaver holds, while `:150-158` says they are the configured values pending refresh. The same claim that settings did not apply is also made for transport failures, whose outcome can be unknown. AC-04 checks that the pool remains untainted and can recover, while allowing both claims in the same apply output.
PROPOSAL: Report a confirmed refusal separately from a PATCH whose outcome is unknown. When read-back fails, keep the pool ID, identify the settings as unconfirmed, and have AC-04 check that the diagnostics agree with the saved state.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Scope, identity binding lookup. Design D4. Acceptance Criteria AC-07. Test Plan AC-07. `spec/data-sources/stackweaver_identity_binding.md:30-33,52-63` and `website/docs/d/identity_binding.html.markdown:52-55`.
EVIDENCE: Scope and D4 specify `hosted = true` as the hosted filter. The published contract also supports `hosted = false` to exclude hosted bindings, and the implementation applies either boolean at `internal/provider/data_source_stackweaver_identity_binding.go:77-91`. AC-07 can pass if `false` is ignored, even though a customer binding and a hosted binding of the same name would then remain ambiguous for a documented lookup.
PROPOSAL: Specify the behavior for omitted, true and false values. Add the `hosted = false` collision case to AC-07 and require a pool ID when multiple customer bindings still match.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Scope, Stackweaver provider plan table. Design D4 and D7. Acceptance Criteria AC-12. Test Plan AC-12. Task T16.
EVIDENCE: The provider plan table at Stackweaver `5b366d531`, `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:248-249`, lists the identity binding data source without its organization-wide lookup route and lists effective settings without the inventory route. D4, D7 and the pinned API routes include both. The AC-12 table check can pass while the table still sends a reader to the pool-scoped list for the organization-wide lookup and omits one of the four supported effective-settings object kinds.
PROPOSAL: Update the table with the organization-wide identity binding route and the inventory effective-settings route. Include both routes in the AC-12 table check.

### R-16

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, binding replacement and shared binding moves. Test Plan AC-12. `website/docs/r/identity_binding.html.markdown:91-107,127-133`. `spec/resources/stackweaver_identity_binding.md:75-87`.
EVIDENCE: The procedure records every inventory that resolves the old binding, then tells the operator to point each recorded inventory at the replacement. Stackweaver `70610744d` returns inherited bindings for any readable inventory (`backend/internal/api/v2/handlers/effective_settings.go:283-327`), but rejects `identity-binding-id` writes on non-VCS inventories with 422 (`backend/internal/api/v2/handlers/ansible/inventories.go:47-53,595-603`). An ordinary inventory can therefore appear in the procedure's list with no supported way to perform its prescribed update. On objects that do allow a direct selection, writing an override for an inherited value also changes how future project or organization updates propagate. The AC-12 proof checks the route and replacement ID without checking this distinction.
PROPOSAL: Use the reported `level` to distinguish a direct selection that must be changed from an inherited selection that must be verified after updating its parent. Document the VCS-only write rule and check the procedure with a non-VCS inventory that inherits the old binding.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary. Design D2, pool reads and lookup recovery. Acceptance Criteria AC-04 and AC-05. Test Plan AC-04 and AC-05. `spec/resources/tfe_agent_pool.md:74-79`. `spec/data-sources/tfe_agent_pool.md`, Wire contract and Divergences from upstream / TFE. `website/docs/d/agent_pool.html.markdown`, final paragraph.
EVIDENCE: D2 makes the added native settings GET fatal during refresh and lookup even when the stock request already returned the pool. At Stackweaver `70610744d`, both the list and the single-pool response use `formatAgentPoolResponse`, which includes all five settings (`backend/internal/api/v2/handlers/agent_pools.go:224-264,322-339,447-453`). The provider's second read uses the configured host and a fixed `/api/v2` prefix, while go-tfe uses the discovered service URL and retries server errors (`internal/provider/provider.go:208-220`, `internal/stackweaver/client.go:139-162`, `internal/client/client.go:119-177`). A transient failure on the added read can now block an existing configuration that only needs the pool ID. The AC-05 outage proof fails the queue-depth request only.
PROPOSAL: Preserve the successful stock lookup and refresh when the additional settings read is unavailable, with explicit behavior for unconfirmed settings. Add a check where the stock read succeeds and the native settings read fails.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary, pool create recovery. Design D2, create read-back. Acceptance Criteria AC-04. Test Plan AC-04. Tasks T19 and T54. `spec/resources/tfe_agent_pool.md:80-89`. `website/docs/r/agent_pool.html.markdown:81-88`.
EVIDENCE: D2 promises to retain the pool ID and warn when read-back fails after a successful create. Create calls the ordinary refresh handler, which clears the ID and returns nil on a go-tfe 404 (`internal/provider/resource_tfe_agent_pool.go:141-166`). The create diagnostics then see a successful read-back. If the native PATCH succeeded, they produce no warning. If it failed, the warning claims the pool was saved with the server's values and receives the now-empty ID. The AC-04 recovery proof uses a 503 from the native read, so it misses this path.
PROPOSAL: Define how a 404 immediately after a confirmed create differs from a 404 on an ordinary refresh. Test that the resulting diagnostic and saved state agree in both cases.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D4. Test Plan AC-12, Stackweaver provider plan table. Task T16.
EVIDENCE: The Stackweaver table revision cited by T16 (`47c79e0a9`, `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:349`) documents `agent_pool_id` or `hosted = true` and says ambiguity always asks for either argument. D4, AC-07's proof and `spec/data-sources/stackweaver_identity_binding.md` also support `hosted = false`. When several customer pools still match, the diagnostic asks the user to replace `hosted` with `agent_pool_id`, since the arguments conflict. The AC-12 table check can pass once the route appears while leaving the filter and recovery instructions incomplete.
PROPOSAL: Update the table and its AC-12 check to cover the omitted, true and false forms of `hosted` and the diagnostic when customer matches remain ambiguous.

### R-17

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D2, native settings read and queue-depth failure paragraphs. Acceptance Criteria AC-05. Test Plan AC-05 and AC-12. `spec/data-sources/tfe_agent_pool.md`, Wire contract.
EVIDENCE: The R-16 revision says a failed native settings read after go-tfe finds the pool preserves the pool ID, leaves the native settings and queue depth null, and warns (`plan/features/runner-resources.md:353-360`). The earlier R-15 text still says the same failure fails the lookup (`:403-405`). Both instructions also appear in `spec/data-sources/tfe_agent_pool.md:64-81`. The exported code returns a warning and preserves the ID (`internal/provider/data_source_agent_pool.go:155-171`), and the new AC-05 proof expects that behavior.
PROPOSAL: Remove the stale fatal-error rule from D2 and the per-source spec. Make AC-05 explicitly require the warning, retained ID, and null settings and queue depth when the native settings read fails.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary. Design D1, cross-pool shared binding moves. Test Plan AC-12. `website/docs/r/identity_binding.html.markdown:118-142`. `spec/resources/stackweaver_identity_binding.md:58-94`.
EVIDENCE: The cross-pool procedure tells operators to move every inheriting inventory before changing the shared binding. At Stackweaver `70610744d`, a VCS inventory's file sync is placed on the pool of its effective binding. A VCS inventory that keeps inheriting moves when the parent binding changes, and its sync can be refused if the destination pool disallows the inventory or the organization disallows its stored VCS credential on agent pools (`core/services/ansible/work_items.go:354-408`). The R-16 proof uses a static inventory and bindings on the same pool (`internal/provider/resource_stackweaver_identity_binding_test.go:837-926`), so it cannot establish that the cross-pool procedure preserves VCS syncs.
PROPOSAL: Explain that changing the parent binding moves inheriting VCS file syncs and give operators the destination pool and credential checks to perform before changing it. Keep the workspace move sequence and add a cross-pool VCS scenario to the AC-12 proof.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context, Background on #1261. Scope, Stackweaver provider plan table. Design D3. Test Plan AC-12. Task T16.
EVIDENCE: The Stackweaver provider table cited by T16 (`7a6eb4b29`, `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:375-388`) puts the three policy relationships on `stackweaver_agent_pool` and says the workspace resource sends `agent-pool-id` only with `execution-mode: agent`. The pool schema has no policy relationship arguments (`spec/resources/tfe_agent_pool.md:41-53`). The three relationship resources perform those writes (`internal/provider/resource_tfe_agent_pool_policy_test.go:223-237`). A workspace update can send the pool without the mode (`internal/provider/resource_tfe_workspace.go:825-841,861-864`), and the API checks the stored mode in that case (`70610744d`, `backend/internal/api/v2/handlers/terraform/workspaces.go:124-132`). AC-12 can pass while the table still directs readers to the wrong resource and misstates a supported update.
PROPOSAL: Name the three relationship resources in the #1261 table and state that a pool-only workspace update uses the stored mode. Check both statements in AC-12.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary and proof status. Test Plan, acceptance fixture requirements. Tasks T17, T22, T35, T40, T45, T51, T57 and T61.
EVIDENCE: The Test Plan explicitly allows required fixtures to be missing and says a test then skips (`plan/features/runner-resources.md:568-577`). The harness does so even in an enabled acceptance run (`internal/provider/acceptance_helpers_test.go:40-62`). The pinned `conventions/testing.md`, Read the evidence, requires a test to fail when a dependency it needs is missing. A run with no scoped read key or launcher can exit successfully without exercising AC-05 or AC-09.
PROPOSAL: Require the runner acceptance run to fail if a fixture needed by a selected runner test is missing. Keep ordinary unit runs able to omit acceptance tests.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D4. Acceptance Criteria AC-07. Test Plan AC-07. `spec/data-sources/stackweaver_identity_binding.md:52-67`.
EVIDENCE: AC-07 says `agent_pool_id` or `hosted` resolves the ambiguity. D4 and the per-source spec explain that `hosted = false` can still match multiple customer pools. The AC-07 proof covers that collision, but omits the criterion's no-match case even though `TestIdentityBindingLookupNoMatch` exists at `internal/provider/data_source_stackweaver_identity_binding_test.go:257`.
PROPOSAL: State that the filter succeeds when it leaves exactly one candidate, and name `TestIdentityBindingLookupNoMatch` in the proof.

### R-18

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary. Design D1, shared binding moves. Test Plan AC-12. `website/docs/r/identity_binding.html.markdown:144-154`. `spec/resources/stackweaver_identity_binding.md:94-101`.
EVIDENCE: The R-17 revision says changing a parent binding moves inheriting VCS file syncs to the new pool. Stackweaver `70610744d` places each sync when it queues the work item and resolves the binding again when issuing the job token. `TestFileSyncIdentity_SelectionChangedBeforeTheClaim` queues a sync on pool A, changes the project to a pool B binding, and expects the token request on pool A to fail with 409 (`backend/internal/api/v2/handlers/runner_agent_bindings_test.go:200-225`). The AC-12 test requests each sync after the parent change, so it can pass while already queued syncs fail.
PROPOSAL: State that the parent change moves newly queued syncs. Tell operators to let old-pool syncs finish before switching or request failed syncs again after the switch, and include the queued-before-switch case in the AC-12 check.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, shared binding moves and direct Ansible selections. Test Plan AC-12. `website/docs/r/identity_binding.html.markdown:86-89,136-154`. `spec/resources/stackweaver_identity_binding.md:72-101`.
EVIDENCE: The cross-pool procedure tells operators to move every inheriting consumer first, then says an inheriting VCS inventory moves with its parent. It also gives an identity-only PATCH for direct Ansible selections without explaining how to move the execution pool. At Stackweaver `70610744d`, a job template's PATCH checks its binding against its resulting pool and accepts an `agent-pool` relationship in the same request (`backend/internal/api/v2/handlers/ansible/playbooks.go:1185-1214,1388-1403,1426-1428`). A dynamic inventory source instead takes its pool from the execution defaults, and its runner checks the source's binding against that pool when issuing the job token (`core/services/ansible/work_items.go:718-723`, `backend/internal/api/v2/handlers/runner_agent_bindings.go:157-170,195-198`). A source can read back the intended binding ID and still fail its sync.
PROPOSAL: Give a cross-pool procedure for each Ansible consumer. Cover the combined template update, the source's execution defaults and sync check, and the destination checks for VCS inventories that stay inherited.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D2, refresh and update failure handling. Test Plan AC-04. `spec/resources/tfe_agent_pool.md:81-96`. `website/docs/r/agent_pool.html.markdown:91-94`.
EVIDENCE: D2 says a refresh whose native read fails keeps the last known settings. If an update's native PATCH is refused and its read-back also fails, `resourceTFEAgentPoolUpdate` returns both errors without preserving prior native values (`internal/provider/resource_tfe_agent_pool.go:228-257`). SDKv2 v2.41.1 returns `data.State()` alongside the update error and uses the planned diff for values the provider did not set unless partial mode is enabled (`helper/schema/resource.go:976-994`, `helper/schema/resource_data.go:453-468`). A subsequent refresh with the same read failure can therefore retain a refused value as the last known setting and produce no corrective diff. The AC-04 failure tests cover create and refresh separately.
PROPOSAL: Define what state an update saves when its native write and read-back both fail. Add a test that refuses a native setting, fails the read-back and the next refresh, and checks that the refused value never becomes the last confirmed value.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Context, Background on pull Secrets. Design D1, pull Secret destroy. Test Plan AC-12. Task T16, Stackweaver provider plan table.
EVIDENCE: The Stackweaver provider plan cited by T16 says a pull Secret declared by another manager rejects deletion with 409 (`f60bade30`, `docs/internal/plans/features/terraform/terraform-provider-stackweaver-plan.md:250`). The API refuses deletion only when `DeclaredExternally` is true and `Reference` is false (`70610744d`, `backend/internal/api/v2/handlers/pull_secrets.go:321-338`). D1 describes that distinction correctly. AC-12 checks the provider's resource spec and registry page but can pass with the incorrect refusal rule in the Stackweaver table.
PROPOSAL: Correct the Stackweaver table's deletion rule and include the externally declared reference case in the AC-12 documentation check.

### R-19

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, same-pool identity binding replacement. Test Plan AC-01 and AC-12. `website/docs/r/identity_binding.html.markdown:89-105`. `spec/resources/stackweaver_identity_binding.md:58-66`.
EVIDENCE: The replacement procedure requires a new binding name but allows both launcher-managed bindings to use the same Kubernetes ServiceAccount. Stackweaver `70610744d` makes the binding name unique within the pool, then sends every create-mode binding to the launcher by ServiceAccount name with its annotations (`core/models/identity_binding.go:35-48`, `core/repository/identity_binding.go:381-384`, `backend/internal/api/v2/handlers/runner_agent_bindings.go:219-231`). The launcher applies both to the same namespace and name (`backend/internal/launcher/driver/kubernetes.go:708-751`). For a binding without per-job accounts, a pod selects that ServiceAccount by name (`core/runnerdriver/kubernetes/identity.go:48-57`). Staging an Azure replacement with a different client ID can therefore change the identity available to newly launched jobs that still select the old binding. The AC-01 move test uses two reference bindings to the same account and checks binding IDs, so it cannot detect the overwrite (`internal/provider/resource_stackweaver_identity_binding_test.go:541-585`).
PROPOSAL: Require a separate ServiceAccount when the old and new bindings need different cloud identities during the migration. Check that the replacement account is ready before switching consumers, and cover the launcher-managed case in the proof.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, Ansible placement. Test Plan AC-12. Task T67. `website/docs/r/identity_binding.html.markdown:122-127`. `spec/resources/stackweaver_identity_binding.md:80-84`.
EVIDENCE: The R-18 revision says newly queued Ansible work uses the new binding's pool. At Stackweaver `70610744d`, a job template's launch uses the template's pool or its execution defaults (`core/services/ansible/job.go:1191-1198`), and a dynamic inventory sync uses project or organization execution defaults or hosted capacity (`core/services/ansible/work_items.go:603,715-724`). A new sync can therefore queue on the old pool and fail when the runner checks the new binding against that pool (`backend/internal/api/v2/handlers/runner_agent_bindings.go:157-170,195-198`). The named AC-12 test exercises a VCS inventory file sync, whose placement does follow the binding (`core/services/ansible/work_items.go:364-418`).
PROPOSAL: Limit the placement statement and its proof to newly requested VCS inventory file syncs that pass Stackweaver's placement checks. For job templates and dynamic inventory sources, state that selecting a binding alone leaves the execution pool unchanged.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary. Design D2, update failure and refresh. Test Plan AC-04. Task T66. `spec/resources/tfe_agent_pool.md:74-97`.
EVIDENCE: The R-18 recovery resets prior native settings only after the native PATCH fails. A mixed update that changes the pool name and `cpu_limit` returns earlier if go-tfe refuses the rename, before any native PATCH or state reset (`internal/provider/resource_tfe_agent_pool.go:228-263`). A duplicate name is a real 409 path at Stackweaver `70610744d` (`backend/internal/api/v2/handlers/agent_pools.go:1055-1068`). SDKv2 2.41.1 returns the resource state with the error and can take untouched values from the planned diff (`helper/schema/resource.go:976-994`, `helper/schema/resource_data.go:453-468,613-635`). A subsequent refresh with an unavailable native read can then retain a `cpu_limit` that was never sent. T66 changes only the native setting and cannot exercise this branch.
PROPOSAL: Define how a failed go-tfe update preserves prior state for native settings it never attempted. Add a mixed rename and CPU-limit case that refuses the rename, confirms no native PATCH was sent, and verifies that a failed refresh retains the prior limit.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, direct Ansible selections in the same-pool replacement. Test Plan AC-12. Task T67. `website/docs/r/identity_binding.html.markdown:82-105`. `spec/resources/stackweaver_identity_binding.md:58-66`.
EVIDENCE: The AC-12 row still asks both the identity binding and run image docs to give the route and attribute pairs for direct Ansible selections. The R-18 revision removed those pairs from the identity binding design and docs. The same row's identity-specific check now asks only for a generic UI or API reference. The two instructions give different pass conditions for the same-pool replacement docs.
PROPOSAL: Give AC-12 one explicit pass condition for direct identity binding selections during a same-pool replacement. Apply that condition to both the registry page and the resource spec.

### R-20

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, ServiceAccount replacement. Test Plan AC-12. Task T71. `website/docs/r/identity_binding.html.markdown:58-61,99-105`. `spec/resources/stackweaver_identity_binding.md:84-90`.
EVIDENCE: The R-19 revision requires `object_present = true` before switching to a replacement with `per_job_sa = true`, including when `reference = true`. At Stackweaver `70610744d`, the launcher only reconciles named ServiceAccounts for bindings with `reference = false` and `declared_externally = false` (`core/repository/identity_binding.go:333-342,378-384`). It creates per-job accounts at placement under the job's name and excludes them from inventory reports (`backend/internal/launcher/driver/kubernetes.go:176-195,676-695`, `core/runnerdriver/kubernetes/render.go:375-387`). A valid reference binding with per-job accounts and a fresh `service_account` name can therefore report `false` indefinitely.
PROPOSAL: Describe named ServiceAccount reconciliation and per-job account creation separately. Make AC-12 require a readiness check for the account the job actually uses in each mode.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D1, same-pool replacement. Test Plan AC-12. Task T71. `website/docs/r/identity_binding.html.markdown:99-110`. `spec/resources/stackweaver_identity_binding.md:84-90`.
EVIDENCE: The R-19 revision limits its separate-account rule to two launcher-managed bindings. An old reference binding can still use a launcher-managed account. At Stackweaver `70610744d`, the create-time clash check only rejects accounts reported as externally managed, and the launcher can update a Stackweaver-managed account by namespace and name (`backend/internal/api/v2/handlers/identity_bindings.go:370-385`, `backend/internal/launcher/driver/kubernetes.go:708-751`). If a new create-mode Azure binding reuses that name with a different client ID, newly admitted pods still selecting the old reference binding can pick up the replacement identity before operators switch them (`docs/user-guides/launchers/identity-bindings-and-pull-secrets.md:103`).
PROPOSAL: Require separate Kubernetes accounts whenever the old and new consumers must retain different identities during the overlap, including when either binding references an existing account. Check that staging the replacement leaves the old account's identity intact.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary. Design D1, replacement readiness. Test Plan AC-12. Task T71. `website/docs/r/identity_binding.html.markdown:99-105`. `spec/resources/stackweaver_identity_binding.md:84-90`.
EVIDENCE: The R-19 readiness check can pass before the replacement can authenticate. At Stackweaver `70610744d`, `object-present` records whether inventory contains the named Kubernetes account (`core/repository/identity_binding.go:312-342`). The Azure setup guide requires a federated credential whose subject includes the exact namespace and ServiceAccount name (`docs/user-guides/launchers/identity-bindings-and-pull-secrets.md:92-103`). The new account can therefore report present while Azure still trusts only the old account. AC-12 checks the wording, and the same-pool acceptance test checks selected binding IDs using two reference bindings (`internal/provider/resource_stackweaver_identity_binding_test.go:546-585`).
PROPOSAL: Require operators to establish cloud trust for the replacement account and verify that a job using the replacement authenticates as the intended identity before switching existing consumers. Include that pass condition in AC-12.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D1 and D3, workspace pool move. Test Plan AC-12 and AC-13. Task T34. `website/docs/r/workspace.html.markdown:155`.
EVIDENCE: The workspace registry page tells users to change `agent_pool_id` and `identity_binding_id` in one apply. For a workspace that inherits agent execution while its stored mode is `remote`, those two changes alone are refused. D3 and `TestAccStackweaverIdentityBinding_inheritedAgentMove` include the required `execution_mode = "agent"` change (`internal/provider/resource_stackweaver_identity_binding_test.go:808-832`). The written AC-12 check can pass because it checks this prerequisite on the identity binding page and in the specs, while the workspace page gives its own incomplete procedure.
PROPOSAL: Add the stored-mode prerequisite to the workspace registry page and check it there in AC-12.

### R-21

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Scope, replacement identity limit. Design D1, replacement order and readiness. Test Plan AC-12. Task T73. `website/docs/r/identity_binding.html.markdown:89-108`. `spec/resources/stackweaver_identity_binding.md:58-66,84-87`.
EVIDENCE: Scope says “Not handled: preparing a replacement binding's ServiceAccount and cloud trust; Stackweaver's identity bindings guide owns it.” The procedure requires a new binding name and a successful job on the replacement. It can pass after staging the replacement has already changed the identity of newly admitted jobs still selecting the old binding. At Stackweaver `70610744d`, the clash check only rejects a ServiceAccount reported as externally managed, and the launcher can update a Stackweaver-managed account by namespace and name (`backend/internal/api/v2/handlers/identity_bindings.go:370-385`, `backend/internal/launcher/driver/kubernetes.go:708-751`). The linked guide explains that the Azure admission webhook reads the account's client ID for each new pod (`docs/user-guides/launchers/identity-bindings-and-pull-secrets.md:92-103`). An old binding can therefore give jobs the replacement identity and its permissions before their selections change.
PROPOSAL: Require staging to preserve the old consumers' identity until cutover, using distinct ServiceAccounts when the two identities must coexist. Keep the cloud setup in the linked guide and have AC-12 check that the replacement procedure preserves both identities during the overlap.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary. Design D2, request sequencing. Acceptance Criteria AC-04. Test Plan AC-04. `website/docs/r/agent_pool.html.markdown:81-82`. `spec/resources/tfe_agent_pool.md:74-79`.
EVIDENCE: D2 and the registry page put the native PATCH after a go-tfe create or update. AC-04 requires the retry after a refused native create setting to send only the native PATCH. The per-resource spec and `internal/provider/resource_tfe_agent_pool.go:228-254,373-402` distinguish all explicitly configured settings on create from changed settings on update, and call go-tfe on update only when `name` or `organization_scoped` changes. Following D2's stated order on a native-only retry would fail AC-04.
PROPOSAL: State the create, mixed update and native-only update sequences in D2, the summary and the registry page. Use the per-resource spec's rules for which settings each write carries.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, pull Secret destroy. Acceptance Criteria AC-02. Test Plan AC-02 and AC-12. `internal/provider/resource_stackweaver_pull_secret_test.go:119-149`.
EVIDENCE: AC-02 requires a destroy to leave the Kubernetes Secret the launcher created. The acceptance check only requires 404 for the Stackweaver records, and AC-12 checks the wording in the documentation. Both checks can pass if the Kubernetes Secret disappears after the record is deleted.
PROPOSAL: Add a proof that starts with a launcher-created Kubernetes Secret, destroys the Terraform resource, and verifies that the API record is gone while the same Kubernetes Secret remains after launcher reconciliation.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D2, create read-back. Test Plan AC-04. `spec/resources/tfe_agent_pool.md:85-95`. `website/docs/r/agent_pool.html.markdown:81-89`.
EVIDENCE: A stock agent pool can be created with none of the five native settings configured. The native helper skips the PATCH when the settings map is empty (`internal/provider/native_seam.go:43-46`). If read-back fails, `agentPoolCreateDiagnostics` treats the skipped PATCH as success and says it “applied” an empty settings list and saved configured values (`internal/provider/resource_tfe_agent_pool.go:397-402,410-436`). The specified failure checks use a configured `cpu_limit`, so they miss the inaccurate warning on stock configurations.
PROPOSAL: Specify the warning for a successful stock create followed by a failed read-back. Add a check that it keeps the pool ID, asks for a refresh and describes only the writes that ran.

### R-22

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, binding and run image replacement. Test Plan AC-12. `website/docs/r/identity_binding.html.markdown:89-110`, `website/docs/r/run_image.html.markdown:56-85`, `spec/resources/stackweaver_identity_binding.md:58-66`, `spec/resources/stackweaver_run_image.md:61-70`.
EVIDENCE: Both procedures verify only the consumers recorded at the start. If another workspace or template selects the old binding or image during cutover, every recorded check can pass and deletion still silently clears the new selection. At Stackweaver `70610744d`, both delete paths clear every selection that matches at deletion time (`core/repository/identity_binding.go:101-119`, `backend/internal/api/v2/handlers/run_images.go:297-323`).
PROPOSAL: Coordinate selection changes during cutover and check that no consumers still select the old object before deleting it. Make AC-12 check for both steps in the replacement procedures.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-02. Test Plan AC-02 and AC-12. Task T75.
EVIDENCE: The R-21 revision documents that the slot uses the container driver, but AC-02 still requires a launcher-created Kubernetes Secret to survive destroy. `TestAccStackweaverPullSecret_basic` checks only that the API records are gone (`internal/provider/resource_stackweaver_pull_secret_test.go:119-149`). The cited repository method shows that the API deletes only its row (`core/repository/pull_secret.go:55-58` at Stackweaver `70610744d`). That inspection and the AC-12 documentation check would both pass if the launcher later removed the Secret during reconciliation.
PROPOSAL: Add a Kubernetes-backed check that observes the launcher-created Secret before destroy and confirms the same Secret remains after the API record is gone and the launcher has reconciled.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary. Design D2, omitted settings. Acceptance Criteria AC-04. Test Plan AC-04. `spec/resources/tfe_agent_pool.md:74-84`, `website/docs/r/agent_pool.html.markdown:61-84`.
EVIDENCE: D2 promises that omitting a setting preserves its server value. The AC-04 proof for `tfe_agent_pool` creates a fresh pool with no native settings, checks the default `local_readthrough`, and expects an empty plan (`internal/provider/resource_stackweaver_agent_pool_native_test.go:840-858`). That scenario would pass if a later stock update reset existing nondefault limits or retention settings whenever the configuration omitted them.
PROPOSAL: Add an AC-04 case that omits settings on a pool with nondefault values, updates only a stock field such as the name, and verifies that the API still holds the same native values and the update sent no native PATCH.

FINDING: F-04
KIND: factual
SEVERITY: nit
WHERE: Context, Owner summary. Design D2, request sequencing and create read-back. `website/docs/r/agent_pool.html.markdown:81-92`.
EVIDENCE: The revised registry page still describes the native request as following every create or stock-field update and introduces the create warning as a settings request failure. The resource spec explicitly skips the native PATCH when there are no settings to send (`spec/resources/tfe_agent_pool.md:74-79`). The stock-create check also expects a warning when only read-back fails (`internal/provider/resource_stackweaver_agent_pool_native_test.go:1098-1126`).
PROPOSAL: State that the native PATCH runs only when it has settings to send. Include the read-back warning for a create with no native settings configured.

### R-23

CRITERION: AC-01 An identity binding can be created on a pool, changed in place, imported and destroyed; removing the annotations of a binding whose mechanism needs none clears them; changing `agent_pool_id` replaces it; an unknown mechanism fails at plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverIdentityBinding_basic` and `TestAccStackweaverIdentityBinding_clearAnnotations` passed on isolated slot 4 at the target. They checked the in-place update, import, pool replacement plan, invalid mechanism diagnostic, empty annotations through the API, and 404 for the recorded IDs after destroy.

CRITERION: AC-02 A pull Secret can be created with a registry credential, changed and imported, and its Stackweaver record destroyed, leaving any Kubernetes Secret the launcher created to the operator; a `reference` Secret applies without a credential.
VERDICT: untested
EVIDENCE: `TestAccStackweaverPullSecret_basic` passed on isolated slot 4 at the target. It checked the credential-backed create, update, import, credential-free reference, and 404 for the destroyed records. The slot uses the container driver. The test never creates a Kubernetes Secret or observes whether one survives destroy and launcher reconciliation.

CRITERION: AC-03 A run image can be created, changed, imported by `<organization>/<id>` and destroyed, and a refresh never plans its replacement; removing its digest clears it; changing `kind` replaces it; an empty `digest` fails at plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverRunImage_basic` passed on isolated slot 4 at the target. It checked an empty plan after refresh, an in-place update, digest removal through the API, composite-ID import, kind replacement, and destroy. `make test` passed at the target, including `TestTrimmedValuesRefusedAtPlan` for the literal empty digest and `TestRunImageReadKeepsOrganization` for refresh.

CRITERION: AC-04 An agent pool can set, change and import every native setting, and setting every reset value leaves the pool reading like a new one; a configuration that names none of them, using `tfe_agent_pool`, plans no change after apply; a create whose native settings the API refuses leaves an untainted pool and a warning, and the next apply sends only the native PATCH.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPool_nativeSettings` and `TestAccStackweaverAgentPool_createNativeRefused` passed on isolated slot 4 at the target. They checked all five settings, import, reset, the empty stock plan, and a refused create followed by an untainted in-place correction. `make test` passed at the target. Its HTTP test server checks the warning, compares reset values to a new pool, and captures exactly one native write for the corrective CPU-only update.

CRITERION: AC-05 The agent pool data source returns the native settings and the queue depth, and with a key that may read the pool but not its queue depth, or with the queue depth unavailable, it still returns the pool, with the queue depth null and a warning carrying the reason; when go-tfe finds the pool but its native settings read fails, it keeps the pool id, leaves the settings and the queue depth null and returns a warning.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPoolDataSource_native` and `TestAccStackweaverAgentPoolDataSource_scopedReadKey` passed on isolated slot 4 at the target. The scoped-key test checked the retained ID and settings, absent queue outputs, and the API's missing-scope reason. `make test` passed at the target, including the HTTP tests for queue-depth server and transport failures and for a failed native settings read.

CRITERION: AC-06 Setting, changing and clearing an agent pool's allowed workspaces, allowed projects and excluded workspaces applies against the #1261 API and clearing leaves the set empty; a workspace moved from `agent` to `remote` reads back no pool; a `remote` workspace with a pool fails at plan with the provider's sentence.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPoolPolicy_relationships`, `TestAccStackweaverWorkspace_remoteClearsPool`, and `TestAccStackweaverWorkspace_poolOnlyUpdate` passed on isolated slot 4 at the target. The relationship test read back all three cleared sets through the API. The workspace test checked the cleared pool and the provider's plan diagnostic. `make test` also passed the go-tfe relationship byte checks at the target.

CRITERION: AC-07 The identity binding data source finds a binding by name; it errors on no match and on a match in two pools, including when the two matches are on different pages, and a filter (`agent_pool_id`, or `hosted` true or false) succeeds only when exactly one candidate remains, including a customer binding named like the hosted one; otherwise it errors.
VERDICT: met
EVIDENCE: `TestAccStackweaverIdentityBindingDataSource_lookup` passed on isolated slot 4 at the target. `make test` passed at the target, including the lookup tests for no match, collisions within and across pages, explicit pool selection, a hosted and customer name collision, and ambiguity after `hosted = false`. Hosted responses were exercised through the HTTP test server.

CRITERION: AC-08 The pull Secret and run image data sources find an object by id and by name.
VERDICT: met
EVIDENCE: `TestAccStackweaverPullSecretDataSource_basic` and `TestAccStackweaverRunImageDataSource_basic` passed on isolated slot 4 at the target. Both compared the attributes returned by each lookup form against the resource created by the test.

CRITERION: AC-09 Opening the JIT token ephemeral resource returns a token that registers a launcher once, and neither a `stackweaver_agent_pool_jit_token` entry nor the token value appears in state.
VERDICT: met
EVIDENCE: `TestAccStackweaverAgentPoolJITToken_basic` passed on isolated slot 4 at the target. The first launcher registered in a pool created for the test, the second registration with the same token was refused, and the checks found neither the resource entry nor the token value in persisted state, including decoded provider-private state.

CRITERION: AC-10 The hosted capacity data source reads the organization's capacity for a member and surfaces the 403 for a non-member.
VERDICT: met
EVIDENCE: `TestAccStackweaverHostedCapacityDataSource_basic` passed on isolated slot 4 at the target. The member read returned the pool and capacity fields, and the other organization's credential received the membership refusal. `make test` passed the 403 diagnostic check at the target.

CRITERION: AC-11 The effective settings data source returns each setting's value and level for each of the four object kinds.
VERDICT: met
EVIDENCE: `TestAccStackweaverEffectiveSettingsDataSource_kinds` and `TestAccStackweaverEffectiveSettingsDataSource_organization` passed on isolated slot 4 at the target. `make test` passed `TestEffectiveSettingsDataSourceKinds`, which compares the complete value and level map and the request path for each of the four object kinds.

CRITERION: AC-12 Every spec file Scope names exists or is updated with the surface and wire contract it describes, registry docs describe every new and changed attribute, including the agent pool resource and data source pages and a `website/docs/ephemeral-resources/` page for the token, `spec/README.md` lists the new surface, the README names the Stackweaver release carrying #1261, and the Stackweaver provider plan table matches D6.
VERDICT: met
EVIDENCE: At the target, I checked the 15 scoped specs, the index links, 102 schema entries against the registry pages, and the relationship, workspace, and replacement instructions. Stackweaver tag `5.142.1` contains the #1261 policy changes, and its provider plan at `950753bcf` describes hosted capacity as a data source and names the administrator route required for the follow-up resource. `TestAccStackweaverIdentityBinding_replaceInheritedOnInventory` passed on isolated slot 4 at the target.

CRITERION: AC-13 A workspace's agent pool and identity binding change together in one apply, with no fallback in between, when its stored execution mode is agent or the same apply sets it to agent, and go-tfe's request bytes for that update are unchanged.
VERDICT: met
EVIDENCE: `TestAccStackweaverIdentityBinding_crossPoolMove` and `TestAccStackweaverIdentityBinding_inheritedAgentMove` passed on isolated slot 4 at the target. `make test` passed `TestWorkspacePoolAndBindingMoveTogether` and `TestWorkspaceMoveFromStoredRemote`. Both capture the combined native write before the go-tfe update and compare the go-tfe writes with the corresponding golden.

FINDING: F-01
KIND: factual
SEVERITY: nit
WHERE: `website/docs/r/agent_pool.html.markdown:81-92`.
EVIDENCE: The registry page describes a settings request after every create and introduces the warning as a settings request failure. `TestAgentPoolStockCreateReadBackFails` passed at the target and checks a create that sends no native PATCH and still warns when the read-back fails.
PROPOSAL: State that the settings PATCH runs only when it has settings to send. Include the read-back warning for a create with no native settings configured.
