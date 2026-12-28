<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_ansible_schedule
tfe_alias: n/a
kind: resource
family: ansible
origin: native
backing_api: implemented
client_approach: native-client
status: spec'd
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/ansible_schedule.go)
---
# stackweaver_ansible_schedule

**Native resource - no TFE equivalent.** A **declarative** cron schedule that periodically triggers an
Ansible target: a job template, an inventory-source sync, a playbook VCS sync, or a workflow. The
schedule is a persisted, reconciled object (cron expression + timezone + optional date-range window +
enabled/disabled state) - the server-side scheduler fires it; the resource only manages its definition.
Model: `core/models/ansible_schedule.go` (`AnsibleSchedule`).

## Client approach

`native-client`. Not in `go-tfe`; served by a new `internal/stackweaver` `AnsibleSchedules` service
(List/Create/Read/Update/Delete). Every schedule endpoint speaks **JSON:API** with the resource type
`schedules` and hyphenated attribute keys (`schedule-type`, `job-template-id`, `cron-expression`,
`start-date-time`, …): see `CreateScheduleRequest`, `UpdateScheduleRequest` and
`formatScheduleResponse` in `backend/internal/api/v2/handlers/ansible/schedules.go`.
The enable/disable/run-now actions are exposed as separate action calls, not lifecycle CRUD.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string (uuid) | Computed | - | - | no | server-assigned |
| `name` | string | Required | no | - | no | display name; 1 to 255 Unicode code points (`scheduleNameLength`, counted with `utf8.RuneCountInString` as the API's validator counts them, R-23 F-02), the API's create binding `min=1,max=255`; a name only known at apply is checked in Create and Update before any request, so an in-place apply cannot store `""`, and a replacement whose name resolves invalid at apply is refused after the default order removed the old schedule (R-23 F-03); the API's update does not check the name, so the provider refuses `""` at plan for create and update alike, and an empty name set through the API is restored in place by the configured name (R-22 F-02) |
| `description` | string | Optional+Computed | no | - | no | left out, the provider does not manage it and keeps the value Stackweaver holds; an update never sends an unknown value |
| `type` | string | Required | yes | - | no | one of `job_template` \| `inventory_source` \| `playbook_sync` \| `workflow` \| `inventory_sync` (wire key `schedule-type`); determines which target id is required: a schedule without its type's target is refused with the API's sentence ("job-template-id is required for job_template schedules", "inventory-source-id ...", "playbook-id ...", "workflow-id ...", "inventory_id is required for inventory_sync schedules") and the argument to set, at plan when known, otherwise at apply before any request; a known value outside the five types fails at plan (`stringvalidator.OneOf`, R-21 F-02), and one resolving only at apply is refused in Create before any request (`scheduleTypes` in `scheduleRefusalsAtApply`); in a replacement that refusal comes after Terraform's default order removed the old schedule (R-26 F-02); an existing schedule whose `type` is unknown at plan fails at plan (`scheduleUnknownTypeError` in `ModifyPlan`), because it would replace the schedule, which Stackweaver creates enabled without its run history, even when it resolves to the current type; a first create may use an unknown type (#70); for a known type only a known change of its own target replaces the schedule, and another target, even one unknown at plan, never does (`scheduleTargetReplaces`, R-21 F-03); an existing schedule whose own target is unknown at plan while state still holds a target, or when changing an existing schedule's `type`, fails at plan (`scheduleUnknownTargetError` in `ModifyPlan`), so it is never replaced on a value that may resolve to the same target (losing its status and run history) or on a type change whose new target cannot be verified before removing the schedule; a first create may use an unknown target, and so may a same-type replacement of a schedule whose target Stackweaver cleared because it was deleted (state reads null), which the initial plan already replaces, so Terraform never sees an update turn into a replacement (R-27 F-01, R-28 F-01); before any planned replacement whose new own target is known at plan, a type change included, `ModifyPlan` reads that target (`TargetExists`) and fails the plan while it answers 404, then reads its organization (an inventory's or a workflow's `organization` relationship, an inventory source's through its inventory, a job template's or playbook's through its project's `organization` on the TFE projects endpoint, `ScheduleTargetOrganization`) and fails while it is not the provider's organization (by name, or by UUID against `GET /organizations/:name` `external-id`), and for `inventory_sync` reads the inventory and checks `sync-schedulable` when the API reports it (catching an inventory synced long ago whose applied sync sequence is still zero, and accepting one reported schedulable), falling back on an older API without `sync-schedulable` to requiring a VCS inventory with a connection, a repository, a path and a set `last-sync-at` (`scheduleInventoryEligibility`), so the schedule and its run record stay (`scheduleTargetRefusal`, R-30 F-01, R-31 F-02, #73, #82); an `inventory_sync` schedule whose inventory is created in the same apply fails at plan: it has never synced, which Stackweaver requires of an `inventory_sync` target, so the operator creates the inventory and waits for its first sync first (R-29 F-01); the provider checks `name` (1 to 255 code points) and `type` (the five types) at plan and, when late, before the create, the target rules and target syntax, and an explicit empty `timezone`; Stackweaver alone validates `cron_expression`, a non-empty `timezone`, and the dates on create and on update, so a refused in-place edit leaves the stored timing (R-22 F-03, R-25 F-05) |
| `job_template_id` | string (uuid) | Optional | yes | - | no | set iff `type = job_template`; exactly one target id must match `type`; a known value `uuid.Parse` refuses fails at plan, or at create when late, with the API's "Invalid job-template-id" |
| `inventory_source_id` | string (uuid) | Optional | yes | - | no | set iff `type = inventory_source`; a known value `uuid.Parse` refuses fails at plan, or at create when late, with the API's "Invalid inventory-source-id" |
| `playbook_id` | string (uuid) | Optional | yes | - | no | set iff `type = playbook_sync`; a known value `uuid.Parse` refuses fails at plan, or at create when late, with the API's "Invalid playbook-id" |
| `workflow_id` | string (uuid) | Optional | yes | - | no | set iff `type = workflow`; a known value `uuid.Parse` refuses fails at plan, or at create when late, with the API's "Invalid workflow-id"; read from the `workflow` relationship by a read that carries `last-run-followed` (Stackweaver 5.157.0 and later), and kept from state otherwise |
| `inventory_id` | string (uuid) | Optional | yes | - | no | set iff `type = inventory_sync` (wire key `inventory-id`); the inventory must be a VCS inventory of the organization with a VCS connection, a repository and a path that has synced successfully once (`inventoryEligible`, `core/services/ansible/scheduler.go:887-902` at `70610744d`), else the API's 400 sentence reaches the diagnostic; with `type = inventory_sync` any other target fails, at plan when known, otherwise at apply before any request, with the API's own sentence "an inventory_sync schedule takes only inventory-id"; an id in another spelling of the same UUID (uppercase, say) is kept as configured, since Stackweaver answers in lowercase; a known value `uuid.Parse` refuses fails at plan, or at create when late, with the API's "Invalid inventory-id" (`schedules.go` at `70610744d`), so a mistyped replacement target keeps the schedule (R-19 F-03) |
| `cron_expression` | string | Required | no | - | no | standard 5-field cron (`minute hour day month weekday`) |
| `timezone` | string | Optional+Computed | no | `UTC` | no | IANA tz (e.g. `America/New_York`); defaults to `UTC` when left out; an explicit `""` fails at plan and, when late, in Create and Update before any request (`timezoneNotEmpty`): the API's create requires it, while its update stores `""` because `time.LoadLocation("")` reads as UTC (`schedules.go:93-105,119-124`, `scheduler.go:1070-1095` at `70610744d`), so a later replacement would fail (R-24 F-03) |
| `start_date_time` | string (RFC3339) | Optional | no | - | no | schedule active after this instant; updated in place, and removing it or setting `""` clears it (sent as `null`); `""` and null both mean no date; a refresh keeps the configured spelling of the instant the API returns, compared to the whole second (`refreshDate`) |
| `end_date_time` | string (RFC3339) | Optional | no | - | no | schedule stops after this instant; updated, cleared and refreshed like `start_date_time` |
| `extra_vars` | dynamic | Optional | no | - | no | launch value, `job_template` schedules only: another type is refused with the API's sentence "config is not accepted for <type> schedules; send an empty config" and the Terraform remedy, at plan when the type is known, otherwise at apply before any request; key `extra_vars` of the wire `config` object; the API merges it over the template's extra vars key by key at launch (a key set here wins, a template key left out still applies, `{}` changes nothing; priority variable sets still win); an object whose values keep their JSON type (a string, number, boolean, null, list or object) both ways; a number that does not survive Stackweaver's 64-bit float round trip fails at plan, or, when it is unknown at plan, at apply before the request that would send it (in a destroy-first replacement Terraform may already have deleted the old object), with fixed text that names only the argument (`plan/features/ansible-variable-types.md`, D4); on a `job_template` schedule a value that is not an object is refused with Stackweaver's sentence "config.extra_vars must be an object" and the Terraform remedy, after the type rule above; not marked sensitive (matching `stackweaver_ansible_job_template` and `stackweaver_ansible_job`), so values appear in Terraform plans and are stored unencrypted in Terraform state and in Stackweaver's schedule config |
| `limit` | string | Optional | no | - | no | launch value, `job_template` only; key `limit` of `config`; `""` is a value (empty limit) |
| `tags` | string | Optional | no | - | no | launch value, `job_template` only; key `tags` of `config`; `""` is a value (no tags) |
| `skip_tags` | string | Optional | no | - | no | launch value, `job_template` only; key `skip_tags` of `config`; `""` is a value (skips none) |
| `enabled` | bool | Optional+Computed | no | `true` | no | create sends `status` (`enabled` or `disabled`), stored in the create's insert; `false` first reads the schedule list meta `schedule-create-attributes` and, when it does not name `status`, fails before any write naming the API release that creates a schedule disabled, never creating and then disabling; an update toggles it through `POST /ansible/schedules/:id/actions/enable` or `actions/disable`; refresh reads `status == "enabled"`; a v0 state upgrades to `status != "disabled"` (#60) |
| `status` | string | Computed | - | - | no | `enabled` \| `disabled`, as the API reports it; `enabled` sets it |
| `next_run_at` / `last_run_at` / `last_run_status` / `last_job_id` / `run_count` | (various) | Computed | - | - | no | execution-tracking readback |
| `misfire_grace` | number (seconds) | Optional+Computed | no | `3600`, Stackweaver's | no | wire key `misfire-grace`; 0 (no limit) or 60 to 604800, checked at plan and, when late, in Create and Update before any request (`scheduleMisfireGraceError`); left out of a create, the API applies its default; a configuration without it plans 3600 for a schedule that holds another limit (`planMisfireGraceDefault`), and that update sends `null`, not a number; there is no schema default, because an API that does not return the attribute would then plan a change on every run: from such an API it reads null and plans nothing, and a configured value fails before any write (`schedule-create-attributes` in the list meta does not name it) |
| `last_work_item_id` | string | Computed | - | - | no | id of the `last-work-item` relationship: the work item recorded for the last run when one exists, which `inventory_sync`, `inventory_source` and `playbook_sync` runs request (`core/services/ansible/scheduler.go`, `executeSchedule`); empty for `job_template` and `workflow` runs and when absent |
| `last_run_error` | string | Computed | - | - | no | `last-run-error` attribute: why the last occurrence of an `inventory_sync` schedule requested no work (`core/services/ansible/scheduler.go`, the inventory occurrence, at `70610744d`, #1112); empty when it requested work, for other schedule types, and against an API before #1112 |
| `last_skipped_at` / `last_skip_reason` | string | Computed | - | - | no | `last-skipped-at` and `last-skip-reason`: when the schedule last skipped an occurrence, and why (`late`, `previous_occurrence_queued`, `queue_full`). A skip of a `workflow` schedule is recorded from Stackweaver 5.188.0 (michielvha/stackweaver#1602), one of the other types and the reason `late` from 5.189.0 (michielvha/stackweaver#1611). Null before a skip, on a workflow schedule when the token may not read the workflow's runs, and from an API without them (`TestScheduleRefreshMapsSkip`, `TestScheduleReadsLastSkip`, `TestAccStackweaverAnsibleSchedule_skippedOccurrence`, `TestAccStackweaverAnsibleSchedule_lastSkip`) |

The resource has no `config` attribute; the typed launch values build it. The schema version is 2. A
state upgrader from version 1 (provider 0.7.x) turns the `extra_vars` string map into an object of the
same strings; the next refresh reads the types Stackweaver holds. A state upgrader from version 0
automatically upgrades stored state only when `config` is in the supported shape: empty (absent,
blank, the JSON literal `null` or `{}`) or a JSON object containing only `extra_vars` (an object),
`limit` (a string), `tags` (a string) and `skip_tags` (a string), moving those values into the typed
attributes with each `extra_vars` value keeping the JSON type the config held (`json.Number` keeps a
number's digits). The API decodes numbers
through `float64`, so a number above 2^53 that
provider 0.4.1 or the API already rounded reads back rounded on the next refresh: a configuration
writing the stored number plans nothing, and one writing the original digits as a quoted string
replaces it with that string in place (`TestScheduleUpgradeThenRefreshReadsStoredNumber`; end to end,
`TestAccStackweaverAnsibleSchedule_upgradeCorrectsRoundedNumber` and the rounded case of
`TestAccStackweaverAnsibleVariables_upgrade`). Apart from those supported shapes, text that is not
JSON, a JSON value that is not an object, any other key (reported by count without printing key names
in `upgradeScheduleConfigV0`), an `extra_vars` that is not an object, or a
`limit`, `tags` or `skip_tags` that is not a string fails the upgrade with an error naming the
schedule, stating that changing the configuration does not get past the upgrade, and instructing the
operator to remove the schedule from Terraform state (`terraform state rm <resource_address>`) and
import it again (`terraform import <resource_address> <id>`), rather than dropping a value. A schedule of another type than `job_template` whose stored config holds launch values (an older API stored them without checking the type) upgrades with them in state; a configuration without launch values then updates it in place with `config: {}`, keeping its id, which Stackweaver requires before it launches the schedule. A schedule of another type whose stored config is empty upgrades to unset launch values and needs no update: the planned and stored launch values match, so no `config` is sent (R-20 F-05).

## Wire contract

- **Create:** `POST /organizations/:org/ansible/schedules` - JSON:API body under `data.attributes`:
  `name`, `description?`, `schedule-type`, one of `job-template-id`/`inventory-source-id`/`playbook-id`/`workflow-id`/`inventory-id`
  (no other target key is sent), `cron-expression`, `timezone`, `start-date-time?`, `end-date-time?`,
  `misfire-grace?`, `config?`. `config` is built from the typed launch values (`extra_vars`, `limit`, `tags`, `skip_tags`)
  and omitted when none is set.
- **Read:** `GET /ansible/schedules/:schedule_id` - answers a `schedules` resource: the attributes
  `name`, `description`, `schedule-type`, `status`, `cron-expression`, `timezone`, `config`,
  `inventory-id`, `last-run-error`, the timestamps and the run tracking, and the relationships
  `organization`, `job-template`, `inventory-source`, `playbook`, `inventory` (type
  `ansible-inventories`, while the target inventory exists), `last-job`, `last-work-item` and
  `created-by` when set, and from Stackweaver 5.157.0 on `workflow` (type `ansible-workflows`) and
  the `last-run-followed` attribute. The four launch values are read from
  `config`, `inventory_id` from `inventory-id`; on a refresh `job_template_id`, `inventory_source_id`
  and `playbook_id` are read from their relationships too, so a deleted target, which the API clears,
  reads null and the next plan replaces the schedule, `last_work_item_id` from the `last-work-item`
  relationship and `last_run_error` from `last-run-error`. `workflow_id` is read the same way only
  from a read that carries `last-run-followed`; an older API never relates the workflow, so from it
  `workflow_id` is kept from state, and an ID-only import of a `workflow` schedule (the prior state has
  no type) is refused, rather than read a schedule whose matching configuration would plan its
  replacement (R-29 F-03). Both dates are read on every refresh (`refreshDate`).
- **Update:** `PATCH /ansible/schedules/:schedule_id` - document
  `{"data":{"type":"schedules","attributes":{"name","description","cron-expression","timezone","config","start-date-time","end-date-time","misfire-grace"}}}`,
  each attribute optional and an omitted one left as it is; a date is sent only when its planned value
  differs from state, `""` and null being the same, as its value or as `null` to clear it. The provider sends `config` only when the
  planned launch values differ from state, built from the typed launch values and `{}` when none is
  left, so removing a launch value removes it on the server; an update to another attribute omits
  `config` and leaves the stored values, numbers included, as they are. Because a `config` write
  replaces the stored config whole, the provider first reads the schedule (`GET`) and refuses the update
  before any write when the stored config holds keys other than the four launch values, or one of them
  with the wrong type, which an older Stackweaver accepted and the current API refuses to launch with;
  Read and import read each launch value on its own, read a
  mistyped one as unset and warn of both, reporting unsupported keys by count without printing their
  names and naming any mistyped launch fields (`scheduleConfigIssues`,
  `scheduleLaunchValuesLenient`, R-28 F-02, R-29 F-02). A plan that replaces the schedule (a type
  or target change, `scheduleReplacementPlanned`) reads the schedule too and fails while
  its stored config holds such values, because the replacement's create sends only the four typed
  values and the delete would remove their only copy (R-30 F-02). A replacement Terraform selects outside the
  provider's plan (`lifecycle.replace_triggered_by`, `terraform apply -replace`, a tainted schedule) plans
  its create with a null prior state, which `replacementRefusals` never sees; Create, Read and Update
  record the schedule id in private state (`schedulePrivateKey`), Terraform hands it to that null-prior
  plan call, and `ModifyPlan` reads the named schedule there and fails while its stored config holds such
  values (`replacedConfigRefusal`, #74); a first create carries no private id and is not read. State last
  written by provider 0.7.x and earlier has no id until a refresh, create or update records it. `terraform
  destroy` reaches Delete, which cannot tell it from an intended destroy, so the docs tell operators to
  save the stored config first (R-31 F-01). `type` and the target id are never sent and cannot change in place, so changing them forces
  recreate (ForceNew); the dates change in place on Stackweaver 5.157.0 and later. Answers the `schedules` resource.
- **Delete:** `DELETE /ansible/schedules/:schedule_id`.
- **Actions (ephemeral - NOT part of CRUD state):**
  `POST /ansible/schedules/:schedule_id/actions/enable`,
  `POST /ansible/schedules/:schedule_id/actions/disable`,
  `POST /ansible/schedules/:schedule_id/actions/run-now` (fires the target immediately, out of band).
  `enable`/`disable` flip `status`, which the resource reads but does not set; `run-now`
  is a fire-once trigger with no Terraform analogue - document as an optional action, never a lifecycle
  step.
- **Envelope:** JSON:API with hyphenated attribute keys. Native client owns marshalling.

**Update rule (#63, #83).** An update sends only the attributes whose planned value differs from prior state, a configured, unchanged one included. After the PATCH, every attribute the plan knew keeps its planned value in state and the response supplies only planned-unknown ones, so the apply matches the plan; the next refresh shows a concurrent change to an unsent attribute as drift (`keepKnownPlanned`, `stackweaver_changed_only.go`). Proven by `TestJobTemplateUpdateSendsOnlyChanged`, `TestInventoryUpdateSendsOnlyChanged`, `TestScheduleUpdateSendsOnlyChanged` and the saved-plan acceptance tests `TestAccStackweaverAnsibleColumnScoped_*`.

**Replacement of an `inventory_sync` schedule (#82).** Before a replacement, `scheduleInventoryEligibility`
(and `scheduleInventorySyncRefusal` for a replacement Terraform selects through `-replace` or
`replace_triggered_by`) reads the target inventory and fails when its `sync-schedulable` is false; against
an older API that does not report `sync-schedulable`, `scheduleInventoryEligibility` falls back to checking
that the inventory is a VCS inventory with a connection, a repository, a path and a set `last-sync-at`.
Not handled: a saved replacement plan applied after the inventory lost eligibility deletes the old schedule
before the create is refused, and against an older API without `sync-schedulable` an inventory synced only
before Stackweaver kept its sync record can still pass the plan and be refused at apply.

## Acceptance criteria (these ARE the test)

1. `apply` of `{name, type = "job_template", job_template_id, cron_expression}`, with the organization
   from the provider configuration, creates the schedule; `id`, `name`, `type`, `cron_expression`, `timezone`, `status` round-trip into
   state.
2. Re-`plan` after apply shows **no drift** - computed `next_run_at`/`last_*`/`run_count` fields must
   not produce a perpetual diff.
3. `timezone` defaults to `UTC` when omitted, and a new schedule reads `status = "enabled"`.
4. Updating `cron_expression`/`description`/`extra_vars`/`limit`/`tags`/`skip_tags`/`start_date_time`/`end_date_time` applies in place; changing `type` or the matching
   target id (e.g. `job_template_id`) forces recreate.
5. Exactly one target id may be set and it must correspond to `type`; a mismatch (e.g. `type =
   inventory_source` with `job_template_id`) is rejected by the API and surfaced as a plan/apply error.
6. `destroy` removes it; a subsequent `GET /ansible/schedules/:schedule_id` returns 404.
7. An existing schedule whose `type` is unknown at plan fails at plan, before any request, and keeps its id and
   its disabled status (`TestSchedulePlanRefusesUnknownType`, `TestAccStackweaverAnsibleSchedule_unknownType`, #70).
8. A replacement selected through `lifecycle.replace_triggered_by` fails at plan while the stored config holds
   values Terraform cannot manage, and the schedule keeps its id and config; once the config is clean the same
   trigger replaces it (`TestScheduleReplacedConfigRefusal`,
   `TestAccStackweaverAnsibleSchedule_triggeredReplacementKeepsConfig`, #74).
9. A replacement to a known target that does not exist, a type change included, or to a target of another
   organization fails at plan and keeps the schedule; replacements to targets of the provider's organization apply
   (`TestSchedulePlanRefusesReplacementTargetGaps`, `TestAccStackweaverAnsibleSchedule_replacementTargetChecks`, #73).
10. `extra_vars` holding a number, a boolean, a null, a list and a nested object round-trips with each JSON type, and a value another client stored reads with its type; on a `job_template` schedule `extra_vars = { big = 9007199254740993 }` fails at plan, after the type and shape refusals; state at schema version 1 (a string map) and version 0 (a `config` string) upgrades to version 2 (`TestAnsibleVariablesUpgrade`, `TestScheduleExtraVarsMustBeObject`, `TestScheduleLateTypeLaunchChecks`, `TestAccStackweaverAnsibleVariables_types`, `_upgrade`, #55).
11. `misfire_grace` is created, changed and removed in place: `59` fails at plan, a removed limit reads 3600 with an
   empty plan after it, and a limit changed through the API plans an update back to the configuration
   (`TestScheduleMisfireGracePlan`, `TestScheduleMisfireGraceUpdate`, `TestScheduleMisfireGraceCreate`,
   `TestAccStackweaverAnsibleSchedule_misfireGrace`).
12. A schedule that has skipped an occurrence reads `last_skipped_at` and `last_skip_reason` as the API returns them
   (`TestScheduleReadsLastSkip`, `TestAccStackweaverAnsibleSchedule_lastSkip`, which takes such a schedule from
   `STACKWEAVER_ACC_SKIPPED_SCHEDULE_ID`).

## Runtime criterion

The schedule is declarative config with a **real runtime effect**: the server-side scheduler evaluates
`cron_expression`/`timezone` within the optional `start`/`end` window and fires the target, advancing
`next_run_at`/`last_run_at`/`run_count`. Verified: create a `job_template` schedule with a
near-future/short-interval cron and observe `run_count`/`last_run_at` advance (or invoke the `run-now`
action and observe `last_job_id` populate). Config-with-real-effect, not dead CRUD.

## Docs + example

- Provider docs page: `docs/resources/ansible_schedule.md` - the five `type` values and their matching
  target id, cron/timezone semantics, the optional date window, and the enable/disable/run-now actions
  (ephemeral, not lifecycle).
- Example: `examples/resources/stackweaver_ansible_schedule/resource.tf` - a job-template schedule
  (`type = "job_template"`, `cron_expression = "0 2 * * *"`, `timezone = "UTC"`) referencing a
  `stackweaver_ansible_job_template` id.

## Divergences from upstream / TFE

Native resource - no TFE equivalent. `run-now` is a Stackweaver action with no Terraform analogue
(surfaced as an optional action, not a lifecycle requirement). `status` is read only: the enable/disable actions change it outside this resource, and managing it
waits for a Stackweaver create that accepts a disabled status (#1324).
