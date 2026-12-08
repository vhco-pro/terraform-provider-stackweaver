---
status: draft
status_description: "Being written; not yet reviewed."
issue: null
goal: "Every user-configurable attribute of the Stackweaver Ansible inventory, inventory source, job template, credential, schedule, host and group APIs can be managed with the provider, and inventory writes that race a sync succeed without user action."
covers:
  - internal/stackweaver/client.go
  - internal/stackweaver/ansible_job_template.go
  - internal/stackweaver/ansible_inventory_source.go
  - internal/stackweaver/ansible_inventory.go
  - internal/stackweaver/ansible_credential.go
  - internal/stackweaver/ansible_schedule.go
  - internal/stackweaver/ansible_host.go
  - internal/stackweaver/ansible_group.go
  - internal/provider/resource_stackweaver_ansible_job_template.go
  - internal/provider/resource_stackweaver_ansible_inventory_source.go
  - internal/provider/resource_stackweaver_ansible_inventory.go
  - internal/provider/resource_stackweaver_ansible_credential.go
  - internal/provider/resource_stackweaver_ansible_schedule.go
  - internal/provider/resource_stackweaver_ansible_host.go
  - internal/provider/resource_stackweaver_ansible_group.go
  - website/docs/r/ansible_job_template.html.markdown
  - website/docs/r/ansible_inventory_source.html.markdown
  - website/docs/r/ansible_inventory.html.markdown
  - website/docs/r/ansible_credential.html.markdown
  - website/docs/r/ansible_schedule.html.markdown
  - spec/resources/stackweaver_ansible_job_template.md
  - spec/resources/stackweaver_ansible_inventory_source.md
  - spec/resources/stackweaver_ansible_inventory.md
  - spec/resources/stackweaver_ansible_credential.md
  - spec/resources/stackweaver_ansible_schedule.md
  - spec/resources/stackweaver_ansible_host.md
  - spec/resources/stackweaver_ansible_group.md
  - README.md
---

# Plan: Ansible resources reach API parity

The provider's Ansible resources gain the run image, identity binding and timeout settings, the
registry credential type, typed schedule launch values, inventory sync schedules, and a retry for
inventory writes that meet a running sync.

## Context

### Owner summary

Stackweaver's API has moved ahead of the provider on the Ansible surface. A customer who manages
Ansible through Terraform cannot choose the run image or identity binding a job template or
inventory source uses, cannot bind a VCS inventory to a workload identity, cannot create an
inventory sync schedule, and has to write schedule launch values as a raw JSON string. The client
Ansible pilot needs all of these, and the owner asked for the provider to ship with the API, not
after it.

This feature adds the missing attributes to seven existing resources and adds no new resource. Job
templates and inventory sources get `run_image_id` and `identity_binding_id`, inventory sources get
`sync_timeout`, and VCS inventories get `identity_binding_id`. Credentials document the `registry`
type and expose the read-only `vault_id`. Schedules get typed `extra_vars`, `limit`, `tags` and
`skip_tags` in place of the raw `config` string, the read-only `last_work_item_id`, and the
`inventory_sync` type with `inventory_id` and `last_run_error`.

Host and group writes change behaviour in two ways. The client retries a write that the API refused
only because a sync held the inventory, since that refusal guarantees nothing was saved. An update
sends only the attributes the plan changed, so editing a description no longer overwrites a
hostname a sync wrote.

Defaults follow the API: an unset setting inherits from the project, organization or deployment,
and removing it from configuration returns it to inheriting. Removing `config` from the schedule
resource is a breaking change, accepted while the product is alpha. A state upgrader moves existing
values into the typed attributes, so existing configurations need only the rename.

The inventory sync schedule and the busy-inventory retry depend on two Stackweaver API features
still on branches (michielvha/stackweaver#1112 and #1165). The provider PR merges after both API
changes merge and publish, and the release notes name the Stackweaver version it needs.

Planned proof: unit tests on the exact request bytes for every new attribute and the retry,
which run in CI, and acceptance tests that apply, refresh, change and destroy each attribute against
a Stackweaver worktree slot running the target API. Nothing is executed yet. No owner decision is
open. Acceptance authorizes implementing this document on a feature branch; merging and releasing
still need the owner.

### Background

Harm: a pilot customer configures these settings by hand in the UI, outside Terraform, and every
apply that touches the resource then fights or forgets them; schedule launch values cannot be
cleared at all. The simplest alternative without machinery is documenting the UI path, which leaves
the pilot's configuration outside code and breaks the "API first, then UI and provider" rule the
Stackweaver repository holds itself to. The design adds attributes to existing resources and one
retry branch in the client, which is in proportion to the harm.

Current API (Stackweaver `d3c04fd82`, origin/main on 2026-12-08):

- Job templates take `run-image-id` and `identity-binding-id` as attributes on create and update
  (`backend/internal/api/v2/handlers/ansible/playbooks.go:274-275`, `job_types.go:251-252`).
- Inventory sources take `sync-timeout`, `run-image-id` and `identity-binding-id`
  (`backend/internal/api/v2/handlers/ansible/inventory_sources.go:133-135`, `:164-166`); a timeout
  must be 0 (inherit) up to 86400 seconds (`core/settings/timeout.go:26-28`).
- For both, an absent attribute leaves the level unchanged and `""` clears it, which inherits
  (`backend/internal/api/v2/levelrefs/levelrefs.go:30-40`); reads return the id or null
  (`levelrefs.go:104-110`). A run image of another organization or of the `tofu` kind, or a binding
  of another organization, answers 422 (`levelrefs.go:43-85`).
- Inventories take a nullable `identity-binding-id`; null or empty inherits
  (`backend/internal/api/v2/handlers/ansible/inventories.go:191-193`). Any presence of the key on an
  inventory whose type is not `vcs`, null included, answers 422 "identity-binding-id is set only on
  an inventory of type vcs; ..." (`inventories.go:47-53`). A VCS inventory can be created without a
  VCS connection (`e2e/tests/ansible-inventory-identity-binding.spec.ts:90-95`).
- Credentials accept the types `ssh`, `vault`, `machine-ssh`, `aws`, `azure`, `gcp`, `vmware` and
  `registry`, and refuse anything else with 400 "Invalid credential type"
  (`backend/internal/api/v2/handlers/ansible/credentials.go:197-207`). `scm` is refused
  (`core/models/ansible_credential.go:28-29`). A registry credential holds a username and a
  password or token (`core/models/ansible_credential.go:23-25`). `vault-id` is returned
  (`job_types.go:603`) and accepted by neither request (`credentials.go:48-109`).
- A schedule's `config` accepts only `extra_vars` (an object) and `limit`, `tags` and `skip_tags`
  (strings), only on `job_template` schedules; other keys or other types answer 400
  (`core/services/ansible/schedule_config.go:40-87`). An update with a config replaces the stored
  config whole (`core/services/ansible/scheduler.go:760-764`). Reads carry the `last-work-item`
  relationship (`job_types.go:300-301`).
- Inventory sync schedules (michielvha/stackweaver#1112, branch `feat/vcs-inventory-schedules`
  at `8edcd247e`, spec `docs/internal/plans/features/ansible/vcs-inventory-refresh-controls.md`):
  `schedule-type: "inventory_sync"` with the attribute `inventory-id`; reads return `inventory-id`,
  the `inventory` relationship and `last-run-error`; a PATCH sending the type, a target or the
  `inventory` relationship, null included, answers 400 "a schedule's type and target cannot change".
  Create answers 400 with "inventory_id is required for inventory_sync schedules", "inventory not
  found", "only a VCS inventory with a repository and path can be synced on a schedule", "the
  inventory must sync successfully once before it can be synced on a schedule" or "an inventory_sync
  schedule takes only inventory-id".
- Inventory hand writes (michielvha/stackweaver#1165, branch
  `feat/inventory-hand-edit-sync-ordering` at `bf8cf08ad`): a host or group write that could not
  lock the inventory answers 409 with the detail "this inventory is busy with a sync or another
  change; nothing was saved, try again" (`core/repository/inventory_hand_write.go:21`,
  `backend/internal/api/v2/handlers/ansible/hosts.go:360-361`). Duplicate names and VCS refusals
  are also 409, with other details (`hosts.go:362-363`). A PATCH writes only the attributes sent.

Current provider (`2238b26`):

- None of the job template, inventory source or inventory resources has `run_image_id`,
  `identity_binding_id` or `sync_timeout`: `grep -c 'run_image_id\|identity_binding_id\|sync_timeout'`
  over the three `internal/provider/resource_stackweaver_ansible_{job_template,inventory_source,inventory}.go`
  files prints 0 for each.
- The credential description lists `scm` and omits `registry`, and no validator limits the type
  (`internal/provider/resource_stackweaver_ansible_credential.go:147`).
- The schedule resource takes `config` as a raw JSON string
  (`internal/provider/resource_stackweaver_ansible_schedule.go:147-150`), and the client omits an
  empty config on update (`internal/stackweaver/ansible_schedule.go:137`), so removing every launch
  value leaves the stored ones in place. The target validator has no `inventory_id`
  (`resource_stackweaver_ansible_schedule.go:183-187`).
- Host update sends every attribute from the plan
  (`internal/provider/resource_stackweaver_ansible_host.go:296-303`). The client maps a 404 to
  `ErrNotFound` (`internal/stackweaver/client.go:152-154`), and host and group reads already remove
  a missing object from state (`resource_stackweaver_ansible_host.go:247-249`,
  `resource_stackweaver_ansible_group.go:224-226`). No request is retried (`client.go:122-160`).

## Scope

In scope, on the existing resources:

- `stackweaver_ansible_job_template`: `run_image_id`, `identity_binding_id`.
- `stackweaver_ansible_inventory_source`: `run_image_id`, `identity_binding_id`, `sync_timeout`.
- `stackweaver_ansible_inventory`: `identity_binding_id`, VCS inventories only.
- `stackweaver_ansible_credential`: the `registry` type documented and tested; computed `vault_id`.
- `stackweaver_ansible_schedule`: `extra_vars`, `limit`, `tags`, `skip_tags` replacing `config`,
  with a state upgrader; computed `last_work_item_id`; type `inventory_sync` with `inventory_id` and
  computed `last_run_error`.
- `stackweaver_ansible_host` and `stackweaver_ansible_group`, and every other client call: a 409
  whose detail is the busy sentence is retried; host and group updates send only changed attributes.
- Registry docs, the per-resource `spec/` files and the README compatibility section.

Out of scope:

- The VCS and constructed inventory write-rule documentation (provider #35), which open PR #37
  delivers.
- Agent pools, identity bindings, run images and pull secrets as resources, and organization,
  project and workspace settings: separate features.
- Data sources for these resources: the provider has none for them today.
- Repository (`scm`) inventory sources (provider #39), parked by the owner.
- Not handled: `extra_vars` values other than strings. The schedule's `extra_vars` is a map of
  strings, like the job template's (`resource_stackweaver_ansible_job_template.go:237`); a nested
  value is read back as its JSON text.

## Design

### D1. Run image and identity binding on job templates and inventory sources

Both attributes are Optional strings, not Computed. Create sends them only when set. Update sends
the planned value when set, and `""` when the plan is null and the state holds a value, which
clears the level so it inherits. Read stores the API's id, or null. Because they are not Computed,
a value set outside Terraform shows as drift, which is what a managed setting should do. A 422 from
the API (another organization's image, a `tofu` image, a binding the pool does not offer) reaches
the diagnostic unchanged. Reason for not Computed: the read value of an unset setting is null, so
there is no server default to absorb.

### D2. Inventory source sync timeout

`sync_timeout` is Optional and Computed with a static default of 0, which inherits. Removing it from
configuration therefore sends 0 and returns to inheriting, as `timeout_seconds` on job templates
does. A plan-time validator allows 0 to 86400, the API's range, so the error appears at plan.

### D3. Inventory identity binding

`identity_binding_id` is an Optional string. Because the API refuses the key on a non-VCS inventory
even when null, the client sends it only when the inventory's `type` is `vcs`, and a configuration
that sets it with another type is a plan-time error stating the API's rule. Update sends the value,
or JSON null when the plan is null and the state holds a value. Read stores the id or null.

### D4. Credentials

The `credential_type` description lists the accepted types and drops `scm`. A `registry` credential
uses the existing `username` and write-only `password`. `vault_id` is Computed, read-only: the API
returns it and accepts it on no request. No type validator is added: the API's 400 "Invalid
credential type" already reaches the diagnostic, and a provider list would drift from the API.

### D5. Schedule launch values

`config` is removed. `extra_vars` (map of strings), `limit`, `tags` and `skip_tags` (strings) are
Optional and allowed only when `type` is `job_template`, checked at plan time. Create and update
build the `config` object from them. Update always sends the full object, `{}` when none are set,
so removing a value removes it on the server. `""` is a value: it overrides the template's value
with an empty one, as the API does. Read fills the four attributes from the returned config.

The schema version moves from 0 to 1, with a state upgrader that parses a stored `config` string and
moves its four keys into the typed attributes. An unparseable string or another key fails the
upgrade with an error naming the schedule, rather than dropping a value silently. The release notes
tell users to replace `config` with the typed attributes.

### D6. Schedule tracking attributes

`last_work_item_id` is Computed from the `last-work-item` relationship, empty when absent.
`last_run_error` is Computed from the `last-run-error` attribute, empty when absent.

### D7. Inventory sync schedules

`type` accepts `inventory_sync`. `inventory_id` joins the exactly-one-of target set and is
ForceNew, like the other targets. Create sends `schedule-type` and `inventory-id` and no other
target key, which the existing `omitempty` tags already guarantee
(`internal/stackweaver/ansible_schedule.go:116-121`). Update never sends the type or a target.
Read takes `inventory_id` from the `inventory-id` attribute. The API's 400 sentences reach the
diagnostic unchanged. Against an API without the feature, the create fails with the API's 400;
the README states the minimum Stackweaver version.

### D8. Busy inventory retry

`Client.do` retries a request whose response is 409 with an error detail exactly equal to "this
inventory is busy with a sync or another change; nothing was saved, try again". It waits 1, 2, 4, 8
and 16 seconds between attempts, six attempts in all, and stops early when the context ends. The
request body is buffered, so every attempt sends the same bytes. Any other 409, such as a duplicate
name or a VCS refusal, is returned at once. Retrying is safe because the API guarantees the refused
write saved nothing; a retried create cannot create twice. After the last attempt the error is
returned with its detail.

Concurrency: two applies writing the same host each retry independently; the API orders them, and
the later write wins for the attributes it sends, which D9 narrows to the changed ones.

### D9. Changed-only host and group updates

Host and group updates send an attribute only when its planned value differs from the state; the
response replaces the state. A host or group a sync
removed while the write waited answers 404, which update reports and the next read removes from
state, as reads already do.

### Compatibility and rollback

A provider with this feature against an older Stackweaver: D1 to D6 and D9 work against the current
API (`d3c04fd82`); D7 needs the #1112 API; D8 never triggers against an API that does not send the
busy sentence. Rolling the provider back to 0.4.x fails on state written at schema version 1 for
schedules; the release notes say to keep the newer provider once applied.

## Acceptance Criteria

- [ ] AC-01: A job template and an inventory source can set, change and clear `run_image_id` and
      `identity_binding_id`; after clearing, the API reports both unset and a refresh plans no change.
- [ ] AC-02: An inventory source's `sync_timeout` can be set, changed and removed, removal returning
      it to 0; a value outside 0 to 86400 fails at plan.
- [ ] AC-03: A VCS inventory can set, change and clear `identity_binding_id`; a static inventory
      that sets it fails at plan with the API's rule, and a static inventory without it applies
      with no `identity-binding-id` key in any request.
- [ ] AC-04: A `registry` credential with a username and password applies and imports; every
      credential exposes `vault_id` read-only; the documented type list matches the API's.
- [ ] AC-05: A job template schedule can set, change and remove each of `extra_vars`, `limit`,
      `tags` and `skip_tags`, and removing the last one leaves the API's config empty; setting one
      on a schedule of another type fails at plan.
- [ ] AC-06: State written by provider 0.4.1 with a `config` string upgrades to the typed attributes
      with the same values, and a refresh plans no change once the configuration uses them.
- [ ] AC-07: An `inventory_sync` schedule on an eligible VCS inventory applies, reads back
      `inventory_id`, and after a run exposes `last_work_item_id` or `last_run_error`; changing
      `inventory_id` replaces the schedule; an ineligible inventory fails apply with the API's
      sentence.
- [ ] AC-08: A host or group write that meets the busy 409 succeeds on a later attempt without user
      action, and any other 409 fails at once with its detail.
- [ ] AC-09: An update that changes only some of a host's or group's attributes sends only those
      attributes, so a value another writer stored after the plan's refresh is left as it was.
- [ ] AC-10: The registry docs and `spec/` files for the seven resources describe every attribute
      above, and the README names the minimum Stackweaver version.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests in `internal/stackweaver/` on the request documents: create with both ids, update with a new value, update sending `""` on clear. Acceptance `TestAccStackweaverAnsibleJobTemplate_runSettings` and `TestAccStackweaverAnsibleInventorySource_runSettings` on a slot: create an Ansible run image and an identity binding on a pool, apply with both, change, remove from configuration, check the API reads null, then an empty plan. |
| AC-02 | Unit test: the validator rejects -1 and 86401 and accepts 0 and 86400. Acceptance `TestAccStackweaverAnsibleInventorySource_syncTimeout`: set 600, change to 1200, remove and read 0, empty plan. |
| AC-03 | Unit tests: a VCS update with null sends `"identity-binding-id": null`; a static create and update omit the key. Acceptance `TestAccStackweaverAnsibleInventory_identityBinding`: a VCS inventory without a connection sets, changes and clears the binding; a static inventory with it gives the plan error (`ExpectError`); a static inventory without it applies. |
| AC-04 | Acceptance `TestAccStackweaverAnsibleCredential_registry`: create, refresh, import with `ImportStateVerify` ignoring the password; `vault_id` present in state. Docs check: the type list in the schema description and registry doc equals the eight API types. |
| AC-05 | Unit tests: update with no launch values sends `"config": {}`; values build the expected object. Acceptance `TestAccStackweaverAnsibleSchedule_launchValues`: set all four, change each, remove all and read an empty config through the API; a playbook schedule with `limit` gives the plan error. |
| AC-06 | Unit test of the state upgrader: a 0.4.1 state with `config = "{\"limit\":\"web\",\"extra_vars\":{\"a\":\"1\"}}"` becomes `limit = "web"`, `extra_vars = {a = "1"}`; a string with an unknown key fails naming the schedule. Acceptance `TestAccStackweaverAnsibleSchedule_upgradeFromConfig`: apply with provider 0.4.1 from the registry (`ExternalProviders`), then plan with this build and the typed configuration: empty plan. |
| AC-07 | Unit test: the create document carries `inventory-id` and no other target key; update carries neither type nor target. Acceptance `TestAccStackweaverAnsibleSchedule_inventorySync` against a slot running the #1112 API with a launcher, a VCS connection and the fixture repository (`STACKWEAVER_ACC_VCS_CONNECTION_ID`, `STACKWEAVER_ACC_VCS_REPOSITORY`, skipped with a message when unset, run when recording evidence): a VCS inventory on `ansible-examples/inventory/test.ini` syncs once, the schedule applies and reads `inventory_id`, a run-now through the API sets `last_work_item_id`, a changed `inventory_id` plans a replacement, a static inventory fails with "only a VCS inventory with a repository and path can be synced on a schedule". |
| AC-08 | Unit tests with `httptest`: a server answering the busy 409 twice then 200 sees three identical requests and the call succeeds; a 409 with the duplicate-name detail is returned after one request; a cancelled context stops retries. Acceptance `TestAccStackweaverAnsibleHost_busyRetry` against a slot running the #1165 API: a host update issued while an inventory sync applies to the same inventory succeeds. |
| AC-09 | Unit tests with a request-capturing `httptest` server: a host update whose plan differs from state only in `description` sends an attributes object with only `description`; the same for a group's `description`. Acceptance `TestAccStackweaverAnsibleHost_changedOnly`: change only the description, then read through the API that the other attributes are unchanged. |
| AC-10 | Written check: each attribute named in D1 to D7 appears in its `website/docs/r/` page and its `spec/resources/` file, checked with `grep` per attribute, and the README compatibility section names the Stackweaver version that carries #1112 and #1165. |

## Tasks

None yet; written once the document is planned.

## Open Questions

None.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
