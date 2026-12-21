---
status: draft
status_description: "Being written; not yet reviewed."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/81
goal: "A schedule's start and end dates change and clear in place, a workflow schedule reads its workflow back and imports by ID, and an inventory source no longer offers sync_schedule."
covers:
  - internal/provider/resource_stackweaver_ansible_schedule.go
  - internal/provider/resource_stackweaver_ansible_schedule_test.go
  - internal/provider/resource_stackweaver_ansible_inventory_source.go
  - internal/provider/resource_stackweaver_ansible_inventory_source_test.go
  - internal/stackweaver/ansible_schedule.go
  - internal/stackweaver/ansible_schedule_test.go
  - internal/stackweaver/ansible_inventory_source.go
  - internal/stackweaver/ansible_inventory_source_test.go
  - spec/resources/stackweaver_ansible_schedule.md
  - spec/resources/stackweaver_ansible_inventory_source.md
  - website/docs/r/ansible_schedule.html.markdown
  - website/docs/r/ansible_inventory_source.html.markdown
  - examples/resources/stackweaver_ansible_schedule/resource.tf
  - README.md
---

# Plan: Schedules redesign in the provider

Brings `stackweaver_ansible_schedule` and `stackweaver_ansible_inventory_source` in line with the
Stackweaver Schedules redesign: the dates update in place, a workflow schedule reads its workflow,
and the inventory source drops `sync_schedule`.

## Context

### Owner summary

Stackweaver 5.157.0 shipped the Schedules redesign. Three of its API changes need provider work;
the fourth, `enabled`, already shipped through provider PR #85.

- **Dates in place.** Today a change to `start_date_time` or `end_date_time` replaces the schedule,
  which deletes it and creates a new one, enabled and without its run history. After this feature
  the provider sends the change in the update, and removing a date clears it. A date changed
  outside Terraform shows as drift.
- **Workflow read back.** Today the provider cannot see a schedule's workflow, so it keeps
  `workflow_id` from state, refuses to import a workflow schedule by ID, and cannot notice a deleted
  workflow. After this feature all three work as they do for the other targets.
- **`sync_schedule` removed.** The attribute never started a sync, and the API now refuses a
  non-empty value. A configuration that still sets it fails at plan with Terraform's unsupported
  argument error; the release notes point to `stackweaver_ansible_schedule` with
  `type = "inventory_source"`. Existing state needs no migration.

Against a Stackweaver older than 5.157.0, the provider keeps `workflow_id` from state as it does
today, because such an API never returns the workflow. Without that guard every workflow schedule
would plan a replacement. A date update against an older API changes nothing, and the next plan
shows the difference again; the README states 5.157.0 as the minimum for these changes.

Planned proof: unit tests for the update document and the read, and acceptance tests against a
Stackweaver slot running 5.157.0 or later. None has run yet. Acceptance authorizes the tasks and the
implementation on a feature branch; the release and the merge stay separate decisions.

### Background

A schedule replacement loses what the API keeps per schedule: its status, run count and run history.
The provider replaces a schedule for any date change, because both dates carry `RequiresReplace`
(`internal/provider/resource_stackweaver_ansible_schedule.go:1016-1024`) and
`scheduleReplacementPlanned` counts a date change as a replacement (`:592-597`). The update options
say why: the window was create-only (`internal/stackweaver/ansible_schedule.go:107-115`). Stackweaver
now accepts both dates in a PATCH, with an omitted date left alone and `null` clearing it
(`backend/internal/api/v2/handlers/ansible/schedules.go:134-147` in michielvha/stackweaver at
`f97719948`), and lists them in the schedule list's `schedule-patch-attributes` (`:45`).

The read has no workflow relationship in the provider's client
(`internal/stackweaver/ansible_schedule.go:172-201`), so a refresh keeps `workflow_id` from state
(`resource_stackweaver_ansible_schedule.go:1474-1484`), a deleted workflow never plans a replacement
(`:585`), and an ID-only import of a workflow schedule is refused (`:1316-1328`). Stackweaver now
relates the workflow as `ansible-workflows` (`schedules.go:422`).

`sync_schedule` is stored and sent by the provider
(`internal/provider/resource_stackweaver_ansible_inventory_source.go:63`, `:232`, `:343`, `:437`;
`internal/stackweaver/ansible_inventory_source.go:160`, `:250`, `:319`). Stackweaver answers a
non-empty `sync-schedule` with `400` and the message "sync-schedule is not accepted: create a
schedule of type inventory_source for this source"
(`backend/internal/api/v2/handlers/ansible/inventory_sources.go:527-553`), so a configuration that sets
it can no longer apply.

The harm is concrete: a one-line date edit deletes a schedule's history, a workflow schedule cannot be
adopted by import, and a documented argument now fails every apply. The simplest alternative without
code, documenting all three, leaves the history loss in place. Each change here is the smallest one
the API now allows.

## Scope

In scope:

- `start_date_time` and `end_date_time` on `stackweaver_ansible_schedule` update in place, are cleared
  by removal, and are read from the API on refresh.
- `workflow_id` read from the `workflow` relationship on refresh and import; a deleted workflow plans
  a replacement as a deleted job template does; the ID-only import of a workflow schedule works.
- `sync_schedule` removed from `stackweaver_ansible_inventory_source`, its client options and its
  documentation.
- The per-resource specs, website pages, example and README minimum-release note.

Out of scope, by name:

- `enabled`: shipped in provider PR #85 for #60.
- The upcoming-runs and preview endpoints, the recent-run attributes, the job's `schedule`
  relationship and the new list filters: computed views and run history with no place in state, as
  the Stackweaver spec's Provider surface table records.
- A state upgrader for `sync_schedule`: the framework already drops an attribute the schema no
  longer has (`IgnoreUndefinedAttributes: true` in terraform-plugin-framework v1.19.0,
  `internal/fwserver/server_upgraderesourcestate.go:60-64`).

Not handled: a date update against a Stackweaver older than 5.157.0 changes nothing on the server;
the next plan shows the same difference, and the README names the minimum release.

## Design

**Update document.** `AnsibleScheduleUpdateOptions` gains `StartDateTime` and `EndDateTime` of a
nullable type that tells three cases apart: not sent, `null`, and a value. `scheduleUpdateAttributes`
writes `null` for a cleared date and leaves an unsent one out, which the API reads as "leave it"
(`schedules.go:143`). The resource's `Update` sends a date only when its planned value differs from
state, as it does for the other attributes (`changedStringPtr`), and a removed date is a null plan
value against a non-null state.

**Plan.** Both dates lose `RequiresReplace`, and `scheduleReplacementPlanned` stops counting them, so
`replacementRefusals` no longer runs for a date change. An update that changes only the dates calls
the update; `Update`'s condition that decides whether to send a PATCH includes them.

**Refresh of the dates.** The read returns each date in RFC 3339 UTC to the second
(`backend/internal/api/v2/jsonapi/time.go:15-17`), which may be spelled differently from the
configured value. On refresh the provider keeps the state's string when it names the same instant, to
the second, as the API's value, and otherwise takes the API's value, so a
date changed outside Terraform appears as drift and a reformatted spelling does not. A date the API
does not return reads as null.

**Workflow.** The client reads `relationships.workflow.data.id` into `AnsibleSchedule.WorkflowID`. The
refresh treats `workflow_id` like the other targets (`refreshTarget`), and the import reads it with the
others, so the import refusal and its test `TestAccStackweaverAnsibleSchedule_importWorkflowRefused`
are removed. `scheduleTargetPaths` gains `workflow_id: /ansible/workflows/`, so a planned replacement
checks a configured workflow as it checks the other targets.

**Older APIs.** A read from Stackweaver before 5.157.0 has no workflow relationship for any schedule.
Treating that absence as a deleted workflow would plan a replacement of every workflow schedule. The
provider therefore reads the workflow only from a read that carries `recent-run-counts`, an attribute
every schedule read from 5.157.0 on carries (`job_types.go:353`, set for every schedule at
`schedules.go:825`). Without it, `workflow_id` stays as state has it and the import refusal still
applies. This is one condition on a field the same response holds; it costs no extra request. Dates
need no such guard: older APIs return them too.

**Inventory source.** `sync_schedule` leaves the model, the schema, the create and update options and
the read. A configuration that sets it fails at plan with Terraform's unsupported argument error,
which names the argument. Stored state that holds it loads, because the framework ignores attributes
the schema lacks.

**Concurrency, retry and upgrade.** A date update is one PATCH, as the other in-place attributes are,
and Stackweaver applies it under the schedule's row lock. A retried apply resends the same values, and
the API keeps a due run when the sent timing equals the stored timing. Upgrading the provider over
existing state plans no change for a schedule whose dates and workflow match the API. Downgrading
puts `RequiresReplace` back on the dates; state written by this version is still valid for it.

## Acceptance Criteria

- [ ] AC-01: Changing `start_date_time` or `end_date_time` of an existing schedule updates it in place:
  the plan shows an update, not a replacement, and after apply the schedule keeps its ID and run count
  and the API returns the new date.
- [ ] AC-02: Removing `start_date_time` or `end_date_time` from the configuration clears that date in
  place, and the API then returns no value for it.
- [ ] AC-03: A date changed outside Terraform shows as a planned update on the next plan, while a
  configured date the API returns in another spelling of the same instant plans no change.
- [ ] AC-04: A workflow schedule imports by ID with its `workflow_id`, and a matching configuration then
  plans no change.
- [ ] AC-05: After the schedule's workflow is deleted, the next plan for a configuration that still names
  it plans a replacement and checks the workflow as it checks other targets.
- [ ] AC-06: Against a schedule read without `recent-run-counts`, `workflow_id` keeps its state value
  and the ID-only import of a workflow schedule is refused as it is today.
- [ ] AC-07: `stackweaver_ansible_inventory_source` has no `sync_schedule`: a configuration that sets it
  fails at plan with the unsupported argument error, and state that holds it loads and plans no
  change.
- [ ] AC-08: The schedule and inventory source specs, website pages and example describe the changes,
  and the README names Stackweaver 5.157.0 as the minimum for them.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Acceptance test `TestAccStackweaverAnsibleSchedule_windowInPlace` against a slot on 5.157.0 or later: create with both dates, change each, `plancheck.ExpectResourceAction` update, ID unchanged, API read returns the new dates. Unit test on `newScheduleUpdateAttributes` for a changed date. |
| AC-02 | The same acceptance test removes one date and reads the API; unit test that a cleared date marshals as `null` and an unsent one is absent. |
| AC-03 | The same acceptance test changes a date through the API and expects a non-empty plan; a step with an offset spelling of the stored instant expects an empty plan. |
| AC-04 | Acceptance test `TestAccStackweaverAnsibleSchedule_importWorkflow`: create a workflow and its schedule outside the configuration, import by ID, `ImportStateVerify`, then an empty plan. Replaces `TestAccStackweaverAnsibleSchedule_importWorkflowRefused`. |
| AC-05 | Acceptance test `TestAccStackweaverAnsibleSchedule_deletedWorkflow`: delete the workflow through the API, expect a planned replacement and the target check's refusal for the missing workflow. |
| AC-06 | Unit tests on the refresh and import with a read fixture that has no `recent-run-counts`: `workflow_id` kept, import refused. |
| AC-07 | Acceptance test `TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved`: a configuration with `sync_schedule` expects the unsupported argument error; a unit test loads raw state that holds `sync_schedule` through the resource's schema. |
| AC-08 | Review of the changed files against this document; `go build ./... && go vet ./...`, `make test` and `golangci-lint run` pass. |

## Tasks

None yet; written once the document is planned.

## Open Questions

None.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |

## Sources

- [vhco-pro/terraform-provider-stackweaver#81](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/81): the four changes and the not-exposed list.
- [vhco-pro/terraform-provider-stackweaver#60](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/60), closed 2026-12-15: `enabled` shipped through PR #85.
- [Schedules redesign, Provider surface](https://github.com/michielvha/stackweaver/blob/main/docs/internal/plans/features/ansible/schedules-redesign.md): the provider rows this feature delivers.
- michielvha/stackweaver at `f97719948`: `backend/internal/api/v2/handlers/ansible/schedules.go`, `job_types.go` and `inventory_sources.go`, the PATCH dates, the workflow relationship, `recent-run-counts` and the `sync-schedule` refusal. Tag 5.157.0 is at this commit.
- terraform-plugin-framework v1.19.0, `internal/fwserver/server_upgraderesourcestate.go`: state attributes the schema lacks are ignored.
