---
status: complete
status_description: "Complete on feat/ansible-runner-settings: all 10 criteria met in implementation review R-34; accepted under the owner's option B exception; deferred follow-ups D-01 to D-15; awaiting merge."
branch: feat/ansible-runner-settings
issue: null
goal: "Every user-configurable attribute of the Stackweaver Ansible inventory, inventory source, job template, credential, schedule, host and group APIs can be managed with the provider, and an inventory write that races a sync is retried without user action within a bounded budget and succeeds once the API accepts a retry."
covers:
  - internal/stackweaver/*.go
  - internal/provider/acceptance_helpers_test.go
  - internal/provider/stackweaver_name_length.go
  - internal/provider/resource_stackweaver_ansible_*_test.go
  - internal/provider/provider_test.go
  - website/docs/r/ansible_host.html.markdown
  - website/docs/r/ansible_group.html.markdown
  - internal/provider/resource_stackweaver_ansible_job_template.go
  - internal/provider/resource_stackweaver_ansible_inventory_source.go
  - internal/provider/resource_stackweaver_ansible_inventory.go
  - internal/provider/resource_stackweaver_ansible_credential.go
  - internal/provider/resource_stackweaver_ansible_schedule.go
  - internal/provider/resource_stackweaver_ansible_host.go
  - internal/provider/resource_stackweaver_ansible_group.go
  - internal/provider/stackweaver_level_reference.go
  - internal/provider/stackweaver_level_reference_test.go
  - examples/resources/stackweaver_ansible_schedule/resource.tf
  - internal/provider/stackweaver_apply_refusals_test.go
  - spec/README.md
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

Stackweaver's API moved ahead of the provider on the Ansible surface. A customer who manages Ansible
through Terraform cannot choose the run image or identity binding of a job template or inventory
source, cannot bind a VCS inventory to a workload identity, cannot create an inventory sync
schedule, and writes schedule launch values as a raw JSON string. The client Ansible pilot needs all
of these, and the owner asked for the provider to ship with the API.

The feature adds attributes to seven existing resources and no new resource. Job templates and
inventory sources get `run_image_id` and `identity_binding_id`, inventory sources `sync_timeout`,
VCS inventories `identity_binding_id`, and credentials document the `registry` type. An unset
setting inherits from the next level, removing it returns to inheriting, and an explicit `""` fails
at plan. A credential's vault label stays out: the API neither returns nor accepts it
([michielvha/stackweaver#1284](https://github.com/michielvha/stackweaver/issues/1284)). Schedules get
typed `extra_vars`, `limit`, `tags` and `skip_tags`, which the API merges over the template's at
launch, plus `last_work_item_id`, `last_run_error` and the `inventory_sync` type with `inventory_id`.
`status` stays read only.

Host and group writes retry, within six attempts, a write the API refused only because a sync held
the inventory, and an update sends only the attributes the plan changed. Removing a group's parent, or
setting `parent_id = ""`, fails at plan, because the API cannot detach a group in place, and an
in-place update so refused keeps the group under its parent; a Stackweaver follow-up would lift that.
Moving a group to another inventory replaces it, so leaving its parent out there makes it top-level,
in an inventory that accepts manual groups. The plan reads the destination type once per move and
refuses VCS or constructed destinations for both groups and hosts. Check the destination parent and
available names before moving a group. If the create fails during apply, Terraform's default order
has already deleted the original group. Even a successful move drops the group's host memberships
and child links. Group
names are held to 1 to 255 characters and malformed group ids fail at plan; group ids are compared
by UUID, so a case-only edit is not a move, an existing group's inventory id or an existing schedule's
own target unknown at plan fails at
plan rather than replacing the group, and a name or parent that turns out invalid only during a move is refused
after the source is gone; a parent that resolves to `""` only during apply destroys the old group before the new one is refused
in Terraform's default order. A schedule whose target inventory was deleted reads no `inventory_id`, so
the next plan replaces it instead of showing no change, but only onto a target the plan can confirm:
one that exists and, for an inventory sync, has completed its first sync; otherwise the plan fails and
the schedule keeps its run record. Elsewhere target existence and eligibility are Stackweaver's
create-time checks. The inventory identity binding refusal quotes
the API's sentence exactly.

Existing schedule configurations must be rewritten: `config = jsonencode({...})` becomes up to four
typed arguments. A state upgrader moves stored values on the first plan: the empty forms provider
0.4.1 could store (no config, blank, JSON `null`, `{}`) become no launch values, `extra_vars` values
become strings, and anything else that is not the four keys with their types fails naming the
schedule. A large number 0.4.1 or Stackweaver already stored rounded plans one in-place update that
writes the original digits, after which the plan is empty. A job template's `retention_days` left out
of the configuration is never sent, so an upgrade with an unchanged configuration does not change it;
Stackweaver itself can still save a stale retention during an unrelated edit (Scope). Provider 0.6.x and
earlier cannot read the upgraded state. This is accepted while the product is alpha.

The API changes this needs shipped in Stackweaver 5.143.0 (API image 0.17.153), which the README
names.

On 2026-12-13 the owner deferred five R-8 findings about limits that predate this feature to
follow-up issues (D-01 to D-05): concurrent schedule writes, the pre-#1165 API, variable types, the
0.4.1 state upgrade's unknown keys and a release-package check. The same day the orchestrator, under
the owner's standing rule to fix at the source rather than build around a missing API, took the
schedule `enabled` argument out of this feature: Stackweaver creates every schedule enabled, so a
disabled create needed a create, disable and cleanup sequence. It moved to a follow-up (D-06) that
waits for Stackweaver to create a schedule disabled
([michielvha/stackweaver#1324](https://github.com/michielvha/stackweaver/issues/1324)). R-11 F-01 to
F-04 and F-08 concerned that argument and left with it; no owner question is open.

Evidence so far is pre-acceptance: the R-6 to R-11 fixes, and the enablement work since removed, were implemented on
the feature branch before this revision is accepted, and every Ansible acceptance test passed on a
slot built from Stackweaver main `70610744d`, with the provider commit each run tested recorded under
its task (T32, T36, T41 for the removed enablement; T45, T50, T55, T60, T65, T70, T74, T80, T87, T93, T100, T106, T112, T118, T124, T130, T136, T142, T149, T155 and T161 for the later revisions). Verification against the accepted baseline, the full acceptance run and an
implementation review, follows acceptance. Acceptance authorizes implementing this revision on the
feature branch; merging follows the repository's contract-verified merge rules or the owner.

### Background

Harm: a pilot customer configures these settings by hand in the UI, outside Terraform, and every
apply that touches the resource then fights or forgets them; schedule launch values cannot be
cleared at all. The simplest alternative without machinery is documenting the UI path, which leaves
the pilot's configuration outside code and breaks the "API first, then UI and provider" rule the
Stackweaver repository holds itself to. The design adds attributes to existing resources and one
retry branch in the client, which is in proportion to the harm.

Current API (Stackweaver `d3c04fd82`, origin/main on 2026-12-08):

- Job templates take `run-image-id` and `identity-binding-id` as attributes on create and update
  (`backend/internal/api/v2/handlers/ansible/playbooks.go:274-275`, `:336-337`), and return them
  (`job_types.go:251-252`). A job template whose pool does not offer the binding answers 422
  (`playbooks.go:1192-1207`); inventory sources make no such check (`inventory_sources.go:65-95`).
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
  password or token (`core/models/ansible_credential.go:23-25`). The credential responses
  (`CredentialAttributes`, `job_types.go:564-579`) carry no `vault-id`, and no request sets it
  (`credentials.go:48-109`); only a job template's credential list shows it (`job_types.go:603`).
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
  found", "only a VCS inventory with a repository and path can be synced on a schedule" (also for a
  VCS inventory without a VCS connection, `inventoryEligible`, `core/services/ansible/scheduler.go:887-902`
  at `70610744d`), "the
  inventory must sync successfully once before it can be synced on a schedule" or "an inventory_sync
  schedule takes only inventory-id".
- Inventory hand writes (michielvha/stackweaver#1165, branch
  `feat/inventory-hand-edit-sync-ordering` at `bf8cf08ad`): a host or group write that could not
  lock the inventory within 10 seconds answers 409 with the JSON:API error code `inventory-busy` and
  the detail "this inventory is busy with a sync or another change; nothing was saved, try again"
  (`CodeInventoryBusy` in `hosts.go:355-372` at `bbe361db5`; `core/repository/inventory_hand_write.go:21`,
  `:28-46`, `backend/internal/api/v2/handlers/ansible/hosts.go:360-361`). Duplicate names and the
  constructed-inventory refusal are also 409, with other details (`hosts.go:359`, `:362-363`). A
  PATCH writes only the attributes sent.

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
- `stackweaver_ansible_credential`: the `registry` type documented and tested.
- `stackweaver_ansible_schedule`: `extra_vars`, `limit`, `tags`, `skip_tags` replacing `config`,
  with a state upgrader; computed `last_work_item_id`; type `inventory_sync` with `inventory_id` and
  computed `last_run_error`; `status` stays read only.
- `stackweaver_ansible_host` and `stackweaver_ansible_group`, and every other client call: a 409
  with the error code `inventory-busy` is retried; host and group updates send only changed attributes.
- Registry docs, the per-resource `spec/` files and the README compatibility section.

Out of scope:

- The VCS and constructed inventory write-rule documentation (provider #35), which open PR #37
  delivers.
- Agent pools, identity bindings, run images and pull secrets as resources, and organization,
  project and workspace settings: separate features.
- Data sources for these resources: the provider has none for them today.
- A credential's `vault_id`: the credential API neither returns nor accepts it; it is a Stackweaver API gap
  tracked in [michielvha/stackweaver#1284](https://github.com/michielvha/stackweaver/issues/1284).
- Repository (`scm`) inventory sources (provider #39), parked by the owner.
- Not handled: `extra_vars` values other than strings. The schedule's `extra_vars` is a map of
  strings, like the job template's (`resource_stackweaver_ansible_job_template.go:237`); a nested
  value is read back as its JSON text. A number or nested value the API holds is written back as a
  string only when that schedule's launch values change, never by an update to another attribute
  (R-6 F-01).
- Not handled: a deleted workflow target. `GET /ansible/schedules/:id` returns no `workflow` relationship
  or `workflow-id` attribute (`backend/internal/api/v2/handlers/ansible/schedules.go:357-375` at
  `70610744d`), although deleting a workflow clears the schedule's target
  (`fk_ansible_schedules_workflow` SET NULL, `core/models/fk_delete_rules.go`). The provider therefore
  keeps `workflow_id` from state and cannot plan the replacement it plans for the other targets. The
  accepted Schedules redesign adds the `workflow` relationship (`ansible-workflows`) to the read,
  tracked in [michielvha/stackweaver#1327](https://github.com/michielvha/stackweaver/issues/1327)
  (R-17 F-02). For the same reason an ID-only import of a `workflow` schedule is refused: it would
  read no `workflow_id`, and a matching configuration would plan a replacement that loses the
  schedule's status and run history (R-29 F-03).
- Not handled: detaching a group from its parent in place. Stackweaver's group update never clears a
  parent (`backend/internal/api/v2/handlers/ansible/groups.go`, `Update` passes `clearParent=false`),
  so the provider refuses removing an existing `parent_id` at plan (D9). A Stackweaver follow-up
  should let a PATCH with a null `parent` relationship detach the group; the provider then drops the
  refusal and sends that null (R-7 F-01).
- Not handled: telling a legacy `-1` retention apart from inheriting. Provider 0.4.1 sent a negative
  `retention_days` on create, and the API stores it as given (`playbooks.go:1124` at `70610744d`), so
  that template keeps its jobs forever while a configured `-1` means inherit. The read returns `-1`,
  which equals the configuration, so the plan shows no change and the history stays; the README and
  job template page say to set `0` to keep it, or apply `0` and then `-1` to inherit; tracked in [vhco-pro/terraform-provider-stackweaver#61](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/61) (R-18 F-01).
- Not handled: an unrelated job template edit can restore a retention another writer changed between
  the API's read and save; Stackweaver must write only the columns a request names. The API reads the
  row and saves `retention_days` from that snapshot even when the PATCH omits the key
  (`playbooks.go:1229,1334-1339,1430-1434`, `core/repository/ansible_playbook.go:495-535` at
  `70610744d`), so the provider, which never sends it when the configuration omits it, cannot close
  this; tracked in [michielvha/stackweaver#1330](https://github.com/michielvha/stackweaver/issues/1330)
  (R-20 F-01).
- Not handled: an explicit -replace or destroy of a schedule whose stored config holds values Terraform
  cannot represent deletes those values with the schedule; the plan-time guard covers replacements the
  configuration causes (R-31 F-01). Delete cannot tell `terraform apply -replace` or `terraform destroy`
  from an intended destroy, and refusing there would block every destroy; the README, the page's Import
  and Replacing a schedule sections and the spec tell operators to save the stored config first.
- Not handled: a group's parent chosen among its own descendants, or the group itself. Stackweaver's
  `checkParentGroup` checks only that the parent exists in the same inventory
  (`core/services/ansible/inventory.go:544-551,609-617`, `core/repository/ansible_inventory.go:688-694`
  at `70610744d`), so it saves the link and the rendered inventory gets a cycle
  (`inventory.go:887-896`). The provider would need the parent chain from the API to refuse it, so the
  group page, spec and the detach message warn instead; tracked in
  [michielvha/stackweaver#1332](https://github.com/michielvha/stackweaver/issues/1332) (R-26 F-03).

## Design

Every plan-time refusal below (the empty selections of D1 and D3, the inventory identity binding
rule of D3, the launch value rule of D5, the target, name and timezone rules of D7 and the group name, id syntax and parent rules of D9) is
refused at plan when the values are known, otherwise at apply before any write: Create and Update
run the same check on the values known then and return the same diagnostic before sending a request,
because a value unknown at plan (a type from another resource, say) skips the plan-time validator
(R-12 F-02). A refusal at plan keeps the existing object. A refusal at apply keeps it on an in-place
update, but not on a replacement: in Terraform's default order the old object is destroyed before the
create is refused, and with `create_before_destroy` the failed apply leaves it deposed and the next
plan includes deleting it. D5, D7 and D9 state where each resource meets this (R-19 F-02, F-04).

### D1. Run image and identity binding on job templates and inventory sources

Both attributes are Optional strings, not Computed. Create sends them only when set. Update sends
the planned value when set, and `""` when the plan is null and the state holds a value, which
clears the level so it inherits. Read stores the API's id, or null. Because they are not Computed,
a value set outside Terraform shows as drift, which is what a managed setting should do. A 422 from
the API (another organization's image, a `tofu` image, or, for job templates only, a binding the
template's pool does not offer) reaches the diagnostic unchanged. Reason for not Computed: the read value of an unset setting is null, so
there is no server default to absorb. An explicit `""` fails at plan with "remove the argument
instead of setting \"\"": the API reads `""` as clearing the selection (`levelrefs.go:29-40` at
`d3c04fd82`) and the read stores the unset selection as null, so a configured `""` would fail the
apply after the API accepted the write (R-7 F-05).

Stackweaver accepts any spelling of a UUID and answers in lowercase. State keeps the configured
spelling when the API's id names the same UUID (`keepIDSpelling`, on create, update and read), so an
uppercase id neither fails the apply as an inconsistent result nor plans a change on refresh; a
different UUID or a cleared value is taken from the API. The same applies to the inventory's
`identity_binding_id` (D3) and the schedule's `inventory_id` (D7), where a mismatch would plan a
replacement (R-16 F-02).

A job template's `retention_days` (an existing attribute) is Optional and Computed, without
`UseStateForUnknown`. Left out of the configuration, an update omits `retention-days` from the PATCH,
decided from the configuration and not from the plan, so the provider never writes the override when
the configuration omits it: an upgrade from 0.4.1 with an unchanged configuration and an unrelated edit
send nothing for it, including after another writer changed it once the plan was saved, whose loss
could delete old jobs (R-18 F-01, R-19 F-01). The API can still save a stale retention read during
the same edit; that is the Scope limit tracked in #1330 (R-20 F-01). A plan
with other changes shows the value as known after apply, and state takes the API's value. `0` keeps jobs forever: `CleanupExpiredJobs`
deletes only under a positive effective retention (`core/repository/ansible_job.go:612-626` at
`70610744d`). `-1` is the explicit way to inherit the organization setting: an update sends -1, the
API's clear value (`playbooks.go:1334-1339` at `70610744d`), a create omits the key so no override is
stored, and state keeps -1 while the API reads null. Any other negative value is refused at plan, or at
apply before any request when it is only known then, with what the API would do with it: it reads a
negative value as clearing the override, which can delete old jobs, and `0` keeps them forever. A
negative value an earlier provider stored reads back as it is, so a stored -5 shows the refusal and
the guidance says to set `0` to keep that history (R-17 F-01); a stored -1 is the Scope limit above.

The same rule was checked for every other Optional and Computed attribute this feature sends on
update (R-19 F-01). The schedule's `description` has no `UseStateForUnknown`, so left out it is
unknown in a changing plan and an update omits it (D5). Host and group updates send only attributes
whose planned value is known and differs from state (D9); a left-out attribute plans the state value,
so it is never sent. The inventory source's `sync_timeout` has a static default of 0, so leaving it out
is the configured choice to inherit (D2), not an omission. `run_image_id` and `identity_binding_id`
are Optional only, so leaving them out is the configured choice to inherit (this section and D3). The
job template's and inventory's other Optional and Computed attributes predate this feature and are
not sent differently by it.

### D2. Inventory source sync timeout

`sync_timeout` is Optional and Computed with a static default of 0, which inherits. Removing it from
configuration therefore sends 0 and returns to inheriting. A value outside 0 to 86400 is refused with
the API's sentence "sync-timeout must be zero (inherit) or a number of seconds up to 86400 (24 hours)"
(`CheckRunTimeout` in `core/settings/timeout.go` at `70610744d`) and the remedy "Set sync_timeout
between 0 and 86400.", at plan when known, otherwise at apply in Create and Update before any request
(R-13 F-01).

A configuration upgraded from a provider without these arguments resets a run image, identity binding
or sync timeout already set through Stackweaver when it leaves them out (D1 to D3's removal rule). The
README and the registry pages tell upgrading users to add those values before their first apply
(R-13 F-02).

### D3. Inventory identity binding

`identity_binding_id` is an Optional string. Because the API refuses the key on a non-VCS inventory
even when null, the client sends it only when the inventory's `type` is `vcs`, and a configuration
that sets it with another type is a plan-time error that opens with the API's exact sentence,
"identity-binding-id is set only on an inventory of type vcs; every file sync, of any inventory type,
inherits the binding of its project or organization" (`inventories.go:52` at `70610744d`), and then
names the Terraform argument to remove (R-8 F-08). The rule judges the effective type: the configured
`type`, else the stored type on an update (`type` is Optional and Computed), else the static default
on a create, so a VCS inventory managed without a `type` argument can set its binding (R-17 F-04). Update sends the value,
or JSON null when the plan is null and the state holds a value. Read stores the id or null. An
explicit `""` fails at plan, as in D1, because the API reads it as a clear
(`inventories.go:191-193` at `d3c04fd82`) (R-7 F-05).

### D4. Credentials

The `credential_type` description lists the accepted types and drops `scm`. A `registry` credential
uses the existing `username` and `password`. `password` is an Optional, Sensitive attribute, not a
write-only one: Terraform keeps the configured value in state, and Stackweaver stores its own copy
encrypted (`credentials.go:245-266`, `core/models/ansible_credential.go:53-59` at `70610744d`). The
credential CRUD responses never return it, so a read never changes it (R-9 F-07). A launcher
authorized for the organization does receive a `registry` credential's decrypted password, to pull
run images, through `GET /api/v2/runner/images/:id/pull-credential` (`GetPullCredential` in
`backend/internal/api/v2/handlers/runner_agent_images.go:114-172` at `70610744d`) (R-11 F-05). No type validator is added: the API's 400 "Invalid
credential type" already reaches the diagnostic, and a provider list would drift from the API.

### D5. Schedule launch values

`config` is removed. `extra_vars` (map of strings), `limit`, `tags` and `skip_tags` (strings) are
Optional and allowed only when `type` is `job_template`. Another type is refused with the API's
sentence "config is not accepted for <type> schedules; send an empty config"
(`scheduleLaunchOverrides`, `core/services/ansible/schedule_config.go:40-47` at `70610744d`), followed
by the remedy "Remove extra_vars, limit, tags and skip_tags: they apply only to a job_template
schedule's launch.", at plan when the type is known, otherwise at apply before any request (R-12 F-02,
F-04). At plan only a known, non-null launch value counts as set; an unknown one may resolve to null
and is judged at apply (R-14 F-03).

A known change of `type` or of the type's own target replaces the schedule; an existing schedule
whose own target is unknown at plan fails at plan instead (D7, R-27 F-01). This boundary holds for both refusals a
replacement can meet, the launch values here and the target rule of D7. The provider can keep the old
schedule only when the replacement's values are known at plan, because the refusal then fails the
plan. When they
resolve during apply, Terraform has already planned the replacement: by default it destroys the old
schedule before the new one's create is refused. With `create_before_destroy` these are two separate
events: the failed apply leaves the old schedule in Stackweaver, recorded as deposed, and the next
plan includes deleting it, which its apply carries out whether or not the new schedule was created.
The schedule page promises no preservation and tells operators to check that next plan for the
deletion (R-19 F-04). Target existence, like inventory eligibility, is a create-time check (D7,
R-20 F-03), except for a schedule whose target Stackweaver cleared, which the plan checks (D7, R-30
F-01, R-31 F-02, F-03). The provider cannot stop either, so the schedule page tells users to apply the resources those values come from
first, which makes them known at plan (R-14 F-02). Create and update
build the `config` object from them. Update sends `config` only when the planned launch values
differ from state, and then sends the full object, `{}` when none are left, so removing a value
removes it on the server. An update that changes only another attribute omits `config`, so the
values the API holds stay as stored (R-6 F-01). An update never sends an unknown planned value: a
plan leaves an unconfigured `description` (Optional and Computed) unknown, and sending it as `""`
would clear a description set in Stackweaver; the response fills it instead (R-10 F-01). `""` is a value: it overrides the template's value
with an empty one, as the API does. Read fills the four attributes from the returned config.

At launch the API merges the schedule's `extra_vars` over the template's key by key: platform
variables, then variable sets, then the template's `extra_vars`, then the schedule's, with variable
sets marked priority winning over both (`core/services/ansible/job.go:1132-1149` and
`core/services/variable/service_ansible.go:148-164` at `70610744d`). A key the schedule sets wins, a
template key it leaves out still reaches the job, and no `extra_vars` (`{}` on the wire) launches
with the template's variables unchanged; a schedule cannot remove a template key (R-7 F-03). The
schema description, the spec file and the registry page say so.

The schema version moves from 0 to 1, with a state upgrader that parses a stored `config` string and
moves its four keys into the typed attributes. The upgrader and the read path decode the config with
`json.Number`, so an integer beyond float64's exact range, such as 9007199254740993, keeps every digit
when an `extra_vars` value becomes a string (R-14 F-04). A value provider 0.4.1 or the API already
rounded keeps the text state holds through the upgrade; the next refresh reads the value the API
stores, which the API decodes through `float64` (`core/models/ansible_schedule.go:44-54` at
`70610744d`), so a configuration holding the original digits plans an update to them. The update sends
the value as a JSON string, which the API stores as text, so the refresh after it reads the configured
digits and the next plan is empty. The README, the registry page and the spec say when this
corrective plan appears (R-18 F-04). Provider 0.4.1 stored no launch values as a null
attribute, a blank string, the JSON literal `null` or `{}` (`v0.4.1:internal/provider/stackweaver_json.go:21-32`);
each upgrades to unset launch arguments. Each `extra_vars` value becomes a string, a number or
boolean its text and an object or array its JSON text (D-03). Apart from those four empty forms,
text that is not JSON, a JSON value that is not an object, any other key, an `extra_vars` that is not an object, or a `limit`, `tags` or
`skip_tags` that is not a string fails the upgrade with an error naming the schedule, rather than
dropping a value silently (R-11 F-06). The release notes
tell users to replace `config` with the typed attributes.

Import and refresh read the API's stored config, which may hold keys other than the four launch
values, or one of them with the wrong type (such as `{"limit":42}`): Stackweaver before `3eec74173`
stored any key and value (`be102f244:core/services/ansible/scheduler.go:638-654,701-703`),
and the current API returns them and refuses to launch such a schedule (`scheduleLaunchOverrides`,
`core/services/ansible/schedule_config.go:31-46,77-86` at `70610744d`). State cannot represent them,
so the choice is: Read and import read each launch value on its own (`scheduleLaunchValuesLenient`),
keep every value of the right type, read a mistyped one as unset, and add a warning naming the unknown
keys and the mistyped fields with the remedy; an update that would write `config`, which replaces it
whole, first reads the schedule and is refused before any write while such keys or values are stored,
so they are never dropped or overwritten silently; an update that sends no `config` goes ahead. A
plan the configuration causes to replace the schedule is refused the same way (a forced `-replace` or
a destroy is the Scope limit of R-31 F-01): `ModifyPlan` works out the replacement
(`scheduleReplacementPlanned`: a type, date window or target change, since the framework passes it no
attribute's RequiresReplace), reads the schedule, and fails while such values are stored, because the
replacement's create sends only the four typed values and its delete would remove their only copy
(R-30 F-02). The
remedy is to remove or correct them in Stackweaver, keeping any launch values the configuration needs,
and apply again (`scheduleConfigIssues`, R-28 F-02, R-29 F-02).

### D6. Schedule tracking attributes

`last_work_item_id` is Computed from the `last-work-item` relationship: the work item recorded for the
last run when one exists. `inventory_sync`, `inventory_source` and `playbook_sync` runs request a work
item; a `job_template` run records a job (`last_job_id`) and a `workflow` run neither
(`core/services/ansible/scheduler.go` at `70610744d`, the dispatch by schedule type), so it is empty
for those and when absent (R-8 F-09).
`last_run_error` is Computed from the `last-run-error` attribute: why the last occurrence of an
`inventory_sync` schedule requested no work, which only the #1112 API records
(`core/services/ansible/scheduler.go:548-587`, `schedules.go:326-338` at `70610744d`). It is empty
when the occurrence requested work, for other schedule types, and against an older API (R-10 F-07).

### D7. Inventory sync schedules

`type` accepts `inventory_sync`. `inventory_id` joins the exactly-one-of target set and is
ForceNew, like the other targets. Create sends `schedule-type` and `inventory-id` and no other
target key, which the existing `omitempty` tags already guarantee
(`internal/stackweaver/ansible_schedule.go:116-121`). Update never sends the type or a target.
Read takes `inventory_id` from the `inventory-id` attribute on every refresh: when the inventory is
deleted, Stackweaver clears the schedule's target and omits `inventory-id`
(`core/models/fk_delete_rules.go:187`, `backend/internal/api/v2/handlers/ansible/schedules.go:340-342`
at `70610744d`), so state reads null and a configuration still naming an inventory plans the
schedule's replacement rather than an empty plan (R-8 F-01). The API refuses an `inventory_sync`
create that names any other target with "an inventory_sync schedule takes only inventory-id"; the
provider states the same rule with the API's exact sentence, followed by the remedy in Terraform's
terms (set only `inventory_id`; remove `job_template_id`, `inventory_source_id`, `playbook_id` and
`workflow_id`), at plan when known, otherwise at apply, so `type = "inventory_sync"` with any of
those fails before any request (R-7 F-04, R-12 F-02). An eligible target is a VCS inventory of the
organization with a VCS connection, a repository and a path, which has synced successfully once; a
VCS inventory without a connection is refused with "only a VCS inventory with a repository and path
can be synced on a schedule" (R-12 F-03). The plan checks only what the configuration says: the
target count, the target matching the type and the launch value rule. Eligibility (a VCS inventory with
a connection, a repository and a path, synced once) is checked by Stackweaver only on create, so a
replacement onto a known ineligible inventory passes the plan, and in Terraform's default order the
old schedule is already destroyed when the create is refused. The schedule page's Replacing a schedule
section tells operators to read the new inventory first, and treats `create_before_destroy` as D5 does
(R-18 F-02, R-19 F-04). A known, non-empty target that `uuid.Parse`, which the API uses, refuses fails
at plan with the API's sentence for that target ("Invalid job-template-id", "Invalid
inventory-source-id", "Invalid playbook-id", "Invalid workflow-id", "Invalid inventory-id",
`backend/internal/api/v2/handlers/ansible/schedules.go:186-252` at `70610744d`) and the argument to
fix, so a mistyped replacement target keeps the schedule; a value only known at apply is checked in
Create before any request. Update never sends a target, so it does not check (R-19 F-03). For every
target type the plan checks syntax only; whether the target exists and belongs to the organization
Stackweaver checks only on create (`checkTarget`, `core/services/ansible/scheduler.go:811-827,986-1001`
at `70610744d`), refusing for example with "job template not found". A replacement onto a well-formed id
of a missing target therefore passes the plan, and in the default order the old schedule is gone when
the create is refused; the schedule page's Replacing a schedule section lists this case and tells
operators to check the target exists first (R-20 F-03). The exception is a schedule whose own target
Stackweaver cleared because it was deleted, described below: there the plan checks the configured
target (R-30 F-01, R-31 F-02, F-03). `type` has a `OneOf` validator for the API's
five types, matching its `oneof` binding (`schedules.go:86-105` at `70610744d`), so a known typo fails
at plan and keeps the schedule; a type that resolves only at apply is checked against the same five
values in Create before any request (`scheduleTypes`), which in a replacement comes after the default
order removed the old schedule (R-26 F-02). The cron expression and timezone are validated only by Stackweaver,
on create and on update (`validateTiming`, `scheduler.go:778-793,975-980,1070-1079` at `70610744d`),
and the date window on create; the provider adds no validators for them except one: an explicit
`timezone = ""` fails at plan and, when it resolves only at apply, in Create and Update before any
request (`timezoneNotEmpty`). The API's create requires a timezone, but its update stores `""`, which
`time.LoadLocation` reads as UTC (`schedules.go:93-105,119-124`, `scheduler.go:1070-1095` at
`70610744d`), so an in-place apply could save a value a later replacement's create refuses. Leaving
`timezone` out keeps the UTC default (R-24 F-03). A replacement with an invalid
value passes the plan and is refused at create, which the Replacing a schedule section lists; an
in-place edit with an invalid cron expression or a non-empty invalid timezone is refused by the update
and leaves the
schedule and its stored timing unchanged (R-21 F-02, R-22 F-03). `name` is held to 1 to 255 Unicode code points
by `scheduleNameLength`, the API's create binding `min=1,max=255` (`schedules.go:86-105` at
`70610744d`), counted with `utf8.RuneCountInString` as go-playground/validator counts a string, so a
multibyte name gets the API's limit, not a byte count (R-23 F-02). The API's update does not
check the name and would store `""` (`schedules.go:113-125`, `scheduler.go:1052-1066`), so the
provider refuses a known empty name at plan for create and update alike, and Create and Update check
a name only known at apply before any request, so no apply stores `""` (R-23 F-03). A replacement
whose name resolves to an invalid value only at apply is refused before its create, after the default
order removed the old schedule; the Replacing a schedule section lists that with the other late
values. A name another writer emptied through the API reads
back as `""` and the configured name restores it in place; the registry page says so (R-22 F-02). For a known type, only a known change of that type's own target drives a replacement
(`scheduleTargetReplaces`): another target never does, even one unknown at plan that resolves to `""`,
so a shared module's late empty `job_template_id` updates an `inventory_source` schedule in place; the
exactly-one and inventory_sync rules still judge it once known. An unknown type keeps the per-target
rule (R-21 F-03). An existing schedule whose own target is unknown at plan fails at plan
(`scheduleUnknownTargetError` in `ModifyPlan`) with what to do: take the id from a value known at
plan. Terraform could not compare an unknown value with state, so it would replace the schedule, and a
replacement loses its status (Stackweaver creates every schedule enabled) and run history even when
the value resolves to the same target; the schedule is therefore never replaced on an unknown target
while state holds one. A first create, which has no state, may use one, and so may a schedule whose
target Stackweaver cleared because it was deleted (state reads null): it needs a new target, and the
target's replacement rule marks the replacement in the initial plan when state is null and the new
target unknown, so Terraform never sees an update turn into a replacement at apply (R-27 F-01, R-28
F-01). `TestAccStackweaverAnsibleSchedule_recreatedTarget` proves it with an `inventory_source`
schedule whose deleted source is recreated in the same apply. An `inventory_sync` schedule is the
exception: a VCS inventory created in that apply has never synced, which Stackweaver requires of a
target (`inventoryEligible`, `scheduler.go:1016-1027` at `70610744d`), so the replacement's create
would fail after Terraform destroyed the schedule. `scheduleUnknownTargetError` therefore fails the
plan of an existing `inventory_sync` schedule whose inventory was deleted and whose new `inventory_id`
is unknown, telling the operator to create the inventory and wait for its first sync first (for
example `terraform apply -target`), then apply again (R-29 F-01). When refresh found the own target
cleared on a schedule of the same type and the configuration names a known id, which can be the deleted
target's own id from a variable, `ModifyPlan` reads that target (`TargetExists`, a `GET` of
`/ansible/job-templates/`, `/ansible/inventory-sources/`, `/ansible/playbooks/` or
`/ansible/inventories/` plus the id) and fails the plan while it answers 404, so the schedule and its run
record stay; Stackweaver clears the target but keeps the schedule (`fk_delete_rules.go:179-187`) and
would refuse the replacement's create (`scheduleClearedTargetRefusal`, R-30 F-01). For `inventory_sync`
existence is not enough: the plan reads the inventory and fails unless it is a VCS inventory with a
connection, a repository and a path that has an applied sync (`scheduleInventoryEligibility`, against
`inventoryEligible`, `scheduler.go:1016-1027` at `70610744d`). The read does not expose the applied
sync sequence, so a set `last-sync-at` is the proxy: Stackweaver writes it only when it applies a sync's
result (`writeTargetApplied`, `core/services/ansible/sync_sequence.go` at `70610744d`), so it is null
until the first successful sync and kept after a later failed one (R-31 F-02). A type change names a
new target and keeps the create-time check of R-20 F-03.
Every type needs its own target: `job_template` needs
`job_template_id`, `inventory_source` `inventory_source_id`, `playbook_sync` `playbook_id`, `workflow`
`workflow_id` and `inventory_sync` `inventory_id`. A schedule without it is refused with the API's
sentence ("job-template-id is required for job_template schedules", and so on, from
`backend/internal/api/v2/handlers/ansible/schedules.go:186-222`; "inventory_id is required for
inventory_sync schedules" from `scheduler.go:870`) and the argument to set, at plan when known,
otherwise at apply before any request. So switching a schedule's type while keeping another target
fails at plan and does not replace it (R-15 F-01). A known `""` target is missing: it does not count
as the one set target, and the type's own target rule refuses it with the API's sentence, so a
replacement with an empty target fails at plan; the exactly-one check is the provider's own for that
reason (R-16 F-01). Two known non-empty targets fail at plan whatever another target resolves to
(R-17 F-03). An empty non-matching target counts as omitted everywhere: the inventory_sync rule
ignores it, a refresh keeps a configured `""` when the API has no target, and a target moving between
null and `""`, or between spellings of one UUID, is an in-place update, not a replacement (R-17 F-05).
A refresh reads `job_template_id`, `inventory_source_id` and `playbook_id` from their relationships as
well, so a deleted target plans a replacement; a deleted workflow cannot be seen (Scope) (R-17 F-02). The API's 400
sentences reach the diagnostic unchanged. Against an API without the feature, the create fails with the API's 400;
the README states the minimum Stackweaver version.

### D8. Busy inventory retry

`Client.do` retries a request whose response is 409 with the JSON:API error code `inventory-busy`,
which Stackweaver defines as the client contract for this answer (`CodeInventoryBusy` in
`backend/internal/api/v2/handlers/ansible/hosts.go:355-372` at `bbe361db5`, #1165): the retry keys on
the code, not on the detail's wording, and the final error keeps the detail ("this inventory is busy
with a sync or another change; nothing was saved, try again") (R-14 F-01). It waits 1, 2, 4, 8
and 16 seconds between attempts, six attempts in all, and stops early when the context ends. The
request body is buffered, so every attempt sends the same bytes. Any other 409, such as a duplicate
name or the constructed-inventory refusal, is returned at once. Retrying is safe because the API guarantees the refused
write saved nothing; a retried create cannot create twice. After the last attempt the error is
returned with its detail.

Concurrency: two applies writing the same host each retry independently; the API orders them, and
the later write wins for the attributes it sends, which D9 narrows to the changed ones.

### D9. Changed-only host and group updates

Host and group updates send an attribute only when its planned value is known and differs from the
state. The state written after the update keeps the planned value of every attribute that was known
at plan time, and takes the response only for computed fields (`updated_at`) and for attributes whose
planned value was unknown, such as `variables` when the configuration leaves it out. Taking the
whole response would fail the apply with Terraform's inconsistent-result error whenever another
writer changed an unsent attribute between plan and apply; keeping the planned value lets the next
refresh show that writer's value as drift; when the attribute is left out of the configuration the
plan can then be empty, and the host and group pages tell operators to read the drift note (R-22 F-05).
A host or group a sync
removed while the write waited answers 404, which update reports and the next read removes from
state, as reads already do.

A group's `parent_id` changes in place to another group. Removing an existing `parent_id` fails at
plan with "Stackweaver cannot detach a group from its parent in place", naming the alternatives:
the API ignores a missing parent relationship and cannot clear one, so the removal would otherwise
apply as a no-op and the parent would return on the next refresh (R-7 F-01). An explicit
`parent_id = ""` names no group, so it fails at plan on every group with the same alternatives: on an
attached group it would be the same silent no-op, and on a new group it would read back null (R-8
F-05).

The alternatives are keeping the parent, setting `parent_id` to another group of the inventory that is
not the group itself or one of its descendants (Scope, #1332), or
making the group top-level in two applies: remove its resource block and apply, which deletes it,
then add the block back without `parent_id` and apply. Group names are unique within an inventory
(`AnsibleInventoryGroup` in `core/models/ansible_inventory.go`), so both cannot happen in one apply.
The delete removes the group's host memberships and sets its child groups' parent to null
(`fk_ansible_inventory_host_groups_ansible_inventory_group` CASCADE and
`fk_ansible_inventory_groups_children` SET NULL in `core/models/fk_delete_rules.go` at `70610744d`),
so the new group starts without the old one's hosts and children. `terraform apply -replace` does not
work: Terraform plans against the existing state first, and the refusal stops that plan (R-10 F-04).

Changing `inventory_id` replaces the group. When the same change sets `parent_id` from a value only
known at apply that resolves to `""`, the new group is refused before any request, but in the default
order Terraform has already destroyed the old group, removing its host memberships and clearing its
children's parent links (the delete rules above), while the host itself and the old group's parent
remain. The null-parent refusal applies only to an in-place update: when a known `inventory_id` names
a different inventory UUID, the group is replaced (a move), the refusal is skipped (`groupReplaced` in
`ModifyPlan`), and an omitted parent creates a top-level group in the new inventory, which Stackweaver accepts
(`groups.go:158-175`, `core/services/ansible/inventory.go:544-551` at `70610744d`); `""` stays refused
on every create and update, at plan and, when late, in Create and Update before any request, a
top-level group's update included (R-20 F-02, R-24 F-06). `inventory_id` and `parent_id` are compared
by UUID value: `groupReplaced` and the `inventory_id` replacement modifier use `keepIDSpelling`, so
another spelling of the same inventory is neither a move nor a reason to skip the null-parent refusal,
and Create, Read and Update keep the configured spelling when the API answers the same UUID in its
canonical form (`groups.go:140-165,283-291` at `70610744d`) (R-24 F-02). That holds for a value known
at plan. For an existing group, an `inventory_id` unknown at plan fails at plan
(`groupUnknownInventoryError` in `ModifyPlan`) with what to do: take it from a value known at plan, and
give a real move a known destination. Terraform could not compare an unknown value with state, so it
would replace the group and drop its links even when the value resolves to the same inventory; the
group is therefore never replaced on an unknown id. A first create, which has no state, may use an id
only known during apply (R-25 F-01, R-26 F-01). A known `inventory_id` or
`parent_id` that `uuid.Parse` refuses fails at plan with the API's "Invalid inventory ID" or "Invalid
parent group ID" (`groups.go:140-165`), and a late one in Create (and, for the parent, Update) before
any request (`uuidSyntax`, R-25 F-02). An update sends the parent relationship only when the parent's
UUID changes: a spelling-only change sends nothing, so it cannot move back a group another writer
moved after the plan (`inventory.go:578-594,609-617` at `70610744d`), and state keeps the configured
spelling (R-25 F-04). The move succeeds only when the destination accepts manual
groups and any parent belongs to it: Stackweaver refuses a group created in a VCS or constructed
inventory, and a parent of another inventory with "parent group not found" (`checkHandMadeWrite`,
`checkParentGroup`, `core/services/ansible/inventory.go:302-318,508-551` at `70610744d`). The plan
reads the destination inventory and refuses a move into either type. If the API refuses a parent
during apply, the default order has already deleted the old group. The destination must also not hold a group of the same name, which
Stackweaver refuses with "a group named ... already exists in this inventory" (`DuplicateNameError`,
`inventory.go:508-535` at `70610744d`); the plan cannot check that either, so the same docs add the
name to the operator's checks (R-22 F-01). A group name must be 1 to 255 Unicode code points
(`groupNameLength`): the create binding `required` refuses `""` (`groups.go:72-79,152-155` at
`70610744d`), and the name column is `varchar(255)` (`AnsibleInventoryGroup` in
`core/models/ansible_inventory.go:154-159`), which PostgreSQL counts in characters, so a longer name
would fail the insert after the default order removed the source. A known name of another length fails
at plan and keeps the source. A name only known at apply is checked in Create and Update before any
request, but in a move that check comes after Terraform's default order destroyed the source group, so
a late invalid name follows the replacement order of the Design introduction (R-23 F-01, R-24 F-01,
R-25 F-03). The group page's VCS paragraph and its move guidance
both say the API refuses the write during apply, after a plan that passed (R-24 F-07). A successful move deletes the source group too: its host memberships go and its child groups
become top-level, and the destination create carries neither (`internal/stackweaver/ansible_group.go`
create document); the docs tell operators to record them and add them again for the destination (R-23
F-04). With `create_before_destroy` a refused replacement leaves the
old group deposed with its memberships and child links until the next plan's deletion is applied; the
schema description, the spec and the group page say so (R-20 F-04). The refusal keeps a group under its parent only on an in-place update; the schema description,
the spec and the group page say so wherever they describe it, and tell operators to make `parent_id`
known at plan, treating `create_before_destroy` as D5 does (R-18 F-03, R-19 F-02).

### Compatibility and rollback

A provider with this feature against an older Stackweaver: D1 to D5 and `last_work_item_id` of D6
work against `d3c04fd82`; D9 keeps another writer's unsent fields only against Stackweaver 5.143.0
and later (against an older API the server still reads and rewrites the whole row, so a concurrent
change to an unsent field can be lost); D7 and `last_run_error` of D6 need the #1112 API; D8 never
triggers against an API that does not send
the `inventory-busy` code. Rolling the provider back to 0.6.x fails on state written at schema version 1 for
schedules; the release notes say to keep the newer provider once applied.

## Acceptance Criteria

- [x] AC-01: A job template and an inventory source can set, change and clear `run_image_id` and
      `identity_binding_id`; after clearing, the API reports both unset and a refresh plans no change;
      an id in another spelling of the same UUID applies and plans no change; and a job template's
      `retention_days` left out of the configuration is never sent on update, including when
      another writer changed it after the plan was saved, `-1` returns it to inheriting with the API reading no
      override, and another negative value is refused.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleInventorySource_runSettings`, `TestAccStackweaverAnsibleJobTemplate_omittedRetentionNotSent`, `TestAccStackweaverAnsibleJobTemplate_runSettings`, `TestAccStackweaverAnsibleJobTemplate_upgradeKeepsAPIRetention`, `TestAccStackweaverAnsibleJobTemplate_upgradeNegativeRetention`; unit `TestKeepIDSpelling`, `TestLevelReferenceRefusesEmpty`, `TestRefusalsAtApplyBeforeAnyWrite`, `TestRetentionRefusal`, `TestRetentionRequestValues`, `TestRetentionStateValue`. Limitation: the API can still save a stale retention read during an unrelated edit (Scope, #1330), which the criterion does not claim.
- [x] AC-02: An inventory source's `sync_timeout` can be set, changed and removed, removal returning
      it to 0; a value outside 0 to 86400 fails with the API's sentence, at plan or, when it is only
      known then, at apply before any write.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleInventorySource_syncTimeout`, `TestAccStackweaverAnsibleInventorySource_upgradeKeepsAPISettings`; unit `TestRefusalsAtApplyBeforeAnyWrite`, `TestSyncTimeoutRefusedAtPlan`.
- [x] AC-03: A VCS inventory can set, change and clear `identity_binding_id`; a static inventory
      that sets it fails, at plan or, when a value is only known then, at apply before any write, with the API's rule, and a static inventory without it applies
      with no `identity-binding-id` key in any request.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleInventory_bindingWithoutType`, `TestAccStackweaverAnsibleInventory_identityBinding`; unit `TestInventoryEffectiveType`, `TestInventoryIdentityRefusalPattern`, `TestInventoryIdentityRuleSentence`, `TestLevelReferenceRefusesEmpty`, `TestRefusalsAtApplyBeforeAnyWrite`.
      Evidence: R-33 at `824b65e`: not met. When a binding resolves at apply on a static inventory, both apply paths report the empty-selection error before the API's VCS-only rule.
      Evidence: after the fix in `beddb7e` (both apply paths check the inventory-type rule before the empty selection), `acc-env-v2.sh go test ./internal/provider/ -run '^(TestAccStackweaverAnsibleInventory_|TestAccStackweaverAnsibleSchedule_)' -count=1 -timeout 60m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `c504882`: 19 passed, 0 failed, including `TestAccStackweaverAnsibleInventory_identityBinding` and `TestAccStackweaverAnsibleInventory_bindingWithoutType`; unit tests at the same commit: 294 passed, including `TestRefusalsAtApplyBeforeAnyWrite`, whose static inventory case now resolves the binding to `"ib-1"` and to `""` and requires the API's sentence "identity-binding-id is set only on an inventory of type vcs" with no request on create and update (it failed for `""` before the fix), `TestInventoryEffectiveType`, `TestInventoryIdentityRefusalPattern`, `TestInventoryIdentityRuleSentence` and `TestLevelReferenceRefusesEmpty`.
- [x] AC-04: A `registry` credential with a username and password applies and imports, the
      documented type list matches the API's, and the docs limit the no-readback statement for
      `password` to credential CRUD responses.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleCredential_registry`; unit `TestCredentialIndexRowDescribesState`, `TestCredentialSpecDescribesPassword`.
- [x] AC-05: A job template schedule can set, change and remove each of `extra_vars`, `limit`,
      `tags` and `skip_tags`, and removing the last one leaves the API's config empty; setting one
      on a schedule of another type fails, at plan or, when a value is only known then, at apply
      before any write, with the API's sentence. A replacement whose values are known at plan and
      break that rule fails at plan and keeps the schedule; when they resolve only at apply, the new
      schedule is refused before any write, but Terraform's replacement removes the old one: at once
      in the default order, or, with `create_before_destroy`, through a deletion of the deposed
      schedule that the next plan shows, as the docs state; the same holds for a replacement that
      breaks the target rule. A malformed target fails at plan and keeps the schedule; a well-formed
      id of a missing target passes the plan and is refused at create, which in the default order
      leaves the old schedule deleted, as the docs state, except for a schedule whose target
      Stackweaver cleared, whose plan checks the target (AC-07); a known type outside the five fails at
      plan and keeps the schedule, and one resolving only at apply is refused before any create
      request; an invalid cron expression in a replacement passes the plan and
      is refused at create, which in the default order leaves the old schedule deleted; an invalid
      cron expression in an in-place edit is refused and leaves the schedule and its timing
      unchanged; a known `name` outside 1 to 255 code points fails at plan, and one that resolves
      to `""` during an in-place apply is refused before any request with the stored name unchanged; an explicit
      `timezone = ""` fails at plan, or at apply before any request when it resolves only then, and
      a schedule with `timezone` left out gets UTC.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleSchedule_extraVarsMerge`, `TestAccStackweaverAnsibleSchedule_launchValues`, `TestAccStackweaverAnsibleSchedule_nameAndTimingEdits`, `TestAccStackweaverAnsibleSchedule_refusedAtApply`, `TestAccStackweaverAnsibleSchedule_replacementMissingTarget`, `TestAccStackweaverAnsibleSchedule_replacementRefusal`, `TestAccStackweaverAnsibleSchedule_unrelatedUpdateKeepsValues`; unit `TestNameLengthCountsCodePoints`, `TestNameRefusedAtApply`, `TestRefusalsAtApplyBeforeAnyWrite`, `TestScheduleLaunchRefusalPattern`, `TestScheduleLaunchValueUnknownAtPlan`, `TestScheduleNameNotEmpty`, `TestSchedulePlanRefusesLegacyConfigReplacement`, `TestScheduleTimezoneNotEmpty`, `TestScheduleTypeOneOf`, `TestScheduleTypeRefusedAtApply`, `TestScheduleUpdateKeepsUnconfiguredDescription`, `TestScheduleUpdateRefusesLegacyConfigRewrite`, `TestScheduleUpdateRefusesMistypedConfigRewrite`, `TestScheduleUpdateRemovesOneLaunchValue`. Limitation: the legacy config replacement refusal is unit-only (`TestSchedulePlanRefusesLegacyConfigReplacement`, fake API), because the API refuses to store such a config on slot 4.
- [x] AC-06: State written by provider 0.4.1 with no `config`, a blank one, the JSON literal `null` or
      `{}` upgrades to unset launch arguments. State whose `config` string is a JSON object of the
      four launch keys upgrades to the typed attributes: `limit`, `tags` and `skip_tags` keep their
      strings, and every `extra_vars` value becomes a string, a number or boolean its text and an
      object or array its JSON text (the string-map limit of D-03,
      [#55](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55)). Apart from those
      four empty forms, a `config` that is not a JSON object, holds another key, has an `extra_vars`
      that is not an object, or a `limit`, `tags` or `skip_tags` that is not a string fails the
      upgrade naming the schedule (recovery: D-04,
      [#56](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/56)). After the
      upgrade: a `job_template` schedule whose stored values the API holds exactly plans no change
      once the configuration uses them; one whose API value is a number rounded from the configured
      digits plans an in-place update whose apply sends the original digits as a JSON string, and
      the next refresh and plan are empty; a schedule of another type that still holds obsolete
      launch values is updated in place with an empty config and keeps its id; and a schedule of
      another type whose config is already empty sends no `config` and plans no change.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleSchedule_upgradeCorrectsRoundedNumber`, `TestAccStackweaverAnsibleSchedule_upgradeEmptyPlaybookSync`, `TestAccStackweaverAnsibleSchedule_upgradeFromConfig`; unit `TestScheduleConfigUpgradeV0EmptyForms`, `TestScheduleConfigUpgradeV0KeepsNumberPrecision`, `TestScheduleConfigUpgradeV0ValueTypes`, `TestScheduleEmptyConfigNeedsNoUpdate`, `TestScheduleRefreshKeepsNumberPrecision`, `TestScheduleRefreshWarnsOfLegacyConfigKeys`, `TestScheduleRefreshWarnsOfMistypedLaunchValues`, `TestScheduleStateUpgraderCarriesLaunchValues`, `TestScheduleUpdateClearsObsoleteLaunchValues`, `TestScheduleUpgradeThenRefreshReadsStoredNumber`. Limitation: the legacy and mistyped config read paths are unit-only, as the API refuses to store them; the upgrade cases run live from provider 0.4.1.
- [x] AC-07: An `inventory_sync` schedule on an eligible VCS inventory applies, reads back
      `inventory_id`, and after a run exposes `last_work_item_id` or `last_run_error`; changing
      `inventory_id` replaces the schedule; an ineligible inventory fails apply with the API's
      sentence; a malformed target fails at plan with the API's "Invalid inventory-id" sentence and
      keeps the schedule; for a known type, a non-matching target that is unknown at plan and
      resolves to `""` updates the schedule in place and keeps its id; an existing
      schedule whose own target is unknown at plan, while it still holds one, fails at plan and keeps
      its id and status; an existing
      `inventory_sync` schedule whose inventory was deleted and whose new `inventory_id` is unknown
      fails at plan and keeps the schedule; a malformed `inventory_id` on an existing schedule fails
      at plan with "Invalid inventory-id"; an ID-only import of a `workflow` schedule fails and leaves
      the schedule as it was; a schedule
      whose own target Stackweaver cleared and whose configuration names a known id fails at plan
      while that target answers 404, or, for `inventory_sync`, until it is an eligible VCS inventory
      that has completed its first sync, and keeps its id and run record.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleSchedule_importWorkflowRefused`, `TestAccStackweaverAnsibleSchedule_inventorySync`, `TestAccStackweaverAnsibleSchedule_inventorySyncTargetRule`, `TestAccStackweaverAnsibleSchedule_lateEmptyForeignTarget`, `TestAccStackweaverAnsibleSchedule_recreatedTarget`, `TestAccStackweaverAnsibleSchedule_replacementRefusal`, `TestAccStackweaverAnsibleSchedule_staleTargetID`, `TestAccStackweaverAnsibleSchedule_unknownOwnTarget`; unit `TestAnsibleScheduleImportTarget`, `TestRefusalsAtApplyBeforeAnyWrite`, `TestScheduleEmptyTargetIsMissing`, `TestScheduleEmptyTargetNotReplaced`, `TestScheduleImportRefusesWorkflow`, `TestScheduleInventorySyncTargetRule`, `TestScheduleOnlyMatchingTargetReplaces`, `TestSchedulePlanRefusesIneligibleInventory`, `TestSchedulePlanRefusesMissingTarget`, `TestScheduleRefreshClearsDeletedInventory`, `TestScheduleRefreshClearsDeletedTargets`, `TestScheduleRefreshMapsLastRunError`, `TestScheduleTargetCountAndEmptyForeignTarget`, `TestScheduleTargetRequired`, `TestScheduleTargetSyntax`, `TestScheduleUnknownTargetRefused`.
- [x] AC-08: A host or group write that meets the busy 409 (error code `inventory-busy`) is retried without user action, up to six
      attempts with waits of 1, 2, 4, 8 and 16 seconds, and succeeds as soon as the API accepts a
      retry; when every attempt is busy the write fails with the busy detail, a cancelled run stops
      the retries, and any other 409 fails at once with its detail.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: unit `TestClientCancelDuringBusyBackoff`, `TestClientRetriesOnBusyCode`, `TestSleepContextStopsOnCancel`. Limitation: unit-only against an `httptest` busy 409, as the Test Plan row prescribes; a live coded 409 is D-13 (#72).
- [x] AC-09: An update that changes only some of a host's or group's attributes sends only those
      attributes and succeeds when another writer changed an unsent attribute after the plan, leaving
      that writer's value on the server; removing an existing group's `parent_id` fails, at plan or at apply before any write, and
      on an in-place update leaves the group under its parent; moving a group to another inventory
      that accepts manual groups (static or dynamic), with `parent_id` left out or naming a group of
      that inventory and a name of 1 to 255 code points no group there uses, replaces it there and
      reads the new parent back in the configured spelling, the source group's host memberships and
      child links going with the source group; another spelling of the same `inventory_id` known
      at plan updates in place and keeps the group and its links, while an existing group's
      `inventory_id` unknown at plan fails at plan and keeps the group and its links; a known malformed `inventory_id` or
      `parent_id`, or a known empty or overlength name, fails at plan and keeps the original and its
      links, while a name that resolves invalid only during a move is refused after the default
      order destroyed the source; a resolved `parent_id = ""` is refused on every update before any
      request, and an update that changes only the parent's spelling sends no parent. Moving a host
      or group into a known VCS or constructed inventory fails at plan and keeps the original and
      its links. A group move under a parent of another inventory or onto a name the destination
      uses passes the plan and is refused at create. A replacement refused at
      apply, in Terraform's default order, leaves the old group deleted, its host without the
      membership and its child group top-level, and with `create_before_destroy` leaves the old
      group deposed with both until the next apply deletes it, as the docs state.
      Historical evidence from 2026-12-14 predates the plan-time destination check.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: acceptance `TestAccStackweaverAnsibleGroup_changedOnly`, `TestAccStackweaverAnsibleGroup_lateAndMalformedIDs`, `TestAccStackweaverAnsibleGroup_moveLinks`, `TestAccStackweaverAnsibleGroup_moveWithoutParent`, `TestAccStackweaverAnsibleGroup_parentRemovalRefused`, `TestAccStackweaverAnsibleGroup_refusedMove`, `TestAccStackweaverAnsibleGroup_replacementCreateBeforeDestroy`, `TestAccStackweaverAnsibleGroup_replacementLateParent`, `TestAccStackweaverAnsibleHost_changedOnly`; unit `TestGroupApplyRefusalsR24`, `TestGroupDetachRefusalPattern`, `TestGroupIDSyntax`, `TestGroupInventorySpelling`, `TestGroupParentEmptyRefused`, `TestGroupParentRemovalRefused`, `TestGroupReplacedSkipsParentRemoval`, `TestGroupStateAfterUpdateKeepsPlan`, `TestGroupUnknownInventoryRefused`, `TestGroupUpdateParentSpelling`, `TestNameLengthCountsCodePoints`, `TestNameRefusedAtApply`, `TestRefusalsAtApplyBeforeAnyWrite`.
- [x] AC-10: The registry docs and `spec/` files for the seven resources describe every attribute
      above, the host and group spec files and registry pages state the busy retry and the
      changed-only update, and the README names the minimum Stackweaver version.
      Evidence: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed. Passed: unit `TestScheduleExampleUsesSchema`, `TestScheduleSpecMatchesSchema`. Written check run at `09d7bd4`: `grep` per attribute found `run_image_id`, `identity_binding_id`, `retention_days` in the job template page and spec; `run_image_id`, `identity_binding_id`, `sync_timeout` in the inventory source page and spec; `identity_binding_id` in the inventory page and spec; `registry` in the credential page and spec; `extra_vars`, `limit`, `tags`, `skip_tags`, `last_work_item_id`, `last_run_error`, `inventory_id` and `inventory_sync` in the schedule page and spec; `inventory-busy`, the busy detail and the changed-only update sentence in the host and group pages and specs (the spec sentences wrap over lines); `5.143.0` in the README; `inventory_sync`, `inventory_source`, `playbook_sync` and `last_work_item_id` in the schedule schema, page and spec, and `status` described as read only; "requested no work" for `last_run_error` in all three; five target types in `spec/README.md`; the four empty `config` forms in the README, page and spec upgrade sections; the run image, binding and sync timeout upgrade note in the README and the three pages; `ansible-inventories` in the schedule spec's read contract; both `sync_timeout` refusal paths in the inventory source page and spec; the Replacing a schedule section; the apply-time refusal in the group page's VCS paragraph and move guidance; the request and response types, relationship types and `created-at`/`updated-at` keys in the host and group specs. `terraform fmt -check examples/resources/stackweaver_ansible_schedule/resource.tf` passes.

## Test Plan

Acceptance tests use the muxed provider factory under the provider name `stackweaver` (the framework
provider's type name), read `TFE_HOSTNAME`, `TFE_TOKEN` (an organization owner on the slot) and
`STACKWEAVER_ACC_ORGANIZATION`, and create every fixture they need through the Stackweaver API with
the `internal/stackweaver` client, deleting only what they created. The shared factory, environment
reading and fixture helpers live in `internal/provider/acceptance_helpers_test.go`. The provider speaks HTTPS only,
so `TFE_HOSTNAME` points at a TLS terminator in front of the slot's API port, with its certificate
trusted through `SSL_CERT_DIR`, as the Stackweaver repository's
`docs/internal/setup/worktree-parallel-dev.md` describes. A test whose fixture variable is
unset skips with a message naming it; every test runs when evidence is recorded.

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit tests in `internal/stackweaver/` on the request documents: create with both ids, update with a new value, update sending `""` on clear. Acceptance `TestAccStackweaverAnsibleJobTemplate_runSettings` and `TestAccStackweaverAnsibleInventorySource_runSettings` on a slot: a `PreConfig` step creates two Ansible run images, an agent pool and two identity bindings on that pool through the Stackweaver API, so the change step has a valid second value of each; the job template runs on that pool (`agent_pool_id`) so the pool offers the binding; apply with both ids, change, remove from configuration, check the API reads null, then an empty plan Unit test `TestLevelReferenceRefusesEmpty`: `run_image_id` and `identity_binding_id` with `""` on both resources fail with a message telling the user to remove the argument; an id passes. `TestRefusalsAtApplyBeforeAnyWrite` runs create and update with `""` selections (and, for AC-03, a static inventory with a binding) only known at apply against an API that answers no request, and requires the same refusal and no request (R-12 F-02). `TestKeepIDSpelling`: the configured uppercase spelling stays for the same UUID; a different UUID, a cleared value and a non-UUID take the API's value. The job template test adds uppercase run image and binding ids: the apply succeeds, state keeps the spelling and a plan-only step is empty (bypassing `keepIDSpelling` fails it with "Provider produced inconsistent result after apply"). `TestRetentionRequestValues`: a create with -1 sends nothing, an update with -1 sends -1, an update keeping a server 0 sends 0 and never a clear; `TestRetentionStateValue`: -1 stays in state while the API reads null; `TestRetentionRefusal`: -1, 0 and positive pass, -5 is refused with "-1 to inherit", "0 keeps jobs forever" and "clearing the override". The job template test sets `retention_days = 30` (the API reads 30), sets -1 (the API reads null, then an empty plan) and leaves the argument out (an empty plan). `TestAccStackweaverAnsibleJobTemplate_upgradeKeepsAPIRetention`: provider 0.4.1 creates a template without `retention_days`, 0 is set through the API, and the current provider with the configuration unchanged plans no change and the API still reads 0 (the previous code planned an update clearing it). `TestAccStackweaverAnsibleJobTemplate_upgradeNegativeRetention`: a -1 stored by 0.4.1 with -1 configured plans no change; a stored -5 is refused at plan, setting 0 updates in place and the API reads 0 (R-17 F-01, R-18 F-01). `TestAccStackweaverAnsibleJobTemplate_omittedRetentionNotSent`: `retention_days = 30` applies, then the configuration leaves it out and changes the description; a PreApply check sets 0 through the API after the plan is saved; the apply leaves the API at 0, state reads 0 and the next plan is empty (the previous code sent 30). `TestRetentionRequestValues`: left out of the configuration with 30 planned, an update sends nothing (R-19 F-01). The saved-plan test shows only what the provider controls: it sends no `retention-days`; the API's save from a stale read during the same PATCH is the Scope limit (#1330) and is not claimed here (R-20 F-01). `TestAccStackweaverAnsibleInventorySource_runSettings` applies uppercase spellings of the run image and binding UUIDs, state keeps both, and a plan-only step after the refresh is empty (R-29 F-06). |
| AC-02 | Unit test: the validator rejects -1 and 86401 and accepts 0 and 86400. Acceptance `TestAccStackweaverAnsibleInventorySource_syncTimeout`: set 600, change to 1200, remove and read 0, empty plan. `TestSyncTimeoutRefusedAtPlan`: -1 and 86401 fail with "sync-timeout must be zero (inherit) or a number of seconds up to 86400 (24 hours)", 0 and 86400 pass. `TestRefusalsAtApplyBeforeAnyWrite` runs create and update with 86401 and -1 against an API that answers no request. The acceptance test adds a plan-only step with 86401 and an update whose 86401 comes from `terraform_data`, both failing with that sentence and remedy; the next step plans no change for the source and the API still reads 0. `TestAccStackweaverAnsibleInventorySource_upgradeKeepsAPISettings`: a source managed by provider 0.4.1 (the newest release in the Terraform Registry) gets a run image, binding and sync timeout of 900 through the API; the upgraded provider with them left out plans a change, and with them added plans no change for the source while the API keeps all three (R-13 F-01, F-02). |
| AC-03 | Unit tests: a VCS update with null sends `"identity-binding-id": null`; a static create and update omit the key. Acceptance `TestAccStackweaverAnsibleInventory_identityBinding`: a VCS inventory without a connection sets, changes and clears the binding; a static inventory with it gives the plan error (`ExpectError`); a static inventory without it applies. `TestLevelReferenceRefusesEmpty` also covers the inventory `identity_binding_id`. `TestInventoryIdentityRuleSentence`: the refusal opens with the API's exact sentence ("identity-binding-id is set only on an inventory of type vcs; ...") and then names `identity_binding_id`; the acceptance step is `PlanOnly` and its `ExpectError` requires the complete API sentence followed by the remedy "Remove identity_binding_id, or set type = \"vcs\".", with any whitespace between words (`TestInventoryIdentityRefusalPattern`). Must pass: the provider's refusal text, and the same text wrapped over several lines as Terraform prints it. Must fail: the opening words alone; the sentence with `identity_binding_id` in place of `identity-binding-id`; the API sentence without the remedy. `TestRefusalsAtApplyBeforeAnyWrite` runs create and update with `""` selections (and, for AC-03, a static inventory with a binding) only known at apply against an API that answers no request, and requires the same refusal and no request (R-12 F-02). `TestInventoryEffectiveType`: configured type, else the stored type, else static. `TestAccStackweaverAnsibleInventory_bindingWithoutType`: a VCS inventory created through the API and imported, managed without `type`, sets and changes `identity_binding_id`; on the old code the plan refused it (R-17 F-04). |
| AC-04 | Acceptance `TestAccStackweaverAnsibleCredential_registry`: create, refresh, import with `ImportStateVerify` ignoring the password. Docs check: the type list in the schema description and registry doc equals the eight API types, and the schema description, the registry page, the credential spec, the `spec/README.md` resource index and D4 describe `password` as a sensitive attribute Terraform keeps in state, which Stackweaver stores encrypted and credential reads never return, and say that an authorized launcher receives a `registry` credential's password to pull run images, which D4 cites to `GetPullCredential` (no page calls it write-only, `TestCredentialIndexRowDescribesState` checks the index row says the secrets are kept in state and omitted from responses (R-18 F-05), `TestCredentialSpecDescribesPassword` checks the credential spec's overview, secret section and wire contract say neither write-only nor an unlimited no-readback, and name credential CRUD responses, Terraform keeping the value and the launcher (R-19 F-06), and D4 limits the no-readback statement to credential CRUD responses) |
| AC-05 | Unit tests: an update that removes the last launch value sends `"config": {}`, an update whose launch values match state sends no `config`, and values build the expected object. Acceptance `TestAccStackweaverAnsibleSchedule_launchValues`: set all four, change each, remove all and read an empty config through the API; a playbook schedule with `limit` gives the plan error. Acceptance `TestAccStackweaverAnsibleSchedule_unrelatedUpdateKeepsValues`: a number written into `extra_vars` by provider 0.4.1 is still a number in the API after an update that changes only `description`. Acceptance `TestAccStackweaverAnsibleSchedule_extraVarsMerge`: a template with `tf_acc_keep` and `tf_acc_over`, a schedule overriding only `tf_acc_over`; after a run-now the launched job's `extra-vars` (`GET /ansible/jobs/:id`) hold the schedule's `tf_acc_over` and the template's `tf_acc_keep`; with the schedule's `extra_vars` removed, the next launched job holds both template values. The playbook schedule's refusal step is `PlanOnly` and matches the API's sentence followed by the remedy (`TestScheduleLaunchRefusalPattern`). Must pass: "config is not accepted for playbook_sync schedules; send an empty config. Remove extra_vars, limit, tags and skip_tags: they apply only to a job_template schedule's launch.", also wrapped over lines. Must fail: the API's sentence alone; the earlier provider sentence "extra_vars, limit, tags and skip_tags apply only a job_template schedule's launch; a playbook_sync schedule takes none"; the full text naming a `workflow` schedule. `TestRefusalsAtApplyBeforeAnyWrite` covers create and update with launch values and a `playbook_sync` type only known at apply, and acceptance `TestAccStackweaverAnsibleSchedule_refusedAtApply` takes the type from `terraform_data`: the apply fails with that text and no schedule of that name exists (R-12 F-02, F-04). Unit test `TestScheduleUpdateKeepsUnconfiguredDescription`: an edit of the cron expression with `description` unknown in the plan sends a PATCH without `description`, and state keeps the server's description (sending the unknown value as `""` fails it). A step removes `limit` alone while `extra_vars`, `tags` and `skip_tags` stay; the API's config then holds those three and no `limit` (R-13 F-03). `TestScheduleLaunchValueUnknownAtPlan`: an unknown `limit` with a known `playbook_sync` type passes at plan; at apply, a `limit` resolved to null sends the create, and one resolved to `web` is refused before any request (R-14 F-03). `TestAccStackweaverAnsibleSchedule_replacementRefusal`: from an `inventory_source` schedule, a literal invalid replacement and one whose type comes from a `terraform_data` applied in an earlier run both fail at plan and the original id still answers 200; a replacement whose type comes from a `terraform_data` created in the same apply, with `create_before_destroy`, fails at apply and the original still answers 200, and the next apply plans a create and the original then answers 404 (R-14 F-02). The replacement test then covers Terraform's default order: a late launch value and a late type `job_template` with only `inventory_source_id`, each from a `terraform_data` created in the same apply, are refused at apply (the latter with "job-template-id is required for job_template schedules") and the original then answers 404, destroyed before the refused create (R-15 F-03). `TestAccStackweaverAnsibleSchedule_replacementMissingTarget`: an `inventory_source` schedule replaced by a `job_template` schedule naming a well-formed id of no job template passes the plan, the create fails with "job template not found", and the original answers 404 (default order) (R-20 F-03). `TestScheduleTypeOneOf`: the five types pass; "inventory-sync", "Job_template" and "" fail. `TestAccStackweaverAnsibleSchedule_replacementMissingTarget` now also plans `type = "inventory-sync"`: the plan fails with "value must be one of" and the original answers 200 (on the previous code the step lost it); then a replacement onto a second inventory source with `cron_expression = "61 * * * *"` passes the plan, fails with "invalid cron expression", and the original answers 404 (R-21 F-02). `TestScheduleUpdateRemovesOneLaunchValue`: removing `extra_vars`, `tags` or `skip_tags` alone sends a config without that key and with the other three values unchanged (R-21 F-05). `TestScheduleNameNotEmpty`: `""` fails, a name passes (it failed first). `TestAccStackweaverAnsibleSchedule_nameAndTimingEdits`: a configured empty name fails at plan with "name must be 1 to 255 characters", the same diagnostic the apply-time check gives; a name emptied through the API (the API reads `""`) plans an in-place update and the API then reads the configured name; an in-place edit to `61 * * * *` fails with "invalid cron expression", and the schedule answers 200 with cron `0 4 * * *` and keeps its id (R-22 F-02, F-03). The empty-name replacement case cannot be reached from the provider any more; the API-seeded empty name is restored in place before any target change. `TestNameLengthCountsCodePoints`: a schedule name of 255 copies of "é" (510 bytes) passes, 256 fail, `""` fails (the byte-counting validator refused 255). `TestNameRefusedAtApply`: a schedule name `""` at apply is refused on create and update before any request. In `TestAccStackweaverAnsibleSchedule_nameAndTimingEdits`, `name = terraform_data.late_name.output` (created in the same apply, `""`) is refused with "name must be 1 to 255 characters" and the API still reads the configured name (R-23 F-02, F-03). `TestScheduleTimezoneNotEmpty`: `timezone = ""` fails at plan and, late, on create and update before any request. In `TestAccStackweaverAnsibleSchedule_nameAndTimingEdits`, `timezone = ""` fails with "timezone must not be empty" in place and in a replacement onto a second inventory source, and the schedule still answers 200 with timezone UTC (R-24 F-03). The default: `TestAccStackweaverAnsibleSchedule_nameAndTimingEdits` creates the schedule with `timezone` left out, and the API reads UTC before and after the refused empty value (R-25 F-05). `TestScheduleTypeRefusedAtApply`: a create whose type resolves to `inventory-sync` is refused with "value must be one of" before any request (it failed to build first, the check being new) (R-26 F-02). The replacement boundary applies to known target changes; an unknown own target on an existing schedule is refused at plan (AC-07, R-27 F-01). `TestScheduleUpdateRefusesLegacyConfigRewrite`: with a stored config of `{"limit":"web","forks":5}`, an update changing `limit` reads the schedule and is refused with an error naming `forks` and sends no PATCH; a cron edit, which sends no `config`, applies. The update tests that write `config` now expect that read before their one PATCH (R-28 F-02). `TestScheduleUpdateRefusesMistypedConfigRewrite`: with a stored config of `{"limit":42,"tags":"nightly"}`, an update changing `tags` is refused naming `limit` and sends no PATCH (R-29 F-02). `TestSchedulePlanRefusesLegacyConfigReplacement`, against a fake API because the current API refuses to store such a config on slot 4: a `start_date_time` change on a schedule whose stored config is `{"limit":"web","forks":5}` is refused at plan naming `forks`, with reads only; a clean config allows it, and a plan without a replacement makes no read (R-30 F-02). The legacy config refusal covers replacements the configuration causes; a forced `-replace` or a destroy is the Scope limit of R-31 F-01, which the docs warn about (R-31 F-01). |
| AC-06 | Unit test of the state upgrader: a 0.4.1 state with `config = "{\"limit\":\"web\",\"extra_vars\":{\"a\":\"1\"}}"` becomes `limit = "web"`, `extra_vars = {a = "1"}`; a string with an unknown key fails naming the schedule. Acceptance `TestAccStackweaverAnsibleSchedule_upgradeFromConfig`: step 1 applies with `ExternalProviders` `stackweaver = { source = "vhco-pro/stackweaver", version_constraint = "0.4.1" }`; step 2 uses the in-process factory under the same local name `stackweaver` with the typed configuration and expects an empty plan; the test sets `TF_ACC_PROVIDER_NAMESPACE=vhco-pro`, so both steps use the source address `registry.terraform.io/vhco-pro/stackweaver` Unit test `TestScheduleConfigUpgradeV0ValueTypes`: `extra_vars` values 3, true, `{"a":1}` and `[1,2]` become "3", "true", `{"a":1}` and "[1,2]"; `extra_vars` as a string or array, `limit` 3, `tags` as an array and `skip_tags` true each fail naming the schedule. `TestScheduleConfigUpgradeV0EmptyForms`: an omitted, blank (`"  \n"`), `null` and `{}` config each upgrade to four null launch arguments, and `[]`, `"x"`, `3`, `{` and `nul` fail naming the schedule. `TestScheduleStateUpgraderCarriesLaunchValues`: the registered upgrader, run on version 0 state before any refresh, carries `extra_vars`, `limit`, `tags` and `skip_tags` into their version 1 attributes and keeps the id and target; a null config gives four nulls (breaking the `skip_tags` mapping fails it). `TestScheduleConfigUpgradeV0KeepsNumberPrecision` and `TestScheduleRefreshKeepsNumberPrecision`: 9007199254740993 in `extra_vars`, alone and inside an object, becomes "9007199254740993" and `{"n":9007199254740993}` on the upgrade and read paths (float64 decoding fails both); `{} x` and `{}{}` fail the upgrade (R-14 F-04). `TestScheduleUpgradeThenRefreshReadsStoredNumber`: version 0 state holding 9007199254740993 upgrades to that text, a refresh against an API storing 9007199254740992 reads the stored value, so a configuration with the original digits plans an update, and that update's config sends `"9007199254740993"` as a string (R-18 F-04). Corrective case, end to end: `TestAccStackweaverAnsibleSchedule_upgradeCorrectsRoundedNumber`: provider 0.4.1 stores `{"extra_vars":{"big":9007199254740993}}` (the API holds a number); the current provider with `extra_vars = { big = "9007199254740993" }` plans an in-place update (`ExpectResourceAction` update, same id), the API then holds the string "9007199254740993", and a plan-only step is empty. The empty-plan case stays `TestAccStackweaverAnsibleSchedule_upgradeFromConfig` (R-19 F-05). `TestScheduleUpdateClearsObsoleteLaunchValues`: a `playbook_sync` schedule's version 0 state with `{"limit":"web"}` upgrades to `limit = "web"`; an update without launch values sends one PATCH of the same schedule with `config` `{}` and state has a null `limit`. The live 0.4.1 path is not reachable: Stackweaver now refuses a non-empty config for a type other than `job_template` on create and update (`scheduleLaunchOverrides`, `schedule_config.go:36-47` at `70610744d`), so provider 0.4.1 cannot write that state against it (R-16 F-03). `TestScheduleEmptyConfigNeedsNoUpdate`: a `playbook_sync` schedule's version 0 state with `{}` upgrades to four null launch values, and an update of the cron expression sends no `config`; `TestScheduleUpdateClearsObsoleteLaunchValues` covers the obsolete-values case (R-20 F-05). `TestAccStackweaverAnsibleSchedule_upgradeEmptyPlaybookSync`: provider 0.4.1 creates a `playbook_sync` schedule with `config = "{}"` (the API accepts it); the current provider with no launch values plans no change (`ExpectEmptyPlan`) and keeps the id (R-21 F-04). `TestScheduleRefreshWarnsOfLegacyConfigKeys`: a refresh of a schedule whose stored config holds `limit` `web` and the unmanaged keys `forks` and `verbosity` reads `limit` and returns one warning naming `forks, verbosity`, that Stackweaver refuses to launch it and to remove them. The current API refuses new legacy keys, so the case is a read-path unit test (R-28 F-02). `TestScheduleRefreshWarnsOfMistypedLaunchValues`: a stored `{"limit":42,"tags":"nightly"}` reads `tags` `nightly` and `limit` unset (prior state held `web`), with one warning naming `limit` (R-29 F-02). The same refusal covers a replacement after an import of such a schedule (R-30 F-02). |
| AC-07 | Unit test: the create document carries `inventory-id` and no other target key; update carries neither type nor target; `TestScheduleInventorySyncTargetRule` refuses an `inventory_sync` configuration with any other target with the API's sentence "an inventory_sync schedule takes only inventory-id" (must pass: that sentence with the remedy appended; must fail: the same sentence with `inventory_id`). Acceptance `TestAccStackweaverAnsibleSchedule_inventorySyncTargetRule`: a plan of an `inventory_sync` schedule with `playbook_id` fails with that sentence. Acceptance `TestAccStackweaverAnsibleSchedule_inventorySync` against a slot running the #1112 API with a launcher, a VCS connection and the fixture repository (`STACKWEAVER_ACC_VCS_CONNECTION_ID`, `STACKWEAVER_ACC_VCS_REPOSITORY`, skipped with a message when unset, run when recording evidence): a VCS inventory on `ansible-examples/inventory/test.ini` syncs once, the schedule applies and reads `inventory_id`, a run-now through the API sets `last_work_item_id`, a changed `inventory_id` plans a replacement, a static inventory fails with "only a VCS inventory with a repository and path can be synced on a schedule". Unit test `TestScheduleRefreshMapsLastRunError`: a provider refresh against an `httptest` API whose schedule answers `last-run-error` and a `last-work-item` relationship stores both in `last_run_error` and `last_work_item_id` (removing the state mapping fails it). Unit test `TestScheduleRefreshClearsDeletedInventory`: a refresh whose API document omits `inventory-id` stores a null `inventory_id`. In `TestAccStackweaverAnsibleSchedule_inventorySync`, the target inventory is deleted through the API, a refresh reads no `inventory_id`, and configuring the eligible inventory `a` plans and applies the schedule's replacement (keeping the prior id on refresh fails this step). `TestScheduleRefreshMapsLastRunError` uses API-shaped documents: a run that requested a sync has `last-work-item` and no `last-run-error`; a run that requested no work has "the inventory was deleted" and no work item, and the refresh clears the stored work item. The live test runs the schedule on inventory `b` (a work item, no reason), then deletes `b`, runs it again through the API and refreshes: no `inventory_id`, `last_run_error` "the inventory was deleted", no `last_work_item_id`; the next plan replaces the schedule (D7), so a run through the API is the reachable path. A VCS inventory `noconn` with a repository and path but no connection is refused with "only a VCS inventory with a repository and path can be synced on a schedule". `TestRefusalsAtApplyBeforeAnyWrite` covers the target rule with a type only known at apply (R-12 F-02, F-03, F-05). `TestScheduleTargetRequired`: each type without its own target gets the API's sentence ("job-template-id is required for job_template schedules", "inventory-source-id ...", "playbook-id ...", "workflow-id ...", "inventory_id is required for inventory_sync schedules"); its own target passes; an unknown type or target is left to apply; create and update with a late mismatch are refused before any request. The live test switches the `inventory_sync` schedule to `job_template` keeping only `inventory_id`: the plan fails with that sentence, the schedule still answers 200 and the next plan is a no-op with the same id (R-15 F-01). `TestScheduleEmptyTargetIsMissing`: `inventory_source_id = ""` with type `inventory_source` gets "inventory-source-id is required for inventory_source schedules" at plan and at apply before any request, and does not count as the one set target; one target plus an empty one passes; two targets fail. The replacement test's empty-target step fails at plan and the original still answers 200. The live test adds a schedule created with `upper(...)` of the inventory id: state keeps the uppercase spelling and a plan-only step is empty (bypassing `keepIDSpelling` leaves a non-empty refresh plan) (R-16 F-01, F-02). `TestScheduleRefreshClearsDeletedTargets`: a refresh with the job template, inventory source or playbook relationship absent stores null; present, it keeps the configured uppercase spelling. `TestAnsibleScheduleImportTarget` keeps a workflow target from state. `TestScheduleTargetCountAndEmptyForeignTarget` and `TestScheduleEmptyTargetNotReplaced`: two known targets with an unknown third fail; an inventory_sync schedule with `job_template_id = ""` passes; null and `""` are not a replacement. In the live tests, two known targets with an unknown `workflow_id` fail at plan and the original answers 200, and adding `job_template_id = ""` to the inventory_sync schedule is an in-place update keeping the id, then an empty plan (R-17 F-02, F-03, F-05). Before the `noconn` step, the original schedule answers 404: the replacement onto an ineligible inventory passed the plan and the default order destroyed it before the create was refused (R-18 F-02). `TestScheduleTargetSyntax`: "not-a-uuid" in each target gets "Invalid <key>" naming the argument; canonical, uppercase, braced, `urn:uuid:` and unhyphenated spellings, `""`, null and unknown pass; a create with a late malformed target is refused before any request. In `TestAccStackweaverAnsibleSchedule_replacementRefusal`, `inventory_source_id = "not-a-uuid"` fails at plan with "Invalid inventory-source-id" and the original still answers 200; on the previous code the replacement destroyed it (404). After the refused `create_before_destroy` replacement, the next plan's check `testAccExpectDeposedDelete` finds the deposed schedule's deletion (R-19 F-03, F-04). The missing-target case of AC-05 applies to every target type, `inventory_id` included, as D7 states (R-20 F-03). `TestScheduleOnlyMatchingTargetReplaces`: for a known type only its own target replaces; a foreign target unknown at plan does not; an unknown type keeps the per-target rule. `TestAccStackweaverAnsibleSchedule_lateEmptyForeignTarget`: an `inventory_source` schedule gains `job_template_id = terraform_data.shared.output` ("" at apply): the plan is an in-place update, the id is kept, and a plan-only step is empty; on the previous code the plan was delete and create (R-21 F-03). `TestScheduleOnlyMatchingTargetReplaces` now expects no replacement for an unknown own target, and `TestScheduleUnknownTargetRefused`: an existing schedule's own target unknown at plan is refused while state holds a target; a deleted (null) prior target, a foreign unknown target and an unknown type pass. The first full run failed `TestAccStackweaverAnsibleSchedule_inventorySync` at the step that recreates the deleted inventory `b` ("inventory_id must be known at plan"), which led to the deleted-target exception in `7fef8c6`. `TestAccStackweaverAnsibleSchedule_unknownOwnTarget`: a schedule disabled through the API, then `inventory_source_id = terraform_data.src.output` (the same source, unknown at plan) fails with "inventory_source_id must be known at plan"; the schedule answers 200 with the same id and status `disabled`, and the next plan is empty. On the previous code the plan was a replacement (R-27 F-01). `TestScheduleOnlyMatchingTargetReplaces` adds a null prior target with an unknown own target, which replaces. `TestAccStackweaverAnsibleSchedule_recreatedTarget`: the schedule's inventory source is deleted out of band; the unchanged configuration recreates it, the initial plan replaces the schedule (`ExpectResourceAction` replace), the new schedule targets the new source, and the next plan is empty. On the previous code the plan was an in-place update (R-28 F-01). In `TestAccStackweaverAnsibleSchedule_inventorySync`, after inventory `b` is deleted out of band, the refresh step's plan, with the configuration still naming `b`, fails with "wait for its first sync"; the schedule answers 200 under the same id with no `inventory-id` and `last-run-error` "the inventory was deleted" (read through the API, since the refusal now ends that step; the state mapping stays covered by `TestScheduleRefreshMapsLastRunError`). The next step moves the schedule to `a`, which recreates `b`, and waits for `b`'s first sync; then a replacement onto `b` succeeds (R-29 F-01). `TestScheduleUnknownTargetRefused` adds the `inventory_sync` case. A plan-only edit to `inventory_id = "not-a-uuid"` on the existing schedule fails with "Invalid inventory-id", and the next step finds the schedule under the same id (R-29 F-05). `TestScheduleImportRefusesWorkflow` and `TestAccStackweaverAnsibleSchedule_importWorkflowRefused`: an ID-only import of a workflow schedule created and disabled through the API fails with "Workflow schedules cannot be imported yet", and the schedule still answers 200, disabled; a refresh of a managed workflow schedule is not refused (R-29 F-03). `TestSchedulePlanRefusesMissingTarget`: a cleared `job_template_id` with a known configured id fails at plan naming the id while the target answers 404, and passes once it exists. `TestAccStackweaverAnsibleSchedule_staleTargetID`: a schedule names an inventory source by a literal id and has run once; the source is deleted out of band; with the configuration unchanged the plan fails with "Schedule target not found", twice, and between the plans the schedule answers 200 under the same id with its `last-run-at` (R-30 F-01). The cleared-target 404 case of `TestSchedulePlanRefusesMissingTarget` and `TestAccStackweaverAnsibleSchedule_staleTargetID` now proves an explicit clause of this criterion (R-31 F-03). `TestSchedulePlanRefusesIneligibleInventory`: a cleared `inventory_sync` schedule naming a VCS inventory with a connection but no `last-sync-at`, or one without a connection, fails at plan; one with a `last-sync-at` and a later failed sync passes. In `TestAccStackweaverAnsibleSchedule_inventorySync`, after inventory `b` is deleted, an apply naming the existing, never-synced inventory `noconn` fails with "not yet a valid target" (an apply, so its plan refreshes first), and the next step finds the schedule under the same id with its run record (R-31 F-02). |
| AC-08 | Unit tests with `httptest` (`internal/stackweaver/client_test.go`): a server answering the busy 409 twice then 200 sees three identical requests and the call succeeds (success once a retry is accepted); a 409 with the duplicate-name detail is returned after one request; a server answering busy every time sees six requests with waits of 1, 2, 4, 8 and 16 seconds (clock injected) and the error carries the busy detail (exhaustion); a cancelled context stops retries (cancellation). No acceptance step: the API answers busy only after a 10-second lock wait during a sync's apply, which a test cannot make deterministic `TestClientRetriesOnBusyCode`: a 409 with the `inventory-busy` code and reworded detail is retried and succeeds; a 409 with the old busy wording and no code fails after one request; exhausted retries keep the coded answer's detail (R-14 F-01). `TestSleepContextStopsOnCancel` cancels a one-hour production wait after 20 ms and requires `context.Canceled` within its two-second deadline. `TestClientCancelDuringBusyBackoff` wraps the production wait only to signal when the client enters it after the busy 409 (a one-second backoff), then cancels and requires `context.Canceled` within 500 ms and exactly one request; a wait that ignores cancellation fails both (R-13 F-04, R-14 F-06, R-15 F-04). |
| AC-09 | Unit tests with a request-capturing `httptest` server: a host update whose plan differs from state only in `description` sends an attributes object with only `description`, and the same for a group; a host update where the server's response carries a different `hostname` than the known planned value writes the planned `hostname` to state and returns no error; an unknown planned `variables` takes the response. Acceptance `TestAccStackweaverAnsibleHost_changedOnly`, with a configuration that leaves `hostname` out: a step that changes only the description has a custom check in `ConfigPlanChecks.PreApply`, which runs after the saved plan and before the apply, and changes the host's hostname through the API there; the apply succeeds, the API still reads the hostname the check set, and a `ConfigPlanChecks.PostApplyPostRefresh` check finds that hostname change in the plan's `resource_drift` while the plan stays empty Unit test `TestGroupParentRemovalRefused`: removing a set parent returns the refusal naming the alternatives; setting, keeping, changing or an unknown parent pass. Acceptance `TestAccStackweaverAnsibleGroup_parentRemovalRefused`: a child group under a parent; removing `parent_id` fails with "cannot detach a group from its parent in place", the next plan with the parent is empty, and the API still reads the parent (a removal that applied as a no-op fails this test on the non-empty refresh plan); `parent_id = ""` fails the same way. Unit test `TestGroupParentEmptyRefused`: the `parent_id` validator refuses `""` with the alternatives and accepts a group id. Unit test `TestGroupStateAfterUpdateKeepsPlan`: the state after an update keeps the planned description when the response carries another writer's, and takes the response for an unknown planned `variables`. Acceptance `TestAccStackweaverAnsibleGroup_changedOnly`: another writer changes the group's description between plan and apply; the name-only apply is accepted and the API keeps the other writer's description (storing the full response fails it with Terraform's inconsistent-result error). The two refusal steps are `PlanOnly` and match the refusal up to its two-apply advice (`TestGroupDetachRefusalPattern`); the next steps read the parent back from the API. Must pass: the provider's message, also wrapped over lines. Must fail: the first sentence alone; the earlier text advising `terraform apply -replace`. The same test then removes the child group's block and applies (the API answers 404 for it) and adds the block back without `parent_id` (the API reads a top-level group named `child`). `TestRefusalsAtApplyBeforeAnyWrite` covers a create with `parent_id` `""` and updates of an attached group to `""` and null, all only known at apply: the same refusal, no request (R-12 F-02). `TestAccStackweaverAnsibleGroup_replacementLateParent`: a group moved to another inventory with `parent_id` from `terraform_data` resolving to `""` is refused at apply, and the old group answers 404 (R-18 F-03). The test now starts from an attached group (`parent_id` set) with a host member and a child group: after the refusal the old group answers 404, the host answers 200 with no groups, the child group answers 200 with no parent, and the old group's parent answers 200 (R-19 F-02). `TestGroupReplacedSkipsParentRemoval` and `TestAccStackweaverAnsibleGroup_moveWithoutParent`: moving an attached group to another inventory with `parent_id` left out plans a replacement and applies as a top-level group there, then an empty plan; on the previous code the plan was refused with "cannot detach a group"; the in-place detach test is unchanged. `TestAccStackweaverAnsibleGroup_replacementCreateBeforeDestroy`: with `create_before_destroy`, the refused replacement leaves the old group with its host membership and its child's parent link; the next plan deletes the deposed group (`testAccExpectDeposedDelete`), and after that apply the old group answers 404, the host has no groups and the child no parent (R-20 F-02, F-04). `TestAnsibleHostAndGroupMovePlan` checks that moves for both resources read the destination once and fail at plan for VCS and constructed inventories. `TestAccStackweaverAnsibleGroup_refusedMove`: a move into a VCS inventory fails at plan with "Cannot move to this inventory", and the old group still answers 200. A move to static inventory `b` keeping the parent of `a` fails at create with "parent group not found", and the old group answers 404 (R-21 F-01). The same test checks that a move into a constructed inventory fails at plan with the same diagnostic and the old group still answers 200. A group renamed to `web-taken` and moved to `b`, which has a `web-taken` group, fails at create with `a group named "web-taken" already exists in this inventory` and the old group answers 404. A move to `b` under `b-parent` succeeds, state and the API read `b-parent` as the parent, and the next plan is empty (R-22 F-01, F-04). The host and group pages say a concurrent edit of an omitted attribute shows as refresh drift with a possibly empty plan, matching the `resource_drift` check of `TestAccStackweaverAnsibleHost_changedOnly` (R-22 F-05). `TestNameRefusedAtApply` covers a group name `""` at apply on create and update; `TestNameLengthCountsCodePoints` an empty group name at plan. `TestAccStackweaverAnsibleGroup_moveLinks`: a group with a host member and a child group; a move with `name = ""` fails at plan with "name must not be empty" and the group, the membership and the child's parent remain; the move to `b` with its name succeeds, the source group answers 404, the host has no groups, the child has no parent, and the new group has no hosts and no children (R-23 F-01, F-04). `TestNameLengthCountsCodePoints`: a group name of 255 "é" passes and 256 fail. `TestGroupApplyRefusalsR24`: a late overlength name on create, and a late `""` parent on a top-level group's update that also changes the description, are refused before any request. `TestGroupInventorySpelling`: a case-only `inventory_id` is not a move, and the state after an update keeps the configured spelling. `TestAccStackweaverAnsibleGroup_moveLinks` adds: a move with a 256-code-point name fails at plan and the group, the membership and the child link remain (on the previous code the apply destroyed the source); `inventory_id = upper(...)` of the same inventory keeps the group id and a plan-only step is empty; the successful move uses `parent_id = upper(b_parent.id)` and a plan-only step after it is empty (R-24 F-01, F-02, F-06). `TestGroupIDSyntax`: `not-a-uuid` fails at plan with "Invalid inventory ID" and "Invalid parent group ID"; lowercase and uppercase UUIDs pass; late malformed ids are refused before any request on create, and a late malformed parent on update. `TestGroupUpdateParentSpelling`: a spelling-only parent change sends no parent; another parent is sent (both failed first). `TestAccStackweaverAnsibleGroup_lateAndMalformedIDs`: with a host member and a child group, a malformed `inventory_id` and a malformed `parent_id` each fail at plan and the group and both links remain; a move to `b` with `name = terraform_data.name.output` (`""`) fails with "name must not be empty" after the source was destroyed (404, links gone) (R-25 F-01, F-02, F-03, F-04). `TestGroupUnknownInventoryRefused` and `TestAccStackweaverAnsibleGroup_lateAndMalformedIDs`: an existing group's `inventory_id = terraform_data.inv.output` (the same inventory, unknown at plan) now fails at plan with "inventory_id must be known at plan", and the group, its host membership and its child link remain; the R-25 destroy-before-create case is gone with the behaviour (R-26 F-01). `TestGroupDetachRefusalPattern` requires the detach message's warning against the group itself or a descendant (it failed on the old message). Reparenting under a descendant is not tested: Stackweaver accepts it and the refusal belongs there (Scope, #1332, R-26 F-03). |
| AC-10 | Written check: each attribute named in D1 to D7 appears in its `website/docs/r/` page and its `spec/resources/` file (`grep` per attribute); `spec/resources/stackweaver_ansible_host.md`, `stackweaver_ansible_group.md`, `website/docs/r/ansible_host.html.markdown` and `ansible_group.html.markdown` name the `inventory-busy` error code with the busy detail and state that updates send only changed attributes; the README compatibility section names the Stackweaver version that carries #1112 and #1165; the schedule's schema description, `website/docs/r/ansible_schedule.html.markdown` and `spec/resources/stackweaver_ansible_schedule.md` name `inventory_sync`, `inventory_source` and `playbook_sync` as the types whose runs fill `last_work_item_id`, and the spec no longer describes `status` as configurable `last_run_error` is described in the schema, the registry page and the spec as the reason an `inventory_sync` occurrence requested no work, empty for other types and needing Stackweaver 5.143.0. `TestScheduleExampleUsesSchema` checks that every argument of `examples/resources/stackweaver_ansible_schedule/resource.tf` is a schedule attribute (a `config` line fails it), and `terraform fmt -check` passes on the example. `TestScheduleSpecMatchesSchema`: every attribute in `spec/resources/stackweaver_ansible_schedule.md`'s schema table exists in the schema and is marked Required exactly when the schema requires it, every required schema attribute is listed, and the spec's first acceptance example names only schema arguments (the old spec's `organization_id`, required `timezone` and `enabled` each fail it). `spec/README.md` lists five schedule target types. The upgrade sections of the README, the registry page and the spec name the four empty `config` forms as exceptions to the non-object rule. The README's upgrade section and the job template, inventory source and inventory pages tell upgrading users to add run image, identity binding and sync timeout values already set through Stackweaver; the schedule spec's read contract lists the `inventory` relationship of type `ansible-inventories` (R-13 F-02, F-05). The inventory source page and spec state both refusal paths for `sync_timeout` ("at plan when the value is known, otherwise at apply before anything is written"); the host and group pages and specs name the `inventory-busy` code; the schedule page's "Replacing a schedule" section states the replacement boundary (R-14 F-01, F-02, F-05). The group page's "VCS and constructed inventories" paragraph and its `inventory_id` move guidance both say a move into either inventory type fails at plan (R-24 F-07). The group spec's wire contract names the request and response `type` `ansible-groups`, the `parent` relationship `type` `ansible-groups`, the `inventory` relationship `type` `ansible-inventories`, and the attribute keys `name`, `description`, `variables`, `created-at` and `updated-at`, checked against `internal/stackweaver/ansible_group.go` and the API's `GroupAttributes` and `GroupRelationships` (R-26 F-04). The host and group specs describe the request and response envelopes separately: hosts send `type` `ansible-hosts` with `name`, `description`, `hostname`, `port`, `variables` and `enabled` and no relationships, and answer `ansible-hosts` with those keys plus `created-at` and `updated-at` and the `inventory` (`ansible-inventories`) and `groups` (`ansible-groups`) relationships; groups send `ansible-groups` with `name`, `description`, `variables` and an optional `parent` (`ansible-groups`), and answer `ansible-groups` with `created-at` and `updated-at` and the `inventory`, `hosts`, `children` and `parent` relationships; checked against `internal/stackweaver/ansible_host.go`, `internal/stackweaver/ansible_group.go` and `HostAttributes`, `HostRelationships`, `GroupAttributes`, `GroupRelationships` at `70610744d` (R-27 F-03). |

## Tasks

- [x] T1 `internal/provider/acceptance_helpers_test.go` - the acceptance harness: a muxed factory under the provider name `stackweaver`, `TFE_HOSTNAME`/`TFE_TOKEN`/`STACKWEAVER_ACC_ORGANIZATION` reading, the skip-with-message helper for fixture variables, and `internal/stackweaver` fixture helpers that delete only what they create; `go vet ./internal/provider/` passes and `go test ./internal/provider/ -run TestAccStackweaver` without `TF_ACC` skips cleanly (AC-01, AC-02, AC-03, AC-04, AC-05, AC-06, AC-07, AC-09)
      Evidence: `go test ./internal/provider/ -run TestAccStackweaver -count=1 -v` at the T1 commit: the `stackweaver` factory starts and `TestAccStackweaverHarness` skips with "TF_ACC is not set"; task rungs build, unit and lint (`golangci-lint run --new-from-rev=origin/main`) exit 0. A test-first failure does not apply: the harness is test code with no behaviour under test.
- [x] T2 `internal/stackweaver/client_test.go` - failing tests for the busy retry: busy twice then 200 gives three identical requests and success; a duplicate-name 409 returns after one request; busy every time gives six requests with waits of 1, 2, 4, 8 and 16 seconds on an injected clock and the detail in the error; a cancelled context stops; they fail because `Client.do` does not retry (AC-08)
      Evidence: before T3, `go test ./internal/stackweaver/ -run TestClient -count=1` failed to build with "c.sleep undefined (type *Client has no field or method sleep)": the client had no retry. Committed together with T3 because a failing test alone fails the unit rung.
- [x] T3 `internal/stackweaver/client.go` - buffered-body retry of a 409 whose detail is exactly the busy sentence, with the D8 backoff and context cancellation; T2 passes (AC-08)
      Evidence: `go test ./internal/stackweaver/ -count=1` passes, including `TestClientRetriesBusyInventory` (three identical bodies, waits 1s and 2s), `TestClientDoesNotRetryOtherConflicts` (one request), `TestClientGivesUpAfterSixBusyAttempts` (six requests, waits 1, 2, 4, 8, 16 s, detail kept) and `TestClientStopsRetryingWhenContextEnds`; task rungs build, unit and lint exit 0.
      Superseded by T56: the retry now keys on the `inventory-busy` error code, not on the detail (R-14 F-01, R-15 F-02).
- [x] T4 `internal/stackweaver/ansible_job_template_test.go`, `internal/stackweaver/ansible_inventory_source_test.go`, `internal/provider/resource_stackweaver_ansible_job_template_test.go`, `internal/provider/resource_stackweaver_ansible_inventory_source_test.go` - failing unit tests on the create and update documents (both ids set, changed, `""` on clear; `sync_timeout` validator bounds) and the acceptance tests `TestAccStackweaverAnsibleJobTemplate_runSettings`, `TestAccStackweaverAnsibleInventorySource_runSettings` and `TestAccStackweaverAnsibleInventorySource_syncTimeout`; the unit tests fail because the attributes do not exist (AC-01, AC-02)
      Evidence: before T5, `go test ./internal/stackweaver/ -count=1` failed to build with "unknown field RunImageID in struct literal of type AnsibleInventorySourceCreateOptions" and "got.SyncTimeout undefined", and `go vet ./internal/provider/` failed with "undefined: levelRefForUpdate": the attributes did not exist. The client tests live in `internal/stackweaver/ansible_job_template_test.go` and `ansible_inventory_source_test.go`; the acceptance tests are written and skip without `TF_ACC` and their fixture variables; they run in T17. Committed with T5 because the failing tests alone fail the build rung.
- [x] T5 `internal/stackweaver/ansible_job_template.go`, `internal/stackweaver/ansible_inventory_source.go`, `internal/provider/resource_stackweaver_ansible_job_template.go`, `internal/provider/resource_stackweaver_ansible_inventory_source.go` - `run_image_id` and `identity_binding_id` (D1) and `sync_timeout` (D2); T4's unit tests pass (AC-01, AC-02)
      Evidence: `go test ./internal/stackweaver/ -count=1` passes (create sends both ids, unset ids omitted and null decoded as empty, update sends a new id and `""` to clear, inventory source `sync-timeout` 600 then 0); `go test ./internal/provider/ -run 'TestLevelRefForUpdate|TestInventorySourceSyncTimeoutSchema' -count=1` passes (set, first set, removed sends `""`, unset sends nothing; `sync_timeout` optional, computed, default 0, -1 and 86401 refused, 0 and 86400 accepted). The T5 commit `06ca4a0` was made with the lint rung failing (one errorlint finding in the acceptance test helper); the follow-up commit fixes it, and task rungs build, unit and lint exit 0 there.
- [x] T6 `internal/stackweaver/ansible_inventory_test.go`, `internal/provider/resource_stackweaver_ansible_inventory_test.go` - failing unit tests (VCS update with null sends the key as null; static create and update omit it; static with the attribute fails validation) and `TestAccStackweaverAnsibleInventory_identityBinding`; they fail because the attribute does not exist (AC-03)
      Evidence: before T7, `go vet ./internal/provider/ ./internal/stackweaver/` failed with "unknown field IdentityBindingID in struct literal of type AnsibleInventoryCreateOptions" and "undefined: inventoryIdentityConfigError": the attribute did not exist. `TestAccStackweaverAnsibleInventory_identityBinding` is written and skips without `TF_ACC`; it runs in T17. Committed with T7 because the failing tests alone fail the build rung.
- [x] T7 `internal/stackweaver/ansible_inventory.go`, `internal/provider/resource_stackweaver_ansible_inventory.go` - `identity_binding_id` sent only for VCS inventories, null on removal, plan error otherwise (D3); T6's unit tests pass (AC-03)
      Evidence: `go test ./internal/stackweaver/ -count=1` passes (create sends the binding, unset omits it and null decodes empty; update sets it, sends JSON null on clear, omits it otherwise); `go test ./internal/provider/ -run 'TestInventoryIdentity' -count=1` passes (vcs accepts it; static, dynamic and the default type refuse it with the API's rule; unknown values are not judged; update sends the value or null on vcs and nothing on static); task rungs build, unit and lint exit 0 at this commit.
- [x] T8 `internal/provider/resource_stackweaver_ansible_credential_test.go` - `TestAccStackweaverAnsibleCredential_registry` and a unit test that the `credential_type` description lists exactly the eight API types; the unit test fails because the description lists `scm` (AC-04)
      Evidence: before T9, `go test ./internal/provider/ -run TestCredentialTypeDescriptionMatchesAPI -count=1` failed: "documented types = [aws azure gcp machine-ssh scm ssh vault vmware], want [aws azure gcp machine-ssh registry ssh vault vmware]". `TestAccStackweaverAnsibleCredential_registry` (create, refresh, import by `<organization>/<id>`) is written and skips without `TF_ACC`; it runs in T17. Committed with T9 because the failing test alone fails the unit check.
- [x] T9 `internal/provider/resource_stackweaver_ansible_credential.go` - the accepted-type description (D4); T8's unit test passes (AC-04)
      Evidence: the same test passes with the description listing exactly the eight API types; task rungs build, unit and lint exit 0 at this commit.
- [x] T10 `internal/stackweaver/ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - failing unit tests for the launch values (no values sends `"config": {}`, values build the object, a playbook schedule with `limit` fails validation), the 0.4.1 state upgrader (values moved, unknown key fails naming the schedule) and the tracking attributes, plus `TestAccStackweaverAnsibleSchedule_launchValues` and `TestAccStackweaverAnsibleSchedule_upgradeFromConfig` (`TF_ACC_PROVIDER_NAMESPACE=vhco-pro`); they fail because `config` is still a string (AC-05, AC-06)
      Evidence: before T11, `go vet ./internal/stackweaver/ ./internal/provider/` failed with "s.LastWorkItemID undefined (type *AnsibleSchedule has no field or method LastWorkItemID)" and "undefined: scheduleLaunchValues": `config` was still a string and the tracking attributes did not exist. The unit tests live in `internal/stackweaver/ansible_schedule_test.go` and `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go`; `TestAccStackweaverAnsibleSchedule_launchValues` and `_upgradeFromConfig` are in `resource_stackweaver_ansible_schedule_test.go`, skip without `TF_ACC` and the VCS fixture, and run in T17. Committed with T11 because the failing tests alone fail the build rung.
- [x] T11 `internal/stackweaver/ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule.go` - typed `extra_vars`, `limit`, `tags`, `skip_tags` replacing `config`, update always sending the full object, schema version 1 with the state upgrader, computed `last_work_item_id` and `last_run_error` (D5, D6); T10's unit tests pass (AC-05, AC-06)
      Evidence: `go test ./internal/stackweaver/ -count=1` passes (an empty config is sent as `"config":{}`, a nil one omitted; `last-work-item` and `last-run-error` decode); `go test ./internal/provider/ -run 'TestSchedule|TestAnsibleSchedule' -count=1` passes (no launch values build an empty object, values build the expected object, a stored config reads back with non-string extra_vars as JSON text, launch values on a playbook_sync schedule are refused, the version 0 upgrader moves `limit` and `extra_vars` and fails naming the schedule on an unknown key or unparseable string); task rungs build, unit and lint exit 0 at this commit.
- [x] T12 `internal/stackweaver/ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - failing unit tests for `inventory_sync` (the create document carries `inventory-id` and no other target key; update carries neither type nor target) and `TestAccStackweaverAnsibleSchedule_inventorySync` against the #1112 API; they fail because the type and `inventory_id` do not exist (AC-07)
      Evidence: before T13, `go vet ./internal/stackweaver/` failed with "unknown field InventoryID in struct literal of type AnsibleScheduleCreateOptions" and `go test ./internal/provider/ -run TestScheduleInventoryIDIsForceNewTarget` failed with "inventory_id is missing". `TestAccStackweaverAnsibleSchedule_inventorySync` (inventories synced first, run-now, refresh reads `last_work_item_id`, changed inventory plans a replacement, a static inventory fails with the API's sentence) is written and skips without `TF_ACC` and the VCS fixture; it runs in T17 against the #1112 API. Committed with T13 because the failing tests alone fail the build rung.
- [x] T13 `internal/stackweaver/ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule.go` - `inventory_sync` type, ForceNew `inventory_id` in the exactly-one-of target set, read from `inventory-id` (D7); T12's unit tests pass (AC-07)
      Evidence: `go test ./internal/stackweaver/ -count=1` passes (`TestAnsibleScheduleInventorySync`: the create document is exactly name, schedule-type, inventory-id, cron-expression and timezone with no other target key; the update carries no type or target; `inventory-id` decodes); `go test ./internal/provider/ -run TestSchedule -count=1` passes; task rungs build, unit and lint exit 0 at this commit.
- [x] T14 `internal/stackweaver/ansible_host_test.go`, `internal/stackweaver/ansible_group_test.go`, `internal/provider/resource_stackweaver_ansible_host_test.go` - failing unit tests (a description-only update sends only `description` for a host and a group; a response with a different `hostname` keeps the planned value without error; an unknown planned `variables` takes the response) and `TestAccStackweaverAnsibleHost_changedOnly` with its `PreApply` hostname change and `PostApplyPostRefresh` drift check; they fail because updates send every attribute (AC-09)
      Evidence: before T15, `go vet ./internal/provider/` failed with "undefined: hostUpdateOptions": updates sent every attribute. The client tests `TestHostUpdateSendsOnlyGivenAttributes` and `TestGroupUpdateSendsOnlyGivenAttributes` pass on the unchanged client (it already omits nil attributes) and stay as regression guards. `TestAccStackweaverAnsibleHost_changedOnly` (hostname changed through the API in a `PreApply` check, drift found in a `PostApplyPostRefresh` check, API keeps the other writer's hostname) is written and skips without `TF_ACC`; it runs in T17. Committed with T15 because the failing tests alone fail the build rung.
- [x] T15 `internal/provider/resource_stackweaver_ansible_host.go`, `internal/provider/resource_stackweaver_ansible_group.go` - changed-only updates and the D9 state rule; T14's unit tests pass (AC-09)
      Evidence: `go test ./internal/provider/ -run 'TestHost|TestGroup' -count=1` passes: a description-only plan sends only `description` for a host and a group, an unknown planned `variables` is not sent, a removed group parent is sent as `""`, and the state after an update keeps the planned `hostname` when the response carries another, takes `updated_at` and planned-unknown `variables` from the response; task rungs build, unit and lint exit 0 at this commit.
- [x] T16 `website/docs/r/ansible_job_template.html.markdown`, `website/docs/r/ansible_inventory_source.html.markdown`, `website/docs/r/ansible_inventory.html.markdown`, `website/docs/r/ansible_credential.html.markdown`, `website/docs/r/ansible_schedule.html.markdown`, `website/docs/r/ansible_host.html.markdown`, `website/docs/r/ansible_group.html.markdown`, the seven `spec/resources/stackweaver_ansible_*.md` files, `README.md` - every attribute of D1 to D7, the busy retry and changed-only updates on host and group, the upgrade note for `config`, and the minimum Stackweaver version carrying #1112 and #1165; the AC-10 `grep` checks pass (AC-10)
      Evidence: the rest of T16's docs landed before R-5, which found every D1 to D7 attribute and the host and group sentences in place; `b2e0e7d` adds the README paragraph naming Stackweaver 5.143.0 (merged #1112 as `bbe361db5`, tag 5.143.0, synced to stackweaver-api 0.17.153; #1165 is `6f96951fe`, tag 5.142.4). `grep -n '5.143.0' README.md` finds line 73; R-6 returned AC-10 met.
- [x] T17 acceptance run - every `TestAccStackweaverAnsible*` test above on a slot running the #1112 and #1165 API behind a TLS terminator, with the VCS fixture set; all pass, and the command, Stackweaver commit and result are recorded under each criterion (AC-01, AC-02, AC-03, AC-04, AC-05, AC-06, AC-07, AC-08, AC-09)
      Evidence: `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `d198fa8` against slot 11 (Stackweaver `f55ab24b2`, TLS terminator on localhost:9411, slot launchers, VCS fixture) on 2026-12-09: 10 passed, 0 failed, 0 skipped; recorded under AC-01 to AC-09. The first full run on 2026-12-09 failed five tests on test defects (missing provider organization block, Terraform's wrapped error text, a fixed name left by a failed destroy, a has-password check before refresh), fixed in `debbe2d`, `6831e73` and `d198fa8`; the API's create response reporting has-* flags false is Stackweaver #1287.
- [x] T18 `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule.go` - the API's inventory_sync target rule at plan (D7): failing `TestScheduleInventorySyncTargetRule` and `TestAccStackweaverAnsibleSchedule_inventorySyncTargetRule`, then the `ValidateConfig` check that passes them (AC-07)
      Evidence: `TestScheduleInventorySyncTargetRule` failed to build before the check existed (undefined `scheduleTargets` and `scheduleInventorySyncTargetError`), then passed after `669a3d8` added the `ValidateConfig` check; `TestAccStackweaverAnsibleSchedule_inventorySyncTargetRule` passed in the completion run below (a plan of `type = "inventory_sync"` with `playbook_id` fails with "an inventory_sync schedule takes only inventory_id"). The rule matches Stackweaver `core/services/ansible/scheduler.go` `inventoryTargetOnly` at `70610744d`. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
      Evidence (completion, 2026-12-13): `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -json` at `b2e0e7d` (provider main merged) against worktree slot 4 built from Stackweaver main `70610744d`, which contains `bbe361db5` (#1112, release 5.143.0, API image 0.17.153) and #1165, behind a TLS terminator with the slot's launchers and the VCS fixture: 30 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, a released platform test from main that needs mirror variables). Every `TestAccStackweaverAnsible*` test passed, including `_inventorySync` and `_inventorySyncTargetRule`.
- [x] T19 `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go`, `internal/provider/resource_stackweaver_ansible_schedule.go` - R-6 F-01: failing `TestScheduleUpdateConfig` (unchanged launch values send no config, a changed value sends the full object, removing the last sends `{}`), and `TestAccStackweaverAnsibleSchedule_unrelatedUpdateKeepsValues`, then `scheduleUpdateConfig` in `Update` that passes them (D5, AC-05)
      Evidence: `TestScheduleUpdateConfig` failed to build before the helper existed, then passed after `c0f2d97`. `TestAccStackweaverAnsibleSchedule_unrelatedUpdateKeepsValues` on slot 4 (Stackweaver `70610744d`) failed with the old update (`config = {"extra_vars":{"retries":"3"}}`, want the number 3), then passed with the fix, as did `_launchValues` and `_upgradeFromConfig`. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T20 `internal/provider/resource_stackweaver_ansible_schedule.go`, its two test files, `spec/resources/stackweaver_ansible_schedule.md` - R-7 F-04: the inventory_sync refusal opens with the API's exact sentence "an inventory_sync schedule takes only inventory-id" and names the Terraform arguments after it (D7, AC-07)
      Evidence: `TestScheduleInventorySyncTargetRule` failed once its expected sentence named `inventory-id`, then passed after `8b90d3f`; `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -v` on slot 4 (Stackweaver main `70610744d`) on 2026-12-13 passed all 14 tests, including `_inventorySyncTargetRule` with the regex on `inventory-id`.
- [x] T21 `internal/provider/stackweaver_level_reference.go`, `internal/provider/stackweaver_level_reference_test.go`, the job template, inventory source and inventory resources, their spec files and registry pages - R-7 F-05: an explicit `""` run image or identity binding fails at plan, saying to remove the argument to inherit (D1, D3, AC-01, AC-03)
      Evidence: `TestLevelReferenceRefusesEmpty` failed on all five attributes before the validator, then passed after `d4be06f`; `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -v` on slot 4 (Stackweaver main `70610744d`) on 2026-12-13 passed all 14 tests, including the three run settings tests.
- [x] T22 `internal/provider/resource_stackweaver_ansible_group.go`, `internal/provider/resource_stackweaver_ansible_group_test.go`, `spec/resources/stackweaver_ansible_group.md`, `website/docs/r/ansible_group.html.markdown` - R-7 F-01: removing an existing `parent_id` fails at plan with the alternatives (D9, Scope, AC-09)
      Evidence: `TestGroupParentRemovalRefused` failed to build before `groupParentRemovalError` existed, then passed after `386d6e2`. `TestAccStackweaverAnsibleGroup_parentRemovalRefused` failed with the plan check disabled ("After applying this test step, the refresh plan was not empty": the removal applied as a no-op and the parent came back), then passed with it; `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -v` on slot 4 (Stackweaver main `70610744d`) on 2026-12-13 passed all 14 tests.
- [x] T23 `internal/provider/resource_stackweaver_ansible_schedule_read_test.go` - R-7 F-07: a provider refresh stores the API's `last-run-error` and last work item (D6, AC-07)
      Evidence: `TestScheduleRefreshMapsLastRunError` passes at `3de4bcd`; with the state mapping of `last_run_error` replaced by null it fails (`last_run_error = ""`), so it guards the mapping.
- [x] T24 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `spec/resources/stackweaver_ansible_schedule.md`, `website/docs/r/ansible_schedule.html.markdown` - R-7 F-03: the per-key merge of schedule `extra_vars` over the template's, in the schema, spec and registry page, proven on a launched job (D5, AC-05)
      Evidence: `f445c89`. `TestAccStackweaverAnsibleSchedule_extraVarsMerge` passed on slot 4: the launched job's `extra-vars` held the schedule's `tf_acc_over` and the template's `tf_acc_keep`, then both template values once the schedule dropped `extra_vars`. With the first step expecting the template's `tf_acc_over` it fails ("extra var tf_acc_over = schedule"), so it reads real values. It documents API behaviour, so it could not fail before a provider change; the descriptions it backs changed in the same commit.
- [x] T25 this document - R-7 F-08 and F-09: AC-08 and the goal state the retry budget, success once a retry is accepted, the busy detail on exhaustion, the stop on cancellation and the immediate return of other conflicts; the owner summary names Stackweaver 5.143.0, separates earlier runs from this revision's checks and explains the configuration rewrite and state upgrade; OQ-1 records R-7 F-02 for the owner (AC-08)
      Evidence: `6cb5f1a`, `d695617` and this commit; `vh-adlc lint` passes. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues, after wrapping three test errors with `%w`) pass.
- [x] T26 `internal/provider/resource_stackweaver_ansible_schedule_read_test.go`, `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-8 F-01: failing `TestScheduleRefreshClearsDeletedInventory`, then a refresh that reads `inventory_id`, and the deleted target steps in `TestAccStackweaverAnsibleSchedule_inventorySync` (D7, AC-07)
      Evidence: `TestScheduleRefreshClearsDeletedInventory` failed ("inventory_id = \"inv-1\" after the inventory was deleted, want null"), then passed after `47f0e64`. `TestAccStackweaverAnsibleSchedule_inventorySync` passed on slot 4 (Stackweaver `70610744d`) with the out-of-band delete, the refresh reading no `inventory_id` and the replacement onto inventory `a`; with the refresh line disabled it failed.
- [x] T27 `internal/provider/resource_stackweaver_ansible_group.go`, `internal/provider/resource_stackweaver_ansible_group_test.go` - R-8 F-05 and F-11: failing `TestGroupParentEmptyRefused` and the `""` case of `TestGroupParentRemovalRefused`, then the `parent_id` validator and `""` counted as a removal; `TestGroupStateAfterUpdateKeepsPlan` and `TestAccStackweaverAnsibleGroup_changedOnly` (D9, AC-09)
      Evidence: both parent tests failed before `24277fa` (no refusal for `""`) and pass after it; `TestAccStackweaverAnsibleGroup_parentRemovalRefused` passed on slot 4 with the `parent_id = ""` step. `917c921`: with `groupStateAfterUpdate` temporarily returning the full response, `TestGroupStateAfterUpdateKeepsPlan` failed and `TestAccStackweaverAnsibleGroup_changedOnly` failed with "Provider produced inconsistent result after apply"; restored, both pass and the API keeps the other writer's description.
- [x] T28 `internal/provider/resource_stackweaver_ansible_inventory.go`, `internal/provider/resource_stackweaver_ansible_inventory_test.go`, `spec/resources/stackweaver_ansible_inventory.md` - R-8 F-08: failing `TestInventoryIdentityRuleSentence`, then the API's exact sentence followed by the Terraform remedy, and the acceptance regex on the API sentence (D3, AC-03)
      Evidence: `TestInventoryIdentityRuleSentence` failed (the refusal opened with `identity_binding_id`), then passed after `c481142`; `TestAccStackweaverAnsibleInventory_identityBinding` passed on slot 4 with the API sentence regex.
- [x] T29 `internal/provider/resource_stackweaver_ansible_schedule.go`, `website/docs/r/ansible_schedule.html.markdown`, `spec/resources/stackweaver_ansible_schedule.md`, this document - R-8 F-03, F-09 and F-10: `last_work_item_id` described for the run types that fill it, the spec's `status` read only, Q1 in the required format, and the level reference files in `covers` (D6, AC-10)
      Evidence: `94f3ea4` and `fa4dfbf`; `vh-adlc gate planned` lists "Open Questions holds 1 unanswered question(s)"; the AC-10 checks find `inventory_source` and `playbook_sync` in the schema description, the registry page and the spec, and no configurable `status` in the spec.
- [x] T30 `internal/stackweaver/ansible_schedule_test.go`, `internal/stackweaver/ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go`, `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - D10: failing client and provider tests for the actions and the read mapping, then `Enable`, `Disable` and the `enabled` argument, and `TestAccStackweaverAnsibleSchedule_enabled` (none since the cut; D-06)
      Evidence: `TestAnsibleScheduleEnableDisable` failed to build ("NewAnsibleSchedulesService(c).Enable undefined") and the provider tests failed to build ("unknown field Enabled in struct literal"), then passed after `18b901c`. `TestAccStackweaverAnsibleSchedule_enabled` passed on slot 4 (Stackweaver `70610744d`), the API reading `disabled`, `enabled`, `disabled`. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
      Superseded: the owner cut the `enabled` argument on 2026-12-13 (D-06); `e607e74` removes this work and its tests, and the history stays in Git.
- [x] T31 `website/docs/r/ansible_schedule.html.markdown`, `spec/resources/stackweaver_ansible_schedule.md`, this document - D10 in the registry page, the spec file, Scope, Design, the enablement criterion and its Test Plan row, the owner summary, and Open Questions back to none (none since the cut; D-06)
      Evidence: the docs commit after `18b901c` and this document; `grep -n 'enabled'` finds the argument in the registry page and the spec; `vh-adlc lint` passes and `vh-adlc gate planned` no longer reports an open question.
      Superseded: the owner cut the `enabled` argument on 2026-12-13 (D-06); `e607e74` removes this work and its tests, and the history stays in Git.
- [x] T32 completion acceptance for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `18b901c`: 16 passed, 0 failed, 0 skipped. Criteria stay unticked until the revised baseline is accepted.
      Superseded as evidence: this run included the `enabled` tests the cut removed; T45 is the run for this revision.
- [x] T33 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-9 F-01, F-02, F-04, F-05: failing unit tests for the delete after a refused disable, toggle-only updates, a refused action after a PATCH and no plan modifier on `enabled`; then the create rollback, the PATCH only for PATCH fields and `enabled` without `UseStateForUnknown`; acceptance `_externalDisableKept` and `_enableRefused` (none since the cut; D-06)
      Evidence (pre-acceptance): `TestScheduleCreateDisableRefusedDeletes`, `TestScheduleUpdateToggleOnly`, `TestScheduleUpdateFieldAndToggle` and `TestScheduleEnabledPlanModifiers` failed before `1c2f1b5` and pass after it (tests in `16c82d3`). On slot 4 (Stackweaver `70610744d`), `TestAccStackweaverAnsibleSchedule_externalDisableKept` failed with "Provider produced inconsistent result after apply" with `UseStateForUnknown` restored and passes without it; `TestAccStackweaverAnsibleSchedule_enableRefused` passes with the sentence "only a VCS inventory with a repository and path can be synced on a schedule" and an empty plan for the kept state.
      Superseded: the owner cut the `enabled` argument on 2026-12-13 (D-06); `e607e74` removes this work and its tests, and the history stays in Git.
- [x] T34 `internal/provider/resource_stackweaver_ansible_inventory_test.go` - R-9 F-06: the identity binding refusal step `PlanOnly` with the full sentence and remedy, and `TestInventoryIdentityRefusalPattern` with must-pass and must-fail examples (AC-03)
      Evidence (pre-acceptance): `514be1d`; `TestInventoryIdentityRefusalPattern` and `TestAccStackweaverAnsibleInventory_identityBinding` pass on slot 4.
- [x] T35 `website/docs/r/ansible_credential.html.markdown`, `spec/resources/stackweaver_ansible_credential.md`, `website/docs/r/ansible_schedule.html.markdown`, `spec/resources/stackweaver_ansible_schedule.md`, this document - R-9 F-01, F-03, F-07, F-08: the credential secret's two copies, the schedule create rollback and #1324, the Scope limit, AC-06 and enablement criterion wording, the Test Plan rows, the status and the owner summary (AC-04, AC-06, AC-10)
      Evidence: `58ebd5f`, `2ca4284` and this document; `vh-adlc lint` passes.
      Partly superseded: its schedule `enabled` docs were removed with the cut (D-06); the credential docs and AC-06 wording stay.
- [x] T36 pre-acceptance run - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `2ca4284`: 18 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
      Superseded as evidence: this run included the `enabled` tests the cut removed; T45 is the run for this revision.
- [x] T37 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-10 F-01, F-03, F-05: failing unit tests for an unknown description in a toggle, the cleanup after a cancelled apply and an unconfirmed cleanup, and an outside enable before a configured disabled apply; then unknown values as no change, `UseStateForUnknown` on `description`, a bounded detached cleanup context and reconciliation with the reported status; acceptance `_externalEnableReconciled` (D5, AC-05)
      Evidence (pre-acceptance): `TestScheduleToggleKeepsUnknownDescription` (a PATCH before the action), `TestScheduleUpdateReconcilesExternalEnable` (no disable after the PATCH), `TestScheduleCreateCancelledCleansUp` (no delete after the cancel) and `TestScheduleCreateUnconfirmedCleanup` (no "could not be confirmed") failed, then pass after `aef0ac7`; `TestAccStackweaverAnsibleSchedule_externalEnableReconciled` passes on slot 4.
      Partly superseded: the cleanup and reconciliation work left with the `enabled` argument (D-06); the rule that an update never sends an unknown value stays, proven by `TestScheduleUpdateKeepsUnconfiguredDescription` (T42).
- [x] T38 `internal/provider/resource_stackweaver_ansible_group.go`, `internal/provider/resource_stackweaver_ansible_group_test.go`, `website/docs/r/ansible_group.html.markdown`, `spec/resources/stackweaver_ansible_group.md` - R-10 F-04 and F-08: the two-apply detach procedure in the refusal and the docs, exercised in `TestAccStackweaverAnsibleGroup_parentRemovalRefused`, and its refusal steps `PlanOnly` with `TestGroupDetachRefusalPattern` (D9, AC-09)
      Evidence (pre-acceptance): `3a64261`, `a00a49b`, `8bc72bc`; on slot 4 the test refuses both removals at plan, reads the parent back, then removing the child block deletes it (404) and adding it back without `parent_id` creates a top-level group named `child`.
- [x] T39 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go` - R-10 F-02 and F-08: `TestScheduleConfigUpgradeV0ValueTypes` pins the converted and rejected value types, and the launch value refusal step is `PlanOnly` with `TestScheduleLaunchRefusalPattern` (AC-05, AC-06)
      Evidence (pre-acceptance): `a00a49b`; both unit tests pass and pin the existing conversion, so they could not fail first; `TestAccStackweaverAnsibleSchedule_launchValues` passes on slot 4 with the plan-only step.
- [x] T40 `internal/provider/resource_stackweaver_ansible_credential.go`, `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go`, `examples/resources/stackweaver_ansible_schedule/resource.tf`, `website/docs/r/ansible_credential.html.markdown`, `website/docs/r/ansible_schedule.html.markdown`, `spec/resources/stackweaver_ansible_credential.md`, `spec/resources/stackweaver_ansible_schedule.md`, this document - R-10 F-06, F-07, F-09: `password` described as a sensitive attribute kept in state and served to authorized launchers for registry pulls, `last_run_error` limited to inventory sync occurrences on the #1112 API, the compatibility statement, and the schedule example in `covers` and checked by `TestScheduleExampleUsesSchema` and `terraform fmt -check` (AC-04, AC-10)
      Evidence (pre-acceptance): `e6d77ad`, `edceb14`, `ca93b60`; `TestScheduleExampleUsesSchema` fails when a `config` line is added to the example and passes on the example as committed; `terraform fmt -check examples/resources/stackweaver_ansible_schedule/` passes; `grep -n 'write-only'` finds no `password` entry calling it write-only.
- [x] T41 pre-acceptance run - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `8bc72bc`: 19 passed, 0 failed, 0 skipped. `2b7c659` then changes only error wrapping and a guard in two tests; `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at it.
      Superseded as evidence: this run included the `enabled` tests the cut removed; T45 is the run for this revision.
- [x] T42 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/stackweaver/ansible_schedule.go`, `internal/stackweaver/ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_update_test.go` - the owner cut: the `enabled` argument, its reconciliation, the client's enable and disable calls and their tests removed, `status` read only, `UseStateForUnknown` dropped from `description` (it served only toggle-only updates), and the rule that an update never sends an unknown value kept with `TestScheduleUpdateKeepsUnconfiguredDescription` (D5, AC-05)
      Evidence (pre-acceptance): `e607e74`; `TestScheduleUpdateKeepsUnconfiguredDescription` fails when the unknown description is sent as `""` ("the PATCH sent description , want it left out") and passes as committed; `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass.
- [x] T43 `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go` - R-11 F-06 and F-07: `TestScheduleConfigUpgradeV0EmptyForms` (omitted, blank, `null` and `{}` separately, and the malformed forms) and `TestScheduleStateUpgraderCarriesLaunchValues` through the registered upgrader before refresh (D5, AC-06)
      Evidence (pre-acceptance): `5efffee`; with the upgrader's `skip_tags` mapping replaced by null, `TestScheduleStateUpgraderCarriesLaunchValues` failed ("skip_tags = \"\", want \"slow\""), and passes restored; the empty-form test pins existing behaviour, so it could not fail first.
- [x] T44 `README.md`, `website/docs/r/ansible_schedule.html.markdown`, `spec/resources/stackweaver_ansible_schedule.md`, this document - R-11 F-05 and F-06 and the cut: D4 limits the no-readback statement to credential CRUD responses and cites the launcher pull-credential route; D5, AC-06, the README upgrade section, the spec and the registry page state which legacy forms upgrade, how values convert and which fail; `enabled`, D10, the enablement criterion and its Scope entries removed; D-06 added (AC-04, AC-06, AC-10)
      Evidence: `f5cdab3` and this document; `grep -n 'enabled'` finds no argument in the schedule page or spec; `vh-adlc lint` passes.
- [x] T45 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `f5cdab3`: 15 passed, 0 failed, 0 skipped.
- [x] T46 `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/stackweaver_level_reference.go`, the job template, inventory source, inventory, schedule and group resources, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-12 F-02 and F-04: failing `TestRefusalsAtApplyBeforeAnyWrite`, then every plan-time refusal repeated in Create and Update before any request; the launch value refusal opens with the API's sentence and adds the remedy; acceptance `_refusedAtApply` (D1, D3, D5, D7, D9; AC-01, AC-03, AC-05, AC-07, AC-09)
      Evidence (pre-acceptance): `TestRefusalsAtApplyBeforeAnyWrite` failed in every case (a request sent, or an organization or inventory error first), then passed after `017ed86`; `TestAccStackweaverAnsibleSchedule_refusedAtApply` passes on slot 4 (tests in `825cb17`).
- [x] T47 `internal/provider/resource_stackweaver_ansible_schedule_read_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule.go` - R-12 F-03 and F-05: API-shaped refresh fixtures for a run that requested a sync and one that requested no work; the live run after the target's deletion; the `noconn` refusal; the `inventory_id` description naming the connection (D6, D7, AC-07)
      Evidence (pre-acceptance): `7202fe3` and `d236066`; `TestAccStackweaverAnsibleSchedule_inventorySync` passes on slot 4 with the run reason "the inventory was deleted", no work item after the second run, and the `noconn` refusal. The fixtures pin existing mapping, so they could not fail first.
- [x] T48 `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go`, `spec/resources/stackweaver_ansible_schedule.md`, `spec/README.md` - R-12 F-06: `TestScheduleSpecMatchesSchema`, the spec without `organization_id`, `timezone` optional, the first example fixed, five target types in the index (AC-10)
      Evidence: `TestScheduleSpecMatchesSchema` fails on the spec of `1912c5e` (organization_id, required timezone, enabled, the example) and passes on `612afd4`.
- [x] T49 `README.md`, `website/docs/r/ansible_schedule.html.markdown`, the job template, inventory source, inventory and group registry pages, `spec/resources/stackweaver_ansible_schedule.md`, this document - R-12 F-01 to F-04: the four empty forms as exceptions in the upgrade texts, the apply-time refusals stated, the connection rule, the API's launch sentence; the schedule page's target and launch value paragraphs and Attributes Reference heading restored after the enabled removal dropped them (AC-05, AC-06, AC-07, AC-10)
      Evidence: `612afd4` and this document; `vh-adlc lint` passes.
- [x] T50 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `12c13ad`: 16 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T51 `internal/provider/resource_stackweaver_ansible_inventory_source.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_inventory_source_test.go` - R-13 F-01: failing `TestSyncTimeoutRefusedAtPlan` and the sync timeout case of `TestRefusalsAtApplyBeforeAnyWrite`, then a validator and an apply-time check with the API's sentence; plan-only and late-value acceptance steps (D2, AC-02)
      Evidence (pre-acceptance): both unit tests failed before the change and pass after it; `TestAccStackweaverAnsibleInventorySource_syncTimeout` passes on slot 4 with the plan-time and apply-time refusals and the API still reading 0.
- [x] T52 `internal/provider/resource_stackweaver_ansible_inventory_source_test.go`, `README.md`, the job template, inventory source and inventory registry pages - R-13 F-02: the upgrade guidance, proven with provider 0.4.1 (AC-02, AC-10)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleInventorySource_upgradeKeepsAPISettings` passes on slot 4; `e3261c6` adds the guidance. Provider 0.5.0 and 0.5.1 are tagged but not in the Terraform Registry (its versions endpoint lists 0.1.0 to 0.4.1), so the test uses 0.4.1, which also lacks the three arguments.
- [x] T53 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `internal/stackweaver/client_test.go` - R-13 F-03 and F-04: the partial removal step, and the production wait's cancellation through `sleepContext` and the client (AC-05, AC-08)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleSchedule_launchValues` passes with the partial removal; with `sleepContext` changed to ignore the context, `TestSleepContextStopsOnCancel` took 3 s and `TestClientCancelDuringBusyBackoff` 1 s and both failed, and both pass restored.
- [x] T54 `spec/resources/stackweaver_ansible_schedule.md`, this document - R-13 F-05 and F-06: the `inventory` relationship in the read contract, and `stackweaver_apply_refusals_test.go` and `spec/README.md` in `covers` (AC-10)
      Evidence: `e3261c6` and this document; `vh-adlc lint` passes.
- [x] T55 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `e3261c6`: 17 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T56 `internal/stackweaver/client.go`, `internal/stackweaver/client_test.go`, host and group specs and registry pages - R-14 F-01 and F-06: the busy retry keys on the `inventory-busy` code; the cancellation tests cancel inside the real backoff with their own deadlines (D8, AC-08)
      Evidence (pre-acceptance): `TestClientRetriesOnBusyCode` failed to build before `APIError.Code` existed, then passed after the retry change; with `sleepContext` ignoring the context, the reworked tests failed (2 s deadline hit; 902 ms after the cancel) and pass restored.
- [x] T57 `internal/stackweaver/ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule.go`, schedule read and launch tests - R-14 F-04: `json.Number` decoding on read and upgrade, trailing data refused (D5, AC-06)
      Evidence (pre-acceptance): both precision tests failed ("9007199254740992") before the change and pass after it.
- [x] T58 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `website/docs/r/ansible_schedule.html.markdown` - R-14 F-02 and F-03: unknown launch values judged at apply; the replacement boundary stated and proven (D5, AC-05)
      Evidence (pre-acceptance): `TestScheduleLaunchValueUnknownAtPlan` failed (an unknown limit refused at plan) and passes after the change; `TestAccStackweaverAnsibleSchedule_replacementRefusal` passes on slot 4 as the AC-05 row describes.
- [x] T59 `website/docs/r/ansible_inventory_source.html.markdown`, `spec/resources/stackweaver_ansible_inventory_source.md` - R-14 F-05: both `sync_timeout` refusal paths stated (AC-10)
      Evidence: `0846ab0`; `vh-adlc lint` passes.
- [x] T60 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `0846ab0`: 18 passed, 0 failed, 0 skipped. `d135ed2` then changes only how one test formats an error; `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at it.
- [x] T61 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, the schedule page and spec - R-15 F-01: failing `TestScheduleTargetRequired`, then the type's own target required with the API's sentence at plan and at apply; the live type switch step (D7, AC-07)
      Evidence (pre-acceptance): `TestScheduleTargetRequired` failed to build before `scheduleTargetRequiredError` existed, then passed after `45d10e9`; `TestAccStackweaverAnsibleSchedule_inventorySync` passes on slot 4 with the refused switch and the schedule unchanged.
- [x] T62 this document - R-15 F-02: HTTP 409 with code `inventory-busy` in Scope, Context, Compatibility, D8 and the AC-08 and AC-10 rows; T3 marked superseded by T56 (AC-08, AC-10)
      Evidence: `vh-adlc lint` passes.
- [x] T63 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, this document - R-15 F-03: the replacement boundary for both late refusals, and default-order late cases (D5, AC-05)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleSchedule_replacementRefusal` passes on slot 4: a late launch value and a late type mismatch in the default order are each refused at apply, and the original then answers 404.
- [x] T64 `internal/stackweaver/client_test.go` - R-15 F-04: the cancellation test signals from the client's production wait and requires `context.Canceled` and one request (AC-08)
      Evidence (pre-acceptance): `2ddbab3`; with `sleepContext` ignoring cancellation the test failed (the client returned 1.0 s after the cancel), and passes restored.
- [x] T65 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `367af1c`: 18 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T66 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-16 F-01: failing `TestScheduleEmptyTargetIsMissing`, then `""` counted as missing and the provider's own exactly-one check in place of the framework's; the empty-target replacement step (D7, AC-07)
      Evidence (pre-acceptance): `TestScheduleEmptyTargetIsMissing` failed to build before `scheduleExactlyOneTargetError` existed, then passed; the replacement test passes on slot 4 with the empty-target step.
- [x] T67 `internal/provider/stackweaver_level_reference.go`, the job template, inventory source, inventory and schedule resources, their tests - R-16 F-02: failing `TestKeepIDSpelling`, then `keepIDSpelling` on create, update and read; uppercase acceptance steps (D1, D3, D7, AC-01, AC-07)
      Evidence (pre-acceptance): `TestKeepIDSpelling` failed to build first; with `keepIDSpelling` bypassed the job template step failed with "Provider produced inconsistent result after apply" and the schedule step left a non-empty refresh plan, and both pass restored.
- [x] T68 `internal/provider/resource_stackweaver_ansible_job_template.go`, `internal/provider/resource_stackweaver_ansible_job_template_retention_test.go`, `internal/provider/resource_stackweaver_ansible_job_template_test.go`, the job template page and spec - R-16 F-04: failing `TestRetentionForUpdate`, then -1 on removal and a negative value refused; the acceptance steps (D1, AC-01)
      Evidence (pre-acceptance): `TestRetentionForUpdate` failed to build first, then passed; with the old update the acceptance removal step failed at apply, and it passes with the change.
- [x] T69 `internal/provider/resource_stackweaver_ansible_schedule_update_test.go`, `README.md`, the schedule page and spec - R-16 F-03: the in-place cleanup of a non `job_template` schedule's obsolete launch values tested and documented (D5, AC-06)
      Evidence (pre-acceptance): `TestScheduleUpdateClearsObsoleteLaunchValues` passes; it pins existing update behaviour, so it could not fail first; `b18d993` documents it.
- [x] T70 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `b18d993`: 18 passed, 0 failed, 0 skipped. `347d5d5` then only renames a variable; `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at it.
- [x] T71 `internal/provider/resource_stackweaver_ansible_job_template.go`, its retention and acceptance tests, `README.md`, the job template page and spec - R-17 F-01: the negative-value refusal and upgrade guidance point to 0; the 0.4.1 upgrade check (D1, AC-01)
      Evidence (pre-acceptance): `a75e265`, `aec4c6d`; `TestAccStackweaverAnsibleJobTemplate_upgradeNegativeRetention` passes on slot 4 with provider 0.4.1 storing -1.
- [x] T72 `internal/provider/resource_stackweaver_ansible_schedule.go`, schedule tests, the schedule spec, this document - R-17 F-02, F-03, F-05: deleted targets read from relationships, the two-target rule, empty foreign targets, and the workflow stated limit (D7, AC-07)
      Evidence (pre-acceptance): `TestScheduleRefreshClearsDeletedTargets` failed first (the configured ids kept), then passed after `8aa18da`; the other unit tests failed to build first; the live steps pass on slot 4 (`4dbfd30`).
- [x] T73 `internal/provider/resource_stackweaver_ansible_inventory.go`, `internal/provider/resource_stackweaver_ansible_inventory_test.go` - R-17 F-04: the binding rule on the effective type (D3, AC-03)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleInventory_bindingWithoutType` failed on the old code with the binding refused, then passed after `f0f90b8`.
- [x] T74 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `c67dec8`: 20 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T75 `internal/provider/resource_stackweaver_ansible_job_template.go`, its retention and acceptance tests, `README.md`, the job template page and spec - R-18 F-01: `retention_days` Optional and Computed, -1 to inherit, other negatives refused, the legacy -1 limit (D1, AC-01)
      Evidence (pre-acceptance): `44cf743` before `f4cf36d`: `TestAccStackweaverAnsibleJobTemplate_upgradeKeepsAPIRetention` failed on the old code with a planned update clearing the override, then passed; docs `b269d6e`, `fb4eef7`.
- [x] T76 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, the schedule page - R-18 F-02: the original schedule's fate after a refused replacement, and the operator check (D7, AC-07)
      Evidence (pre-acceptance): `e653a7d`; the 404 check passes on slot 4, showing the default order destroyed the original.
- [x] T77 `internal/provider/resource_stackweaver_ansible_group_test.go`, the group page - R-18 F-03: the replacement with a late empty parent and the operator procedure (D9, AC-09)
      Evidence (pre-acceptance): `e653a7d`; `TestAccStackweaverAnsibleGroup_replacementLateParent` passes on slot 4 with the old group answering 404.
- [x] T78 `internal/provider/resource_stackweaver_ansible_schedule_read_test.go`, `README.md`, the schedule page and spec - R-18 F-04: upgrade then refresh of a rounded number and the corrective plan (D5, AC-06)
      Evidence (pre-acceptance): `931ed79`, `64f72ba` pin the existing behaviour (no code change); docs `fb4eef7`.
- [x] T79 `internal/provider/resource_stackweaver_ansible_credential_test.go`, `spec/README.md` - R-18 F-05: the credential index row (D4, AC-04)
      Evidence (pre-acceptance): `TestCredentialIndexRowDescribesState` failed on the old row ("write-only secrets"), then passed after `fb4eef7`.
- [x] T80 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `fb4eef7`: 22 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T81 `internal/provider/resource_stackweaver_ansible_job_template.go`, its retention and acceptance tests, `README.md`, the job template page and spec - R-19 F-01: `retention-days` sent only when configured, `UseStateForUnknown` removed, the other Optional and Computed sends checked (D1, AC-01)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleJobTemplate_omittedRetentionNotSent` failed on the old code ("API retention-days = 30, want 0"), then passed after `4bedcbc`.
- [x] T82 `internal/provider/resource_stackweaver_ansible_group_test.go`, `internal/provider/resource_stackweaver_ansible_group.go`, the group page and spec - R-19 F-02: the attached-group replacement test and the in-place limit of the refusal (D9, AC-09)
      Evidence (pre-acceptance): `a9be7ce`, `cd680a2` and the description in `0defc8d`; the test passes on slot 4. It pins existing behaviour, so it was not watched failing.
- [x] T83 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go`, the schedule page and spec - R-19 F-03: target UUID syntax at plan and at create (D7, AC-07)
      Evidence (pre-acceptance): `TestScheduleTargetSyntax` failed to build first; with the previous resource the acceptance step's original answered 404; both pass after `d68b3f1`.
- [x] T84 the schedule and group pages, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-19 F-04: the failed `create_before_destroy` apply and the deposed cleanup as separate events (D5, AC-05)
      Evidence (pre-acceptance): `e333412` adds `testAccExpectDeposedDelete`, which passes on slot 4.
- [x] T85 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, `README.md`, the schedule page and spec - R-19 F-05: AC-06 split and the end-to-end corrective update from 0.4.1 (D5, AC-06)
      Evidence (pre-acceptance): `9606537`; `TestAccStackweaverAnsibleSchedule_upgradeCorrectsRoundedNumber` passes on slot 4. It pins existing behaviour, so it was not watched failing.
- [x] T86 `spec/resources/stackweaver_ansible_credential.md`, `internal/provider/resource_stackweaver_ansible_credential_test.go` - R-19 F-06: the spec's overview, secret section and wire contract (D4, AC-04)
      Evidence (pre-acceptance): `TestCredentialSpecDescribesPassword` failed on the old spec, then passed after `b8295ee`.
- [x] T87 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `b8295ee` (head `65197aa`): 24 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T88 `internal/provider/resource_stackweaver_ansible_group.go`, its tests, the group page and spec - R-20 F-02: the null-parent refusal limited to in-place updates (D9, AC-09)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleGroup_moveWithoutParent` failed on the old code ("Cannot remove the parent group"), then passed after `8cdb3be`.
- [x] T89 `internal/provider/resource_stackweaver_ansible_group_test.go`, the group schema description, page and spec - R-20 F-04: the refused `create_before_destroy` replacement and its cleanup (D9, AC-09)
      Evidence (pre-acceptance): `ad173d1`, `49265c7`; the test passes on slot 4. It pins existing behaviour, so it was not watched failing.
- [x] T90 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, the schedule page - R-20 F-03: syntax at plan, existence and organization at create, the missing-target replacement (D7, AC-05, AC-07)
      Evidence (pre-acceptance): `5b727a7`; the test passes on slot 4 with the original answering 404. It records existing behaviour.
- [x] T91 `internal/provider/resource_stackweaver_ansible_schedule_update_test.go`, `README.md`, the schedule page and spec - R-20 F-05: AC-06 restructured; an empty config needs no update (D5, AC-06)
      Evidence (pre-acceptance): `fbd4357` pins existing behaviour; docs `f190c49`.
- [x] T92 `README.md`, the job template page and spec, this document - R-20 F-01 and the 0.6.x upgrade wording: the Scope limit with #1330, AC-01 narrowed (D1, AC-01)
      Evidence (pre-acceptance): `f190c49`.
- [x] T93 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `fbd4357` (head `0d750da`): 27 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T94 `internal/provider/resource_stackweaver_ansible_group_test.go`, the group schema description, page and spec - R-21 F-01: move destinations and the refused move (D9, AC-09)
      Evidence (pre-acceptance): `992b7fb`, `12f829f`; the test passes on slot 4 and records existing behaviour.
- [x] T95 `internal/provider/resource_stackweaver_ansible_schedule.go`, its tests, the schedule page and spec - R-21 F-02: the type `OneOf` validator and the create-time timing checks (D7, AC-05)
      Evidence (pre-acceptance): `TestScheduleTypeOneOf` failed first ("inventory-sync" accepted); on the previous code the acceptance step lost the original; both pass after `d14c17c`.
- [x] T96 `internal/provider/resource_stackweaver_ansible_schedule.go`, its tests, the schedule page and spec - R-21 F-03: only the type's own target replaces (D7, AC-07)
      Evidence (pre-acceptance): `TestAccStackweaverAnsibleSchedule_lateEmptyForeignTarget` failed on the old code ("expected Update, got action(s): [delete create]"), then passed after `6e80b4c`.
- [x] T97 `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-21 F-04: the live 0.4.1 `playbook_sync` upgrade with `{}` (AC-06)
      Evidence (pre-acceptance): `40e1cb9`; passes on slot 4. It records existing behaviour.
- [x] T98 `internal/provider/resource_stackweaver_ansible_schedule_update_test.go` - R-21 F-05: single launch value removals (D5, AC-05)
      Evidence (pre-acceptance): `40e1cb9`; it pins existing behaviour.
- [x] T99 the group and schedule pages and specs - R-21 docs (D7, D9)
      Evidence (pre-acceptance): `12f829f`, `c85ef71`.
- [x] T100 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `c85ef71` (head `fc6c81c`): 30 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T101 `internal/provider/resource_stackweaver_ansible_group_test.go`, the group schema description, page and spec - R-22 F-01: the destination name check and the duplicate-name move (D9, AC-09)
      Evidence (pre-acceptance): `d0270a6`, `7244aa2`; passes on slot 4 and records existing behaviour.
- [x] T102 `internal/provider/resource_stackweaver_ansible_schedule.go`, its tests, the schedule page and spec - R-22 F-02: the name length validator and the in-place correction of an API-emptied name (D7, AC-05)
      Evidence (pre-acceptance): `TestScheduleNameNotEmpty` failed first (`""` accepted), then passed after `d3fea0e`.
- [x] T103 `internal/provider/resource_stackweaver_ansible_schedule_test.go`, the schedule page and spec - R-22 F-03: timing validated on update too, and the refused in-place cron edit (D7, AC-05)
      Evidence (pre-acceptance): `d3fea0e`, `c8f141f`; passes on slot 4 and records existing behaviour.
- [x] T104 `internal/provider/resource_stackweaver_ansible_group_test.go` - R-22 F-04: the move under a destination parent and into a constructed inventory (AC-09)
      Evidence (pre-acceptance): `d0270a6`; passes on slot 4.
- [x] T105 the host and group pages - R-22 F-05: concurrent edits show as refresh drift (D9, AC-09, AC-10)
      Evidence (pre-acceptance): `c8f141f`.
- [x] T106 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `c8f141f` (head `43e06c3`): 31 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T107 `internal/provider/stackweaver_name_length.go`, the schedule and group resources, `internal/provider/stackweaver_apply_refusals_test.go` - R-23 F-01, F-02, F-03: name limits in code points, the empty group name, names rechecked at apply (D7, D9, AC-05, AC-09)
      Evidence (pre-acceptance): `TestNameLengthCountsCodePoints` and `TestNameRefusedAtApply` failed first (255 "é" refused, empty names accepted, requests sent), then passed after `9a202b3`.
- [x] T108 `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-23 F-03: the late empty name in an in-place apply (AC-05)
      Evidence (pre-acceptance): `9a202b3`; passes on slot 4.
- [x] T109 `internal/provider/resource_stackweaver_ansible_group_test.go` - R-23 F-01, F-04: the empty-name move and the links after a successful move (AC-09)
      Evidence (pre-acceptance): `686589c`; passes on slot 4. The link loss is existing behaviour.
- [x] T110 the group schema description - R-23 F-04 (D9)
      Evidence (pre-acceptance): `d0ff7c8`.
- [x] T111 the group and schedule pages and specs - R-23 docs (D7, D9)
      Evidence (pre-acceptance): `5e1725e`.
- [x] T112 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `5e1725e` (head `1e06170`): 32 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T113 `internal/provider/stackweaver_name_length.go`, the group and schedule resources, `internal/provider/stackweaver_apply_refusals_test.go` - R-24 F-01, F-02, F-03, F-06: the group name cap, UUID comparison of group ids, the empty timezone, the empty parent on every update (D7, D9, AC-05, AC-09)
      Evidence (pre-acceptance): `TestNameLengthCountsCodePoints`, `TestGroupApplyRefusalsR24`, `TestGroupInventorySpelling` and `TestScheduleTimezoneNotEmpty` failed first, then passed after `ee4fa1d`.
- [x] T114 `internal/provider/resource_stackweaver_ansible_group_test.go` - R-24 F-01, F-02: overlength move, case-only inventory edit, uppercase destination parent (AC-09)
      Evidence (pre-acceptance): on the previous code the overlength step reached apply and failed there; the test passes on slot 4 after `ee4fa1d`.
- [x] T115 `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-24 F-03: empty timezone in place and in a replacement (AC-05)
      Evidence (pre-acceptance): `e0d1a4a`; passes on slot 4.
- [x] T116 the group schema descriptions, the group and schedule pages and specs - R-24 F-02, F-03, F-06, F-07 (D7, D9, AC-10)
      Evidence (pre-acceptance): `24bcf00`, `25f01bf`.
- [x] T117 this document - R-24 F-04, F-05: `covers` names `stackweaver_name_length.go`; the AC-05 proof uses the shared diagnostic
- [x] T118 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `25f01bf` (head `289de97`): 32 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T119 `internal/provider/stackweaver_name_length.go`, `internal/provider/resource_stackweaver_ansible_group.go`, `internal/provider/stackweaver_apply_refusals_test.go` - R-25 F-02, F-04: group id syntax at plan and apply, the parent sent only on a UUID change (D9, AC-09)
      Evidence (pre-acceptance): `TestGroupIDSyntax` and `TestGroupUpdateParentSpelling` failed first, then passed after `7aa59c6`.
- [x] T120 `internal/provider/resource_stackweaver_ansible_group_test.go` - R-25 F-01, F-02, F-03: late and malformed ids, late empty name in a move (AC-09)
      Evidence (pre-acceptance): `674272e`; passes on slot 4. The late cases record the replacement order.
- [x] T121 the group schema descriptions - R-25 F-01 to F-04 (D9)
      Evidence (pre-acceptance): `8c6eed2`.
- [x] T122 the group page and spec, the schedule spec `type` row - R-25 F-01 to F-05 (D7, D9)
      Evidence (pre-acceptance): `1902723`.
- [x] T123 this document - R-25 F-05: AC-05 states the empty-timezone refusal and the UTC default; D7 and the spec rows agree
- [x] T124 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `1902723` (head `45260fd`): 33 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T125 `internal/provider/resource_stackweaver_ansible_group.go`, `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_group_test.go` - R-26 F-01, F-02: the unknown inventory refusal for an existing group and the late type check (D7, D9, AC-05, AC-09)
      Evidence (pre-acceptance): `TestGroupUnknownInventoryRefused` and `TestScheduleTypeRefusedAtApply` failed to build first, then passed after `bba5b51`; the acceptance step passes on slot 4.
- [x] T126 the group detach message and descriptions - R-26 F-01, F-03 (D9)
      Evidence (pre-acceptance): `TestGroupDetachRefusalPattern` failed on the old message, then passed after `b06b0a2`.
- [x] T127 the group page and spec, the schedule spec - R-26 F-01 to F-04 (D7, D9, AC-10)
      Evidence (pre-acceptance): `13c39e7`.
- [x] T128 this document - R-26 F-03: the Scope limit with #1332 and the Test Plan note
- [x] T129 this document - R-26 consistency pass over D7, D9, AC-05, AC-09 and the owner summary
- [x] T130 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `13c39e7` (head `79ee303`): 33 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T131 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-27 F-01: the unknown own target refusal (D5, D7, AC-07)
      Evidence (pre-acceptance): `TestScheduleUnknownTargetRefused` failed to build first and the changed `TestScheduleOnlyMatchingTargetReplaces` case failed; on the previous code `TestAccStackweaverAnsibleSchedule_unknownOwnTarget` got no error at plan; all pass after `b43f638`, `87e6b13`.
- [x] T132 the schedule and group schema descriptions and comments - R-27 F-01, F-02 (D7, D9)
      Evidence (pre-acceptance): `76e3fdd`.
- [x] T133 the schedule page and spec, the group spec rows - R-27 F-01, F-02 (D7, D9)
      Evidence (pre-acceptance): `48911e5`.
- [x] T134 the host and group specs - R-27 F-03: request and response envelopes (AC-10)
      Evidence (pre-acceptance): `48911e5`.
- [x] T135 this document - R-27 consistency pass over the owner summary, D5, D7, D9, AC-05, AC-07, AC-09 and AC-10
- [x] T137 `internal/provider/resource_stackweaver_ansible_schedule.go`, its unit test, the schedule page and spec - R-27 F-01 follow-up: a schedule whose target was deleted may take an unknown new target (D7, AC-07)
      Evidence (pre-acceptance): the first T136 run failed `TestAccStackweaverAnsibleSchedule_inventorySync` with "inventory_id must be known at plan" when recreating the deleted inventory; after `7fef8c6`, `063c7bf` and `cc008c0` it passes on slot 4 with `TestAccStackweaverAnsibleSchedule_unknownOwnTarget`.
- [x] T136 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13. The first run, at `68fae60`, had 33 passed and 1 failed (`TestAccStackweaverAnsibleSchedule_inventorySync`, fixed by T137). The rerun, provider code at `cc008c0` (head `de3b068`): 34 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T138 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/stackweaver_apply_refusals_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-28 F-01: replacement in the initial plan for a recreated deleted target (D7, AC-07)
      Evidence (pre-acceptance): the new unit case and `TestAccStackweaverAnsibleSchedule_recreatedTarget` failed on the previous code ("expected Replace, got action(s): [update]"), then passed after `9bb23c5`.
- [x] T139 `internal/provider/resource_stackweaver_ansible_schedule.go`, the schedule read and update tests - R-28 F-02: the unmanaged config key warning and update refusal (D5, AC-05, AC-06)
      Evidence (pre-acceptance): `TestScheduleRefreshWarnsOfLegacyConfigKeys` and `TestScheduleUpdateRefusesLegacyConfigRewrite` failed first, then passed after `71f6941`.
- [x] T140 `README.md`, the schedule page and spec - R-28 F-01, F-02 (D5, D7)
      Evidence (pre-acceptance): `b6a54ac`.
- [x] T141 this document - R-28 consistency pass over D5, D7, AC-05, AC-06 and AC-07
- [x] T142 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-13, provider code at `b6a54ac` (head `ee953fd`): 35 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T143 `internal/provider/resource_stackweaver_ansible_schedule.go`, its unit test, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-29 F-01, F-05: the inventory_sync recreate refusal, the synced replacement, the malformed inventory_id on an existing schedule (D7, AC-07)
      Evidence (pre-acceptance): the new `TestScheduleUnknownTargetRefused` case failed first, then passed after `8549df5`; the live steps pass on slot 4, where a recreated inventory's first sync completes.
- [x] T144 `internal/provider/resource_stackweaver_ansible_schedule.go`, the schedule read and update tests - R-29 F-02: per-key launch values and the mistyped value refusal (D5, AC-05, AC-06)
      Evidence (pre-acceptance): `TestScheduleRefreshWarnsOfMistypedLaunchValues` and `TestScheduleUpdateRefusesMistypedConfigRewrite` failed first, then passed after `b41217b`.
- [x] T145 `internal/provider/resource_stackweaver_ansible_schedule.go`, the schedule tests - R-29 F-03: the workflow import refusal (Scope, D7, AC-07)
      Evidence (pre-acceptance): `TestScheduleImportRefusesWorkflow` failed first; on the previous code the live import got no error; both pass after `65c8cbf`.
- [x] T146 `internal/provider/resource_stackweaver_ansible_inventory_source_test.go` - R-29 F-06: uppercase run settings ids (AC-01)
      Evidence (pre-acceptance): `7c6831a`; passes on slot 4.
- [x] T147 `README.md`, the schedule page and spec - R-29 F-01, F-02, F-03 (D5, D7)
      Evidence (pre-acceptance): `70a6d19`.
- [x] T148 this document - R-29 consistency pass over Scope, D5, D7, AC-01, AC-05, AC-06, AC-07; the D-12 issue link
- [x] T149 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider code at `70a6d19` (head `2d244b9`): 36 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T150 `internal/stackweaver/ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go` - R-30 F-01, F-02: the cleared target check and the legacy config replacement refusal (D5, D7, AC-05, AC-06, AC-07)
      Evidence (pre-acceptance): both ModifyPlan unit tests failed first, then passed after `7a4c1b9`; the first live run of `TestAccStackweaverAnsibleSchedule_staleTargetID` showed the framework passes ModifyPlan no RequiresReplace, which `3698197` replaces with `scheduleReplacementPlanned`, and the test then passes on slot 4.
- [x] T151 `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-30 F-01: the stale target id acceptance case (AC-07)
      Evidence (pre-acceptance): `3698197`; passes on slot 4.
- [x] T152 `README.md`, the schedule page and spec - R-30 F-01, F-02 (D5, D7)
      Evidence (pre-acceptance): `d37db44`.
- [x] T153 this document - R-30 consistency pass over D5, D7, AC-05, AC-06 and AC-07; the D-13 issue link
- [x] T154 the legacy config replacement case is a unit test with a fake API: the API at `70610744d` refuses to store unknown or mistyped config keys, so slot 4 cannot hold one (AC-05)
- [x] T155 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider code at `d37db44` (head `d80e50d`): 37 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T156 `internal/provider/resource_stackweaver_ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - R-31 F-02: inventory eligibility for a cleared inventory_sync target (D7, AC-07)
      Evidence (pre-acceptance): `TestSchedulePlanRefusesIneligibleInventory` failed first, then passed after `d8a9dae`; the live step first ran plan-only against unrefreshed state and missed the refusal, so it became an apply, which passes on slot 4.
- [x] T157 `README.md`, the schedule page and spec - R-31 F-01, F-02, F-03 (D5, D7)
      Evidence (pre-acceptance): `f0218d9`.
- [x] T158 this document - R-31 F-01: the Scope limit and D5, AC-05 narrowed to replacements the configuration causes
- [x] T159 this document - R-31 F-03: the cleared-target exception in the owner summary, D5, D7 and AC-05, and the cleared-target clause in AC-07
- [x] T160 this document - R-31 consistency pass
- [x] T161 pre-acceptance run for this revision - every `TestAccStackweaverAnsible*` test on slot 4 (AC-01 to AC-10)
      Evidence (pre-acceptance): `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 60m` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider code at `f0218d9` (head `67920d7`): 37 passed, 0 failed, 0 skipped. `make test` and `golangci-lint run --new-from-rev=origin/main` (0 issues) pass at the same commit.
- [x] T162 completion run - the rungs and every `TestAccStackweaver` acceptance test on slot 4 at the feature head, with criterion evidence (AC-01 to AC-10)
      Evidence: `go build ./...`, `go vet ./...`, `make test`, `golangci-lint run --new-from-rev=origin/main` (0 issues) and the document lint (`pass`) at `09d7bd4`; `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -timeout 120m -json` on slot 4 (Stackweaver `70610744d`), 2026-12-14, provider commit `09d7bd4`: 80 passed, 0 failed, 1 skipped (`TestAccStackweaverPlatformSettingsDataSource_mirror`, outside this feature, for want of mirror fixture variables); unit tests `go test ./internal/provider/ ./internal/stackweaver/ -count=1 -json` at the same commit: 294 passed, 0 failed; the AC-10 written check run and recorded under AC-10; nothing left on slot 4 and no process holding the slot lock.
- [x] T163 `internal/provider/resource_stackweaver_ansible_inventory.go`, `internal/provider/stackweaver_apply_refusals_test.go` - R-33 F-01: the inventory-type rule before the empty selection at apply (D3, AC-03)
      Evidence: the extended zero-request case failed for `""` (the empty-selection message), then passed after `beddb7e`.
- [x] T164 `internal/provider/resource_stackweaver_ansible_schedule_update_test.go` - R-33 F-02: the obsolete launch values fixture serves the upgraded `playbook_sync` schedule and its obsolete config (AC-06)
      Evidence: `fa8c5c0`; the test passes, and with a regression that refuses any stored config before the write it fails ("Schedule config holds values Terraform cannot manage"), while the previous job_template `{}` fixture passed under that regression.
- [x] T165 `internal/provider/stackweaver_name_length.go`, `internal/provider/stackweaver_apply_refusals_test.go` - R-33 F-03: the empty timezone diagnostic is titled "Invalid timezone" (AC-05)
      Evidence: `TestScheduleTimezoneNotEmpty` failed on the title "Invalid name", then passed after `c504882`.
- [x] T166 AC-03 re-check run - the inventory and schedule acceptance tests on slot 4 at `c504882` (AC-03)
      Evidence: recorded under AC-03.

## Open Questions

None.

## Deferred

The owner deferred these R-8 findings to follow-ups on 2026-12-13, in their words: "those providers
things can be defered to follow ups but fix them sooner then later thanks" (relayed by the
orchestrating session). Each has its own issue, marked as next up.

- D-01: A schedule update can undo a write made between the API's read and its save, because the API rewrites the whole row, and the provider should send only the changed fields; tracked in [michielvha/stackweaver#1322](https://github.com/michielvha/stackweaver/issues/1322) with #1112's D-05. From: R-8 F-02, deferred at acceptance. Verdict: follow-up [michielvha/stackweaver#1322](https://github.com/michielvha/stackweaver/issues/1322).
- D-02: The changed-only host and group updates protect a concurrent writer's unsent fields only on an API with #1165 (Stackweaver 5.143.0 and later); the compatibility statement and docs should say so; tracked in [vhco-pro/terraform-provider-stackweaver#54](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/54). From: R-8 F-04, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#54](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/54).
- D-03: Inventory, host and group `variables` are string maps, so a number, boolean or object an Ansible variable holds becomes a string when Terraform writes it; tracked in [vhco-pro/terraform-provider-stackweaver#55](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55). From: R-8 F-06, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#55](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55).
- D-04: The state upgrade from provider 0.4.1 refuses a stored `config` with keys other than the four launch values, and no recovery path is documented or tested; tracked in [vhco-pro/terraform-provider-stackweaver#56](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/56). From: R-8 F-07, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#56](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/56).
- D-05: No pre-merge check builds the signed provider packages through the release configuration without publishing; tracked in [vhco-pro/terraform-provider-stackweaver#57](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/57). From: R-8 F-12, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#57](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/57).
- D-06: The schedule enabled argument, reconciled through the enable and disable actions, after Stackweaver can create a schedule disabled (michielvha/stackweaver#1324); tracked in [vhco-pro/terraform-provider-stackweaver#60](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/60). From: owner cut on 2026-12-13. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#60](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/60).
- D-07: Telling a job template's legacy `retention_days = -1` (stored by provider 0.4.1, which keeps jobs forever) apart from a configured `-1` that now means inherit; tracked in [vhco-pro/terraform-provider-stackweaver#61](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/61). From: R-18 F-01, stated limit. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#61](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/61).
- D-08: The credential registry page still calls `ssh_private_key`, `vault_password`, `become_password` and the cloud secrets write-only, although Terraform keeps them in state; pre-existing wording outside this feature's changes; tracked in [vhco-pro/terraform-provider-stackweaver#62](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/62). From: R-18 F-05, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#62](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/62).
- D-09: Job template and inventory updates resend every Optional and Computed attribute from the plan (description, limit, tags, verbosity, forks and others), as provider 0.4.1 did, so a value another writer sets between plan and apply is overwritten by an unrelated edit; pre-existing behaviour outside the attributes this feature adds; tracked in [vhco-pro/terraform-provider-stackweaver#63](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/63). From: R-19 F-01, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#63](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/63).
- D-10: An existing `stackweaver_ansible_host` whose `inventory_id` is unknown at plan, or changes only in spelling, is replaced (losing its group memberships) even when the id resolves to the same inventory; pre-existing behaviour outside the attributes this feature adds, the same rule R-25 to R-27 applied to groups and schedules; tracked in [vhco-pro/terraform-provider-stackweaver#69](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/69). From: R-27 F-01, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#69](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/69).
- D-11: An existing schedule whose `type` is unknown at plan is replaced (Stackweaver creates the replacement enabled) even when it resolves to its current type; a late-value edge case on the existing schedule resource; tracked in [vhco-pro/terraform-provider-stackweaver#70](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/70). From: R-28 F-03, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#70](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/70).
- D-12: The host and group docs describe `source_id` as the dynamic source that owns the object, but the pinned API omits source ownership from both responses and the provider always reads it as null, imported source-owned objects included; pre-existing documentation; tracked in [vhco-pro/terraform-provider-stackweaver#71](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/71). From: R-29 F-04, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#71](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/71).
- D-13: An acceptance proof of the busy retry against a real coded 409, holding the inventory's sync lock as Stackweaver's own hand-write test does, then releasing it and checking the same apply stores the edit; it needs a lock-holding hook the provider's acceptance harness does not have; tracked in [vhco-pro/terraform-provider-stackweaver#72](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/72). From: R-30 F-03, deferred at acceptance. Verdict: follow-up [vhco-pro/terraform-provider-stackweaver#72](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/72).
- D-14: Gaps in the cleared-target replacement check of a schedule: an `inventory_sync` target judged by `last-sync-at` that predates applied sync sequences, no organization comparison for the named target, and a type change after the target was deleted; tracked in [vhco-pro/terraform-provider-stackweaver#73](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/73). From: R-32 F-01, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#73](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/73).
- D-15: A replacement Terraform selects through `lifecycle.replace_triggered_by` skips the stored-config check and deletes values Terraform cannot represent with the schedule; tracked in [vhco-pro/terraform-provider-stackweaver#74](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/74). From: R-32 F-02, deferred at acceptance. Verdict: gap [vhco-pro/terraform-provider-stackweaver#74](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/74).

The owner bounded this feature's spec reviews on 2026-12-13, in their words: "bound G1 as suggested"
(relayed by the orchestrating session). After the R-27 fixes, one more scoped spec review runs. Its
blocking findings that are replacement-order or late-value edge cases on resources the provider already
shipped are deferred at acceptance, each with a follow-up issue marked next up; a regression this
feature introduces or a data-loss path stays blocking and is fixed first.

The owner accepted this feature at `214fc4c` on 2026-12-14 under option B, in their words: "accept G1
at 214fc4c under option B" (relayed by the orchestrating session). Option B is an owner exception to the
rule that only a spec review with no blocking finding is accepted: R-32's five blocking findings are all
replacement-order edge cases on the existing schedule resource, deferred at acceptance as D-14 (#73),
D-15 (#74) and the existing D-03 (#55).

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-08 | R-1 | spec | `b89267c` | claude-opus-5-5 | procedural | 1 blocking, 4 should-fix, 3 nits; revised |
| 2026-12-08 | R-2 | spec | `e585883` | claude-opus-5-5 | procedural | 0 blocking, 3 should-fix, 2 nits; revised |
| 2026-12-08 | R-3 | spec | `5f72429` | claude-opus-5-5 | procedural | 0 blocking, 1 should-fix, 1 nit; revised |
| 2026-12-08 | R-4 | spec | `c374b09` | claude-opus-5-5 | procedural | clean; acceptance requested |
| 2026-12-09 | R-4 | spec | `c374b09` | n/a | n/a | accepted by owner |
| 2026-12-09 | R-5 | implementation | `0784004` | claude-opus-5-5 | procedural | 9 of 10 criteria met; AC-10 not met (README minimum version waits for the API release); 2 nits |
| 2026-12-13 | R-6 | implementation | `869d969` | gpt-6.2-sol | procedural | all 10 criteria met after merging provider main and adding the README release line; 1 should-fix (numeric extra_vars rewritten as strings on an unrelated update), 1 nit |
| 2026-12-13 | R-7 | spec | `b662706` | gpt-6.2-sol | procedural | full pass of the revision after R-6: 6 blocking, 3 should-fix; revising as draft |
| 2026-12-13 | R-8 | spec | `46a3b67` | gpt-6.2-sol | procedural | full pass of the R-7 revision: 10 blocking, 2 should-fix; owner direction requested on scope |
| 2026-12-13 | R-9 | spec | `42e24d5` | gpt-6.2-sol | procedural | scoped re-review of the R-8 revision: 4 blocking, 4 should-fix, mostly on the new `enabled` argument; revising |
| 2026-12-13 | R-10 | spec | `5164323` | gpt-6.2-sol | procedural | scoped re-review of the R-9 revision: 6 blocking, 3 should-fix; revising |
| 2026-12-13 | R-11 | spec | `1c0cba3` | gpt-6.2-sol | procedural | scoped re-review of the R-10 revision: 6 blocking, 2 should-fix; four on the `enabled` argument, put to the owner |
| 2026-12-13 | R-12 | spec | `3a6ef15` | gpt-6.2-sol | procedural | scoped re-review after `enabled` moved to a follow-up: 4 blocking, 2 should-fix; revising |
| 2026-12-13 | R-13 | spec | `5c53295` | gpt-6.2-sol | procedural | scoped re-review of the R-12 revision: 2 blocking, 4 should-fix; revising |
| 2026-12-13 | R-14 | spec | `6b3cadf` | gpt-6.2-sol | procedural | scoped re-review of the R-13 revision: 3 blocking, 3 should-fix; revising |
| 2026-12-13 | R-15 | spec | `d99e961` | gpt-6.2-sol | procedural | scoped re-review of the R-14 revision: 2 blocking, 2 should-fix; revising |
| 2026-12-13 | R-16 | spec | `e66884d` | gpt-6.2-sol | procedural | scoped re-review of the R-15 revision: 4 blocking; revising |
| 2026-12-13 | R-17 | spec | `e25e5bd` | gpt-6.2-sol | procedural | scoped re-review of the R-16 revision: 4 blocking, 1 should-fix; revising |
| 2026-12-13 | R-18 | spec | `6d8934a` | gpt-6.2-sol | procedural | scoped re-review of the R-17 revision: 4 blocking, 1 should-fix; revising |
| 2026-12-13 | R-19 | spec | `7f73165` | gpt-6.2-sol | procedural | scoped re-review of the R-18 revision: 6 blocking; revising |
| 2026-12-13 | R-20 | spec | `670880a` | gpt-6.2-sol | procedural | scoped re-review of the R-19 revision: 5 blocking; F-01 needs a Stackweaver change, the rest revising |
| 2026-12-13 | R-21 | spec | `e5deae1` | gpt-6.2-sol | procedural | scoped re-review of the R-20 revision: 3 blocking, 2 should-fix; revising |
| 2026-12-13 | R-22 | spec | `9d4e60a` | gpt-6.2-sol | procedural | scoped re-review of the R-21 revision: 3 blocking, 2 should-fix; revising |
| 2026-12-13 | R-23 | spec | `42166b4` | gpt-6.2-sol | procedural | scoped re-review of the R-22 revision: 3 blocking, 1 should-fix; revising |
| 2026-12-13 | R-24 | spec | `148723f` | gpt-6.2-sol | procedural | scoped re-review of the R-23 revision: 5 blocking, 2 should-fix; revising |
| 2026-12-13 | R-25 | spec | `c51aa6d` | gpt-6.2-sol | procedural | scoped re-review of the R-24 revision: 5 blocking; revising |
| 2026-12-13 | R-26 | spec | `507367a` | gpt-6.2-sol | procedural | scoped re-review of the R-25 revision: 3 blocking, 1 should-fix; revising |
| 2026-12-13 | R-27 | spec | `5a78af9` | gpt-6.2-sol | procedural | scoped re-review of the R-26 revision: 3 blocking; revising |
| 2026-12-13 | R-28 | spec | `0febc3f` | gpt-6.2-sol | procedural | bounded final scoped review: 3 blocking; F-01 and F-02 are regressions this feature introduces and are fixed, F-03 is a late-value edge case on the existing schedule resource, deferred under the owner's bound |
| 2026-12-13 | R-29 | spec | `59b8de3` | gpt-6.2-sol | procedural | confirming review after the bounded round: 4 blocking, 2 should-fix; F-01 to F-03, F-05, F-06 fixed as regressions or data-loss paths of this feature, F-04 deferred under the bound |
| 2026-12-14 | R-30 | spec | `5d31ef6` | gpt-6.2-sol | procedural | scoped review: 2 blocking (data-loss paths of this feature, fixed), 1 should-fix deferred |
| 2026-12-14 | R-31 | spec | `b5778e3` | gpt-6.2-sol | procedural | scoped review: 3 blocking; F-02 and F-03 fixed, F-01 (an operator-forced `-replace`) answered with a stated limit |
| 2026-12-14 | R-32 | spec | `46a78c1` | gpt-6.2-sol | procedural | scoped review: 5 blocking, all replacement-order edge cases on the existing schedule resource; deferred under the owner's bound as D-14, D-15 and the existing D-03 |
| 2026-12-14 | R-32 | spec | `214fc4c` | n/a | n/a | accepted by owner |
| 2026-12-14 | R-33 | implementation | `824b65e` | gpt-6.2-sol | procedural | 9 of 10 criteria met; AC-03 not met (the apply-time check names an empty selection before the inventory type rule); 1 should-fix, 1 nit |
| 2026-12-14 | R-34 | implementation | `63e6584` | gpt-6.2-sol | procedural | re-check of AC-03 since `b7172b4`: all 10 criteria met; 1 nit |

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary ("expose the read-only `vault_id`"); Context, Background, credentials bullet; Scope, `stackweaver_ansible_credential` line; Design, D4; AC-04; Test Plan, AC-04 row
EVIDENCE: api-parity lens. Background says "`vault-id` is returned (`job_types.go:603`)". At d3c04fd82, job_types.go:603 is in `TemplateCredentialAttributes`, the slim projection that only `formatTemplateCredential` (template_credentials.go:55-64) emits for a job template's credential list. The credential endpoints answer with `formatCredentialResponse` (credentials.go:272, 320, 487, 550) using `CredentialAttributes` (job_types.go:564-579), and that struct has no `vault-id` key. `grep -n 'vault-id' handlers/ansible/*.go` finds only job_types.go:603. The model's VaultID (core/models/ansible_credential.go:51) is also set by no request. So a Computed `vault_id` read from GET /ansible/credentials/:id would always be empty, and AC-04's "every credential exposes `vault_id` read-only" plus its Test Plan check "`vault_id` present in state" test an attribute the API does not return.
PROPOSAL: Remove `vault_id` from the credential resource in the summary, Scope, D4, AC-04 and its row, and record in Context that the credential API neither returns nor accepts `vault-id`, so it is a Stackweaver API gap to track there. If the attribute is kept, cite an API commit whose credential response carries `vault-id`.

FINDING: F-02
KIND: judgement
SEVERITY: should-fix
WHERE: Context, Owner summary ("editing a description no longer overwrites a hostname a sync wrote"); Design, D8 Concurrency paragraph; Design, D9; AC-09; Test Plan, AC-09 row
EVIDENCE: D9 says "the response replaces the state". Host `hostname`, `port`, `description` and `enabled` are Optional+Computed with `UseStateForUnknown` (internal/provider/resource_stackweaver_ansible_host.go:118-150), so their planned values are the prior state and are known. In the race this feature targets, a sync changes the hostname after the plan's refresh. The changed-only PATCH then leaves that hostname in place, but the response carries the sync's value, which differs from the known planned value. Terraform core rejects that with "Provider produced inconsistent result after apply", so the apply fails exactly when AC-09 says it succeeds. The AC-09 proof only changes the description with no concurrent writer, so it passes either way and never tests "a value another writer stored after the plan's refresh". D9 also leaves open how an unknown planned value compares with state, for example `variables`, which is Optional+Computed with no plan modifier (:144-149).
PROPOSAL: Define the state written after a changed-only update: keep planned values for unchanged attributes and take only computed fields such as `updated_at` from the response, so the next refresh shows the other writer's value as drift. Say how an unknown planned value is treated. Extend the AC-09 proof so another write lands between plan and apply, for example a PATCH from a test hook, then check that the apply succeeds and the API keeps the other writer's value.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Scope ("Registry docs, the per-resource `spec/` files"); AC-10; Test Plan, AC-10 row; frontmatter `covers`
EVIDENCE: per-resource-spec lens. AC-10's proof greps only "each attribute named in D1 to D7" in `website/docs/r/` and `spec/resources/`. `stackweaver_ansible_host` and `stackweaver_ansible_group` change behaviour only through D8 (busy retry) and D9 (changed-only PATCH), and add no attribute. AGENTS.md says `spec/resources/<name>.md` holds each surface's "schema, wire contract and acceptance criteria", so the host and group spec files (listed in `covers`) can stay unchanged while AC-10 passes. `website/docs/r/ansible_host.html.markdown` and `ansible_group.html.markdown` exist but are missing from `covers`. Tasks are not written yet, so no task updates these files.
PROPOSAL: Extend AC-10 and its proof so the host and group spec files state the busy-409 retry and the changed-only update wire contract, and checks name those statements. Add the host and group registry pages to `covers` if they will document the retry.

FINDING: F-04
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan, AC-08 row
EVIDENCE: The acceptance step "a host update issued while an inventory sync applies to the same inventory succeeds" does not make the API return the busy 409. On the #1165 branch a hand write waits up to 10 seconds for the inventory's locks before answering busy (feature spec inventory-hand-edit-sync-ordering.md:226-229; core/repository/inventory_hand_write.go:28-46). A sync holds those locks only while it applies its result, so the update normally waits and then succeeds on its first request. The step passes with no retry implemented, and it says nothing about AC-08's "succeeds on a later attempt". The httptest unit tests in the same row do prove the retry.
PROPOSAL: Make the acceptance step observe a refused first attempt, for example by holding the inventory's lock past the bound through a test hook or a long-running sync and logging the attempts. Otherwise rest AC-08 on the unit tests and drop the acceptance claim.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan, rows AC-01 to AC-09 (the `TestAccStackweaver*` acceptance tests)
EVIDENCE: The repository has no acceptance test for any `stackweaver_*` resource: `grep -rln 'TestAccStackweaver' internal test` prints nothing, and the only schedule test is the unit test `TestAnsibleScheduleImportTarget`. The muxed test factory is keyed `"tfe"` (internal/provider/provider_test.go:34), while the framework provider's type name is `"stackweaver"` (internal/provider/provider_next.go:59). A test config using `stackweaver_ansible_*` resources therefore resolves to a provider the factory does not serve. AC-06 also mixes `ExternalProviders` for 0.4.1 (source `vhco-pro/stackweaver`, README.md:22) with the in-process build under one local name. The plan names nine acceptance tests but not the harness they need.
PROPOSAL: Add the harness to the Test Plan: a factory entry keyed `stackweaver`, the provider configuration and environment (`TFE_HOSTNAME`, `TFE_TOKEN`, organization) the tests read, and the local name the AC-06 upgrade steps share.

FINDING: F-06
KIND: factual
SEVERITY: nit
WHERE: Design, D2
EVIDENCE: D2 says removing `sync_timeout` "sends 0 and returns to inheriting, as `timeout_seconds` on job templates does". `timeout_seconds` is Optional+Computed with no Default (internal/provider/resource_stackweaver_ansible_job_template.go:283-287), so removing it keeps the prior state value and sends nothing. D2's own "static default of 0" still states the intended behaviour.
PROPOSAL: Drop the comparison with `timeout_seconds`, or replace it with an attribute that really has a static default.

FINDING: F-07
KIND: factual
SEVERITY: nit
WHERE: Context, Background (job templates bullet, inventory hand writes bullet); Design, D1 and D8; Test Plan, AC-01 row
EVIDENCE: "Job templates take `run-image-id` and `identity-binding-id` ... on create and update (`playbooks.go:274-275`, `job_types.go:251-252`)": job_types.go:251-252 is the response struct `JobTemplateAttributes`, and the update request fields are at playbooks.go:336-337. The other 409 that host writes return besides duplicates is the constructed-inventory refusal (`writeConstructedRefusal`, hosts.go on bf8cf08ad; `ErrConstructedInventory`, core/services/ansible/errors.go:29), not a "VCS refusal" as Background and D8 say. D1 lists "a binding the pool does not offer" as a 422 for both job templates and inventory sources, but only the job template handler checks it (`checkTemplateIdentityOffered`, playbooks.go:1192-1207), and `levelRefOptions` for inventory sources (inventory_sources.go:65-95) does not. For the same reason, the AC-01 acceptance setup must run the job template on the pool that offers the binding, which the row does not say.
PROPOSAL: Cite playbooks.go:336-337 for update, write "constructed-inventory refusal" in Background and D8, limit the "pool does not offer" 422 to job templates, and say in the AC-01 row that the template uses the binding's pool.

FINDING: F-08
KIND: factual
SEVERITY: nit
WHERE: frontmatter `covers`
EVIDENCE: `covers` must list every path whose change can affect the feature. It omits the test files the Test Plan adds or changes (for example `internal/stackweaver/client_test.go`, `internal/stackweaver/ansible_schedule_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` and the new `resource_stackweaver_ansible_*_test.go` acceptance files), so `feature_tree_clean` will not see changes to them.
PROPOSAL: Add the test files, or a glob such as `internal/provider/resource_stackweaver_ansible_*_test.go` and `internal/stackweaver/*_test.go`, to `covers`.

### R-2

FINDING: F-01
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan, AC-09 row (acceptance `TestAccStackweaverAnsibleHost_changedOnly`)
EVIDENCE: This traces to the R-1 F-02 revision. The row says "a `PreConfig` step changes the hostname through the API, the next step changes only the description, the apply succeeds and the API still reads the API-set hostname". In terraform-plugin-testing v1.16.0 (go.mod:20), `PreConfig` runs before the step starts (helper/resource/testing_new.go:169-171). The step then runs `CreatePlan`, which refreshes, and applies that saved plan (testing_new_config.go:113-128, :197-206). So the plan's refresh picks up the API-set hostname before planning. `hostname` is Optional+Computed with `UseStateForUnknown` (internal/provider/resource_stackweaver_ansible_host.go:129-136), so the plan already holds the API value. The current implementation sends every planned attribute and replaces state with the response (:296-319), and it also passes this step. No write lands between plan and apply, so the step never tests AC-09's "another writer changed an unsent attribute after the plan". Only the unit tests in the same row cover that case.
PROPOSAL: Make the API write land between plan and apply. A custom check in the step's `ConfigPlanChecks.PreApply` runs after the saved plan and before apply (testing_new_config.go:133-149), and it can PATCH the hostname there. Otherwise, call the acceptance step a regression check and let AC-09 rest on the unit tests.

FINDING: F-02
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan, harness paragraph; Test Plan, AC-06 row
EVIDENCE: This traces to the R-1 F-05 revision. The AC-06 row runs step 1 with `ExternalProviders` source `vhco-pro/stackweaver` and step 2 with "the in-process factory under the same local name `stackweaver`". terraform-plugin-testing serves a factory at `registry.terraform.io/hashicorp/<name>` unless `TF_ACC_PROVIDER_NAMESPACE` is set (helper/resource/plugin.go:526-537, `getProviderAddr`). Step 2 therefore runs a different provider source address from the one step 1 recorded in state. A shared local name does not make the addresses equal. The proof then depends on Terraform moving the resource's state from `vhco-pro/stackweaver` to `hashicorp/stackweaver`, which nothing in the document states or establishes. If that move does not happen, the "empty plan" check exercises something other than the 0.4.1-to-this-build upgrade.
PROPOSAL: State that the upgrade test sets `TF_ACC_PROVIDER_NAMESPACE=vhco-pro`, or something equivalent, so both steps use `registry.terraform.io/vhco-pro/stackweaver`. Put this in the harness paragraph or the AC-06 row.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan, harness paragraph ("read `TFE_HOSTNAME`, `TFE_TOKEN` (an organization owner on the slot)")
EVIDENCE: The native client always uses HTTPS: `newNativeClient` builds `BaseURL: "https://" + host` (internal/provider/provider.go:207-215), and the go-tfe client also expects HTTPS. A worktree slot's API serves plain HTTP on localhost. Stackweaver's docs/internal/setup/worktree-parallel-dev.md:82 says a TLS terminator in front of the slot's API port is needed ("socat OPENSSL-LISTEN ... set `TFE_HOSTNAME=localhost:<port>`, and trust the certificate through `SSL_CERT_DIR`"). The harness tells the tests to read `TFE_HOSTNAME` "on the slot" but never says how they reach it over HTTPS. Pointed straight at the slot, every acceptance test fails at its first request.
PROPOSAL: Add to the harness paragraph that `TFE_HOSTNAME` points at a TLS terminator in front of the slot's API, using the recipe in worktree-parallel-dev.md, with the certificate trusted through `SSL_CERT_DIR`.

FINDING: F-04
KIND: factual
SEVERITY: nit
WHERE: frontmatter `covers`; Test Plan, harness paragraph; Test Plan, AC-01 row
EVIDENCE: The harness says fixtures are created "through the Stackweaver API with the `internal/stackweaver` client". AC-01 needs a run image, an agent pool and an identity binding (API routes `POST /organizations/:name/run-images` and `POST /agent-pools/:id/identity-bindings`, routes.go:968 at d3c04fd82). `internal/stackweaver/` at e585883 has no run image or identity binding service: its files are the ansible_* files plus client.go, codec.go, runner.go, vcs.go and webhook_events.go. The new exported client code will live in non-test files under `internal/stackweaver/`, and `covers` lists only specific ansible_* files and client.go there. The same applies to any shared acceptance helper under `internal/provider/` that does not match `resource_stackweaver_ansible_*_test.go`.
PROPOSAL: Widen `covers` to `internal/stackweaver/*.go`, or list the fixture client files and any shared acceptance helper file the harness adds.

FINDING: F-05
KIND: judgement
SEVERITY: nit
WHERE: Test Plan, AC-01 row
EVIDENCE: The row's `PreConfig` "creates an Ansible run image, an agent pool and an identity binding on that pool", then says "apply with both ids, change, remove from configuration". Changing each id needs a second Ansible run image and a second binding offered by the same pool. `checkTemplateIdentityOffered` (playbooks.go:1192-1214 at d3c04fd82) refuses a binding the template's pool does not offer. The row's fixture list does not include them.
PROPOSAL: Say the `PreConfig` creates two Ansible run images and two identity bindings on the pool, so the change step has a valid second value.

### R-3

FINDING: F-01
KIND: judgement
SEVERITY: should-fix
WHERE: Test Plan, AC-09 row (acceptance `TestAccStackweaverAnsibleHost_changedOnly`)
EVIDENCE: This comes from the R-2 F-01 revision, which dropped the R-2 row's "with a configuration that leaves `hostname` out" and added "the next plan shows it as drift". In terraform-plugin-testing v1.16.0 (go.mod:20), every non-destroy step runs a non-refresh plan and then a refresh plan after the apply. The step fails if either plan is non-empty and `ExpectNonEmptyPlan` is unset, and it fails if the refresh plan is empty and `ExpectNonEmptyPlan` is set (helper/resource/testing_new_config.go:258-337, :339-400). `hostname` is Optional+Computed with `UseStateForUnknown` (internal/provider/resource_stackweaver_ansible_host.go:129-136). The row does not say whether the configuration sets `hostname`, and the two cases give opposite results. If the configuration leaves it out, the refresh plan takes the API value, so the plan is empty and the drift appears only in the plan JSON's `resource_drift`. Then a test that reads "the next plan shows it as drift" as `ExpectNonEmptyPlan` fails a correct implementation. If the configuration sets it, the refresh plan reverts the hostname and the step fails unless `ExpectNonEmptyPlan` is set. The PreApply timing itself is right: `ConfigPlanChecks.PreApply` runs on the saved plan before `wd.Apply` (:135-149, :197-206).
PROPOSAL: Restore "with a configuration that leaves `hostname` out" and replace "the next plan shows it as drift" with a check that can be observed, for example a `PostApplyPostRefresh` plan check that finds the hostname change in the plan's resource drift while the plan stays empty. Or set `hostname` in the configuration and say the step sets `ExpectNonEmptyPlan`.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: frontmatter `covers`
EVIDENCE: This comes from the R-2 F-04 revision. `covers` now lists `internal/stackweaver/*.go`, which already matches the separate `internal/stackweaver/client.go` and `internal/stackweaver/ansible_*.go` entries, so those entries are redundant. It also adds `internal/provider/acceptance_helpers_test.go`, but no Design or Test Plan text names that file: `grep -n acceptance_helpers` on the document finds only frontmatter line 9. If the harness helper ends up under another name, `covers` misses it.
PROPOSAL: Drop the entries the glob covers, and either name `acceptance_helpers_test.go` in the Test Plan harness paragraph as the file holding the shared fixtures and factory, or replace it with a glob that matches the helper file the harness adds.

### R-4

NO FINDINGS

### R-5

TARGET: 0784004e7028ef344c358438157994bdd0696c3f

CRITERION: AC-01 A job template and an inventory source can set, change and clear `run_image_id` and `identity_binding_id`; after clearing, the API reports both unset and a refresh plans no change.
VERDICT: met
EVIDENCE: `/home/m/code/provider-acc/acc-env.sh go test ./internal/provider/ -run '^TestAccStackweaver' -count=1 -v` at 0784004 against slot 11 (Stackweaver f55ab24b2) on 2026-12-09. TestAccStackweaverAnsibleJobTemplate_runSettings and TestAccStackweaverAnsibleInventorySource_runSettings passed: set, change (planned as an update), clear with testAccCheckLevelRefsCleared reading both ids null through the API, then ExpectEmptyPlan. `go test ./internal/stackweaver/` passed TestJobTemplateCreateSendsRunSettings, TestJobTemplateCreateOmitsUnsetRunSettings, TestJobTemplateUpdateSendsChangeAndClear and TestInventorySourceSendsRunSettings, and `go test ./internal/provider/` passed TestLevelRefForUpdate. The request keys match the slot source (playbooks.go:274-275, :336-337; inventory_sources.go:133-135, :164-166; job_types.go:251-252, :470-471). Limitation: none.

CRITERION: AC-02 An inventory source's `sync_timeout` can be set, changed and removed, removal returning it to 0; a value outside 0 to 86400 fails at plan.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleInventorySource_syncTimeout passed (600, 1200, removal reads 0, empty plan). `go test ./internal/provider/ -run TestInventorySourceSyncTimeoutSchema -v` passed (optional, computed, default 0; -1 and 86401 refused; 0 and 86400 accepted). Limitation: the plan-time refusal is shown at schema validator level, not in an acceptance ExpectError step, which the Test Plan does not ask for.

CRITERION: AC-03 A VCS inventory can set, change and clear `identity_binding_id`; a static inventory that sets it fails at plan with the API's rule, and a static inventory without it applies with no `identity-binding-id` key in any request.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleInventory_identityBinding passed (VCS set, change, clear; static with the binding fails at plan; static without it applies). The "no key in any request" part rests on unit tests that passed in this review: TestInventoryCreateOmitsUnsetIdentityBinding, TestInventoryUpdateSetsClearsAndOmitsIdentityBinding (stackweaver) and TestInventoryIdentityForUpdate, TestInventoryIdentityConfigError (provider). Create sends the key only when type is vcs (resource_stackweaver_ansible_inventory.go Create) and update only when state type is vcs (inventoryIdentityForUpdate). Limitation: none.

CRITERION: AC-04 A `registry` credential with a username and password applies and imports, and the documented type list matches the API's.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleCredential_registry passed (create, refresh, import with ImportStateVerify). `go test ./internal/provider/ -run TestCredentialTypeDescriptionMatchesAPI` passed (exactly aws, azure, gcp, machine-ssh, registry, ssh, vault, vmware). website/docs/r/ansible_credential.html.markdown documents `registry` and no longer lists `scm`. Limitation: none.

CRITERION: AC-05 A job template schedule can set, change and remove each of `extra_vars`, `limit`, `tags` and `skip_tags`, and removing the last one leaves the API's config empty; setting one on a schedule of another type fails at plan.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleSchedule_launchValues passed. Unit tests TestAnsibleScheduleUpdateSendsEmptyConfig (stackweaver), TestScheduleLaunchConfig, TestScheduleLaunchValuesFromConfig and TestScheduleLaunchValuesTypeRule (provider) passed. The slot API accepts an empty config on every schedule type (core/services/ansible/schedule_config.go scheduleLaunchOverrides returns early on len(config)==0), so always sending `{}` on update does not break non-job_template schedules. Limitation: none.

CRITERION: AC-06 State written by provider 0.4.1 with a `config` string upgrades to the typed attributes with the same values, and a refresh plans no change once the configuration uses them.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleSchedule_upgradeFromConfig passed (step 1 ExternalProviders vhco-pro/stackweaver 0.4.1 with TF_ACC_PROVIDER_NAMESPACE=vhco-pro, step 2 in-process provider with typed attributes and ExpectEmptyPlan). TestScheduleConfigUpgradeV0 passed (values moved; unknown key and unparseable string fail naming the schedule). Limitation: none.

CRITERION: AC-07 An `inventory_sync` schedule on an eligible VCS inventory applies, reads back `inventory_id`, and after a run exposes `last_work_item_id` or `last_run_error`; changing `inventory_id` replaces the schedule; an ineligible inventory fails apply with the API's sentence.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleSchedule_inventorySync passed in 15.1s against the slot launcher and VCS fixture (replacement planned via ExpectResourceAction Replace). TestAnsibleScheduleInventorySync and TestScheduleInventoryIDIsForceNewTarget passed. Keys match the slot source (schedules.go:67, :100; job_types.go:291, :294, :306; scheduler.go:876-879). Limitation: none.

CRITERION: AC-08 A host or group write that meets the busy 409 succeeds on a later attempt without user action, and any other 409 fails at once with its detail.
VERDICT: met
EVIDENCE: `go test ./internal/stackweaver/ -count=1 -v` at 0784004 passed TestClientRetriesBusyInventory, TestClientDoesNotRetryOtherConflicts, TestClientGivesUpAfterSixBusyAttempts and TestClientStopsRetryingWhenContextEnds. Client.do (internal/stackweaver/client.go) compares APIError.Detail, decoded from errors[0].detail, with the exact sentence the slot API writes (core/repository/inventory_hand_write.go:21; hosts.go:360-361). Limitation: no live busy 409, as the Test Plan states.

CRITERION: AC-09 An update that changes only some of a host's or group's attributes sends only those attributes and succeeds when another writer changed an unsent attribute after the plan, leaving that writer's value on the server.
VERDICT: met
EVIDENCE: Same acceptance run: TestAccStackweaverAnsibleHost_changedOnly passed (hostname PATCHed in a PreApply check, the description-only apply succeeded, the API kept 10.42.0.7, PostApplyPostRefresh found it in resource_drift). Unit tests TestHostUpdateOptionsChangedOnly, TestGroupUpdateOptionsChangedOnly, TestHostStateAfterUpdateKeepsPlan, TestHostUpdateSendsOnlyGivenAttributes and TestGroupUpdateSendsOnlyGivenAttributes passed. Limitation: the group race is covered only at unit level, which the Test Plan accepts.

CRITERION: AC-10 The registry docs and `spec/` files for the seven resources describe every attribute above, the host and group spec files and registry pages state the busy retry and the changed-only update, and the README names the minimum Stackweaver version.
VERDICT: not met
EVIDENCE: I ran the AC-10 written check at 0784004. Every D1 to D7 attribute appears in its website/docs/r page and spec/resources file. The busy sentence, with line breaks folded, and the changed-only statement appear in all four host and group files. But README.md's Compatibility section (lines 46-68) names only "Stackweaver 5.97.0 or later" for v0.4.0 and the 0.4.x schedule upgrade note. It names no Stackweaver version carrying #1112 and #1165, and commit 3e2c7d4 says "The minimum Stackweaver version is added when the API releases". T16 is unticked. Limitation: none.

FINDING: F-01
KIND: factual
SEVERITY: nit
WHERE: Design, D7; internal/provider/resource_stackweaver_ansible_schedule.go stateFromSchedule
EVIDENCE: D7 says "Read takes `inventory_id` from the `inventory-id` attribute." stateFromSchedule keeps `InventoryID: prior.InventoryID` and reads `s.InventoryID` only on import, when every target in prior state is null, as it does for the other ForceNew targets. Because the API refuses a target change on PATCH, nothing a user does is affected.
PROPOSAL: Say in D7 that read keeps the prior target and takes `inventory-id` from the API only on import, like the other targets. No code change needed.

FINDING: F-02
KIND: judgement
SEVERITY: nit
WHERE: internal/provider/resource_stackweaver_ansible_job_template_test.go:86-109; resource_stackweaver_ansible_inventory_source_test.go:70-75; resource_stackweaver_ansible_host_test.go:145; resource_stackweaver_ansible_schedule_test.go:156, :244-268
EVIDENCE: T17's evidence records "a fixed name left by a failed destroy" as one cause of the first failed run. The fix in 6831e73 and d198fa8 named only some objects uniquely. The tests above still use fixed names such as "tf-acc-jt-run-settings", "tf-acc-src-run-settings", "tf-acc-host-changed-only" and "tf-acc-inv-sync-a", while acceptance_helpers_test.go:71 already has a unique-name helper. After one failed destroy, the next run fails for every user of the shared organization until someone cleans up by hand.
PROPOSAL: Build these names with the existing unique-name helper, as the inventory identity test does.

### R-6

CRITERION: AC-01 A job template and an inventory source can set, change and clear `run_image_id` and `identity_binding_id`; after clearing, the API reports both unset and a refresh plans no change.
VERDICT: met
EVIDENCE: `acc-env-v2.sh go test ./internal/provider -run '^TestAccStackweaverAnsible' -count=1 -json` ran at the target against isolated Stackweaver slot 4 (`70610744d`). Both run-settings tests passed. Each set and changed both IDs, cleared them, read both unset through the API, and verified an empty plan. The native client request tests passed in the uncached unit run.

CRITERION: AC-02 An inventory source's `sync_timeout` can be set, changed and removed, removal returning it to 0; a value outside 0 to 86400 fails at plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleInventorySource_syncTimeout` passed on slot 4, setting 600, changing to 1200, then removing the setting and reading 0. `TestInventorySourceSyncTimeoutSchema` passed in the uncached provider run. It exercised the registered plan validator directly, accepting 0 and 86400 and rejecting -1 and 86401.

CRITERION: AC-03 A VCS inventory can set, change and clear `identity_binding_id`; a static inventory that sets it fails at plan with the API's rule, and a static inventory without it applies with no `identity-binding-id` key in any request.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleInventory_identityBinding` passed on slot 4 for VCS set, change and clear, static plan refusal, and static apply without a binding. The uncached native client tests verified that unset create and update requests omit the key and that a VCS clear sends JSON null.

CRITERION: AC-04 A `registry` credential with a username and password applies and imports, and the documented type list matches the API's.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleCredential_registry` passed on slot 4, verifying create, refresh and import with password excluded from import comparison. `TestCredentialTypeDescriptionMatchesAPI` passed. The registry page and resource spec list the same eight types accepted by the Stackweaver 5.143.0 credential handler.

CRITERION: AC-05 A job template schedule can set, change and remove each of `extra_vars`, `limit`, `tags` and `skip_tags`, and removing the last one leaves the API's config empty; setting one on a schedule of another type fails at plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleSchedule_launchValues` passed on slot 4. It checked the API config after setting and changing all four values, read an empty config after removal, and observed the plan refusal for `limit` on a `playbook_sync` schedule. `TestAnsibleScheduleUpdateSendsEmptyConfig` passed in the uncached native client run and verified that clearing sends an explicit `{}`.

CRITERION: AC-06 State written by provider 0.4.1 with a `config` string upgrades to the typed attributes with the same values, and a refresh plans no change once the configuration uses them.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleSchedule_upgradeFromConfig` passed on slot 4. Provider 0.4.1 wrote the state, and the target provider produced an empty plan with equivalent typed configuration under the same provider address. `TestScheduleConfigUpgradeV0` passed in the uncached provider run. The acceptance proof covers the supported string values. F-01 records a separate failure on a later update to a schedule with legacy numeric data.

CRITERION: AC-07 An `inventory_sync` schedule on an eligible VCS inventory applies, reads back `inventory_id`, and after a run exposes `last_work_item_id` or `last_run_error`; changing `inventory_id` replaces the schedule; an ineligible inventory fails apply with the API's sentence.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleSchedule_inventorySync` passed on slot 4. It applied against a synced VCS inventory, checked the target ID, refreshed to read `last_work_item_id` after run-now, applied after checking the replacement action, and observed the API's refusal for a static inventory. `TestAnsibleScheduleInventorySync` passed and verified wire decoding of `inventory-id` and omission of immutable targets on PATCH. The live run exercised the work-item branch.

CRITERION: AC-08 A host or group write that meets the busy 409 succeeds on a later attempt without user action, and any other 409 fails at once with its detail.
VERDICT: met
EVIDENCE: `go test ./internal/stackweaver ./internal/provider -count=1 -json` passed at the target. The native client tests observed identical request bodies on retry, success after two busy responses, immediate return with the duplicate-name detail, six attempts when busy persisted, and cancellation. The retry detail matched Stackweaver 5.143.0 `core/repository/inventory_hand_write.go:21`. The tests used a local HTTP server to supply the busy response.

CRITERION: AC-09 An update that changes only some of a host's or group's attributes sends only those attributes and succeeds when another writer changed an unsent attribute after the plan, leaving that writer's value on the server.
VERDICT: met
EVIDENCE: The host and group request-body tests passed in the uncached native client run. `TestAccStackweaverAnsibleHost_changedOnly` passed on slot 4 and verified that the provider kept the hostname written after planning. `go test -overlay group-overlay.json ./internal/provider -run '^TestReviewGroupChangedOnly$' -count=1 -json` also passed on slot 4. The temporary review test changed a group's description after planning a variables-only update, observed a successful apply, and verified that the API retained the other writer's description.

CRITERION: AC-10 The registry docs and `spec/` files for the seven resources describe every attribute above, the host and group spec files and registry pages state the busy retry and the changed-only update, and the README names the minimum Stackweaver version.
VERDICT: met
EVIDENCE: A scripted text check passed across all fourteen registry and spec files and `README.md`. The four host and group files contain the busy detail and describe changed-only updates. `README.md:73` names Stackweaver 5.143.0. Git ancestry checks confirmed that the 5.143.0 tag contains both named API changes.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: `internal/provider/resource_stackweaver_ansible_schedule.go:138`, `internal/provider/resource_stackweaver_ansible_schedule.go:592`, `website/docs/r/ansible_schedule.html.markdown:118`
EVIDENCE: Scope says “Not handled: `extra_vars` values other than strings” and states that nested values read back as JSON text. A live review check wrote numeric `retries = 3` with provider 0.4.1, then observed an empty upgrade plan with `retries = "3"` in the typed configuration. Changing only the cron expression subsequently replaced the API's number with a JSON string. Terraform reported a successful apply even though an unchanged launch value changed type.
PROPOSAL: Omit `config` on updates when the launch values are unchanged. Keep sending an explicit empty config when the user removes the final launch value.

FINDING: F-02
KIND: factual
SEVERITY: nit
WHERE: `internal/provider/resource_stackweaver_ansible_host_test.go:145`, `internal/provider/resource_stackweaver_ansible_inventory_source_test.go:70`, `internal/provider/resource_stackweaver_ansible_job_template_test.go:86`, `internal/provider/resource_stackweaver_ansible_schedule_test.go:244`
EVIDENCE: These acceptance fixtures still create inventories with fixed names. Stackweaver 5.143.0 enforces inventory name uniqueness within an organization in `core/models/ansible_inventory.go:49`. An interrupted run that leaves an inventory behind can prevent the next run from reaching its assertions.
PROPOSAL: Generate these fixture names with the existing `testAccName` helper and reuse the generated names throughout each test.

### R-7

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D9, AC-09, Test Plan AC-09 and AC-10 rows, Task T15, `spec/resources/stackweaver_ansible_group.md` acceptance criterion 5
EVIDENCE: Removing `parent_id` passes `""` to the client, which omits the parent relationship (`internal/provider/resource_stackweaver_ansible_group.go:283-291`, `internal/stackweaver/ansible_group.go:184-192`). Stackweaver 5.143.0 passes `clearParent=false` to `UpdateGroup` (`backend/internal/api/v2/handlers/ansible/groups.go:222-240`). D9 then records the planned null as if the group had been detached. Apply can report success, and the next refresh restores the parent. The group spec promises in-place detachment, and T15's check only proves that `""` reaches the client options.
PROPOSAL: Require an actionable diagnostic when configuration removes an existing parent, and align the group spec with the API's supported in-place reparenting. Add an AC-09 check that catches a successful apply which leaves the parent attached.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `goal`, Owner summary, Scope schedule item, Design D7, `spec/resources/stackweaver_ansible_schedule.md` schema and actions, `website/docs/r/ansible_schedule.html.markdown` Attributes Reference
EVIDENCE: The goal promises that every user-configurable schedule setting can be managed. Stackweaver 5.143.0 creates schedules enabled and exposes enable and disable actions (`core/services/ansible/scheduler.go:1004-1010`, `backend/internal/api/v2/routes/ansible_routes.go:529-530`). The provider makes `status` computed-only (`internal/provider/resource_stackweaver_ansible_schedule.go:347-350`), while the resource spec says users can configure it. A user can satisfy every criterion and still need to pause an inventory sync schedule outside Terraform.
PROPOSAL: Resolve whether declarative enable and disable belong in this feature. If included, specify and test how the provider reconciles status through the API actions. If excluded, narrow the goal and make the resource spec agree with the registry docs.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D5, AC-05, Test Plan AC-05 and AC-10 rows, `website/docs/r/ansible_schedule.html.markdown` `extra_vars` argument, provider schema description for `extra_vars`
EVIDENCE: The registry page and schema describe schedule `extra_vars` as replacing the template's variables. Stackweaver 5.143.0 merges overrides by key, retaining template keys that the schedule omits and preserving priority variable-set values (`core/services/ansible/job.go:1141-1149,1163-1179`, `core/services/variable/service_ansible.go:148-164`). A user who sets `{}` expecting to clear template variables still runs with them. The AC-05 proof reads the stored config and never inspects the launched job, so it can pass with the wrong contract documented.
PROPOSAL: Specify the per-key merge and what `{}` does. Add a launch check with one overridden template key and one untouched template key, and align the schema and registry descriptions with that behavior.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Context API background on inventory sync schedules, Design D7, Test Plan AC-07 row, Task T18, `spec/resources/stackweaver_ansible_schedule.md` `inventory_id` row
EVIDENCE: The D7 revision requires the API's rule at plan time. Stackweaver 5.143.0 and `70610744d` both define the refusal as `an inventory_sync schedule takes only inventory-id` (`core/services/ansible/scheduler.go:880,989`). The new proof, task evidence and resource spec use `inventory_id`. The acceptance regex at `internal/provider/resource_stackweaver_ansible_schedule_test.go:380` would reject the exact API sentence and accepts the provider's different one.
PROPOSAL: Use the exact API sentence in the diagnostic and its checks. Name the Terraform arguments separately in the remediation text.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D1 and D3, AC-01 and AC-03, Test Plan AC-01 and AC-03 rows, the affected registry and resource specs
EVIDENCE: The design permits optional strings and only describes null or removal as Terraform's inherit input. A module can pass `""` explicitly. Stackweaver interprets that as clearing the selection (`d3c04fd82`, `backend/internal/api/v2/levelrefs/levelrefs.go:29-40` and `backend/internal/api/v2/handlers/ansible/inventories.go:191-193`). The provider schemas accept `""`, while their state mappings turn the resulting unset reference into null. The distinction between a planned empty string and returned null can fail apply after the API has accepted the write. The proof only removes the argument.
PROPOSAL: Define the Terraform contract for explicit empty IDs. If null is the supported inherit input, reject `""` at plan time with that instruction and add a check for it.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `status` and `status_description`, Design D5 and D7, Test Plan AC-05 and AC-07 rows, Acceptance Criteria AC-01 through AC-10, Review Log
EVIDENCE: The frontmatter identifies D5 and D7 as revised after R-6. The export still says `in-progress` and carries all criterion ticks and prior evidence. The latest owner acceptance names R-4 at `c374b09`. The pinned `conventions/feature-documents.md:72-75,119-120` requires a move to `draft` before a normative revision, renewed acceptance and a reset of the criterion ticks and evidence.
PROPOSAL: Record this revised baseline as `draft`, clear the criterion ticks and their attached evidence, and retain the prior results in review history. Record owner acceptance of the revised baseline before moving it to `planned`.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Design D6, AC-07, Test Plan AC-07 row
EVIDENCE: D6 promises `last_run_error` in Terraform state. The live proof checks only the successful run's `last_work_item_id`. Its ineligible inventory case fails at schedule creation and never exercises a failed run (`internal/provider/resource_stackweaver_ansible_schedule_test.go:317-347`). `TestAnsibleScheduleDecodesTrackingAttributes` stops at the native client, so dropping the provider's state mapping for `last_run_error` would leave both checks green.
PROPOSAL: Require separate proof that a failed run's `last-run-error` reaches Terraform state. A provider refresh check with a representative API response can cover the mapping.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter `goal`, opening summary, Design D8, AC-08, Test Plan AC-08 row
EVIDENCE: AC-08 promises that a write encountering the busy 409 succeeds on a later attempt. D8 correctly returns the final 409 after six busy responses and stops on cancellation. The proof itself expects a failure when all attempts are refused, so the criterion and its proof describe different guarantees.
PROPOSAL: State that the provider retries the busy response within the defined budget and succeeds if the API accepts a retry. Make exhaustion, cancellation and immediate return of other conflicts explicit in AC-08.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Owner summary, frontmatter `status_description`, Design Compatibility and rollback, Tasks T16, T18 and T19
EVIDENCE: The owner summary says the API changes are still on branches and nothing has been executed. The local Stackweaver tag `5.143.0` resolves to `bbe361db5` and contains `6f96951fe`, and the document already records earlier acceptance runs and remaining verification. The summary also says existing configurations need only a rename, while D5 replaces one JSON argument with up to four typed arguments and defines upgrade error cases.
PROPOSAL: Update the owner summary with the shipped API floor, distinguish prior runs from checks pending on this revision, and explain the configuration rewrite and state upgrade conditions before asking for acceptance.

### R-8

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-07, Test Plan AC-07 row, `spec/resources/stackweaver_ansible_schedule.md` read contract
EVIDENCE: D7 says refresh reads `inventory_id` from the API. Stackweaver 5.143.0 clears the schedule's inventory foreign key when the inventory is deleted (`core/models/fk_delete_rules.go:187`) and omits `inventory-id` from GET after that (`backend/internal/api/v2/handlers/ansible/schedules.go:340-342`). The provider retains the prior ID on ordinary refresh and reads the API value only on import (`internal/provider/resource_stackweaver_ansible_schedule.go:686-709`). Terraform can report an empty plan for a schedule that no longer has a target. The AC-07 proof uses a healthy target throughout refresh and passes with this behavior.
PROPOSAL: Specify that refresh clears `inventory_id` when the API omits it. Extend AC-07 to check that deleting the target out of band exposes the missing target and that configuring an eligible replacement plans to replace the schedule.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D5, Open Questions, Test Plan AC-05 row, `spec/resources/stackweaver_ansible_schedule.md` update contract
EVIDENCE: D5 says omitting `config` on an unrelated edit preserves the stored launch values. Stackweaver 5.143.0 loads the schedule, applies the patch to that copy and writes back every column except the run columns and inventory target (`core/services/ansible/scheduler.go:1059-1095`, `core/repository/ansible_schedule.go:147-160`, `core/repository/update_loaded.go:12-17`). A description edit can restore an older `config` or undo a concurrent disable if that other write lands between the load and save. The AC-05 proof has no concurrent writer.
PROPOSAL: State the preservation guarantee for sequential updates and document the concurrent-write limit. If concurrent preservation is required, make Stackweaver update only the fields the patch names and prove that a concurrent launch-value edit and disable both survive.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `goal`, Owner summary, Scope schedule item, Open Questions, Task T25, `spec/resources/stackweaver_ansible_schedule.md` schema and actions
EVIDENCE: The revision leaves the schedule enablement decision in a bullet beginning `OQ-1`. The pinned convention recognizes only headings matching `^### Q\d+: `, and applying that expression to the section found zero questions. The gate can therefore proceed without the decision the owner summary says is pending. The resource spec also promises a configurable `status`, while the provider schema makes it computed-only (`internal/provider/resource_stackweaver_ansible_schedule.go:347-350`).
PROPOSAL: Record the decision under a recognized `### Q1: ...` heading and fold the owner's answer into the goal, scope and resource spec. If the owner includes declarative enablement, define what happens between create and disable, since Stackweaver creates schedules enabled.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D9 and Compatibility and rollback, AC-09, Test Plan AC-09 row, README compatibility
EVIDENCE: Compatibility says D9 works against `d3c04fd82`. At that revision the API loads and rewrites the host or group row (`core/services/ansible/inventory.go:349-375,440-472`, `core/repository/ansible_inventory.go:645-646,729-730`). Sending fewer PATCH attributes cannot preserve an unsent field changed during that server-side read and write. Stackweaver 5.143.0 uses the locked, named-column path (`core/services/ansible/inventory.go:412-447,570-617`), and the test plan runs against a stack with that change.
PROPOSAL: State that the provider can send a changed-only PATCH to the older API and that the concurrent-write guarantee requires #1165. Keep the compatibility statement aligned with the README's supported floor.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D9, AC-09, Test Plan AC-09 row, Task T22, group resource spec and registry page
EVIDENCE: The revision rejects null `parent_id` but accepts `parent_id = ""` (`internal/provider/resource_stackweaver_ansible_group.go:284-309`). The client omits the parent relationship for `""` (`internal/stackweaver/ansible_group.go:184-191`), and the provider records the planned empty string after the update (`internal/provider/resource_stackweaver_ansible_group.go:335-346`). A module that uses `""` to indicate no parent can therefore get a successful apply while the group remains attached. The test only removes the argument.
PROPOSAL: Define and enforce the contract for an explicit empty `parent_id`, including when a module supplies it. Test that changing an attached group to `""` fails at plan and leaves its parent unchanged.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `goal`, Scope, Design D9, AC-09, inventory, host and group resource specs
EVIDENCE: The goal promises every user-configurable API attribute, but Stackweaver 5.143.0 accepts arbitrary JSON values in inventory, host and group `variables` (`core/models/ansible_inventory.go:24-25` and the respective request handlers). The provider converts numbers, booleans and objects to strings on read (`internal/stackweaver/ansible_inventory.go:190-205`) and sends string-valued maps on write. For example, changing a group's variables through Terraform can turn an Ansible integer into a string even when the user meant to keep that key unchanged. The inventory resource spec advertises `map(string→any)` at line 49.
PROPOSAL: Either preserve JSON types in the affected resources or narrow the parity promise and describe the string-map behavior in their contracts. Add a check using a non-string inventory variable so the promised behavior is observable.

FINDING: F-07
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and Compatibility and rollback, AC-06, Test Plan AC-06 row, README upgrade section, schedule resource spec and registry page
EVIDENCE: AC-06 promises that state written by 0.4.1 with a `config` string upgrades with the same values. D5 and the test plan explicitly require upgrade failure for an unknown key. Provider 0.4.1 accepts arbitrary JSON object keys (`v0.4.1:internal/provider/stackweaver_json.go:21-32`), so state written by that provider against a permissive server can hit the failure path. Rewriting the HCL alone leaves the old state string for the upgrader to reject.
PROPOSAL: Limit AC-06's successful migration promise to the supported legacy object shape. Add a separate check for rejected state and document a verified recovery path for affected users.

FINDING: F-08
KIND: factual
SEVERITY: blocking
WHERE: Context API background on inventories, Design D3, AC-03, Test Plan AC-03 row, Task T7, `spec/resources/stackweaver_ansible_inventory.md`
EVIDENCE: AC-03 calls for the API's rule, and the resource spec presents the sentence as such. The cited Stackweaver handler begins `identity-binding-id is set only on an inventory of type vcs` (`d3c04fd82:backend/internal/api/v2/handlers/ansible/inventories.go:47-53`). The provider and acceptance regex use `identity_binding_id` in the sentence (`internal/provider/resource_stackweaver_ansible_inventory.go:121-123`, `internal/provider/resource_stackweaver_ansible_inventory_test.go:128`). The proof would reject the exact API sentence.
PROPOSAL: Use the API sentence in the diagnostic and proof. Name the Terraform argument separately in the remediation text.

FINDING: F-09
KIND: factual
SEVERITY: blocking
WHERE: Design D6, AC-07 and AC-10, Test Plan AC-07 and AC-10 rows, schedule schema, resource spec and registry page
EVIDENCE: The schema and registry page say `last_work_item_id` is empty outside `inventory_sync` runs (`internal/provider/resource_stackweaver_ansible_schedule.go:406-408`, `website/docs/r/ansible_schedule.html.markdown:114-115`). Stackweaver 5.143.0 also records a work item for `inventory_source` and `playbook_sync` runs (`core/services/ansible/scheduler.go:422-451,476-477`), and the provider maps that relationship without filtering by schedule type. AC-10's attribute-presence check accepts the incorrect description.
PROPOSAL: Describe `last_work_item_id` as the work item recorded for the last run when one exists. Make the documentation check verify which schedule types can populate it.

FINDING: F-10
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `covers`, Design D1 and D3, Task T21
EVIDENCE: T21 added `internal/provider/stackweaver_level_reference.go` and its test. The changed resource schemas delegate their empty-ID validation to that helper. Neither file matches `covers`, so a later change to the validator or its proof alone can escape the pinned convention's review freshness check.
PROPOSAL: Add both files to `covers` so changes to the shared validator or its proof affect review freshness.

FINDING: F-11
KIND: factual
SEVERITY: should-fix
WHERE: Design D9, AC-09, Test Plan AC-09 row, Tasks T14 and T15
EVIDENCE: The host proof covers a response that differs from the planned state and a concurrent edit after planning. The group proof covers the PATCH body, and its live test covers parent removal. Returning the full response from the group update would still pass those checks but can fail Terraform apply when another writer changed an unsent group field. R-6 records a group race check run through a temporary overlay. That check is absent from the current proof.
PROPOSAL: Keep a repeatable group check that exercises the resource update with a changed unsent response field. Assert both that the other writer's value survives on the server and that Terraform accepts the apply.

FINDING: F-12
KIND: factual
SEVERITY: should-fix
WHERE: Design Compatibility and rollback, AC-10, Test Plan AC-10 row, Tasks T16 and T17
EVIDENCE: The pinned `conventions/delivery.md:111-117` requires the feature document to name affected release artifacts and a pre-merge check that rebuilds them through their publication path. This plan checks source, runs acceptance tests with the in-process provider and greps the docs. It gives no release-path check for the signed provider packages that `.github/workflows/release.yml` publishes for Terraform Registry ingestion.
PROPOSAL: Name the provider packages and Registry documentation, link their release path, and add a pre-merge package build check that exercises the release configuration without publishing.

### R-9

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Scope schedule item, Design D10, AC-11, Test Plan AC-11 row, schedule resource spec and registry page
EVIDENCE: AC-11 requires a schedule configured with `enabled = false` to be disabled after apply. The new D10 explicitly allows apply to succeed with a warning while the schedule remains enabled and Terraform state reports `enabled = false`. `TestScheduleCreateDisableRefusedWarns` requires that outcome (`internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go:174-186`). Stackweaver inserts the schedule enabled and makes it eligible for cron immediately (`70610744d:core/services/ansible/scheduler.go:1004-1039`, `:298-354`). A failed disable can therefore leave a playbook running on its normal cadence after a successful apply until someone takes corrective action.
PROPOSAL: Require the API to confirm the schedule is disabled before apply reports success, and test a refused disable through Terraform. If creating it enabled even briefly is unacceptable, raise atomic disabled creation as an owner decision and make the criterion and public docs reflect that decision.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Scope schedule item, Design D10, Test Plan AC-11 row, schedule resource spec and registry page
EVIDENCE: The new D10 combines `UseStateForUnknown` with updating state from the API's actual status. When `enabled` is omitted, the modifier puts the prior boolean into the saved plan. If an operator disables the schedule after planning an unrelated edit, the provider sends no status action and returns `enabled = false` from the PATCH response, although the saved plan requires `true` (`internal/provider/resource_stackweaver_ansible_schedule.go:408-414,653-678,713-722`). Terraform can reject the result after the edit has already been saved. The AC-11 checks never change an omitted `enabled` between plan and apply.
PROPOSAL: Leave unconfigured `enabled` unknown on updates so the provider can record the live value. Add a saved-plan check that changes status through the API before apply and verifies that the unrelated edit succeeds and the external status change survives.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Scope, Owner summary, Design D5, AC-06, Test Plan AC-06 row, README upgrade section, schedule resource spec and registry page
EVIDENCE: The accepted D-04 entry says the upgrader “refuses a stored `config` with keys other than the four launch values.” AC-06 still promises that state written by 0.4.1 with a `config` string upgrades with the same values. Provider 0.4.1 accepted arbitrary keys in that object (`v0.4.1:internal/provider/stackweaver_json.go:21-32`), and the AC-06 proof explicitly expects rejection for an unknown key. The criterion requires success for a case the proof requires to fail.
PROPOSAL: Restrict AC-06's successful migration promise to legacy objects with the four supported keys and value types. Retain the rejection check and the agreed follow-up.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D10, Test Plan AC-11 row
EVIDENCE: The new refusal example uses “the inventory must sync successfully once before it can be synced on a schedule” for an existing schedule whose inventory became ineligible. At `70610744d`, create requires an applied sync, the applied sequence never decreases, and enable checks the same inventory (`core/services/ansible/scheduler.go:887-902,986-996,1108-1118`). Removing the repository or path produces the VCS eligibility sentence, and deleting the inventory produces `inventory not found`. The fake API in `internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go:223-229` supplies the never-synced sentence without establishing a reachable state.
PROPOSAL: Use a reachable refusal from the pinned API, such as enabling a disabled schedule after its target inventory was deleted. Verify both the diagnostic and the state retained from the successful PATCH.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D10, AC-11, Test Plan AC-11 row, schedule resource spec
EVIDENCE: The new enablement path sends a PATCH even when `enabled` is the only change (`internal/provider/resource_stackweaver_ansible_schedule.go:638-667`). At `70610744d`, PATCH recalculates and saves the next run from the current time, while the disable action only changes status (`core/services/ansible/scheduler.go:1088-1095,1134-1136`). A pause-only apply can therefore advance a due run before the disable request is attempted. If disable is refused, the schedule stays enabled with its next run already advanced. The test requires the PATCH for a toggle-only update.
PROPOSAL: Send only the status action for a toggle-only update. Use a separate test for an update that changes both status and a PATCH field, including partial failure after the PATCH succeeds.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Design D3, AC-03, Test Plan AC-03 row, Task T28
EVIDENCE: The revised AC-03 proof calls the refusal a plan error. The acceptance step uses `ExpectError` without `PlanOnly`, and its pattern checks only the opening words (`internal/provider/resource_stackweaver_ansible_inventory_test.go:140-143`). The full-sentence unit check calls the helper directly (`:50-58`). Both checks could pass if the refusal moved from planning to apply, or if the provider's actual diagnostic lost the latter part of the API sentence.
PROPOSAL: Make the acceptance step plan-only and require the complete API sentence followed by the Terraform remedy. Add must-pass and must-fail examples to the Test Plan row.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Owner summary, Design D4, AC-04, Test Plan AC-04 row, credential resource spec and registry page
EVIDENCE: D4 calls `password` write-only. The provider declares it as an ordinary Optional, Sensitive attribute (`internal/provider/resource_stackweaver_ansible_credential.go:188-192`), so Terraform stores it in state. The registry page and resource spec call state the only place the value exists after apply (`website/docs/r/ansible_credential.html.markdown:19-24`, `spec/resources/stackweaver_ansible_credential.md:42-46`). The API also persists an encrypted copy (`70610744d:backend/internal/api/v2/handlers/ansible/credentials.go:245-266`, `core/models/ansible_credential.go:53-59`). This distinction matters to operators rotating a registry token or handling backups.
PROPOSAL: Say that Terraform retains the sensitive value in state and Stackweaver stores it encrypted without returning it through the API. Include that distinction in the AC-04 documentation check.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter `status_description`, Owner summary, Tasks T30-T32, Review Log
EVIDENCE: The revised summary says the follow-ups still await the owner's direction, although `545297d` records that decision. It also says full acceptance follows acceptance, while T32 records a pre-acceptance run without the provider commit. The branch adds the enablement implementation in `18b901c` before adding D10 to the draft in `86dbdfc`. The latest owner acceptance in the Review Log is for R-4, and the pinned feature-document convention requires renewed acceptance before implementation resumes on a revised baseline.
PROPOSAL: Record the owner's follow-up decision and identify the enablement work and test run as pre-acceptance evidence, with the tested provider commit if it can be established. Distinguish that evidence from verification against the eventual accepted baseline.

### R-10

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Scope schedule item, Design D10, AC-11, Test Plan AC-11, Task T33, schedule resource spec and registry page
EVIDENCE: A real toggle-only plan can leave `description` unknown because it is Optional and Computed and has no default or plan modifier (`internal/provider/resource_stackweaver_ansible_schedule.go:298-302`, Terraform Plugin Framework v1.19.0 `internal/fwserver/server_planresourcechange.go:191-200,250-252`). The update compares that unknown with the known prior description and sends a PATCH with an empty description before the action (`resource_stackweaver_ansible_schedule.go:645-660`). This can clear a description set through the UI and recalculate the next run. The request-count test copies the description from prior state into its hand-built plan (`resource_stackweaver_ansible_schedule_enabled_test.go:237-255`). The live test checks status and the Terraform action, so an extra PATCH can pass unnoticed (`resource_stackweaver_ansible_schedule_test.go:546-560`).
PROPOSAL: Treat an unknown unconfigured description as absent from the PATCH. Test a toggle with `description` omitted and a nonempty description on the server, and assert that the only write is the status action.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Scope `extra_vars` limit, Design D5, AC-06, Test Plan AC-05 and AC-06, Tasks T10, T19 and T35, README upgrade section, schedule resource spec and registry page
EVIDENCE: AC-06 requires a legacy `config` with any unsupported value type to fail upgrade. The AC-05 proof deliberately writes `extra_vars = { retries = 3 }` with provider 0.4.1 and requires that same state to upgrade so Terraform can edit the description (`internal/provider/resource_stackweaver_ansible_schedule_test.go:415-449`). The upgrader calls the read converter, which turns the number into `"3"` (`resource_stackweaver_ansible_schedule.go:146-162,229-255`). The AC-06 proof checks rejection of an unknown key only. Both rows can pass while the value-type rejection promised by AC-06 fails.
PROPOSAL: Define which legacy values the upgrader rejects and which it converts, then align AC-06 and the upgrade docs. If legacy non-string `extra_vars` must be rejected, seed the AC-05 numeric fixture through the API after migration and add a separate upgrade rejection check.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Scope disabled-create limit, Design D10, AC-11, Test Plan AC-11, Tasks T33 and T35, schedule resource spec and registry page
EVIDENCE: AC-11 promises that a failed disable leaves no schedule behind. D10 allows deletion to fail and the test requires null Terraform state even in that case (`internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go:210-225`). Canceling the apply after create is one way to reach this outcome. The disable and cleanup DELETE use the same canceled context (`resource_stackweaver_ansible_schedule.go:568-579`, `internal/stackweaver/client.go:173-186`). The schedule can remain enabled outside Terraform state, and a retry can create another one. The Scope limit says “if the disable fails, the provider deletes it again.”
PROPOSAL: Give cleanup a bounded context that survives cancellation of the apply. Make the criterion distinguish confirmed deletion from unconfirmed cleanup, document how to recover the named schedule before retrying, and test cancellation and cleanup failure.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D9, AC-09, Test Plan AC-09, Tasks T22 and T27, group resource spec and registry page
EVIDENCE: D9 recommends removing `parent_id` and using `terraform apply -replace` to recreate the group without a parent. Terraform first asks the provider to plan against the existing state and returns provider errors before selecting the replacement action. The provider's `ModifyPlan` refuses that first plan whenever the existing group has a parent and the planned parent is null (`internal/provider/resource_stackweaver_ansible_group.go:291-302,326-339`). AC-09 checks refusal and parent retention, so it can pass while the documented recovery fails. [Terraform v1.14.7 planning source](https://github.com/hashicorp/terraform/blob/v1.14.7/internal/terraform/node_resource_abstract_instance.go#L900-L1065)
PROPOSAL: Replace the `-replace` advice with a verified recreation procedure that explains what happens to host memberships and child groups. Exercise the procedure against an attached group before documenting it.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Scope schedule item, Design D10, AC-11, Test Plan AC-11, schedule resource spec and registry page
EVIDENCE: D10 compares the planned `enabled` value with prior Terraform state. If both are `false` and someone enables the schedule after a description edit is planned, the provider applies the edit, skips the disable action, and returns `enabled = true` from the PATCH response (`internal/provider/resource_stackweaver_ansible_schedule.go:645-698,733-743`). Terraform can reject the result after the edit has been saved, with the schedule still running. The saved-plan test covers only the case where `enabled` is omitted (`resource_stackweaver_ansible_schedule_test.go:596-627`).
PROPOSAL: Define how a configured `enabled` value is reconciled when the live status changes after planning. Add a saved-plan check with `enabled = false` and an external enable before apply.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Design D4, AC-04, Test Plan AC-04, Task T35, credential schema, credential resource spec and registry page
EVIDENCE: D4 and the AC-04 proof say Stackweaver never returns the password through the API. The credential CRUD responses omit it, but the authenticated launcher pull-credential endpoint returns the decrypted registry password to authorized launchers (`70610744d:backend/internal/api/v2/handlers/runner_agent_images.go:114-172`, `backend/internal/api/v2/routes/routes.go:1670`). The Terraform schema also describes `password` as write-only for host or SCM access, and the spec and registry attribute tables still call it write-only (`internal/provider/resource_stackweaver_ansible_credential.go:188-192`, `spec/resources/stackweaver_ansible_credential.md:64-72`, `website/docs/r/ansible_credential.html.markdown:121-124`). The proposed documentation check can pass by finding the state disclosure elsewhere on the page.
PROPOSAL: Qualify the no-readback guarantee to credential CRUD responses and name authorized launcher access. Describe `password` consistently as a sensitive attribute retained in Terraform state, and check its schema and attribute descriptions as part of AC-04.

FINDING: F-07
KIND: factual
SEVERITY: blocking
WHERE: Background API contract, Design D6 and Compatibility and rollback, Test Plan AC-07 and AC-10, schedule schema, schedule resource spec and registry page
EVIDENCE: Compatibility says all of D6 works against `d3c04fd82`, but that revision has no `last-run-error` response attribute. At `70610744d`, the API records a reason for an `inventory_sync` occurrence that requests no work (`core/services/ansible/scheduler.go:426-477,548-587`, `backend/internal/api/v2/handlers/ansible/schedules.go:326-338`). The provider schema and public docs describe the attribute as a general explanation of why the last run requested no work. A failed inventory-source or playbook sync can leave it empty, and the mocked refresh test proves decoding only.
PROPOSAL: State that `last_run_error` reports the reason an `inventory_sync` occurrence requested no work and requires the #1112 API. Use that scope in the schema and public docs, and name it in the AC-10 check.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design D5 and D9, AC-05 and AC-09, Test Plan AC-05 and AC-09
EVIDENCE: The launch-value and group-parent proofs promise a plan-time refusal. The corresponding negative steps use `ExpectError` without `PlanOnly` (`internal/provider/resource_stackweaver_ansible_schedule_test.go:148-165`, `internal/provider/resource_stackweaver_ansible_group_test.go:125-130`). They can accept the same provider diagnostic from apply. The group test checks the parent after the failure, which still passes if the provider refuses before sending an update during apply.
PROPOSAL: Make the negative steps plan-only and retain the parent readback check. Include must-pass and must-fail examples for the diagnostic patterns in the Test Plan rows.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter `covers`, Scope schedule item, Design D5 and D7, Task T16, schedule resource spec example
EVIDENCE: The branch changes `examples/resources/stackweaver_ansible_schedule/resource.tf:8-20` to use the typed launch values and to list `inventory_id`, and the resource spec points readers to it. The example is absent from `covers` and from the task that updates the public examples and docs. A later change can restore `config` in this example without changing a covered path.
PROPOSAL: Add the schedule example to `covers` and name its verification in the documentation task.

### R-11

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Scope disabled-create limit, Design D10, AC-11, Test Plan AC-11, schedule resource spec and registry page
EVIDENCE: The Scope limit says a schedule configured `enabled = false` is enabled “from its create until the disable that follows.” Stackweaver inserts the enabled schedule before writing the 201 response (`70610744d:core/services/ansible/scheduler.go:1004-1039`, `70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:286-307`). If the connection drops after insertion, the client can lose the response and schedule ID. The provider returns a generic create error before reaching disable or cleanup, leaving an enabled schedule outside Terraform state (`internal/stackweaver/ansible_schedule.go:266-272`, `internal/provider/resource_stackweaver_ansible_schedule.go:558-575`). AC-11 tests cancellation during disable, after the provider has received the ID.
PROPOSAL: Specify how an operator locates and recovers a possibly committed create before retrying. Add a check that saves the schedule on the server and loses the create response, and require the diagnostic to report the uncertain outcome.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D10, AC-11, Test Plan AC-11
EVIDENCE: AC-11 promises that a schedule configured `enabled = false` is disabled after a successful apply even if someone enabled it between plan and apply. A saved plan with no action for that schedule never calls its Update method, so it cannot reconcile the later change. D10 places reconciliation inside Update, and `TestAccStackweaverAnsibleSchedule_externalEnableReconciled` forces an update by changing `description` (`internal/provider/resource_stackweaver_ansible_schedule_test.go:770-784`). That proof can pass while the criterion's no-op case remains impossible.
PROPOSAL: Limit the saved-plan guarantee to applies that write the schedule. State what a fresh plan does when it observes a configured schedule enabled outside Terraform.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D10, AC-11, Test Plan AC-11, Task T37, schedule schema and resource spec
EVIDENCE: With `description` omitted, `UseStateForUnknown` copies its prior value into the saved plan. If someone edits the description after a toggle-only plan, the action can succeed and return the new description. The provider then writes that description into the apply result, where it conflicts with the known value in the saved plan (`internal/provider/resource_stackweaver_ansible_schedule.go:299-304,683-709,744-749`). `TestScheduleToggleKeepsUnknownDescription` injects an unknown description and gives the server the same value as prior state, so it cannot expose this failure (`internal/provider/resource_stackweaver_ansible_schedule_enabled_test.go:364-383`). This case sends only the action and has no PATCH.
PROPOSAL: Define how the action-only apply preserves the saved plan's known description while leaving the concurrent server edit intact. Exercise a real saved plan with `description` omitted, change the description through the API before apply, and check that the toggle succeeds and the edit survives.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Scope disabled-create limit, Design D10, AC-11, Test Plan AC-11, schedule create diagnostic and registry page
EVIDENCE: D10 says a confirmed deletion means “nothing runs,” and the provider tells the operator exactly that (`internal/provider/resource_stackweaver_ansible_schedule.go:586-587`). The Scope limit explicitly says the schedule “can fire if a run falls due in that moment.” Stackweaver can already have launched a job by then, and its delete operation only deletes the schedule row (`70610744d:core/services/ansible/scheduler.go:343-354,408-420,1139-1142`, `70610744d:core/repository/ansible_schedule.go:274-277`). The registry page also says the provider deletes the schedule after a failed disable without mentioning that cleanup can be unconfirmed (`website/docs/r/ansible_schedule.html.markdown:93-101`).
PROPOSAL: Make the diagnostic and registry page distinguish confirmed schedule removal from unconfirmed cleanup. Explain that a job or sync already started can continue, and check that the confirmed-deletion diagnostic makes no guarantee about prior runs.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D4, Test Plan AC-04, Task T40
EVIDENCE: The R-10 revision corrected the public credential documentation and updated the AC-04 proof, but D4 still says Stackweaver “never returns it through the API” (`plan/features/ansible-resources-api-parity.md:249-254`). The pinned API decrypts and returns the registry password to authorized launchers (`70610744d:backend/internal/api/v2/handlers/runner_agent_images.go:114-172`). The AC-04 proof explicitly requires D4 to describe that launcher access, so the current document fails its own written check.
PROPOSAL: Limit the no-readback guarantee to credential CRUD responses and record the authorized launcher access in D4.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5, AC-06, Test Plan AC-06, README upgrade section, schedule resource spec and registry page
EVIDENCE: AC-06 and the upgrade docs say every stored `config` that is not a JSON object fails upgrade. Provider 0.4.1 accepted blank strings and the JSON literal `null` as empty configuration and could echo either string into state (`v0.4.1:internal/provider/stackweaver_json.go:21-32,60-68`, `v0.4.1:internal/provider/resource_stackweaver_ansible_schedule.go:216-220,383-386`). The new upgrader still treats both as empty. Its test expressly requires a blank string to succeed (`internal/provider/resource_stackweaver_ansible_schedule.go:230-252`, `internal/provider/resource_stackweaver_ansible_schedule_launch_test.go:94-103`).
PROPOSAL: State which legacy empty forms migrate to unset launch arguments and which malformed values fail. Align the upgrade docs and test omitted, blank and literal `null` state separately.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Design D5, AC-06, Test Plan AC-06, Tasks T10, T11 and T39
EVIDENCE: The unit tests call `upgradeScheduleConfigV0` directly, and the acceptance step checks an empty plan after normal refresh (`internal/provider/resource_stackweaver_ansible_schedule_launch_test.go:85-104,175-191`, `internal/provider/resource_stackweaver_ansible_schedule_test.go:225-243`). Refresh independently fills all four launch fields from the API (`internal/provider/resource_stackweaver_ansible_schedule.go:772-779`). Both checks can pass if the state upgrader stops carrying a parsed field into Terraform state.
PROPOSAL: Check the registered state upgrader's returned state before refresh. Seed all four supported keys and assert that each arrives in its schema-version-1 attribute.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design D10, AC-10 and AC-11, Test Plan AC-10, schedule resource spec
EVIDENCE: The per-resource spec says the provider calls the status action when the planned value differs from state (`spec/resources/stackweaver_ansible_schedule.md:54,91`). D10 requires comparison with the PATCH response when there is one. Those rules give opposite results when Terraform has `false` in both plan and state and the API reports `enabled` after PATCH. The AC-10 check can pass by finding the `enabled` attribute while the resource contract still describes the old behavior.
PROPOSAL: Update the resource spec to describe the comparison with the PATCH response and the fallback to prior state. Make the AC-10 check verify that behavior as well as the attribute's presence.

### R-12

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5, AC-06, Test Plan AC-06, Task T44, README upgrade section, schedule resource spec and registry page
EVIDENCE: AC-06 requires a stored JSON literal `null` to upgrade successfully and also requires a `config` that is not a JSON object to fail. The R-11 revision added the success case while leaving the blanket failure rule in AC-06 and the upgrade docs (`README.md:87-91`, `spec/resources/stackweaver_ansible_schedule.md:59-66`, `website/docs/r/ansible_schedule.html.markdown:125-130`). The proof explicitly expects `null` to succeed (`internal/provider/resource_stackweaver_ansible_schedule_launch_test.go:232-247`).
PROPOSAL: State that the four legacy empty forms are exceptions to the rejection rule. Use the same rule in AC-06, D5 and the upgrade docs.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D2, D3, D5 and D7, AC-02, AC-03 and AC-05, Test Plan AC-02, AC-03, AC-05 and AC-07, inventory, inventory source and schedule resource specs
EVIDENCE: The plan-time guarantees are unconditional, but Terraform can receive values that resolve only during apply. A schedule whose `type` comes from a resource created in the same apply can resolve to either `job_template` or `playbook_sync`. With `limit` set, the same plan inputs can therefore produce a valid or invalid configuration. The schedule validator defers an unknown type, and the inventory validator defers an unknown type or binding (`internal/provider/resource_stackweaver_ansible_schedule.go:180-186,210-222`, `internal/provider/resource_stackweaver_ansible_inventory.go:127-136`). The Test Plan uses known values for the refusals. [HashiCorp validation documentation](https://developer.hashicorp.com/terraform/plugin/framework/validation)
PROPOSAL: Require plan-time refusals when the relevant values are known and define how the provider refuses invalid values that resolve during apply. Add a check with a value that resolves only during apply and verify the refusal occurs before a write.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context API background, Design D7, AC-07, Test Plan AC-07, schedule schema, resource spec and registry page
EVIDENCE: The `inventory_id` descriptions list a VCS inventory in the organization with a repository, path and a successful sync, but omit a VCS connection (`internal/provider/resource_stackweaver_ansible_schedule.go:381-385`, `spec/resources/stackweaver_ansible_schedule.md:45`, `website/docs/r/ansible_schedule.html.markdown:74-76`). Stackweaver explicitly rejects a nil `VCSConnectionID` at schedule creation, even when the repository and path are populated (`70610744d:core/services/ansible/scheduler.go:887-902`). D3 already describes VCS inventories without a connection, and the AC-07 refusal fixture covers only a static inventory.
PROPOSAL: Define eligibility with all of the API's prerequisites. Add a refusal check for a VCS inventory with repository and path set but no connection.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D5, Test Plan AC-05, Tasks T10, T11 and T39
EVIDENCE: The API-parity lens requires the API's refusal sentences. Stackweaver refuses nonempty launch config with `config is not accepted for playbook_sync schedules; send an empty config` (`70610744d:core/services/ansible/schedule_config.go:40-47,982-983` for the validation rule and `70610744d:core/services/ansible/scheduler.go:982-983` for its create caller). The AC-05 pattern instead requires the provider's separate sentence beginning `extra_vars, limit, tags and skip_tags apply only a job_template schedule's launch` (`internal/provider/resource_stackweaver_ansible_schedule_test.go:124-143`). The proof rejects a diagnostic that preserves only the API sentence.
PROPOSAL: Require the plan diagnostic to preserve the API sentence and append the Terraform argument names as the remedy. Align the passing and failing examples with that contract.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D6, AC-07, Test Plan AC-07, Task T23
EVIDENCE: The refresh fixture requires Terraform to read both a nonempty `last-run-error` and a `last-work-item` for the same occurrence (`internal/provider/resource_stackweaver_ansible_schedule_read_test.go:20-33`). The pinned API clears the work item when it records a reason and sets a work item only on the success path. The fixture also uses the create-time refusal for an inventory that has never synced as the recorded run error (`70610744d:core/services/ansible/scheduler.go:484-488,548-587,875-880`). The live test checks work-item success and target deletion separately, so it can pass if Terraform retains a stale work-item ID after a run that requests no work (`internal/provider/resource_stackweaver_ansible_schedule_test.go:346-387`).
PROPOSAL: Use separate API-shaped responses for the two outcomes. Extend the existing live test to run the schedule after deleting its target and verify that refresh reports `the inventory was deleted` and clears any prior work-item ID.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Design D7, AC-10, Test Plan AC-10, Task T16, schedule resource spec and spec index
EVIDENCE: The schedule resource spec tells users to set a required `organization_id` and includes it in its first acceptance example, although the resource reads `organization` from provider configuration and exposes no `organization_id` argument. The spec also marks `timezone` required even though the provider defaults it to `UTC` (`spec/resources/stackweaver_ansible_schedule.md:34-47,99-106`, `internal/provider/resource_stackweaver_ansible_schedule.go:282-336,518-530`). The index still lists four schedule target types (`spec/README.md:216`). AC-10's attribute-presence checks can pass while the per-resource example fails Terraform validation.
PROPOSAL: Correct the schedule schema table, acceptance example and index. Check the resource spec's example and required arguments against the actual provider schema.

### R-13

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D2, AC-02, Test Plan AC-02, Tasks T4, T5 and T46, inventory source resource spec and registry page
EVIDENCE: AC-02 requires every out-of-range `sync_timeout` to fail at plan. The provider uses `int64validator.Between`, which skips unknown values, and its create and update guards check only the image and binding selections (`internal/provider/resource_stackweaver_ansible_inventory_source.go:243-248,320-325,409-445`). If an upstream value first resolves to 86401 during apply, the provider sends it and Stackweaver rejects the request. The API's refusal is `sync-timeout must be zero (inherit) or a number of seconds up to 86400 (24 hours)`, which the generic plan validator does not preserve (`70610744d:core/settings/timeout.go:23-30`). The proof exercises the bounds only with known values.
PROPOSAL: Require the API's refusal sentence at plan for known values and at apply before a write for late values. Exercise both paths, including a late invalid value on update.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Owner summary, Design D1 to D3 and Compatibility and rollback, README upgrade guidance, Test Plan AC-10
EVIDENCE: The owner summary identifies settings the pilot already configures outside Terraform, but the upgrade instructions cover only schedules. On the first plan after upgrading, an existing inventory source with a custom API timeout and no `sync_timeout` in HCL can plan a reset to 0. Existing run-image and binding selections can likewise plan clears when the refreshed API IDs are present and the new arguments are absent. Those are the intended removal semantics in D1 to D3, and they also apply when the arguments were unavailable in the previous provider.
PROPOSAL: Tell upgrading users to add any existing image, binding and timeout selections they want to keep before their first apply. Verify the upgrade guidance against a previously managed resource with settings configured through the API.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D5, AC-05, Test Plan AC-05
EVIDENCE: The acceptance test changes all four launch values and then removes all four together (`internal/provider/resource_stackweaver_ansible_schedule_test.go:163-209`). The update unit test changes or removes a solitary `extra_vars` map (`internal/provider/resource_stackweaver_ansible_schedule_launch_test.go:135-170`). Both can pass if an update retains a removed `limit` while any other override remains. The scheduled job would then keep using a stale host restriction.
PROPOSAL: Add a partial-removal step that removes `limit` while keeping another override. Require the API response to omit `limit` and retain the other value.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D8, AC-08, Test Plan AC-08, Tasks T2 and T3
EVIDENCE: `TestClientStopsRetryingWhenContextEnds` replaces the production wait with a fake that cancels the context and immediately returns `context.Canceled` (`internal/stackweaver/client_test.go:137-153`). It verifies that the retry loop propagates an error from its wait function. It still passes if the production `sleepContext` ignores cancellation and waits out the entire backoff (`internal/stackweaver/client.go:102-112`).
PROPOSAL: Exercise the production wait with a cancelled context and a long backoff. Require a prompt cancellation result and no further request.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Context API background, Design D7, AC-10, Test Plan AC-10, schedule resource spec Wire contract
EVIDENCE: Context says schedule reads return both `inventory-id` and the `inventory` relationship. The per-resource wire contract lists `inventory-id` but omits `inventory` from its response relationships (`spec/resources/stackweaver_ansible_schedule.md:74-80`). The pinned API emits `relationships.inventory` with type `ansible-inventories` when the target exists (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:340-342,372-375`). The AC-10 checks can pass with the incomplete wire contract.
PROPOSAL: Record the `inventory` relationship and its JSON:API type in the resource spec. Keep the provider's refresh mapping tied to the `inventory-id` attribute as D7 specifies.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter `covers`, Test Plan AC-01, AC-03, AC-05, AC-07, AC-09 and AC-10, Tasks T46 and T48
EVIDENCE: The pinned convention requires `covers` to list paths whose changes can affect the feature. The list omits `internal/provider/stackweaver_apply_refusals_test.go`, which T46 and five proof rows rely on, and `spec/README.md`, which T48 and AC-10's proof require. Changes to either can invalidate the feature's proof without matching a covered path.
PROPOSAL: Add both paths to `covers`.

### R-14

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context API background, Scope host and group item, Design D8 and Compatibility and rollback, AC-08, Test Plan AC-08 and AC-10, Tasks T2, T3 and T16, host and group resource specs and registry pages
EVIDENCE: The API-parity lens requires the provider to follow Stackweaver's retry contract. At Stackweaver `bbe361db5`, `backend/internal/api/v2/handlers/ansible/hosts.go:355-372` defines `inventory-busy` as the JSON:API error code clients retry, and `docs/internal/plans/features/ansible/inventory-hand-edit-sync-ordering.md:348` explicitly applies that rule to this provider. D8 keys the retry on the detail sentence. The client follows D8 and discards the error code (`internal/stackweaver/client.go:150-156,206-220`). The proof can pass while a legitimate busy response with revised wording fails without a retry.
PROPOSAL: Require HTTP 409 with JSON:API code `inventory-busy` and preserve the detail in the final diagnostic. Prove that the code still triggers a retry with different wording and that the same wording without the code fails immediately.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design introduction, D5 and D7, AC-05, Test Plan AC-05 and AC-07, Task T46, schedule resource spec and registry page
EVIDENCE: The design promises late validation before any write, while the schedule schema makes `type` and its target IDs replacement attributes (`internal/provider/resource_stackweaver_ansible_schedule.go:300-343,399-404`). When an existing job-template schedule is replaced and the new type resolves to `playbook_sync` with `limit` still set, Terraform's default replacement order can delete the old schedule before the replacement reaches the refusal. The provider sends the DELETE independently of the guard in Create (`:524-535,675-695`). The live proof starts with no schedule to preserve (`internal/provider/resource_stackweaver_ansible_schedule_test.go:601-645`). [Terraform replacement ordering](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#create_before_destroy)
PROPOSAL: Specify how a replacement with late-invalid inputs preserves the existing schedule, and test that its original ID is still readable after the refusal. If the provider cannot guarantee that under Terraform's default replacement order, state the boundary in the criterion and document a procedure that preserves the schedule.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D5, AC-05, Test Plan AC-05, Task T46, schedule resource spec and registry page
EVIDENCE: The design defers validation when a relevant value is unknown. `scheduleLaunchValues.any()` nevertheless counts an unknown launch value as present, and `ValidateConfig` uses that result to reject a known non-job type (`internal/provider/resource_stackweaver_ansible_schedule.go:113-116,181-187,435-449`). A module can pass an optional `limit` expression that is unknown at plan and resolves to null at apply. The plan rejects that valid configuration. The late-value proof makes the schedule type unknown and supplies a known `limit`, so it misses the reverse case.
PROPOSAL: Reject known non-null launch values at plan and check unresolved values once they become known. Prove that a known non-job type with a late null passes and that the same configuration with a late non-null value receives the refusal before a schedule write.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Scope `extra_vars` limit, Design D5, AC-06, Test Plan AC-06, schedule upgrade guidance
EVIDENCE: Scope says “a nested value is read back as its JSON text,” and AC-06 requires a number to become its text. Provider 0.4.1 could store the original JSON string verbatim (`v0.4.1:internal/provider/stackweaver_json.go:60-68`). The upgrader decodes it into `map[string]any` with `json.Unmarshal` and then re-encodes each non-string value (`internal/provider/resource_stackweaver_ansible_schedule.go:139-161,246-253`). The intermediate `float64` turns `9007199254740993` into `9007199254740992`, including inside nested values. Schedule reads use the same numeric decoding (`internal/stackweaver/ansible_schedule.go:176,319-325`, `internal/stackweaver/codec.go:64-76`). The AC-06 proof uses only small integers.
PROPOSAL: Preserve numeric precision when converting stored JSON to strings, and test a large integer both directly and inside an object. Keep the existing string-map limit.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-02 and AC-10, Tasks T51 and T52, inventory source resource spec and registry page
EVIDENCE: The registry page says an out-of-range `sync_timeout` fails at plan (`website/docs/r/ansible_inventory_source.html.markdown:81-83`), and the resource spec describes only plan-time validation (`spec/resources/stackweaver_ansible_inventory_source.md:57`). D2, AC-02 and the late-value acceptance step also place the refusal at apply when the value is unknown at plan. The AC-10 check can pass by finding the attribute without checking when the refusal occurs.
PROPOSAL: State both validation paths in the two published references and check that wording under AC-10.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-08 and Task T53
EVIDENCE: `TestClientCancelDuringBusyBackoff` starts the 100 ms deadline before sending the request (`internal/stackweaver/client_test.go:178-199`). If the server receives the request but the deadline expires before the client consumes the 409, `Client.do` can return a wrapped deadline error with one recorded request without entering backoff (`internal/stackweaver/client.go:150-159,184-192`). That satisfies the test. The separate `sleepContext` test calls a one-hour wait synchronously and checks elapsed time only after it returns (`internal/stackweaver/client_test.go:159-169`).
PROPOSAL: Trigger cancellation after the client enters its real backoff and give the test an independent short deadline. Require the context error and exactly one request.

### R-15

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-07, Test Plan AC-07 and AC-10, schedule resource spec Schema and Create, registry page Argument Reference and Replacing a schedule
EVIDENCE: The registry page promises that the target matches `type` and that a known violation stops a replacement at plan. Changing an existing `inventory_sync` schedule to `job_template` while leaving `inventory_id` as its sole target passes the provider's target checks. The exactly-one validator counts one target, and the type-specific check returns immediately for types other than `inventory_sync` (`internal/provider/resource_stackweaver_ansible_schedule.go:219-228,334-337,518-527`). Terraform can then delete the old schedule before Stackweaver refuses the new one with `job-template-id is required for job_template schedules` (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:183-188`). AC-07 tests the reverse mismatch only.
PROPOSAL: Require the selected type's target before a replacement plan can proceed, using the API's missing-target sentence where applicable. Test changing an existing inventory sync schedule to a job template schedule while retaining only `inventory_id`, and verify that the original ID remains readable after the plan fails.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context API background on inventory hand writes, Scope host and group item, Design D8 and Compatibility and rollback, AC-08, Test Plan AC-08 and AC-10, Tasks T3 and T56
EVIDENCE: R-14 changed D8 and AC-08 to require the `inventory-busy` code, while Scope still requires a retry based on the detail and Compatibility still describes the detail as the trigger. Stackweaver reserves the code for this retryable 409 (`bbe361db5:backend/internal/api/v2/handlers/ansible/hosts.go:355-372`). The revised `TestClientRetriesOnBusyCode` explicitly requires the old detail without the code to fail after one request (`internal/stackweaver/client_test.go:254-286`). Following Scope would fail that proof and miss a coded response with revised wording.
PROPOSAL: Use HTTP 409 with JSON:API code `inventory-busy` throughout the current specification. Keep the detail as diagnostic text and identify T3's detail match as superseded by T56.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design introduction, D5 and D7, AC-05, Test Plan AC-05 and AC-07, Task T58, schedule resource spec and registry page Replacing a schedule
EVIDENCE: The R-14 revision explains that a late launch-value refusal can follow deletion of the old schedule, but D7 and its published reference still promise the late target refusal before any request without stating that the promise applies to the new schedule. Both checks run in the same Create guard, and the old schedule's DELETE runs independently (`internal/provider/resource_stackweaver_ansible_schedule.go:231-245,538-549,689-706`). AC-07's late-value proof calls the guard without a replacement. AC-05's replacement test exercises the late refusal only with `create_before_destroy` and restores valid configuration before checking that the next apply deletes the deposed original (`internal/provider/resource_stackweaver_ansible_schedule_test.go:741-762`).
PROPOSAL: State the replacement boundary for both refusals and tie deposed-object cleanup to a subsequent successful apply. Add a default-order late-invalid replacement case that checks the refusal and whether the original ID survives.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Design D8, AC-08, Test Plan AC-08, Tasks T53 and T56
EVIDENCE: The AC-08 proof still calls for `context.DeadlineExceeded` before 900 ms and then requires `context.Canceled` within 500 ms for the same test. The R-14 revision added the second expectation without removing the first. The revised test waits for the server to flush the response, sleeps 100 ms and cancels. The signal comes from the server, so it leaves open whether the client has finished reading the error and entered backoff. A cancellation during the response read can also return `context.Canceled` with one recorded request (`internal/stackweaver/client_test.go:192-250`, `internal/stackweaver/client.go:155-165,189-197`).
PROPOSAL: Replace the superseded procedure with one expectation. Signal from the client when it enters the production wait, then cancel and require a prompt `context.Canceled` result and exactly one request.

### R-16

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-05, Test Plan AC-05 and AC-07, Task T61, schedule resource spec Schema, registry page Argument Reference and Replacing a schedule
EVIDENCE: `scheduleTargetRequiredError` accepts a known empty string because it checks only `IsNull()`. The exactly-one validator counts the empty string as a set target, and the create client omits it from the request (`internal/provider/resource_stackweaver_ansible_schedule.go:244-259,555-565`, `internal/stackweaver/ansible_schedule.go:126-130`). Stackweaver treats an empty target as missing (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:183-253`, `core/services/ansible/scheduler.go:905-910`). A replacement with `inventory_id = ""` can therefore delete the old schedule before the API refuses the create, even though the value was known at plan. The AC-07 proof uses null targets for the missing-target cases.
PROPOSAL: Treat an empty target as missing at plan and apply, using the API's missing-target sentence. Add a replacement test with a known empty target that requires the plan to fail and the original schedule to remain readable.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-07, Test Plan AC-07, schedule resource spec Schema and Read, registry page `inventory_id`
EVIDENCE: Stackweaver accepts uppercase UUIDs through `uuid.Parse` and serializes the inventory ID in lowercase with `.String()` (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:246-252,340-342`). The provider echoes the configured spelling after create, then overwrites it with the API spelling on refresh. `inventory_id` is a plain string with `RequiresReplace` (`internal/provider/resource_stackweaver_ansible_schedule.go:447-452,777-796`). A valid uppercase inventory ID can therefore replace the schedule on every subsequent plan even though the target never changed.
PROPOSAL: Compare inventory IDs by UUID value while retaining the configured spelling when it names the same target. Prove that an uppercase ID settles to an empty plan and that a different UUID or a deleted target still plans replacement.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5, AC-06, Test Plan AC-06, Tasks T10, T11 and T43, README and schedule upgrade guidance
EVIDENCE: AC-06 promises a no-change plan after migrating a legacy object containing the four supported keys. Provider 0.4.1 sent a parsed `config` for any schedule type (`v0.4.1:internal/provider/resource_stackweaver_ansible_schedule.go:216-236`), and the older API stored it without checking the type (`be102f244:core/services/ansible/scheduler.go:602-654`). A stored `playbook_sync` schedule with `{"limit":"web"}` qualifies under AC-06, but D5 refuses the equivalent typed configuration. Stackweaver also refuses to run that schedule until its stored config is cleared (`70610744d:core/services/ansible/scheduler.go:396-405`, `core/services/ansible/schedule_config.go:40-47`). The upgrade acceptance test covers a job template only (`internal/provider/resource_stackweaver_ansible_schedule_test.go:229-257`).
PROPOSAL: Limit the no-change promise for nonempty legacy config to job-template schedules. Document and test an in-place cleanup for other schedule types that clears the obsolete config and keeps the existing schedule ID.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter goal, Scope, Design D1, AC-01, Test Plan AC-01, job template schema, resource spec and registry page `retention_days`
EVIDENCE: The goal promises parity for every user-configurable job-template attribute, and the job-template docs tell users to omit `retention_days` to inherit. On update, omission produces a nil pointer and the client leaves out `retention-days`, so the API retains the override (`internal/provider/resource_stackweaver_ansible_job_template.go:389-395,590`, `internal/stackweaver/ansible_job_template.go:385-387`). The API clears an override only when it receives a negative value, then reads it back as null (`70610744d:backend/internal/api/v2/handlers/ansible/playbooks.go:1334-1339,1675`). Configuring a negative value directly leaves Terraform with a known negative plan value and a null result. The proposed job-template proofs exercise clearing the two new references only.
PROPOSAL: Include retention inheritance in the parity criteria. When a configured override is removed, send the API clear value and verify that the API returns null and the next plan is empty.

### R-17

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary upgrade guidance, Design D1 and Compatibility and rollback, AC-01, Test Plan AC-01, T68, README upgrade guidance, job template retention_days schema, resource spec and registry page
EVIDENCE: Provider v0.4.1 accepted negative retention_days and sent them on create. At Stackweaver 70610744d, playbooks.go:1124 stores that value on create, while playbooks.go:1334-1339 clears the override on update. CleanupExpiredJobs only deletes jobs when effective retention is positive (core/repository/ansible_job.go:612-626). An existing negative override therefore protects old jobs from expiry. The new diagnostic tells an upgrading user to remove the argument, which sends -1 and makes the template inherit. With a positive organization retention, following that advice can delete previously retained jobs and their events.
PROPOSAL: Distinguish the API's create and update behavior. Tell upgrading users with a stored negative override to set retention_days = 0 to preserve their history, and to remove the argument only when they intend to inherit. Add an upgrade check for a template created with a negative override.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter goal, Owner summary, Scope schedule item, Design D7, AC-07, Test Plan AC-07 and AC-10, schedule resource spec Schema and Read, registry page Argument Reference, Replacing a schedule and Import
EVIDENCE: The API clears the target when any of the five schedule target kinds is deleted (Stackweaver 70610744d, core/models/fk_delete_rules.go:179-187). The provider only reconciles inventory_id on an ordinary refresh. It carries the four other target IDs forward from state, even when the API omits a deleted job template, inventory source or playbook relationship (backend/internal/api/v2/handlers/ansible/schedules.go:357-375 and internal/provider/resource_stackweaver_ansible_schedule.go:783-815). A schedule for one of those targets can therefore keep a dead target in state and show an empty plan. The API omits the workflow target even when it exists, so that case also cannot be reconciled or imported faithfully.
PROPOSAL: Extend the deleted-target rule and proof to the three other targets already visible in GET responses. Record workflow readback as an API gap that requires a response field before the feature can claim parity for that target.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design introduction, D5 and D7, AC-05, Test Plan AC-05 and AC-07, T61, T63 and T66, schedule resource spec Schema, registry page Argument Reference and Replacing a schedule
EVIDENCE: The exactly-one check returns as soon as it sees any unknown target (internal/provider/resource_stackweaver_ansible_schedule.go:260-275). A replacement with type = "job_template", known nonempty job_template_id and inventory_source_id, and an unknown playbook_id passes the target checks at plan even though it already has two targets. It fails at apply regardless of how playbook_id resolves. Under the default replacement order, Terraform can delete the old schedule before the provider reports a violation it could already determine at plan. The AC-05 and AC-07 rows cover fully known conflicts and genuinely late conflicts, leaving this case open.
PROPOSAL: Require plan-time refusal when two targets are already known to be set, regardless of other unknown targets. Add a replacement check that verifies the old schedule still answers 200 after that plan fails.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D3, AC-03, Test Plan AC-03, T6 and T7, README settings upgrade guidance, inventory resource spec and registry page
EVIDENCE: The inventory's type is Optional and Computed and carries the existing value in the plan when omitted (internal/provider/resource_stackweaver_ansible_inventory.go:235-242). The new binding validation reads raw configuration and treats an omitted type as static (lines 127-137 and 157-167). An existing VCS inventory managed with type omitted therefore cannot add identity_binding_id, including when following the README upgrade instructions. The API checks the stored inventory type on update, and the proof only exercises a VCS configuration with an explicit type.
PROPOSAL: Validate the binding against the effective type on update, and apply the static default when creating an inventory with no type. Add a case that imports a VCS inventory and sets or changes its binding without adding a type argument.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D7, Test Plan AC-07, T66, schedule resource spec Schema, registry page Argument Reference and Replacing a schedule
EVIDENCE: D7 calls a known empty target missing, and the AC-07 row says one target plus an empty one passes. The proof checks only the count helper on an inventory_source schedule (internal/provider/stackweaver_apply_refusals_test.go:280-307). The separate inventory_sync validator rejects any known non-null foreign target, including an empty string (internal/provider/resource_stackweaver_ansible_schedule.go:217-225), even though the create encoder omits empty target fields (internal/stackweaver/ansible_schedule.go:122-130).
PROPOSAL: Define how an empty nonmatching argument should behave for each schedule type. If it means omission, make both validation and replacement planning treat it that way. Add a plan test for an inventory_sync schedule with a valid inventory_id and an empty nonmatching target.

### R-18

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D1 and Compatibility and rollback, AC-01, Test Plan AC-01 and AC-10, T68 and T71, README upgrade guidance, job template resource spec and registry page
EVIDENCE: An existing template can have `retention-days = 0` set through the API while its Terraform configuration omits `retention_days`. Provider 0.4.1 omits the field on update in that case (`v0.4.1:internal/provider/resource_stackweaver_ansible_job_template.go:532-535`). The proposed provider reads the override into state and sends `-1` on the next apply (`internal/provider/resource_stackweaver_ansible_job_template.go:120-125,664-673`). The API clears the override, so positive organization retention can permanently delete older jobs and their events (`70610744d:backend/internal/api/v2/handlers/ansible/playbooks.go:1334-1339`, `70610744d:core/repository/ansible_job.go:612-649`). The upgrade test starts with an explicitly configured `-1`, and the README warning covers that case.
PROPOSAL: Specify how an upgrade preserves an existing keep-forever override when the configuration already omits the argument. Add a check that starts with provider 0.4.1, sets `0` through the API, upgrades with unchanged configuration, and verifies that the override survives.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-05 and AC-07, Test Plan AC-05, AC-07 and AC-10, schedule resource spec Schema and registry page Replacing a schedule
EVIDENCE: The registry page says a known violation of the preceding rules fails at plan and preserves the schedule. Those rules include inventory eligibility. The provider checks only the target's presence and its correspondence to the schedule type (`internal/provider/resource_stackweaver_ansible_schedule.go:252-267,531-563`). A replacement that names a known static inventory passes those checks. Under the default replacement order, Terraform can delete the existing schedule before Stackweaver refuses the create (`70610744d:core/services/ansible/scheduler.go:887-902,986-995`). The test plan checks an ineligible create and a replacement with an eligible inventory. [Terraform replacement ordering](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#create_before_destroy)
PROPOSAL: State which checks can preserve the old schedule at plan and which Stackweaver performs only on create. Cover a replacement with a known ineligible inventory and document how operators can verify the target before replacing a working schedule.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D9, AC-09, Test Plan AC-09, group resource spec Schema and registry page Argument Reference
EVIDENCE: The design promises late parent validation before any write. Changing `inventory_id` forces group replacement, and an unknown `parent_id` that resolves to `""` is refused in Create (`internal/provider/resource_stackweaver_ansible_group.go:112-116,167-176`). Under the default replacement order Terraform can delete the old group first. That delete removes its host memberships and clears its children's parent links (`70610744d:core/models/fk_delete_rules.go:119,203`). The proposed proof invokes Create and Update directly, so it cannot detect the preceding Delete (`internal/provider/stackweaver_apply_refusals_test.go:166-171`). [Terraform replacement ordering](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#create_before_destroy)
PROPOSAL: Define the late refusal boundary for group replacement, including the effect on memberships and child links. Add a replacement scenario that verifies the old group's fate when the new parent resolves to an empty string.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5, AC-06, Test Plan AC-06, README and schedule registry upgrade guidance, schedule resource spec Schema
EVIDENCE: AC-06 promises an empty plan after changing the configuration to match the upgraded launch values. Provider 0.4.1 can keep the exact configured JSON in state even though its write decoder rounds `9007199254740993` to `9007199254740992`. Its refresh equality check also decodes both sides through `float64`, so it can retain the original state string (`v0.4.1:internal/provider/stackweaver_json.go:21-32,47-79`). The upgraded provider preserves the original digits during state upgrade, then replaces them on refresh with the rounded API value. The pinned API also decodes stored schedule config through `json.Unmarshal` (`70610744d:core/models/ansible_schedule.go:44-54`). The two proposed precision tests feed exact digits separately into the upgrader and a mock GET, so both can pass while a real upgrade produces a diff.
PROPOSAL: Define how the upgrade handles a value already rounded by the old provider or the API. Test state upgrade followed by refresh, and document when migrating the original configuration produces a corrective plan.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D4, Test Plan AC-04 and AC-10, T16, `spec/README.md` credential row
EVIDENCE: Test Plan AC-04 says no page calls `password` write-only. The credential entry in `spec/README.md:208` still describes "write-only secrets", while `internal/provider/resource_stackweaver_ansible_credential.go:188-192` declares `password` as an ordinary sensitive attribute that Terraform stores in state. The proof names the resource spec but omits the index.
PROPOSAL: Update the index to distinguish secrets omitted from credential responses from sensitive values retained in Terraform state. Include the index in the AC-04 documentation check.

### R-19

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1, AC-01, Test Plan AC-01, T75, README retention upgrade guidance, job template schema, resource spec and registry page
EVIDENCE: D1 promises that omitting `retention_days` keeps the value Stackweaver holds, but its update rule resends the value captured at plan time. If the saved plan carries `30` and an operator sets `0` to keep jobs forever before apply, an unrelated template edit sends `30` and restores expiry (`internal/provider/resource_stackweaver_ansible_job_template.go:337-342,609,677-687`). Stackweaver overwrites retention when the PATCH includes it, and cleanup can permanently delete older jobs and their events (`70610744d:backend/internal/api/v2/handlers/ansible/playbooks.go:1334-1339`, `70610744d:core/repository/ansible_job.go:612-649`). The upgrade proof expects an empty plan, so it never exercises this PATCH (`internal/provider/resource_stackweaver_ansible_job_template_test.go:323-337`).
PROPOSAL: Omit `retention-days` from the PATCH when the configuration omits it. Test an unrelated update from a saved plan after an API writer sets `0`, and verify that the API still reports `0` after apply.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design introduction and D9, AC-09, Test Plan AC-09, T77, group schema, resource spec and registry page
EVIDENCE: AC-09 says a refused parent removal leaves the group under its parent. D9 treats `parent_id = ""` on an attached group as a removal, but also says that changing `inventory_id` with a late empty parent can delete the old group before Create refuses the replacement. That deletion removes host memberships and clears child links (`70610744d:core/models/fk_delete_rules.go:119,203`). The R-18 replacement test starts with a top-level group and checks only that it is gone (`internal/provider/resource_stackweaver_ansible_group_test.go:341-375`), so it cannot establish the promise for an attached group.
PROPOSAL: Limit the preservation promise to in-place updates and state the late replacement boundary wherever the refusal is described. Exercise a replacement of an attached group with a host member and a child group, and verify what remains after the refusal.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-07, Test Plan AC-07, schedule resource spec Schema and registry page Replacing a schedule
EVIDENCE: A known malformed `inventory_id` satisfies the proposed checks for one non-empty target matching `inventory_sync`, and changing the target plans a replacement (`internal/provider/resource_stackweaver_ansible_schedule.go:252-296,531-563`). Stackweaver then refuses the create with `Invalid inventory-id` (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:246-252`). The default replacement order can delete a working schedule over a typo that the provider could catch at plan. The proposed proofs cover empty IDs and inventory eligibility, but neither catches this case.
PROPOSAL: Validate the target's UUID syntax using the API's accepted spellings and refusal text. Cover a malformed target at plan and verify the original schedule remains, while retaining the apply-time check for values that resolve late.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-05, Test Plan AC-05 and AC-07, schedule registry page Replacing a schedule
EVIDENCE: The registry page says a failed `create_before_destroy` replacement can leave the old schedule deposed and destroy it on the next apply, then advises setting `create_before_destroy` so the old schedule stays until the new one exists (`website/docs/r/ansible_schedule.html.markdown:111-126`). The replacement proof checks a subsequent successful create followed by cleanup (`internal/provider/resource_stackweaver_ansible_schedule_test.go:863-889`). It does not establish that the next apply always destroys the old schedule or that setting the lifecycle flag guarantees its preservation.
PROPOSAL: Describe the immediate failed apply and the later cleanup as separate events. Qualify the lifecycle advice by telling operators to check the next plan for deletion of the deposed schedule.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5, AC-06, Test Plan AC-06, T78, README and schedule registry upgrade guidance, schedule resource spec Schema
EVIDENCE: R-18 added the corrective-update behavior to D5, but AC-06 still promises an empty plan once the job-template configuration matches the upgraded values. State can upgrade `9007199254740993` exactly, then refresh to the API's stored `9007199254740992`. A configuration matching the upgraded value therefore plans an update. `TestScheduleUpgradeThenRefreshReadsStoredNumber` checks the refresh and marshals the desired value directly, so it can pass even if the resource never sends the corrective PATCH or the next plan still differs (`internal/provider/resource_stackweaver_ansible_schedule_read_test.go:179-212`).
PROPOSAL: Separate the empty-plan case from the corrective-update case in AC-06. For the latter, verify that the upgrade plans an in-place update, the apply sends the original digits as a JSON string, and the next refresh and plan converge.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Design D4, AC-04 and AC-10, Test Plan AC-04 and AC-10, T16 and T79, credential resource spec Overview and Wire contract
EVIDENCE: The credential spec still says secret material is “never returned by the API” and includes `password` among the “write-only” attributes (`spec/resources/stackweaver_ansible_credential.md:17-22,85-102`). Its password row and D4 correctly document the launcher response, which can return the decrypted registry password (`70610744d:backend/internal/api/v2/handlers/runner_agent_images.go:153-172`). The AC-04 proof requires consistent wording across the documentation, but T79's regression test reads only the index row.
PROPOSAL: Limit the no-readback statement to credential CRUD responses and state separately that Terraform retains the sensitive value and authorized launchers can receive the registry password. Check the credential spec's overview and wire contract along with its schema row.

### R-20

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D1, AC-01, Test Plan AC-01, T81, README upgrade guidance, job template resource spec and registry page
EVIDENCE: Omitting `retention-days` protects a change committed before Stackweaver reads the template. The API reads the row and later writes `retention_days` from that snapshot even when the PATCH omits the key (`70610744d:backend/internal/api/v2/handlers/ansible/playbooks.go:1229,1334-1339,1430-1434`, `70610744d:core/repository/ansible_playbook.go:495-535`). If another writer sets `0` between that read and save, an unrelated edit can restore the old positive retention. Cleanup can then permanently delete old jobs and their events (`70610744d:core/repository/ansible_job.go:612-649`). The AC-01 test writes `0` in `PreApply`, before the provider sends its PATCH, so it can pass with this race intact (`internal/provider/resource_stackweaver_ansible_job_template_test.go:394-407`).
PROPOSAL: Make Stackweaver leave the retention column out of the database update when the request omits it. Keep the saved-plan test and add an API test that commits `0` after the unrelated PATCH reads the row and before it saves.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: The draft applies the in-place detach refusal to an attached group even when changing `inventory_id` already requires a replacement. `ModifyPlan` compares the old and new parent without checking whether the inventory changed (`internal/provider/resource_stackweaver_ansible_group.go:111-116,343-356`). Stackweaver accepts an omitted parent on create (`70610744d:backend/internal/api/v2/handlers/ansible/groups.go:158-175`, `70610744d:core/services/ansible/inventory.go:544-551`). Moving an attached group to another static inventory as a top-level group therefore fails if the parent is already known to be null, while the same create can proceed if the parent resolves to null during apply. The test only covers a late empty string (`internal/provider/resource_stackweaver_ansible_group_test.go:397-409`).
PROPOSAL: Limit the null-parent refusal to in-place updates and keep the empty-string refusal for creates and updates. Test a move to another inventory with `parent_id` omitted and keep the separate test for an in-place detach.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-05, Test Plan AC-05 and AC-07, schedule registry page Replacing a schedule
EVIDENCE: The replacement guidance lists late values and an ineligible `inventory_sync` target as the two cases that pass plan and fail at create. A known, valid UUID for a deleted job template also passes the provider's target checks, but Stackweaver rejects the missing template (`internal/provider/resource_stackweaver_ansible_schedule.go:575-610`, `70610744d:core/services/ansible/scheduler.go:817-827,986-1001`). With the default replacement order, Terraform can delete the working schedule before that refusal even after the operator follows the page's advice to make the value known at plan. The malformed-UUID and inventory-eligibility tests do not exercise this case.
PROPOSAL: State that target syntax is checked at plan and target existence and organization membership are checked at create for all target types. Extend the replacement guidance and test a well-formed UUID for a missing target.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D9, AC-09, Test Plan AC-09, T82 and T84, group schema, group resource spec and registry page
EVIDENCE: AC-09 requires a refused replacement to leave the old group deleted, its host membership removed and its child group top-level. D9 and the registry page say that with `create_before_destroy` the refused apply instead leaves the old group deposed until a later deletion. The test exercises only the default order (`internal/provider/resource_stackweaver_ansible_group_test.go:397-429`). The schema and resource spec also suggest `create_before_destroy` without the registry page's warning to check the next plan for deletion (`internal/provider/resource_stackweaver_ansible_group.go:136-139`, `spec/resources/stackweaver_ansible_group.md:42`, `website/docs/r/ansible_group.html.markdown:80-88`).
PROPOSAL: Qualify AC-09's deletion outcome with the default replacement order. Give the same deposed-object guidance in the schema and resource spec, and verify the group's memberships and child links after a refused `create_before_destroy` replacement and after its later cleanup.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D5, AC-06, Test Plan AC-06, README and schedule registry upgrade guidance, schedule resource spec Schema
EVIDENCE: AC-06 says a schedule of another type is updated in place with an empty config without requiring it to hold obsolete launch values. The same criterion requires an already-empty config to upgrade to unset arguments, and D5 sends no `config` when the planned and stored launch values match. The proof starts with `{"limit":"web"}`, so it can pass while the criterion still requires a write for an already-empty schedule (`internal/provider/resource_stackweaver_ansible_schedule_update_test.go:145-178`). The resource spec correctly limits the corrective PATCH to a schedule whose stored config holds launch values (`spec/resources/stackweaver_ansible_schedule.md:58-65`).
PROPOSAL: Apply the in-place corrective update only to non-job-template schedules with obsolete launch values. State that an already-empty config needs no PATCH, and put the string conversion rule with the state-upgrade requirement.

### R-21

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: AC-09 promises that moving a group with `parent_id` omitted creates a top-level group in the destination. Stackweaver refuses manual group creation in VCS and constructed inventories, and it refuses a parent from another inventory (`70610744d:core/services/ansible/inventory.go:302-318,508-551`). The provider's plan checks the detach rule but skips it on replacement and checks neither destination eligibility nor parent membership (`internal/provider/resource_stackweaver_ansible_group.go:343-370`). A move to a VCS inventory, or a move that retains a known parent from the original inventory, can therefore delete the old group and its memberships before create fails. The acceptance proof uses two static inventories and omits the parent on the move (`internal/provider/resource_stackweaver_ansible_group_test.go:457-512`).
PROPOSAL: Limit the successful move criterion to destinations that accept manual groups. Cover the refused replacement with a known destination or parent, and tell operators which destination and parent checks they need before the default-order apply.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-05, Test Plan AC-05 and AC-07, schedule registry page Replacing a schedule
EVIDENCE: The replacement guide lists three ways a plan can pass and create can fail. A known typo in `type`, such as `inventory-sync`, also passes the provider's checks when one valid target UUID is supplied and no launch values are set. The provider has no enum validator and the required-target helper accepts an unrecognized type (`internal/provider/resource_stackweaver_ansible_schedule.go:295-312,460-464,575-612`). Stackweaver rejects it on create (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:86-105`). A known invalid cron, timezone or date window can reach the same destructive path (`70610744d:core/services/ansible/scheduler.go:778-793,975-980`). Making the values known before plan does not protect the old schedule in these cases.
PROPOSAL: Reject a known unsupported schedule type at plan and test that the original schedule remains. Account for the timing validations in the replacement guidance and add a case that proves the stated behavior with a known invalid value.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D7, Test Plan AC-07, schedule registry page Replacing a schedule
EVIDENCE: D7 says an empty non-matching target counts as omitted everywhere and a move between null and `""` is in place. Every target's replacement modifier calls `scheduleTargetChangeReplaces`, which treats a previously null target and a planned unknown as a change (`internal/provider/resource_stackweaver_ansible_schedule.go:315-322,433-441`). An `inventory_sync` schedule with the same `inventory_id` can therefore be replaced when a shared module supplies a `job_template_id` expression that is unknown at plan and resolves to `""` at apply. The test only compares already-known null and empty values (`internal/provider/stackweaver_apply_refusals_test.go:332-348`).
PROPOSAL: For a known schedule type, make only its matching target drive target replacement while retaining validation of the other arguments when they resolve. Add a Terraform plan and apply case with a late empty non-matching target and assert that the schedule keeps its ID.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: AC-06, Test Plan AC-06, T91
EVIDENCE: AC-06 requires a no-change plan after upgrading a non-job-template schedule whose stored config is already empty. `TestScheduleEmptyConfigNeedsNoUpdate` upgrades a synthetic state, copies it into a hand-built plan, changes the cron expression and calls `Update` directly (`internal/provider/resource_stackweaver_ansible_schedule_update_test.go:181-210`). It proves omission of `config` from that PATCH. It can pass even if a Terraform refresh and plan after the upgrade propose a change. The existing live empty-plan upgrade uses a job-template schedule (`internal/provider/resource_stackweaver_ansible_schedule_test.go:237-276`).
PROPOSAL: Keep the PATCH assertion and add a Terraform upgrade step for a `playbook_sync` schedule with `{}` in 0.4.1 state. Refresh it with the current provider and assert an empty plan and the same schedule ID.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D5, AC-05, Test Plan AC-05
EVIDENCE: The acceptance test changes all four launch fields together, removes `limit` on its own and then removes the three remaining fields together (`internal/provider/resource_stackweaver_ansible_schedule_test.go:173-185,209-231`). A provider that retains `extra_vars`, `tags` or `skip_tags` when that field alone is removed can pass the sequence if it sends `{}` when all fields are absent. A stale `tags` or `skip_tags` override changes which tasks the next scheduled job runs.
PROPOSAL: Add table-driven cases that remove `extra_vars`, `tags` and `skip_tags` individually and assert that the PATCH omits the removed key and preserves every other launch value.

### R-22

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: AC-09 promises that a move succeeds if the destination accepts manual groups and the parent is omitted or belongs to the destination. Stackweaver also refuses a name already in use in that inventory (`70610744d:core/services/ansible/inventory.go:508-535`). The move plan checks no destination names (`internal/provider/resource_stackweaver_ansible_group.go:350-370`). An operator can follow the documented checks and still lose the original group and its host and child links before the destination rejects the create.
PROPOSAL: Require the name to be available in the destination and add that check to the operator guidance. Add a replacement case with a duplicate name and verify the refusal and the fate of the original group.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-05, Test Plan AC-05, schedule registry page Replacing a schedule
EVIDENCE: The replacement guide lists four causes of a create refusal after planning. Stackweaver also rejects an empty schedule name on create (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:86-105`), while PATCH accepts it and saves it (`schedules.go:113-125`, `core/services/ansible/scheduler.go:1052-1066`). The provider requires `name` but does not check its length (`internal/provider/resource_stackweaver_ansible_schedule.go:468-471`). A schedule can therefore have an empty name from an earlier successful apply, then be deleted before a replacement with an otherwise valid target fails.
PROPOSAL: Check the create-time name constraint when planning a replacement with a known name, and tell operators how to correct an existing empty name. Verify that a target change on such a schedule keeps the original.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D7, Task T95, schedule resource spec type row and registry page Replacing a schedule
EVIDENCE: The R-21 revision says Stackweaver validates cron and timezone only on create. `UpdateSchedule` calls the same `validateTiming` function whenever the PATCH contains either field (`70610744d:core/services/ansible/scheduler.go:1070-1079`). The provider sends both on an in-place timing edit (`internal/provider/resource_stackweaver_ansible_schedule.go:813-823`). The invalid-cron replacement test exercises only the create path.
PROPOSAL: State that cron and timezone are validated on both POST and PATCH, while the date window is checked on POST. Keep the replacement proof and check that a refused in-place timing edit preserves the existing schedule and its timing.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: AC-09, Test Plan AC-09, Task T94
EVIDENCE: AC-09 includes a successful move under a parent in the destination and refusal of a move into a constructed inventory. The successful move test always omits `parent_id`, and the refusal test covers a VCS destination and a parent in the wrong inventory (`internal/provider/resource_stackweaver_ansible_group_test.go:457-512,743-765`). Those checks can pass if replacement drops a valid destination parent or mishandles the constructed-inventory refusal, which is a separate API branch (`70610744d:core/services/ansible/inventory.go:311-318`).
PROPOSAL: Add a move that reads back the new parent relationship and a move to a constructed inventory that verifies the API refusal.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: Design D9, Test Plan AC-09 and AC-10, host and group registry pages under Updates and inventory syncs
EVIDENCE: Both registry pages say the next plan shows a concurrent edit to an unsent field as a difference from the configuration (`website/docs/r/ansible_host.html.markdown:74-78`, `website/docs/r/ansible_group.html.markdown:108-112`). The AC-09 proof specifies a different result for an omitted `hostname`: refresh records the change in `resource_drift` and the plan remains empty. An operator looking for a proposed change could miss the recorded drift.
PROPOSAL: Say that refresh records the other writer's value as drift. Explain that Terraform may have no change to apply when the field is omitted from the configuration.

### R-23

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: AC-09 promises a successful move when the destination accepts manual groups, the parent is valid or omitted, and the name is unused. A known `name = ""` satisfies those conditions in an empty destination. The provider schema only marks the name Required (`internal/provider/resource_stackweaver_ansible_group.go:118`), while Stackweaver rejects the empty string on create (`70610744d:backend/internal/api/v2/handlers/ansible/groups.go:72-79,152-155`). In Terraform's default order that refusal comes after deletion of the original group and its host memberships and child links. The R-22 revision adds the uniqueness check without covering this case.
PROPOSAL: Require a non-empty name in the move contract and reject a known empty value at plan. Test a move with `name = ""` and verify the original group and its links survive.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-05, Test Plan AC-05, T102, schedule schema, schedule resource spec and registry page
EVIDENCE: D7 says the new `LengthBetween(1, 255)` validator matches the API's create binding. The pinned Terraform validator counts UTF-8 bytes (`terraform-plugin-framework-validators v0.19.0`, `stringvalidator/length_between.go:49-55`). Stackweaver's `max=255` binding (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:86-93`) counts Unicode code points (`go-playground/validator v10.30.1`, `baked_in.go:2412-2421,2507-2509`). A name made of 128 copies of `é` passes the API's length check and fails the provider's. The R-22 tests exercise only an empty name and short ASCII names.
PROPOSAL: Match the API's code-point count. Test that a 255-code-point multibyte name passes and that a 256-code-point name fails.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D7, AC-05, Test Plan AC-05, T102, schedule schema, schedule resource spec and registry page
EVIDENCE: D7 says no state the provider writes can carry an empty schedule name into a replacement. The new validator skips an unknown name, and `Update` sends a changed name once it resolves without rechecking the length (`internal/provider/resource_stackweaver_ansible_schedule.go:361-379,780-825`). Stackweaver's PATCH stores the empty string (`70610744d:core/services/ansible/scheduler.go:1064-1066`). A name produced during apply can therefore be saved as `""`, and a later replacement using a name that again resolves empty during apply can delete the old schedule before create refuses it. The R-22 acceptance test uses a literal empty name and seeds the stored empty name directly through the API.
PROPOSAL: Check resolved names before sending a create or update and document the replacement order when a name becomes known only at apply. Add a Terraform test in which a dependency produces an empty name during an in-place apply and verify the stored name remains unchanged.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: The move guidance describes the loss of host memberships and child links for refused moves and same-inventory recreation. A successful move also deletes the source group. Its delete cascades memberships and clears child parent IDs (`70610744d:core/models/fk_delete_rules.go:119,203`), and the destination create carries no memberships or child links (`internal/stackweaver/ansible_group.go:53-62`). The R-22 success test checks the destination group and its new parent but creates no source host membership or child link (`internal/provider/resource_stackweaver_ansible_group_test.go:722-747,807-831`).
PROPOSAL: State that a successful move also removes the source links, and tell operators how to record and, where needed, recreate them. Add a successful move fixture with a source host membership and child group, and assert what happens to both.

### R-24

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, T107, group schema, group resource spec and registry page
EVIDENCE: AC-09 promises a successful move with a non-empty, unused name in an eligible destination. The R-23 validator accepts a group name of 300 copies of `é`, and `TestNameLengthCountsCodePoints` requires that result (`internal/provider/stackweaver_apply_refusals_test.go:488-501`). Stackweaver inserts the name unchanged into `varchar(255)` (`70610744d:core/services/ansible/inventory.go:511-534`, `core/models/ansible_inventory.go:154-159`). The insert fails after Terraform's default replacement order has deleted the source group and its links. [PostgreSQL character types](https://www.postgresql.org/docs/18/datatype-character.html)
PROPOSAL: Add the storage limit to the group contract and reject a known overlength name at plan. Test the 255-character boundary and verify that an overlength move leaves the source group, its host memberships and its child links intact.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: The group treats `inventory_id` as a raw string with `RequiresReplace` and compares its spelling when deciding whether to skip the parent-removal refusal (`internal/provider/resource_stackweaver_ansible_group.go:112-116,325-329,372-379`). Stackweaver parses the inventory and parent IDs as UUIDs and returns their canonical spelling (`70610744d:backend/internal/api/v2/handlers/ansible/groups.go:140-165,283-291`). Changing only the spelling of an inventory UUID can therefore delete the group and its links even though the destination is the same inventory. On a real move, an uppercase UUID for a valid destination parent also passes the API but returns a lowercase ID to Terraform, since Create stores the API response directly (`resource_stackweaver_ansible_group.go:59-74,197-217`). The successful-move proof uses the API's canonical IDs. [Terraform plan modification](https://developer.hashicorp.com/terraform/plugin/framework/resources/plan-modification)
PROPOSAL: Compare group references by UUID and preserve the configured spelling when the API returns the same ID. Prove that a case-only inventory ID edit preserves the group and its links, and that a real move under an uppercase destination parent applies and refreshes cleanly.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-05, Test Plan AC-05, T103, schedule resource spec and registry page
EVIDENCE: D7 and the replacement guide say an invalid timezone in an in-place edit is refused and leaves the stored timing intact. Create requires a non-empty `timezone`, but PATCH assigns `""` and validates it with `time.LoadLocation("")`, which returns UTC without error (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:93-105,119-124`, `core/services/ansible/scheduler.go:781-795,1070-1095`, Go 1.27.4 `src/time/zoneinfo.go:664-666`). The provider can therefore save `timezone = ""` in place, then lose the schedule when a later replacement sends the same value to Create. The timing proof exercises only an invalid cron expression (`internal/provider/resource_stackweaver_ansible_schedule_test.go:1370-1385`).
PROPOSAL: Specify how explicit `""` is handled on both paths and preserve UTC as the default when `timezone` is omitted. Add a Terraform test that exercises the empty value in an in-place edit and in a replacement.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `covers`, Design D7 and D9, T107
EVIDENCE: R-23 moved the name checks for both resources into `internal/provider/stackweaver_name_length.go` (T107). No `covers` entry matches that file. A later change to the validator alone can alter the behavior of AC-05 and AC-09 without triggering the pinned convention's full re-review condition for changes to covered files.
PROPOSAL: Add `internal/provider/stackweaver_name_length.go` to `covers`.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D7, Test Plan AC-05, T102, T107 and T108
EVIDENCE: The R-23 revision prescribes a shared name check at plan and apply, but the AC-05 proof still requires `string length must be between 1 and 255` for the plan refusal and `name must be 1 to 255 characters` for the apply refusal. `scheduleNameLength` emits the latter in both paths, and the named acceptance test already expects it in both paths (`internal/provider/stackweaver_name_length.go:22-23,50-55`, `internal/provider/resource_stackweaver_ansible_schedule_test.go:1322-1326,1352-1361`). Following the written proof would reject the shared diagnostic.
PROPOSAL: Use the same current diagnostic in both parts of the AC-05 proof and keep the code-point boundary checks.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Owner summary, Design introduction and D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: The design requires `parent_id = ""` to fail on every update before a request. Update only calls `groupParentRemovalError`, which returns success when the prior parent is null (`internal/provider/resource_stackweaver_ansible_group.go:268-276,317-322`). A late empty parent on a top-level group therefore reaches PATCH, which omits the parent relationship and can save other changes (`internal/stackweaver/ansible_group.go:173-200`). The apply refusal test uses an attached group for both update cases (`internal/provider/stackweaver_apply_refusals_test.go:163-172`).
PROPOSAL: Check for a resolved empty `parent_id` on every update and keep the null-detach check for attached groups. Add a top-level update case with a late empty parent and another changed attribute, and assert that it sends no request.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Design D9, AC-09 and AC-10, Test Plan AC-09 and AC-10, group registry page
EVIDENCE: The registry page says a plan to create a VCS group fails with the API's 409 (`website/docs/r/ansible_group.html.markdown:47-53`). The same page's move guidance and D9 say the plan cannot check the destination type and that the API refuses the create after the default replacement order has deleted the source (`website/docs/r/ansible_group.html.markdown:62-73`, Design D9). An operator can read the first statement as a guarantee that planning protects the source group.
PROPOSAL: Correct the VCS paragraph to say the API refuses the write during apply. Have the AC-10 docs check verify that both passages describe the same refusal stage.

### R-25

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, T114, group schema, group resource spec and registry page
EVIDENCE: The R-24 revision promises that another spelling of the same inventory UUID preserves the group and its links. D9 also requires replacement when `inventory_id` is unknown at plan, and `groupReplaced` does so before comparing UUIDs (`internal/provider/resource_stackweaver_ansible_group.go:111-123,343-348`). An expression that resolves during apply to the existing inventory UUID can therefore replace the group in that same inventory and remove its links. The acceptance test changes to `upper(...)` of an inventory ID already known at plan (`internal/provider/resource_stackweaver_ansible_group_test.go:954-967`).
PROPOSAL: Specify what happens when the inventory ID is unknown at plan, and align the same-UUID guarantee and operator guidance with that behavior. Add a Terraform case whose inventory ID resolves during apply to the existing UUID.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, group schema, group resource spec and registry page
EVIDENCE: A known malformed `inventory_id` triggers replacement, and a known malformed non-empty `parent_id` passes the parent validator (`internal/provider/resource_stackweaver_ansible_group.go:111-123,145-148,346-348,371-375`). Stackweaver rejects those inputs with `Invalid inventory ID` or `Invalid parent group ID` during create (`70610744d:backend/internal/api/v2/handlers/ansible/groups.go:140-165`). Terraform's default order has already deleted the original group and its links by then. Both syntax checks can run at plan without reading the destination.
PROPOSAL: Validate both IDs at plan using the API's UUID parser and refusal text. Cover malformed IDs in replacement plans and verify that the original group, host membership and child link remain intact.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D9, AC-09, Test Plan AC-09, T113 and T114, group schema, group resource spec and registry page
EVIDENCE: The R-24 revision says a name checked only during apply means the move "destroys nothing" (`plan/features/ansible-resources-api-parity.md:568-574`). The check runs in Create after Terraform's default replacement order has deleted the source (`internal/provider/resource_stackweaver_ansible_group.go:175-190` and the Design introduction). The overlength unit case checks that Create sends no request, and the acceptance case supplies a known name and proves preservation at plan. Neither establishes preservation when the name resolves during apply.
PROPOSAL: State that a known invalid name protects the source at plan and that a late invalid name follows the documented replacement order. Add a Terraform case that resolves an invalid name during replacement and checks the source group and its links.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, T113 and T114, group resource spec and registry page
EVIDENCE: The R-24 Design says `parent_id` is compared by UUID value. `groupUpdateOptions` compares its raw strings and sends the parent relationship when only the spelling changes (`internal/provider/resource_stackweaver_ansible_group.go:401-410`). If another writer moves the group to a different parent after the plan, Stackweaver treats the spelling-only PATCH as a move back to the old parent (`70610744d:core/services/ansible/inventory.go:578-594,609-617`). The uppercase parent case in T114 covers Create.
PROPOSAL: Compare parent UUIDs when deciding whether to send the relationship, and preserve the configured spelling in state. Add an update check that changes only the spelling and verifies that the request omits the parent relationship.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-05, Test Plan AC-05, T113 and T115, schedule resource spec
EVIDENCE: The R-24 revision requires the provider to refuse `timezone = ""` at plan and, for late values, before sending a create or update. The AC-05 proof covers those paths, but AC-05 itself only requires the invalid cron and name checks. The schedule resource spec also says in its `type` row that timezone validation is performed only by the API, while its `timezone` row describes the provider check (`spec/resources/stackweaver_ansible_schedule.md:39,46`). The criterion can be met even if the empty-timezone guard disappears.
PROPOSAL: Put the empty-timezone refusal and the omitted-timezone UTC default in AC-05. Make D7 and both schema rows agree on which checks run in the provider and which run in Stackweaver.

### R-26

FINDING: F-01
KIND: judgement
SEVERITY: blocking
WHERE: Owner summary, Design D9, AC-09, Test Plan AC-09, T120 to T122, group schema, group resource spec and registry page
EVIDENCE: R-25 makes an unknown `inventory_id` sufficient to replace an existing group, even when it resolves to the same UUID. The acceptance case changes only how the existing inventory ID is obtained and requires a destroy-before-create plan, followed by loss of the host membership and child link (`internal/provider/resource_stackweaver_ansible_group_test.go:1100-1137`). Those links can be managed outside Terraform and are absent from the replacement request (`internal/stackweaver/ansible_group.go:109-141`). The apply can succeed while deleting relationships the operator had no reason to recreate.
PROPOSAL: Require a known `inventory_id` when planning changes to an existing group. Allow unknown IDs for first creates and replace the same-inventory acceptance case with a plan refusal that checks the original group and both links remain intact.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design introduction and D7, AC-05, Test Plan AC-05, schedule schema, schedule resource spec and registry page
EVIDENCE: The replacement guide names a `type` that resolves during apply as a value the provider rejects before sending the new create. The five-value validator runs on configuration, but the Create guard checks name, timezone, launch values and targets without checking the resolved type (`internal/provider/resource_stackweaver_ansible_schedule.go:361-386,488-495,692-750`). With one valid target UUID and no launch overrides, a resolved `inventory-sync` passes that guard and reaches the API's `oneof` binding (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:86-105`). `TestScheduleTypeOneOf` checks known configuration values only.
PROPOSAL: Use the same type check at plan and in Create. Add a late invalid type to AC-05 and verify that the resolved typo sends no create request, while preserving the documented replacement order.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D9 parent-change guidance, AC-09 and its Test Plan, group detach diagnostic, group schema, group resource spec and registry page
EVIDENCE: The detach guidance offers another group in the same inventory as a parent without qualifying that choice. Stackweaver checks only existence and inventory membership before saving the link (`70610744d:core/services/ansible/inventory.go:544-551,609-617`, `core/repository/ansible_inventory.go:688-694`). An operator who selects a descendant by ID can get a successful apply and refresh even though the rendered inventory contains a cycle (`core/services/ansible/inventory.go:887-896`). Stackweaver's inventory parser identifies cycles as invalid Ansible inventory (`core/services/ansible/inventory_output.go:119`).
PROPOSAL: Qualify the reparenting guidance and track cycle rejection in Stackweaver, where the parent chain can be checked under the inventory write lock. Cover reparenting under a descendant and verify a refusal leaves the original hierarchy intact.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Group resource spec, Wire contract, and Test Plan AC-10
EVIDENCE: The API-parity lens requires the JSON:API type and attribute keys in the resource contract. The group's create envelope omits both type members, the read contract gives only a route, and the envelope summary says the keys are snake_case (`spec/resources/stackweaver_ansible_group.md:48-70`). The native client sends `ansible-groups` as both the resource type and the parent relationship type, and decodes `created-at` and `updated-at`. The API emits those types and timestamp keys (`internal/stackweaver/ansible_group.go:14-15,73-87,125-132`, `70610744d:backend/internal/api/v2/handlers/ansible/groups.go:283-303`). The AC-10 attribute-name search can pass with the incorrect wire contract.
PROPOSAL: Record the request and response types, relationship types and exact timestamp keys in the group spec. Include those fields in the AC-10 wire-contract check.

### R-27

FINDING: F-01
KIND: judgement
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-05 and AC-07 and their Test Plan rows, schedule resource spec Schema and Wire contract, schedule registry page Replacing a schedule
EVIDENCE: `TestScheduleOnlyMatchingTargetReplaces` explicitly expects replacement when an existing schedule's matching target is unknown at plan (`internal/provider/stackweaver_apply_refusals_test.go:415-439`). The modifier makes that decision before it can compare the UUIDs (`internal/provider/resource_stackweaver_ansible_schedule.go:322-342,465-472`). Changing only where the target ID comes from can therefore replace a paused schedule even when it resolves to the same UUID. Stackweaver creates the replacement enabled and includes it in due runs (`70610744d:core/services/ansible/scheduler.go:1004-1027`, `core/repository/ansible_schedule.go:105-111`).
PROPOSAL: Require the matching target of an existing schedule to be known at plan, while allowing unknown targets on first create. Add a Terraform case where an unknown target would resolve to the original UUID and verify that the plan preserves the original schedule ID and its disabled status.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D9, AC-09 and its Test Plan, group resource spec Schema rows for `inventory_id` and `parent_id`
EVIDENCE: D9 first says an unknown `inventory_id` replaces the group and skips the detach refusal (`plan/features/ansible-resources-api-parity.md:562-566`). It later says the same input fails the plan for an existing group (`:570-576`), as AC-09 requires. The two schema rows repeat the contradiction (`spec/resources/stackweaver_ansible_group.md:38,42`). `ModifyPlan` refuses the unknown inventory before it checks for a move or a detach (`internal/provider/resource_stackweaver_ansible_group.go:412-437`).
PROPOSAL: State throughout that a known, different inventory UUID permits a move with no parent. An existing group with an unknown inventory UUID fails at plan, and a first create may resolve it at apply.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: AC-10 and its Test Plan, host resource spec Client approach and Wire contract, group resource spec Client approach and Wire contract
EVIDENCE: The host spec omits `data.type` from the create example and describes an envelope with snake_case keys and no relationships (`spec/resources/stackweaver_ansible_host.md:26-31,49-55,70-71`). The client sends `ansible-hosts` on create and update, and the API response includes `created-at`, `updated-at`, and the `inventory` and `groups` relationships (`internal/stackweaver/ansible_host.go:78-94,141,196`, `70610744d:backend/internal/api/v2/handlers/ansible/hosts.go:384-407` and `job_types.go:439-455`). The group spec still describes snake_case keys and omits the parent relationship type in its Client approach example even though its Wire contract records both correctly (`spec/resources/stackweaver_ansible_group.md:26-31,48-72`). The AC-10 proof checks the group's wire contract and can pass with both discrepancies.
PROPOSAL: Describe the request and response envelopes separately for both resources. Check their resource types, relationship types and exact attribute keys in AC-10 against the pinned API and native clients.

### R-28

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-05 and AC-07 and their Test Plan rows, T137, schedule spec Schema, schedule registry page Replacing a schedule
EVIDENCE: The R-27 follow-up in `7fef8c6` lets an unknown target pass validation when the previous target was deleted. `scheduleTargetReplaces` still returns false for every unknown target of a known type (`internal/provider/resource_stackweaver_ansible_schedule.go:337-363,518-523`). A schedule whose inventory is recreated in the same apply can therefore plan an update, then require replacement when the new ID resolves. Terraform rejects that action change. The acceptance test checks for a nonempty plan after deleting inventory `b`, then switches to the already-existing inventory `a` for the step that asserts replacement (`internal/provider/resource_stackweaver_ansible_schedule_test.go:441-474`). [Terraform final-plan check](https://github.com/hashicorp/terraform/blob/v1.17.2/internal/terraform/node_resource_apply_instance.go#L396)
PROPOSAL: Require replacement in the initial plan when an existing schedule has a cleared target and its new target is unknown. Add an AC-07 case that keeps the reference to inventory `b`, recreates it in the same apply, and verifies that the replacement schedule targets the newly created inventory.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D5, AC-05 and AC-06 and their Test Plan rows, schedule spec Wire contract and upgrade guidance, schedule registry page Import and upgrade guidance
EVIDENCE: The state upgrader refuses unknown `config` keys, but import and refresh bypass that check (`internal/provider/resource_stackweaver_ansible_schedule.go:151-190,470-484,937-942,973-980`). Stackweaver before `3eec74173` stored arbitrary config keys (`be102f244:core/services/ansible/scheduler.go:643-654,701-703`). The current API still returns those keys and refuses to launch a schedule that holds them (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:319-333`, `core/services/ansible/schedule_config.go:31-46,77-86`). An imported legacy schedule can therefore look clean in Terraform while its runs fail. Editing a supported launch value then replaces the whole config and silently drops the hidden keys.
PROPOSAL: Validate the API's stored config on import and refresh, and report unsupported keys before allowing a whole-config rewrite. Add a read-path test for a legacy schedule with both a supported value and an unknown key.

FINDING: F-03
KIND: judgement
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-05 and AC-07 and their Test Plan rows, schedule spec `type` row, schedule registry page Replacing a schedule
EVIDENCE: The same-target protection added after R-27 only applies when `type` is known. The `type` attribute uses unconditional `RequiresReplace`, and `scheduleUnknownTargetError` returns without a diagnostic when the type is unknown (`internal/provider/resource_stackweaver_ansible_schedule.go:354-363,517,549-555`). Changing only where the type is derived can replace a disabled schedule even when the expression resolves to its original type and the target UUID stays the same. Stackweaver creates the replacement enabled (`70610744d:core/services/ansible/scheduler.go:1004-1014`). The existing disabled-schedule test holds `type` constant (`internal/provider/resource_stackweaver_ansible_schedule_test.go:1458-1462,1481-1497`).
PROPOSAL: Require the schedule type to be known at plan for an existing schedule, while allowing it to resolve during a first create. Test a disabled schedule whose type resolves to its current value and verify that the original ID and disabled status are preserved.

### R-29

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-07 and its Test Plan row, T138, schedule spec `type` row, schedule registry page Replacing a schedule
EVIDENCE: R-28's `9bb23c5` makes a cleared target plus an unknown new target plan replacement for every schedule type (`internal/provider/resource_stackweaver_ansible_schedule.go:362-375`). With unchanged configuration after an out-of-band inventory deletion, Terraform can now delete the old `inventory_sync` schedule before Stackweaver refuses its replacement. The recreated inventory has never synced, and Stackweaver requires a successful sync before schedule creation (`70610744d:core/services/ansible/scheduler.go:887-902,986-995`). D7 acknowledges that prerequisite, but the registry page says a deleted target can be recreated in the same run without naming this exception. The proof recreates an inventory source, while the inventory-sync proof switches to an already eligible inventory (`internal/provider/resource_stackweaver_ansible_schedule_test.go:441-474,1503-1578`).
PROPOSAL: Fail the plan when an existing `inventory_sync` schedule has a cleared target and its new `inventory_id` is unknown. Tell operators to recreate and sync the inventory first, and add an AC-07 test that verifies the failed plan preserves the schedule and that the replacement succeeds after the first sync.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D5, AC-05 and AC-06 and their Test Plan rows, T139, README schedule upgrade guidance, schedule spec Wire contract, schedule registry page Import
EVIDENCE: R-28's legacy-config check detects unknown keys only. An older API could store `{"limit":42,"tags":"nightly"}` (`be102f244:core/services/ansible/scheduler.go:638-654,701-703`). The current API refuses to launch a job-template schedule with that config (`70610744d:core/services/ansible/schedule_config.go:64-67`, `core/services/ansible/scheduler.go:396-405`). Refresh emits no warning for either key, and the decode error makes it fall back to all prior launch values. A later launch edit passes the same key-only guard and can replace the whole config, dropping the hidden value. The new tests use a valid `limit` and unknown keys, so they miss this path (`internal/provider/resource_stackweaver_ansible_schedule.go:181-205,875-880,916-928,1020-1027`).
PROPOSAL: Detect wrong types for recognized keys on refresh and import, retain independently valid values, and refuse a whole-config rewrite until the operator explicitly resolves the invalid fields. Add a fixture with one valid and one mistyped launch field.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Design D7, AC-07 Test Plan row, schedule spec Wire contract, schedule registry page Import
EVIDENCE: The registry page tells users to import a schedule by ID and match its existing target in configuration. For a live workflow schedule, import seeds only the schedule ID and the API omits the workflow target (`70610744d:backend/internal/api/v2/handlers/ansible/schedules.go:357-375`). Refresh leaves `workflow_id` null, so configuring the schedule's actual workflow UUID plans a replacement. Applying it can discard the existing schedule's run history and replace a disabled schedule with an enabled one (`internal/provider/resource_stackweaver_ansible_schedule.go:350-375,984-985,1012-1016,1039-1048`; `70610744d:core/services/ansible/scheduler.go:1004-1014`). The named `TestAnsibleScheduleImportTarget` case starts with a workflow UUID already in state, which a fresh import lacks.
PROPOSAL: Until the API returns the workflow target, refuse ID-only workflow schedule import with a diagnostic that explains the replacement risk. Test a fresh import of a disabled workflow schedule and verify that the original schedule remains intact.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: AC-10 Test Plan row, host and group specs `source_id` schema and acceptance rows, host and group registry pages Attributes Reference
EVIDENCE: The resource docs describe `source_id` as the dynamic-source owner and say null denotes manual management. The API omits source ownership from both response envelopes (`70610744d:backend/internal/api/v2/handlers/ansible/hosts.go:390-407` and `groups.go:283-303`), and the Terraform mappers set `SourceID` to null unconditionally (`internal/provider/resource_stackweaver_ansible_host.go:57-74` and `resource_stackweaver_ansible_group.go:55-70`). An imported source-owned host or group therefore also reads null. The AC-10 envelope check can pass alongside the misleading schema text.
PROPOSAL: Document that the pinned API leaves `source_id` null for all hosts and groups, including imported source-owned objects, and that Terraform cannot use it to identify ownership.

FINDING: F-05
KIND: factual
SEVERITY: should-fix
WHERE: AC-07 Test Plan row
EVIDENCE: AC-07 requires a malformed `inventory_id` to fail at plan with `Invalid inventory-id` and preserve the existing schedule. `TestScheduleTargetSyntax` calls the syntax helper directly and checks the create-time refusal. The live malformed-target case uses `inventory_source_id`. Both can pass if the inventory-sync plan path stops invoking the syntax check for `inventory_id` (`internal/provider/stackweaver_apply_refusals_test.go:355-383`; `internal/provider/resource_stackweaver_ansible_schedule_test.go:865`).
PROPOSAL: Add a plan-only edit to an existing `inventory_sync` schedule with a malformed `inventory_id`. Require `Invalid inventory-id` and verify the original schedule still answers under the same ID.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Design D1, AC-01 Test Plan row
EVIDENCE: AC-01 requires equivalent UUID spellings to apply and converge for both job templates and inventory sources. The job-template test applies uppercase IDs, but the inventory-source test uses only canonical IDs. `TestKeepIDSpelling` can still pass if inventory-source state mapping stops calling the helper (`internal/provider/resource_stackweaver_ansible_job_template_test.go:158-164`; `resource_stackweaver_ansible_inventory_source_test.go:95-122`; `resource_stackweaver_ansible_inventory_source.go:107-109`).
PROPOSAL: Apply uppercase run-image and binding UUIDs in the inventory-source acceptance test, assert both spellings in state, and require an empty plan after refresh.

### R-30

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-05 and AC-07 and their Test Plan rows, schedule spec Wire contract, schedule registry page Replacing a schedule
EVIDENCE: D7 turns an out-of-band target deletion into a replacement even when the configuration still contains the deleted target's UUID. At `869d969`, refresh kept the target from state. At the reviewed commit, refresh clears it and the known UUID plans replacement (`internal/provider/resource_stackweaver_ansible_schedule.go:395-420,1096-1106`). Stackweaver deliberately preserves the schedule when it clears the target, then refuses a create naming that missing target (`70610744d:core/models/fk_delete_rules.go:179-187`, `core/services/ansible/scheduler.go:811-852,905-915,986-1001`). An unchanged apply using a target UUID supplied by a variable can therefore destroy the schedule and its run history before the guaranteed create failure. The current proofs cover an explicitly changed target and a target recreated by Terraform, leaving the unchanged, stale UUID path uncovered.
PROPOSAL: When refresh finds a cleared target and configuration supplies a known replacement ID, check that the target exists before allowing replacement. Test an unchanged configuration with an out-of-band target deletion and verify that the failed plan preserves the original schedule and its run record.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D5 and D7, AC-05 and AC-06 Test Plan rows, T144 and T147, README schedule upgrade guidance, schedule spec Wire contract, schedule registry page Import and Replacing a schedule
EVIDENCE: D5 protects legacy values from a whole-config PATCH, but a change to `start_date_time` can replace the same schedule without entering Update. Refresh warns and omits the unrepresentable values from state, Create builds config from the four typed arguments, and Delete removes the only stored copy of the omitted values (`internal/provider/resource_stackweaver_ansible_schedule.go:673-681,871-891,944-949,985-997,1030-1049,1092-1095`). The import guidance says other edits apply, and the proof covers an in-place cron edit. An operator can therefore import a schedule with legacy config and lose that config by changing its date window without touching any launch argument.
PROPOSAL: Apply the legacy-config check before planning a replacement, with the same guidance to correct or preserve the stored values first. Add a replacement test that leaves the original schedule and its config intact.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context Background, Design D8, AC-08 Test Plan row
EVIDENCE: The AC-08 proof calls the real busy response nondeterministic and exercises retry success against a fake that returns 409 immediately (`internal/stackweaver/client_test.go:65-101`). The pinned API already produces a deterministic coded 409 by holding the inventory's sync lock and setting a short write bound. Its integration test also checks that the refused write saved nothing (`70610744d:backend/internal/api/v2/handlers/ansible/hand_write_answers_test.go:56-89`). The provider proof can pass without an apply ever receiving an actual busy response and completing the write on retry.
PROPOSAL: Use the existing held-lock technique in one isolated acceptance case. Release the lock after observing the coded 409 and verify that the same apply succeeds and the API stores the requested edit.

### R-31

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D5, AC-05 Test Plan row, T150 and T154, README schedule upgrade guidance, schedule resource spec Wire contract, schedule registry page Replacing a schedule and Import
EVIDENCE: The R-30 guard promises to refuse replacement while a schedule holds legacy config Terraform cannot represent. It checks only changes to the type, date window or target. With unchanged arguments, `terraform plan -replace` passes that check. Terraform selects replacement after the provider's first plan call, then replans with null prior state, which `ModifyPlan` skips. Delete then removes the original schedule and its only copy of the omitted config. The test changes `start_date_time`, so it passes even with this path open (`internal/provider/resource_stackweaver_ansible_schedule.go:492-523,565-568,985-1005,1144-1164`, `internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go:100-121`). [Terraform v1.14.0 planner](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/terraform/node_resource_abstract_instance.go#L1038-L1101) [Terraform replacement action selection](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/terraform/node_resource_abstract_instance.go#L2739-L2778)
PROPOSAL: Protect the stored config at the deletion boundary for engine-forced replacements. Add a Terraform test that requests `-replace` with unchanged schedule arguments and verifies that the original schedule and its legacy values survive.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D7, AC-07 and its Test Plan row, schedule resource spec `inventory_id`, schedule registry page Replacing a schedule
EVIDENCE: D7 protects a schedule whose inventory was deleted when its new target is unknown, but the same recovery can destroy it once the new ID is known. An operator can create the replacement VCS inventory separately and apply before its first successful sync. The R-30 check accepts the inventory's GET 200 without inspecting eligibility. Terraform deletes the old schedule and its run record, then Stackweaver rejects the create because `AppliedSyncSequence` is zero. The current proof covers an unknown target and then a synced target, leaving that interval uncovered (`plan/features/ansible-resources-api-parity.md:519-533`, `internal/provider/resource_stackweaver_ansible_schedule.go:428-479`, `internal/stackweaver/ansible_schedule.go:347-357`, `70610744d:core/services/ansible/scheduler.go:887-915,986-995`).
PROPOSAL: Require an eligibility check before replacing a schedule whose inventory target was cleared. Add a recovery case with a known, existing inventory that has never synced, and require the failed plan to preserve the old schedule and its run record.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-05 and AC-07 and their Test Plan rows, schedule resource spec Wire contract, schedule registry page Replacing a schedule
EVIDENCE: AC-05 says a well-formed ID for a missing target passes plan and leaves the original schedule deleted when create fails. The R-30 change in D7 requires the opposite when refresh cleared the old target, the schedule type stays the same and the known ID returns 404. The AC-07 proof exercises that exception, but AC-07's criterion omits it. The owner summary and resource spec still say a cleared target leads to replacement, and the registry page gives both outcomes without qualifying its general rule (`plan/features/ansible-resources-api-parity.md:76-78,478-481,526-533,687-689,714-725`, `spec/resources/stackweaver_ansible_schedule.md:80-84`, `website/docs/r/ansible_schedule.html.markdown:128-151`).
PROPOSAL: Qualify the create-time refusal rule wherever it appears. Add the cleared-target 404 case to AC-07 so its existing proof checks an explicit acceptance requirement to preserve the schedule and its run record.

### R-32

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D7, AC-07 and its Test Plan row, T156, schedule resource spec `type` and `inventory_id`, schedule registry page Replacing a schedule
EVIDENCE: R-31 treats `last-sync-at` as proof that `AppliedSyncSequence` is positive. An inventory synced before sequence tracking can retain its timestamp while the new column defaults to zero. The earlier runtime recorded the timestamp on success (`0679fd3c7^:core/services/ansible/work_item_runtime.go:283-292`), and `0679fd3c7` adds the sequence with default zero. The provider accepts that inventory at plan (`resource_stackweaver_ansible_schedule.go:493-514`), then Stackweaver refuses the create (`70610744d:core/services/ansible/scheduler.go:887-902`) after Terraform has deleted the old schedule and its run record. The test treats a timestamp as proof of an applied sequence, so it passes with this gap.
PROPOSAL: Base the plan check on an API field or validation operation that establishes current eligibility. Add an upgrade fixture with a retained timestamp and no applied sequence, and require the failed plan to preserve the schedule and its run record.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Scope, Design D5, AC-05 and its Test Plan row, T150, T154, T158, README schedule upgrade guidance, schedule resource spec Wire contract, schedule registry page Replacing a schedule and Import
EVIDENCE: The R-31 limit names “an explicit -replace or destroy” and says “the plan-time guard covers replacements the configuration causes.” A normal apply can also replace a schedule when a resource named in `lifecycle.replace_triggered_by` changes. With the schedule's own arguments unchanged, `scheduleReplacementPlanned` skips the config check. Terraform selects replacement after the provider's first plan call and replans with null prior state, which `ModifyPlan` skips. Delete then removes the original and its only copy of the omitted config. The test changes `start_date_time`, so it passes without covering this path (`resource_stackweaver_ansible_schedule.go:524-557,598-602,1178-1198`, `resource_stackweaver_ansible_schedule_modifyplan_test.go:103-124`). [Terraform lifecycle trigger](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/terraform/node_resource_plan_instance.go#L509-L534) [Terraform replacement planning](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/terraform/node_resource_abstract_instance.go#L1038-L1101)
PROPOSAL: Protect stored config before a lifecycle-triggered replacement can delete it. Add a Terraform planning test that changes only the referenced resource and verifies that the original schedule and its config are preserved.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Scope `extra_vars` limit, Design D5, AC-05 and AC-06 and their Test Plan rows, README schedule upgrade guidance, schedule resource spec Wire contract, schedule registry page Replacing a schedule and Import
EVIDENCE: Scope says “A number or nested value the API holds is written back as a string only when that schedule's launch values change.” An imported job-template schedule can hold a nested object that reads into Terraform as JSON text. A change to `start_date_time` alone forces replacement. The guard accepts the stored `extra_vars` because its outer value is an object, then Create writes its entries from the string map (`resource_stackweaver_ansible_schedule.go:134-192,240-251,582-594,821-829,1020-1044`). The replacement stores a string where Ansible previously received an object, and the original typed value is lost even though the configured launch values stayed the same.
PROPOSAL: Preserve untouched typed entries across replacement or refuse the replacement while they would be discarded. Add a date-only replacement case and assert the stored JSON type, since Terraform reads the object and its JSON-text string as the same value.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-07 and its Test Plan row, T156, schedule resource spec `type` and `inventory_id`, schedule registry page Replacing a schedule
EVIDENCE: The cleared-target preflight checks whether the caller can read the target and, for `inventory_sync`, checks its VCS fields and timestamp. It never compares the target's organization with the organization used to create the replacement (`resource_stackweaver_ansible_schedule.go:457-514,1025-1034`). An operator with access to two organizations can read a synced inventory from the other organization and pass the plan. The API authorizes that GET against the inventory's own organization and returns its organization relationship, but schedule creation rejects the mismatch after Terraform deletes the old schedule (`70610744d:backend/internal/api/v2/handlers/ansible/inventories.go:480-508,998-1000`, `70610744d:core/services/ansible/scheduler.go:887-902`).
PROPOSAL: Validate the target against the destination schedule organization during cleared-target recovery. Add a case where the same token can read both organizations and require the failed plan to retain the schedule and its run record.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Owner summary, Design D5 and D7, AC-05 and AC-07 and their Test Plan rows, T159, schedule resource spec `type`, schedule registry page Replacing a schedule
EVIDENCE: AC-05 and AC-07 promise a plan-time refusal for a missing replacement target when Stackweaver cleared the old target. D7 limits that protection to schedules whose type stays the same, and the provider enforces the limit with `typ.Equal(stateType)` (`resource_stackweaver_ansible_schedule.go:565-576`). A schedule whose inventory source was deleted can therefore be changed to `job_template` with a well-formed ID for a missing template. The plan passes, then the default replacement order deletes the original before Create fails. The named stale-target tests keep the schedule type unchanged.
PROPOSAL: Specify one rule for a type change after target deletion and apply it consistently across both criteria and the operator guidance. Add a case that changes the type and names a missing target, checking the original schedule and its run record.

### R-33

CRITERION: AC-01 A job template and an inventory source can set, change and clear `run_image_id` and `identity_binding_id`; after clearing, the API reports both unset and a refresh plans no change; an id in another spelling of the same UUID applies and plans no change; and a job template's `retention_days` left out of the configuration is never sent on update, including when another writer changed it after the plan was saved, `-1` returns it to inheriting with the API reading no override, and another negative value is refused.
VERDICT: met
EVIDENCE: At the target, both `runSettings` acceptance tests and `TestAccStackweaverAnsibleJobTemplate_omittedRetentionNotSent` passed on isolated slot 4. They checked cleared API values, empty refresh plans, uppercase UUIDs, a concurrent retention edit after plan, and a null override after applying `-1`. The retention validation and request tests also passed. The running slot's backend commit could not be independently attested.

CRITERION: AC-02 An inventory source's `sync_timeout` can be set, changed and removed, removal returning it to 0; a value outside 0 to 86400 fails with the API's sentence, at plan or, when it is only known then, at apply before any write.
VERDICT: met
EVIDENCE: At the target, `TestAccStackweaverAnsibleInventorySource_syncTimeout` passed on slot 4. It set 600, changed it to 1200, removed it, and read 0 from the API after the refusal cases. `TestSyncTimeoutRefusedAtPlan` and the request-counting cases in `TestRefusalsAtApplyBeforeAnyWrite` passed.

CRITERION: AC-03 A VCS inventory can set, change and clear `identity_binding_id`; a static inventory that sets it fails, at plan or, when a value is only known then, at apply before any write, with the API's rule, and a static inventory without it applies with no `identity-binding-id` key in any request.
VERDICT: not met
EVIDENCE: At the target, the inventory acceptance tests and request-body tests passed. A scratch-only apply check then supplied an empty string as the resolved binding ID on a static inventory. Both Create and Update sent zero requests and returned the generic empty-selection diagnostic. Both omitted the required API sentence, "identity-binding-id is set only on an inventory of type vcs".

CRITERION: AC-04 A `registry` credential with a username and password applies and imports, the documented type list matches the API's, and the docs limit the no-readback statement for `password` to credential CRUD responses.
VERDICT: met
EVIDENCE: At the target, `TestAccStackweaverAnsibleCredential_registry` passed on slot 4. It applied the username and password, checked `has_password` after refresh, and verified import. The documented type list matched the create handler's eight cases at Stackweaver `70610744d`, and the docs distinguished CRUD responses from the authorized launcher's password retrieval.

CRITERION: AC-05 A job template schedule can set, change and remove each of `extra_vars`, `limit`, `tags` and `skip_tags`, and removing the last one leaves the API's config empty; setting one on a schedule of another type fails, at plan or, when a value is only known then, at apply before any write, with the API's sentence. A replacement whose values are known at plan and break that rule fails at plan and keeps the schedule; when they resolve only at apply, the new schedule is refused before any write, but Terraform's replacement removes the old one: at once in the default order, or, with `create_before_destroy`, through a deletion of the deposed schedule that the next plan shows, as the docs state; the same holds for a replacement that breaks the target rule. A malformed target fails at plan and keeps the schedule; a well-formed id of a missing target passes the plan and is refused at create, which in the default order leaves the old schedule deleted, as the docs state, except for a schedule whose target Stackweaver cleared, whose plan checks the target (AC-07); a known type outside the five fails at plan and keeps the schedule, and one resolving only at apply is refused before any create request; an invalid cron expression in a replacement passes the plan and is refused at create, which in the default order leaves the old schedule deleted; an invalid cron expression in an in-place edit is refused and leaves the schedule and its timing unchanged; a known `name` outside 1 to 255 code points fails at plan, and one that resolves to `""` during an in-place apply is refused before any request with the stored name unchanged; an explicit `timezone = ""` fails at plan, or at apply before any request when it resolves only then, and a schedule with `timezone` left out gets UTC.
VERDICT: met
EVIDENCE: At the target, the `launchValues`, `refusedAtApply`, `replacementRefusal`, `replacementMissingTarget` and `nameAndTimingEdits` acceptance tests passed on slot 4. The launch-key removal, name-length and zero-request refusal checks passed locally. A scratch-only acceptance variant also passed for a late target refusal with `create_before_destroy`. The original remained readable after the refusal, and the next plan showed a deposed delete.

CRITERION: AC-06 State written by provider 0.4.1 with no `config`, a blank one, the JSON literal `null` or `{}` upgrades to unset launch arguments. State whose `config` string is a JSON object of the four launch keys upgrades to the typed attributes: `limit`, `tags` and `skip_tags` keep their strings, and every `extra_vars` value becomes a string, a number or boolean its text and an object or array its JSON text (the string-map limit of D-03, [#55](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55)). Apart from those four empty forms, a `config` that is not a JSON object, holds another key, has an `extra_vars` that is not an object, or a `limit`, `tags` or `skip_tags` that is not a string fails the upgrade naming the schedule (recovery: D-04, [#56](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/56)). After the upgrade: a `job_template` schedule whose stored values the API holds exactly plans no change once the configuration uses them; one whose API value is a number rounded from the configured digits plans an in-place update whose apply sends the original digits as a JSON string, and the next refresh and plan are empty; a schedule of another type that still holds obsolete launch values is updated in place with an empty config and keeps its id; and a schedule of another type whose config is already empty sends no `config` and plans no change.
VERDICT: met
EVIDENCE: At the target, the `upgradeFromConfig`, `upgradeCorrectsRoundedNumber` and `upgradeEmptyPlaybookSync` live upgrades passed from provider 0.4.1. The local upgrader tests passed for the empty forms, typed values, precision and invalid values. A scratch-only variant served a playbook-sync schedule with obsolete launch values and observed a PATCH with `config: {}` to the same ID. The obsolete-value case used a fake API.

CRITERION: AC-07 An `inventory_sync` schedule on an eligible VCS inventory applies, reads back `inventory_id`, and after a run exposes `last_work_item_id` or `last_run_error`; changing `inventory_id` replaces the schedule; an ineligible inventory fails apply with the API's sentence; a malformed target fails at plan with the API's "Invalid inventory-id" sentence and keeps the schedule; for a known type, a non-matching target that is unknown at plan and resolves to `""` updates the schedule in place and keeps its id; an existing schedule whose own target is unknown at plan, while it still holds one, fails at plan and keeps its id and status; an existing `inventory_sync` schedule whose inventory was deleted and whose new `inventory_id` is unknown fails at plan and keeps the schedule; a malformed `inventory_id` on an existing schedule fails at plan with "Invalid inventory-id"; an ID-only import of a `workflow` schedule fails and leaves the schedule as it was; a schedule whose own target Stackweaver cleared and whose configuration names a known id fails at plan while that target answers 404, or, for `inventory_sync`, until it is an eligible VCS inventory that has completed its first sync, and keeps its id and run record.
VERDICT: met
EVIDENCE: At the target, the `inventorySync`, `lateEmptyForeignTarget`, `unknownOwnTarget`, `importWorkflowRefused` and `staleTargetID` acceptance tests passed on slot 4. They checked live work-item readback, replacement, refusal and preservation of IDs, status and run history. The `last_run_error` state mapping and the cleared-target eligibility and 404 checks also passed locally.

CRITERION: AC-08 A host or group write that meets the busy 409 (error code `inventory-busy`) is retried without user action, up to six attempts with waits of 1, 2, 4, 8 and 16 seconds, and succeeds as soon as the API accepts a retry; when every attempt is busy the write fails with the busy detail, a cancelled run stops the retries, and any other 409 fails at once with its detail.
VERDICT: met
EVIDENCE: At the target, the HTTP client tests passed for identical retry bodies, success on the first accepted reply, six attempts and all five delays, and immediate return of other conflicts. `TestClientCancelDuringBusyBackoff` passed against the production wait. Host and group writes both use the tested client path. The retry responses came from local HTTP fixtures.

CRITERION: AC-09 An update that changes only some of a host's or group's attributes sends only those attributes and succeeds when another writer changed an unsent attribute after the plan, leaving that writer's value on the server; removing an existing group's `parent_id` fails, at plan or at apply before any write, and on an in-place update leaves the group under its parent; moving a group to another inventory that accepts manual groups (static or dynamic), with `parent_id` left out or naming a group of that inventory and a name of 1 to 255 code points no group there uses, replaces it there and reads the new parent back in the configured spelling, the source group's host memberships and child links going with the source group; another spelling of the same `inventory_id` known at plan updates in place and keeps the group and its links, while an existing group's `inventory_id` unknown at plan fails at plan and keeps the group and its links; a known malformed `inventory_id` or `parent_id`, or a known empty or overlength name, fails at plan and keeps the original and its links, while a name that resolves invalid only during a move is refused after the default order destroyed the source; a resolved `parent_id = ""` is refused on every update before any request, and an update that changes only the parent's spelling sends no parent; a move into a VCS or constructed inventory, under a parent of another inventory, or onto a name the destination uses, passes the plan and is refused at create; a replacement refused at apply, in Terraform's default order, leaves the old group deleted, its host without the membership and its child group top-level, and with `create_before_destroy` leaves the old group deposed with both until the next apply deletes it, as the docs state.
VERDICT: met
EVIDENCE: At the target, both `changedOnly` acceptance tests and the group acceptance tests passed on slot 4. The latter checked detach refusal, valid moves, UUID spelling, link preservation on plan refusal, and link removal in both replacement orders. The changed-only wire checks and apply refusals passed locally. A scratch-only acceptance variant passed for a move into a dynamic inventory.

CRITERION: AC-10 The registry docs and `spec/` files for the seven resources describe every attribute above, the host and group spec files and registry pages state the busy retry and the changed-only update, and the README names the minimum Stackweaver version.
VERDICT: met
EVIDENCE: At the target, the written check covered all seven registry pages and resource specs, the host and group envelopes, both retry and update descriptions, and the README compatibility statement. `TestScheduleSpecMatchesSchema`, `TestScheduleExampleUsesSchema` and `terraform fmt -check` passed. The Stackweaver `5.143.0` tag has the inventory-sync schedule and coded busy response. The `5.142.0` tag lacks the coded busy response.

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: AC-03, D3, `internal/provider/resource_stackweaver_ansible_inventory.go:435` and `:538`
EVIDENCE: The API refuses the presence of `identity-binding-id` on a static inventory at `inventories.go:47-53` in Stackweaver `70610744d`. Both provider apply paths check for an empty value before checking the inventory type. The scratch-only apply check observed the empty-selection error on both paths without the API's VCS-only sentence.
PROPOSAL: Check the inventory-type rule first when the binding has resolved on a known non-VCS inventory. Extend the zero-request test to cover the empty string as well as a nonempty ID.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: AC-06 test proof, `internal/provider/resource_stackweaver_ansible_schedule_update_test.go:36` and `:152`
EVIDENCE: `TestScheduleUpdateClearsObsoleteLaunchValues` gives Terraform obsolete values in state, but its API fixture returns a `job_template` schedule with empty config. A regression that rejects the clear after reading obsolete values from a non-job-template schedule could pass this test. The scratch-only variant supplied those values in a `playbook_sync` response and passed.
PROPOSAL: Have the test's GET response return the same schedule type and obsolete config as the upgraded state. Keep the assertions on the empty PATCH and preserved ID.

FINDING: F-03
KIND: factual
SEVERITY: nit
WHERE: Schedule timezone validation, `internal/provider/resource_stackweaver_ansible_schedule.go:819` and `internal/provider/stackweaver_name_length.go:59`
EVIDENCE: A known empty `timezone` uses the shared length validator, which titles the diagnostic "Invalid name". The attribute path and detail identify the timezone.
PROPOSAL: Use "Invalid timezone" as the diagnostic title for this validator.

### R-34

CRITERION: AC-01 A job template and an inventory source can set, change and clear `run_image_id` and `identity_binding_id`; after clearing, the API reports both unset and a refresh plans no change; an id in another spelling of the same UUID applies and plans no change; and a job template's `retention_days` left out of the configuration is never sent on update, including when another writer changed it after the plan was saved, `-1` returns it to inheriting with the API reading no override, and another negative value is refused.
VERDICT: met
EVIDENCE: `acc-env-v2.sh go test ./internal/provider/ -run '^TestAccStackweaverAnsible' -count=1 -timeout 30m -json` at `63e6584` passed 37 tests on isolated slot 4 with no skips. The job template and inventory source run-settings tests checked set, change, clear, API readback and empty refresh plans. The retention checks confirmed that a value written after the saved plan survived the apply, `-1` left the API override unset, and another negative value was refused. The uncached provider and native-client unit suites also passed, with 296 top-level passes and two unrelated skips.

CRITERION: AC-02 An inventory source's `sync_timeout` can be set, changed and removed, removal returning it to 0; a value outside 0 to 86400 fails with the API's sentence, at plan or, when it is only known then, at apply before any write.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleInventorySource_syncTimeout`, `TestSyncTimeoutRefusedAtPlan` and `TestRefusalsAtApplyBeforeAnyWrite` passed at `63e6584`. The acceptance test read back 0 after removal and matched the API sentence for plan-time and late values. The unit test counted zero requests on the late refusal paths. The sentence agrees with `CheckRunTimeout` at Stackweaver `70610744d`.

CRITERION: AC-03 A VCS inventory can set, change and clear `identity_binding_id`; a static inventory that sets it fails, at plan or, when a value is only known then, at apply before any write, with the API's rule, and a static inventory without it applies with no `identity-binding-id` key in any request.
VERDICT: met
EVIDENCE: Both live inventory binding tests passed at `63e6584`. They covered VCS set, change and clear, binding on an imported VCS inventory without an explicit `type`, the static plan refusal and a successful static apply without a binding. Native request capture confirmed key omission and the VCS JSON-null clear. The apply test passed for both a nonempty binding and `""` on Create and Update with zero requests. Substituting only the `b7172b4` inventory implementation into the temporary test export made both `""` cases fail with the empty-selection diagnostic. The pinned API handler at `70610744d` confirms that the VCS-only rule takes precedence when the key is present.

CRITERION: AC-04 A `registry` credential with a username and password applies and imports, the documented type list matches the API's, and the docs limit the no-readback statement for `password` to credential CRUD responses.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleCredential_registry` passed at `63e6584`, including refresh with `has_password = true` and import verification. The type and password documentation tests passed. I compared the eight documented types with the create handler at Stackweaver `70610744d` and confirmed that the registry page and resource spec scope password omission to credential responses and describe launcher readback separately.

CRITERION: AC-05 A job template schedule can set, change and remove each of `extra_vars`, `limit`, `tags` and `skip_tags`, and removing the last one leaves the API's config empty; setting one on a schedule of another type fails, at plan or, when a value is only known then, at apply before any write, with the API's sentence. A replacement whose values are known at plan and break that rule fails at plan and keeps the schedule; when they resolve only at apply, the new schedule is refused before any write, but Terraform's replacement removes the old one: at once in the default order, or, with `create_before_destroy`, through a deletion of the deposed schedule that the next plan shows, as the docs state; the same holds for a replacement that breaks the target rule. A malformed target fails at plan and keeps the schedule; a well-formed id of a missing target passes the plan and is refused at create, which in the default order leaves the old schedule deleted, as the docs state, except for a schedule whose target Stackweaver cleared, whose plan checks the target (AC-07); a known type outside the five fails at plan and keeps the schedule, and one resolving only at apply is refused before any create request; an invalid cron expression in a replacement passes the plan and is refused at create, which in the default order leaves the old schedule deleted; an invalid cron expression in an in-place edit is refused and leaves the schedule and its timing unchanged; a known `name` outside 1 to 255 code points fails at plan, and one that resolves to `""` during an in-place apply is refused before any request with the stored name unchanged; an explicit `timezone = ""` fails at plan, or at apply before any request when it resolves only then, and a schedule with `timezone` left out gets UTC.
VERDICT: met
EVIDENCE: At `63e6584`, the live launch-value, replacement-refusal, missing-target and timing tests passed. They read stored config, checked which old schedules survived, checked the next plan for deposed deletion, and read back the name, cron and UTC timezone after the refused edits. The uncached unit run passed the individual launch-key removal, late zero-request refusal, target syntax, type, Unicode name length and timezone checks. The registry page documents the observed replacement order.

CRITERION: AC-06 State written by provider 0.4.1 with no `config`, a blank one, the JSON literal `null` or `{}` upgrades to unset launch arguments. State whose `config` string is a JSON object of the four launch keys upgrades to the typed attributes: `limit`, `tags` and `skip_tags` keep their strings, and every `extra_vars` value becomes a string, a number or boolean its text and an object or array its JSON text (the string-map limit of D-03, [#55](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55)). Apart from those four empty forms, a `config` that is not a JSON object, holds another key, has an `extra_vars` that is not an object, or a `limit`, `tags` or `skip_tags` that is not a string fails the upgrade naming the schedule (recovery: D-04, [#56](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/56)). After the upgrade: a `job_template` schedule whose stored values the API holds exactly plans no change once the configuration uses them; one whose API value is a number rounded from the configured digits plans an in-place update whose apply sends the original digits as a JSON string, and the next refresh and plan are empty; a schedule of another type that still holds obsolete launch values is updated in place with an empty config and keeps its id; and a schedule of another type whose config is already empty sends no `config` and plans no change.
VERDICT: met
EVIDENCE: The three live schedule upgrade tests from 0.4.1 passed at `63e6584`, covering the exact-value no-op, rounded-number repair with string readback, and empty playbook-sync plan. The unit upgrade cases passed for empty forms, typed conversion, precision and invalid input naming the schedule. The obsolete-value fixture served a `playbook_sync` schedule with the old config, observed one PATCH of `{}` to that schedule and retained its id. The already-empty fixture observed a PATCH that omitted `config`.

CRITERION: AC-07 An `inventory_sync` schedule on an eligible VCS inventory applies, reads back `inventory_id`, and after a run exposes `last_work_item_id` or `last_run_error`; changing `inventory_id` replaces the schedule; an ineligible inventory fails apply with the API's sentence; a malformed target fails at plan with the API's "Invalid inventory-id" sentence and keeps the schedule; for a known type, a non-matching target that is unknown at plan and resolves to `""` updates the schedule in place and keeps its id; an existing schedule whose own target is unknown at plan, while it still holds one, fails at plan and keeps its id and status; an existing `inventory_sync` schedule whose inventory was deleted and whose new `inventory_id` is unknown fails at plan and keeps the schedule; a malformed `inventory_id` on an existing schedule fails at plan with "Invalid inventory-id"; an ID-only import of a `workflow` schedule fails and leaves the schedule as it was; a schedule whose own target Stackweaver cleared and whose configuration names a known id fails at plan while that target answers 404, or, for `inventory_sync`, until it is an eligible VCS inventory that has completed its first sync, and keeps its id and run record.
VERDICT: met
EVIDENCE: At `63e6584`, the live inventory-sync, target-rule, late-empty foreign target, unknown own target, recreated target, workflow import and stale target tests passed. They checked the run readback, replacement action, refusal diagnostics and surviving schedule ids, status or run records as applicable. The cleared-target and target-syntax unit checks also passed.

CRITERION: AC-08 A host or group write that meets the busy 409 (error code `inventory-busy`) is retried without user action, up to six attempts with waits of 1, 2, 4, 8 and 16 seconds, and succeeds as soon as the API accepts a retry; when every attempt is busy the write fails with the busy detail, a cancelled run stops the retries, and any other 409 fails at once with its detail.
VERDICT: met
EVIDENCE: The native-client tests passed at `63e6584`. HTTP fixtures observed identical retried requests, success on acceptance, all five waits before exhaustion, retention of the busy detail, immediate return for a different 409 and cancellation during the production wait. I confirmed that host and group create, update and delete use this client path and that the pinned API emits the `inventory-busy` code. The busy responses in this run came from local HTTP fixtures.

CRITERION: AC-09 An update that changes only some of a host's or group's attributes sends only those attributes and succeeds when another writer changed an unsent attribute after the plan, leaving that writer's value on the server; removing an existing group's `parent_id` fails, at plan or at apply before any write, and on an in-place update leaves the group under its parent; moving a group to another inventory that accepts manual groups (static or dynamic), with `parent_id` left out or naming a group of that inventory and a name of 1 to 255 code points no group there uses, replaces it there and reads the new parent back in the configured spelling, the source group's host memberships and child links going with the source group; another spelling of the same `inventory_id` known at plan updates in place and keeps the group and its links, while an existing group's `inventory_id` unknown at plan fails at plan and keeps the group and its links; a known malformed `inventory_id` or `parent_id`, or a known empty or overlength name, fails at plan and keeps the original and its links, while a name that resolves invalid only during a move is refused after the default order destroyed the source; a resolved `parent_id = ""` is refused on every update before any request, and an update that changes only the parent's spelling sends no parent; a move into a VCS or constructed inventory, under a parent of another inventory, or onto a name the destination uses, passes the plan and is refused at create; a replacement refused at apply, in Terraform's default order, leaves the old group deleted, its host without the membership and its child group top-level, and with `create_before_destroy` leaves the old group deposed with both until the next apply deletes it, as the docs state.
VERDICT: met
EVIDENCE: The live host and group acceptance tests and the request-capture, parent, name and ID unit checks passed at `63e6584`. They checked saved-plan concurrent edits, changed-only requests, plan refusals that preserve links, destination create refusals, spelling preservation and link removal in both replacement orders. The live successful moves used static destinations. The pinned API's `handMadeRefusal` uses the same successful branch for static and dynamic inventories.

CRITERION: AC-10 The registry docs and `spec/` files for the seven resources describe every attribute above, the host and group spec files and registry pages state the busy retry and the changed-only update, and the README names the minimum Stackweaver version.
VERDICT: met
EVIDENCE: At `63e6584`, I checked the attribute descriptions in all seven registry pages and matching resource specs, the retry and changed-only text in both host and group doc pairs, and the README's 5.143.0 compatibility statement. The Stackweaver 5.143.0 tag contains the inventory-sync schedule fields and coded busy response. `TestScheduleSpecMatchesSchema`, `TestScheduleExampleUsesSchema` and `terraform fmt -check examples/resources/stackweaver_ansible_schedule/resource.tf` passed.

FINDING: F-01
KIND: factual
SEVERITY: nit
WHERE: `internal/provider/resource_stackweaver_ansible_schedule.go:762` and `spec/resources/stackweaver_ansible_schedule.md:17`
EVIDENCE: The resource schema summary and spec introduction list four schedule targets. The schema's `type` description, the spec's schema table and the registry page list all five, including VCS inventory file sync.
PROPOSAL: Add VCS inventory file sync to both summary lists.
