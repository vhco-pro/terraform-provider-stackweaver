---
status: complete
status_description: "Complete: every criterion met in implementation review R-3; completion acceptance passed against Stackweaver 5.157.0; PR open, merge waits for the owner."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/81
branch: feat/schedules-redesign
goal: "A schedule's start and end dates change and clear in place, a workflow schedule reads its workflow back and imports by ID, and an inventory source no longer offers sync_schedule."
covers:
  - internal/provider/resource_stackweaver_ansible_schedule.go
  - internal/provider/resource_stackweaver_ansible_schedule_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_read_test.go
  - internal/provider/resource_stackweaver_ansible_inventory_source.go
  - internal/provider/resource_stackweaver_ansible_inventory_source_test.go
  - internal/stackweaver/ansible_schedule.go
  - internal/stackweaver/ansible_schedule_test.go
  - internal/stackweaver/schedule_target_org.go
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

Stackweaver 5.157.0 (API 0.17.173) shipped the Schedules redesign. Three of its API changes need
provider work; the fourth, `enabled`, already shipped through provider PR #85.

- **Dates in place.** Today a change to `start_date_time` or `end_date_time` replaces the schedule,
  which deletes it and creates a new one without its run history and with the status the
  configuration gives it. After this feature the provider sends the change in the update, and
  removing a date clears it. A date changed outside Terraform shows as drift, to the second, which is
  as precise as the API reports dates. An empty string keeps meaning "no date", as it does today.
- **Workflow read back.** Today the provider cannot see a schedule's workflow, so it keeps
  `workflow_id` from state, refuses to import a workflow schedule by ID, and cannot notice a deleted
  workflow. After this feature a workflow schedule imports by ID, and a deleted workflow is noticed
  the way a deleted job template is: the plan fails and the schedule stays as it is.
- **`sync_schedule` removed.** The attribute never started a sync, and the API now refuses a
  non-empty value. A configuration that still sets it fails at plan with Terraform's unsupported
  argument error. The README, the inventory source page and the release note tell users to create a
  `stackweaver_ansible_schedule` with `type = "inventory_source"` instead. Existing state needs no
  migration.

Against a Stackweaver older than 5.157.0, the provider keeps `workflow_id` from state as it does
today, because such an API never returns the workflow; without that guard every workflow schedule
would plan a replacement. A date update against an older API changes nothing, and the next plan
shows the difference again; the README names 5.157.0 as the minimum for these changes.

Planned proof: unit tests for the update document, the read and the plan, and acceptance tests
against a Stackweaver slot on 5.157.0 or later, including an upgrade from the published provider. None
has run yet. Acceptance authorizes the tasks and the implementation on a feature branch; the release
and the merge stay separate decisions.

### Background

A schedule replacement loses what the API keeps per schedule: its run count and run history. The
provider replaces a schedule for any date change, because both dates carry `RequiresReplace`
(`internal/provider/resource_stackweaver_ansible_schedule.go:1016-1024`) and
`scheduleReplacementPlanned` counts a date change as a replacement (`:592-597`). The update options
say why: the window was create-only (`internal/stackweaver/ansible_schedule.go:107-115`). Stackweaver
now accepts both dates in a PATCH, with an omitted date left alone, `null` clearing it and any other
value parsed as RFC 3339 (`backend/internal/api/v2/handlers/ansible/schedules.go:134-162` in
michielvha/stackweaver at `f97719948`), and lists them in the schedule list's
`schedule-patch-attributes` (`:45`). The schema accepts an empty date string today, and the create
leaves an empty date out (`resource_stackweaver_ansible_schedule.go:1016-1024`,
`internal/stackweaver/ansible_schedule.go:138-139`).

The read has no workflow relationship in the provider's client
(`internal/stackweaver/ansible_schedule.go:172-201`), so a refresh keeps `workflow_id` from state
(`resource_stackweaver_ansible_schedule.go:1474-1484`), a deleted workflow is never noticed (`:585`),
and an ID-only import of a workflow schedule is refused (`:1316-1328`). Stackweaver now relates the
workflow as `ansible-workflows` (`schedules.go:422`), and a workflow's read relates its organization
by UUID (`backend/internal/api/v2/handlers/ansible/workflows.go:1194-1197`). The provider's
organization check for a replacement target has no workflow case
(`internal/stackweaver/schedule_target_org.go:26-46`).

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
  by removal or by an empty string, and are read from the API on refresh.
- `workflow_id` read from the `workflow` relationship on refresh and import; a deleted workflow fails
  the plan as a deleted job template does; the ID-only import of a workflow schedule works; the
  replacement target check covers workflows.
- `sync_schedule` removed from `stackweaver_ansible_inventory_source`, its client options and its
  documentation, with migration guidance.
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

Not handled: a date changed outside Terraform by less than a second, because the API reports dates
to the whole second (R-1 F-05).

## Design

**Empty dates.** An empty string and null both mean "no date", as the create already treats them.
Every comparison below uses that rule: a plan value of `""` against a state of null, or the reverse,
is no change, and a refresh that reads no date keeps a prior `""`.

**Update document.** `AnsibleScheduleUpdateOptions` gains `StartDateTime` and `EndDateTime` of a
nullable type that tells three cases apart: not sent, `null`, and a value. `scheduleUpdateAttributes`
writes `null` for a cleared date and leaves an unsent one out, which the API reads as "leave it"
(`schedules.go:143`). The resource's `Update` sends a date only when its planned value differs from
state under the empty-date rule: a planned date sends that value, and a planned null or `""` against a
stored date sends `null`. An empty string is never sent.

**Plan.** Both dates lose `RequiresReplace`, and `scheduleReplacementPlanned` stops counting them, so
`replacementRefusals` no longer runs for a date change. `Update`'s condition that decides whether to
send a PATCH includes the dates. `TestSchedulePlanRefusesLegacyConfigReplacement`, which uses a date
change as its replacement, changes the type instead.

**Refresh of the dates.** The read returns each date in RFC 3339 UTC to the whole second
(`backend/internal/api/v2/jsonapi/time.go:15-17`). On refresh the provider keeps the state's string
when it names the same instant as the API's value, compared to the second, and otherwise takes the
API's value, so a date changed outside Terraform appears as drift and a stored offset spelling does
not. A configuration that changes only the spelling of a date plans an update, which sends the same
instant and changes nothing on the server; that is the ordinary behavior of a string attribute.

**Workflow.** The client reads `relationships.workflow.data.id` into `AnsibleSchedule.WorkflowID`. The
refresh treats `workflow_id` like the other targets (`refreshTarget`), and the import reads it with the
others, so the import refusal goes. `scheduleTargetPaths` gains `workflow_id: /ansible/workflows/`, and
`ScheduleTargetOrganization` gains a `workflow_id` case that reads the workflow's `organization`
relationship, a UUID like an inventory's. A workflow deleted outside Terraform clears `workflow_id` on
refresh; a configuration that still names it then needs a replacement, and the target check refuses
the plan because the workflow is missing, so the schedule and its run history stay as they are, as
they do for a deleted job template (`resource_stackweaver_ansible_schedule_test.go:1687-1709`).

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
the schema lacks. The commit that removes it names the replacement in its subject, so the release
note goreleaser generates from commit subjects carries the migration:
"remove sync_schedule from stackweaver_ansible_inventory_source; use stackweaver_ansible_schedule
with type inventory_source". The README and the inventory source page say the same.

**Concurrency, retry and upgrade.** A date update is one PATCH, as the other in-place attributes are,
and Stackweaver applies it under the schedule's row lock. A retried apply resends the same values, and
the API keeps a due run when the sent timing equals the stored timing. Upgrading the provider over
existing state plans no change for a schedule whose dates and workflow match the API, and for an
inventory source whose state holds `sync_schedule`. Downgrading puts `RequiresReplace` back on the
dates; state written by this version is still valid for it.

## Acceptance Criteria

- [x] AC-01: Changing `start_date_time` or `end_date_time` of an existing schedule updates it in place:
  the plan shows an update, not a replacement, and after apply the schedule keeps its ID and its run
  count and the API returns the new date.
      Evidence: `TestAccStackweaverAnsibleSchedule_windowInPlace` passed against Stackweaver worktree slot 13 at michielvha/stackweaver `58802091f` (the 5.157.0 merge plus docs), Terraform 1.17.2: each date change planned an update (`plancheck.ExpectResourceAction` update), and the schedule kept its id, a run count of 1 and the API returned the new dates.
- [x] AC-02: Removing either date from the configuration, or setting it to `""`, clears that date in
  place while the other date stays, and the API then returns no value for it. A schedule configured
  with `""` dates plans no change after an upgrade from the published provider.
      Evidence: `_windowInPlace` cleared the start by removal while the end stayed, then the end by `""`, both read back as absent from the API; `_upgradeEmptyDates` planned no change after provider 0.10.1 created a schedule with `""` dates; `TestAnsibleScheduleUpdateSendsDates` and `TestScheduleDateChangeIsNoReplacement` pass (against Stackweaver worktree slot 13 at michielvha/stackweaver `58802091f` (the 5.157.0 merge plus docs), Terraform 1.17.2).
- [x] AC-03: A date changed outside Terraform by a second or more shows as a planned in-place update
  of that date on the next plan, while a stored date the API returns in another spelling of the same
  instant plans no change.
      Evidence: `_windowInPlace` set the end through the API, and the next plan was an update with `end_date_time` planned as `""` and `start_date_time` null; `TestScheduleRefreshDates` keeps a `+02:00` spelling and a fractional-second spelling of the API's instant and takes a different instant (against Stackweaver worktree slot 13 at michielvha/stackweaver `58802091f` (the 5.157.0 merge plus docs), Terraform 1.17.2).
- [x] AC-04: A workflow schedule imports by ID with its `workflow_id`, and a matching configuration then
  plans no change.
      Evidence: `TestAccStackweaverAnsibleSchedule_importWorkflow` imported a workflow schedule by id with its `workflow_id` (`ImportStatePersist`, `ImportStateCheck`), then the matching configuration planned no change (against Stackweaver worktree slot 13 at michielvha/stackweaver `58802091f` (the 5.157.0 merge plus docs), Terraform 1.17.2).
- [x] AC-05: After the schedule's workflow is deleted outside Terraform, the next plan for a
  configuration that still names it fails with the missing-target refusal, and the schedule keeps its
  ID and run count. A replacement to a workflow of the same organization passes the target check, and
  one of another organization is refused.
      Evidence: `TestAccStackweaverAnsibleSchedule_deletedWorkflow`: after the workflow was deleted through the API the plan failed with "Schedule target not found", and the schedule kept its id and its stored run count; `TestSchedulePlanChecksWorkflowOrganization` passes a same-organization workflow and refuses another organization's (against Stackweaver worktree slot 13 at michielvha/stackweaver `58802091f` (the 5.157.0 merge plus docs), Terraform 1.17.2).
- [x] AC-06: Against a schedule read without `recent-run-counts`, `workflow_id` keeps its state value
  and the ID-only import of a workflow schedule is refused as it is today.
      Evidence: `TestScheduleRefreshReadsWorkflow` keeps `workflow_id` from state for a read without `recent-run-counts`, and `TestScheduleImportRefusesWorkflow` still refuses the ID-only import from such a read (`make test`).
- [x] AC-07: `stackweaver_ansible_inventory_source` has no `sync_schedule`: a configuration that sets it
  fails at plan with the unsupported argument error, and an inventory source created by the published
  provider plans no change after the upgrade.
      Evidence: `TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved`: a source created by provider 0.10.1 planned no change under this provider, and a configuration setting `sync_schedule` failed with "Unsupported argument"; `TestInventorySourceSendsNoSyncSchedule` passes (against Stackweaver worktree slot 13 at michielvha/stackweaver `58802091f` (the 5.157.0 merge plus docs), Terraform 1.17.2).
- [x] AC-08: The schedule and inventory source specs, website pages and example describe the changes;
  the README names Stackweaver 5.157.0 as the minimum for them; the README, the inventory source page
  and the removing commit's subject tell users to use `stackweaver_ansible_schedule` with
  `type = "inventory_source"`.
      Evidence: `8af7f39`: the specs, both website pages, the example and the README carry the changes and 5.157.0 (API 0.17.173) as the minimum; the README, the inventory source page and the subject of `d4632a5` name `stackweaver_ansible_schedule` with `type = "inventory_source"`; build, `make test`, and `golangci-lint run --new-from-rev=origin/main` pass.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Acceptance test `TestAccStackweaverAnsibleSchedule_windowInPlace` against a slot on 5.157.0 or later: create a schedule with both dates, run it once through `actions/run-now` so its run count is 1, change each date in turn with `plancheck.ExpectResourceAction` update, and check the ID, a run count of 1 and the API's dates. Unit test on `newScheduleUpdateAttributes` for a changed date. |
| AC-02 | The same acceptance test removes the start date and checks that the API has no start and keeps the end, then sets the end to `""` and checks the API has no end. Unit tests: a cleared date marshals as `null`, an unsent one is absent, and `""` against null is no change. Acceptance test `TestAccStackweaverAnsibleSchedule_upgradeEmptyDates`: the published provider creates a schedule with `""` dates, the new provider plans `plancheck.ExpectEmptyPlan`. |
| AC-03 | The same acceptance test changes the end date through the API by one hour and expects an update of `end_date_time` only (`plancheck.ExpectResourceAction` update and `ExpectKnownValue` on the planned date); a unit test on the refresh keeps a stored `+02:00` spelling when the API returns the same instant in UTC. |
| AC-04 | Acceptance test `TestAccStackweaverAnsibleSchedule_importWorkflow`: create a workflow and its schedule through the API, import by ID with `ImportStatePersist` and an `ImportStateCheck` of the schedule and workflow IDs, then a step with the matching configuration expects `plancheck.ExpectEmptyPlan`. Replaces `TestAccStackweaverAnsibleSchedule_importWorkflowRefused`. |
| AC-05 | Acceptance test `TestAccStackweaverAnsibleSchedule_deletedWorkflow`: delete the workflow through the API, expect the plan to fail with the missing-target error, then read the schedule through the API and check its ID and run count. Unit tests on `ScheduleTargetOrganization` for `workflow_id`, and on the replacement check with a workflow of the same organization (passes) and of another (refused). |
| AC-06 | `TestScheduleImportRefusesWorkflow` (`resource_stackweaver_ansible_schedule_read_test.go`) keeps its read fixture without `recent-run-counts` and still expects the refusal; a new unit test with the same fixture checks a managed refresh keeps `workflow_id`; a fixture with `recent-run-counts` and a workflow relationship reads it. |
| AC-07 | Acceptance test `TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved`: the published provider creates a source without `sync_schedule`, the new provider with the same configuration expects `plancheck.ExpectEmptyPlan`, and a configuration with `sync_schedule` expects the unsupported argument error. |
| AC-08 | Review of the changed files and the commit subject against this document; `go build ./... && go vet ./...`, `make test` and `golangci-lint run` pass. |

## Tasks

- [x] T1 `internal/stackweaver/ansible_schedule_test.go` - failing unit tests: the update document marshals a changed date as its value, a cleared date as `null` and leaves an unsent one out; the read parses the `workflow` relationship into `WorkflowID` and reports whether `recent-run-counts` is present; `ScheduleTargetOrganization` reads a workflow's organization UUID; `go test ./internal/stackweaver/ -run Schedule` fails because none of it exists (AC-01, AC-02, AC-05, AC-06)
  - Evidence: `2d3d803`: `go test ./internal/stackweaver/ -run 'TestAnsibleScheduleUpdateSendsDates|TestAnsibleScheduleReadsWorkflowAndRecentRuns|TestScheduleTargetOrganizationWorkflow'` failed to build: unknown fields `StartDateTime` and `EndDateTime` in `AnsibleScheduleUpdateOptions`, and `HasRecentRuns` undefined on `AnsibleSchedule`.
- [x] T2 `internal/stackweaver/ansible_schedule.go`, `internal/stackweaver/schedule_target_org.go` - nullable `StartDateTime` and `EndDateTime` in `AnsibleScheduleUpdateOptions` and the update attributes, `WorkflowID` and the `recent-run-counts` presence on the read, and the `workflow_id` case of the organization lookup; T1 passes (AC-01, AC-02, AC-05, AC-06)
  - Evidence: the three T1 tests and the rest of `go test ./internal/stackweaver/` pass; the task-stage rungs (`cli.ts rungs --base origin/main --stage task --run true`) report build, unit and lint passing with nothing blocking, acceptance deferred to completion.
- [x] T3 `internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_read_test.go` - failing unit tests: a date change plans no replacement and `""` against null is no change; `TestSchedulePlanRefusesLegacyConfigReplacement` uses a type change; the refresh keeps a stored `+02:00` spelling of the API's instant, takes a different instant, and keeps a prior `""` when the API has no date; a read with `recent-run-counts` reads and imports the workflow, and a deleted workflow clears it; a read without it keeps `workflow_id` and `TestScheduleImportRefusesWorkflow` still refuses; the replacement check passes a same-organization workflow and refuses another organization's; `make test` fails on them (AC-02, AC-03, AC-05, AC-06)
  - Evidence: `f9560e3`: against a stub `scheduleDateChanged` (the only missing symbol), `go test ./internal/provider/ -run '...Schedule...'` failed as intended: a date change planned a replacement and read `jt-1`, another organization's workflow passed the replacement check, a changed start kept `09:00:00Z`, a deleted workflow kept `wf-1`, and the import was refused. `TestSchedulePlanRefusesLegacyConfigReplacement` (now a type change) and `TestScheduleImportRefusesWorkflow` passed.
- [x] T4 `internal/provider/resource_stackweaver_ansible_schedule.go` - dates without `RequiresReplace` and out of `scheduleReplacementPlanned`, sent by `Update` under the empty-date rule, refreshed by instant to the second; `workflow_id` refreshed and imported from a read that carries `recent-run-counts`, `scheduleTargetPaths` with workflows, and the import refusal kept only without it; T3 passes and `make test` passes (AC-01, AC-02, AC-03, AC-04, AC-05, AC-06)
  - Evidence: `go test ./internal/provider/ -run Schedule` passes, T3's tests included; the task-stage rungs (`cli.ts rungs --base origin/main --stage task --run true`) report build, unit (`make test`), lint and feature-docs passing with nothing blocking, acceptance deferred to completion.
- [x] T5 `internal/provider/resource_stackweaver_ansible_schedule_test.go` - acceptance tests `TestAccStackweaverAnsibleSchedule_windowInPlace`, `_upgradeEmptyDates`, `_importWorkflow` (replacing `_importWorkflowRefused`) and `_deletedWorkflow` as the Test Plan describes; they pass with `TF_ACC=1` against a Stackweaver slot on 5.157.0 or later (AC-01, AC-02, AC-03, AC-04, AC-05)
  - Evidence: against Stackweaver worktree slot 13 running michielvha/stackweaver `58802091f` (the 5.157.0 merge `f97719948` plus docs), API behind a TLS terminator, Terraform 1.17.2: `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaverAnsibleSchedule_' -count=1` passed `_windowInPlace`, `_upgradeEmptyDates` (published provider 0.10.1, then an empty plan), `_importWorkflow` and `_deletedWorkflow`, and every other schedule acceptance test; `_inventorySync` and `_triggeredReplacementKeepsConfig` passed on a rerun with the slot's launchers started and `STACKWEAVER_ACC_SLOT_DB=sw_wt_13`. `_deletedWorkflow` compares the stored run count instead of running the schedule: Stackweaver answers 500 "workflow has no nodes" to run-now on an empty workflow. Task rungs: build, unit, lint, feature-docs passed.
- [x] T6 `internal/provider/resource_stackweaver_ansible_inventory_source_test.go`, `internal/stackweaver/ansible_inventory_source_test.go` - acceptance test `TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved` and a client unit test that no create or update document carries `sync-schedule`; the unit test fails while the client still sends it (AC-07)
  - Evidence: `501ca85`: `go test ./internal/stackweaver/ -run TestInventorySourceSendsNoSyncSchedule` failed with "update sent sync-schedule, want none"; `TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved` against slot 13 passed its upgrade steps and failed step 3: the plan with `sync_schedule` was not refused.
- [x] T7 `internal/provider/resource_stackweaver_ansible_inventory_source.go`, `internal/stackweaver/ansible_inventory_source.go` - `sync_schedule` removed from the model, schema, options and read, in a commit whose subject names `stackweaver_ansible_schedule` with `type = "inventory_source"` as the replacement; T6 passes, the acceptance test with `TF_ACC=1` against the slot, and `make test` (AC-07, AC-08)
  - Evidence: both T6 tests pass; `TF_ACC=1 go test ./internal/provider/ -run '^TestAccStackweaverAnsibleInventorySource_'` against slot 13 (Stackweaver `58802091f`) passes all four, `_syncScheduleRemoved` included after a closing step on the valid configuration (the first run's destroy reused the refused configuration and left one inventory, deleted through the API). Task rungs: build, unit, lint, feature-docs passed.
- [x] T8 `spec/resources/stackweaver_ansible_schedule.md`, `spec/resources/stackweaver_ansible_inventory_source.md`, `website/docs/r/ansible_schedule.html.markdown`, `website/docs/r/ansible_inventory_source.html.markdown`, `examples/resources/stackweaver_ansible_schedule/resource.tf`, `README.md` - the in-place dates, the workflow read and import, the removed `sync_schedule` with its migration, and 5.157.0 (API 0.17.173) as the minimum; a review against this document, `go build ./... && go vet ./...`, `make test` and `golangci-lint run` pass (AC-08)
  - Evidence: the six files describe the in-place dates, the workflow read and import, the removed `sync_schedule` with its migration (a new "Sync on a schedule" section on the inventory source page and an `inventory_source` schedule in the example), and the README names Stackweaver 5.157.0 (API 0.17.173) as the minimum; `terraform fmt -check` passes on the example; no page outside `plan/` still describes `sync_schedule` as an argument or the workflow import as refused on a current API. Task rungs: build, unit, lint, feature-docs passed.


## Open Questions

None.

## Deferred

- D-01: drift detection for a date changed outside Terraform by less than a second. From: R-1 F-05, stated limit. Verdict: pending.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-21 | R-1 | spec | `11c3c09` | gpt-6.2-sol | procedural | 5 blocking, 5 should-fix, 1 nit; all applied in the next commit, F-05 as a stated limit (D-01) |
| 2026-12-21 | R-2 | spec | `8e68081` | claude-opus-5-5 | procedural | 1 nit, no blocking or should-fix; host vh-adlc-reviewer route under the owner's standing decision while vh-adlc#378 is open (the Codex run returned nothing) |
| 2026-12-21 | R-2 | spec | `8e68081` | n/a | n/a | accepted by owner |
| 2026-12-21 | R-3 | implementation | `5d8bf00` | claude-opus-5-5 | procedural | every criterion met, no findings; host vh-adlc-reviewer route under the owner's standing decision while vh-adlc#378 is open; acceptance tests run against Stackweaver worktree slot 13 |
| 2026-12-21 | R-4 | implementation | `53dd3e7` | claude-opus-5-5 | procedural | every criterion met, no findings; reviewed after the refactor that cleared CI's whole-module nestif lint; host vh-adlc-reviewer route under the owner's standing decision while vh-adlc#378 is open |

### R-4

TARGET: 53dd3e7498d66530b9ffc023e979ce9a62cabe9f

CRITERION: AC-01 Changing `start_date_time` or `end_date_time` of an existing schedule updates it in place: the plan shows an update, not a replacement, and after apply the schedule keeps its ID and its run count and the API returns the new date.
VERDICT: met
EVIDENCE: I ran `/tmp/sched-review/acc13/acc-env.sh go test ./internal/provider/ -run 'TestAccStackweaverAnsibleSchedule_(windowInPlace|upgradeEmptyDates|importWorkflow|deletedWorkflow)$|TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved$' -count=1 -v` against slot 13 (Stackweaver 58802091f) at target 53dd3e7. Result: `--- PASS: TestAccStackweaverAnsibleSchedule_windowInPlace (39.34s)`. The test runs the schedule once through `actions/run-now`, then changes the start and then the end. Each step asserts `plancheck.ExpectResourceAction(update)`, an unchanged id, an API `run-count` of 1 and the new dates read from the API. In the code, both dates no longer carry `forceNewString`, and `scheduleReplacementPlanned` checks only the type and the targets. Under `go test -v`, `TestAnsibleScheduleUpdateSendsDates` and `TestScheduleDateChangeIsNoReplacement` pass. Since R-3, 53dd3e7 only moves code: comparing removed and added lines shows the refresh branch moved unchanged into `scheduleRefreshRead`. Limitations: none.

CRITERION: AC-02 Removing either date from the configuration, or setting it to `""`, clears that date in place while the other date stays, and the API then returns no value for it. A schedule configured with `""` dates plans no change after an upgrade from the published provider.
VERDICT: met
EVIDENCE: Same run, target 53dd3e7. `_windowInPlace` passed. Removing the start planned an update, and the API then returned no start while keeping the end `2027-11-30T00:00:00Z`. Setting the end to `""` planned an update, and the API then returned neither date. Result: `--- PASS: TestAccStackweaverAnsibleSchedule_upgradeEmptyDates (15.17s)`. Provider 0.10.1 created the schedule with `""` dates, and this provider's plan met `plancheck.ExpectEmptyPlan`. Unit tests pass. `TestAnsibleScheduleUpdateSendsDates` sends a cleared date as `null`, checked against the exact PATCH body. `TestScheduleDateChangeIsNoReplacement` treats `""` against null as no change and a removed date as a change. `TestScheduleRefreshDates` keeps a prior `""` when the API has no date. Limitations: end to end, the start is cleared only by removal and the end only by `""`. Both dates go through the same `changedDatePtr` and `scheduleDateNone`, and the unit tests cover both forms.

CRITERION: AC-03 A date changed outside Terraform by a second or more shows as a planned in-place update of that date on the next plan, while a stored date the API returns in another spelling of the same instant plans no change.
VERDICT: met
EVIDENCE: Same run, target 53dd3e7. The last step of `_windowInPlace` PATCHes `end-date-time` through the API. The next plan met three checks: `ExpectResourceAction(update)`, `ExpectKnownValue(end_date_time, "")` and `ExpectKnownValue(start_date_time, null)`. After the apply, the API returns no dates. `--- PASS: TestScheduleRefreshDates`: stored `2027-01-01T08:00:00+02:00` and stored `06:00:00.600Z` are both kept against an API value of `06:00:00Z`, and a stored `09:00:00Z` takes the API value. `refreshDate` truncates both instants to the whole second before comparing them. Limitations: the end-to-end drift case differs by months. The one-second boundary is covered only at unit level through `refreshDate`'s comparison. Sub-second drift is the stated limit D-01.

CRITERION: AC-04 A workflow schedule imports by ID with its `workflow_id`, and a matching configuration then plans no change.
VERDICT: met
EVIDENCE: Same run, target 53dd3e7. Result: `--- PASS: TestAccStackweaverAnsibleSchedule_importWorkflow (5.12s)`. A workflow and its schedule are created through the API and imported by schedule id with `ImportStatePersist`. `ImportStateCheck` asserts the id, `workflow_id` equal to the created workflow, and `type` workflow. The next step, with the matching configuration, meets `plancheck.ExpectEmptyPlan`. The import case of `TestScheduleRefreshReadsWorkflow` passes. Against Stackweaver f97719948, `schedules.go:420-422` relates `ansible-workflows`, and `writeScheduleDocument` calls `applyRecentRuns`, which always sets `recent-run-counts`. Limitations: none.

CRITERION: AC-05 After the schedule's workflow is deleted outside Terraform, the next plan for a configuration that still names it fails with the missing-target refusal, and the schedule keeps its ID and run count. A replacement to a workflow of the same organization passes the target check, and one of another organization is refused.
VERDICT: met
EVIDENCE: Same run, target 53dd3e7. Result: `--- PASS: TestAccStackweaverAnsibleSchedule_deletedWorkflow (4.46s)`. After `DELETE /ansible/workflows/<id>`, the plan fails matching `Schedule\s+target\s+not\s+found`. The test then GETs the same schedule id: it answers 200 with the `run-count` read before the deletion. Result: `--- PASS: TestSchedulePlanChecksWorkflowOrganization`. A same-organization workflow passes, and another organization's is refused with "Schedule target in another organization". `--- PASS: TestScheduleTargetOrganizationWorkflow` covers the client's `workflow_id` case, which reads the `organization` relationship of `/ansible/workflows/<id>`. That relationship is a UUID in `formatWorkflowResponse` at f97719948. Limitations: the stored run count is 0, because Stackweaver refuses run-now on an empty workflow. Run-count preservation therefore rests on the same id answering with an unchanged count, not on a nonzero count.

CRITERION: AC-06 Against a schedule read without `recent-run-counts`, `workflow_id` keeps its state value and the ID-only import of a workflow schedule is refused as it is today.
VERDICT: met
EVIDENCE: I ran `go test ./internal/provider/ -v -run '...TestScheduleRefreshReadsWorkflow|TestScheduleImportRefusesWorkflow...'` at target 53dd3e7, and both pass. In the "older API" case the read has no `recent-run-counts` and no workflow, and `workflow_id` keeps `wf-1` from state. `TestScheduleImportRefusesWorkflow` uses a read fixture without `recent-run-counts` and still gets the import refusal. `TestAnsibleScheduleReadsWorkflowAndRecentRuns` passes and reads `HasRecentRuns` false for the older shape. In the code, `Read` gates the refusal on `!schedule.HasRecentRuns`, and `scheduleRefreshRead` gates both the workflow refresh and the import read on `s.HasRecentRuns`. Limitations: unit level only. No Stackweaver older than 5.157.0 is available here, so the fixtures reproduce the older read shape.

CRITERION: AC-07 `stackweaver_ansible_inventory_source` has no `sync_schedule`: a configuration that sets it fails at plan with the unsupported argument error, and an inventory source created by the published provider plans no change after the upgrade.
VERDICT: met
EVIDENCE: Same acceptance run, target 53dd3e7. Result: `--- PASS: TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved (23.59s)`. Provider 0.10.1 creates the source, and this provider's plan then meets `ExpectEmptyPlan`. A configuration with `sync_schedule = "0 * * * *"` fails matching `Unsupported\s+argument`. `TestInventorySourceSendsNoSyncSchedule` passes: no `sync-schedule` key appears in the create or update document. The diff removes the field from the model, the schema, the create and update calls, the client options and the read. Outside `plan/`, `grep -rn sync_schedule` finds the name only in migration text (README, inventory source page, spec note) and in tests. Limitations: none.

CRITERION: AC-08 The schedule and inventory source specs, website pages and example describe the changes; the README names Stackweaver 5.157.0 as the minimum for them; the README, the inventory source page and the removing commit's subject tell users to use `stackweaver_ansible_schedule` with `type = "inventory_source"`.
VERDICT: met
EVIDENCE: I read `git diff origin/main..53dd3e7` for README.md, both `spec/resources/` files, both `website/docs/r/` pages and `examples/resources/stackweaver_ansible_schedule/resource.tf`. Together they describe:
- in-place, clearable dates;
- the workflow read and import on 5.157.0 and later;
- the removed `sync_schedule` and its migration.
README.md:109 says "works with Stackweaver 5.157.0 and later", and README.md:114 tells users to sync with a `stackweaver_ansible_schedule` of `type = "inventory_source"`. The inventory source page has a "Sync on a schedule" section with that resource. `git log -1 --format=%s d4632a5` prints "feat(provider): remove sync_schedule from stackweaver_ansible_inventory_source; use stackweaver_ansible_schedule with type inventory_source". At 53dd3e7, all three checks pass:
- `go build ./... && go vet ./...`;
- `make test`, ok for `internal/stackweaver` and `internal/provider`;
- `golangci-lint run --config .golangci.yml` over the whole module, 0 issues.
Limitations: I checked the documentation by reading it. The local golangci-lint is v2.14.0, while CI pins v2.15.0.

### R-3

TARGET: 5d8bf00a0a4f98c25df63e4c580885e971c21dfc

CRITERION: AC-01 Changing `start_date_time` or `end_date_time` of an existing schedule updates it in place: the plan shows an update, not a replacement, and after apply the schedule keeps its ID and its run count and the API returns the new date.
VERDICT: met
EVIDENCE: `/tmp/sched-review/acc13/acc-env.sh go test ./internal/provider/ -run 'TestAccStackweaverAnsibleSchedule_(windowInPlace|...)$' -count=1 -v` against slot 13 (Stackweaver 58802091f), target 5d8bf00. `--- PASS: TestAccStackweaverAnsibleSchedule_windowInPlace (17.64s)`. The test runs the schedule once through `actions/run-now`, then changes the start and then the end. For each step it asserts `plancheck.ExpectResourceAction(update)`, an unchanged id, `run-count` 1 and the new dates read from the API. The diff removes `forceNewString` from both dates and drops them from `scheduleReplacementPlanned`. `TestAnsibleScheduleUpdateSendsDates` and `TestScheduleDateChangeIsNoReplacement` pass under `go test -v`. Limitations: none.

CRITERION: AC-02 Removing either date from the configuration, or setting it to `""`, clears that date in place while the other date stays, and the API then returns no value for it. A schedule configured with `""` dates plans no change after an upgrade from the published provider.
VERDICT: met
EVIDENCE: Same run, target 5d8bf00. `_windowInPlace` passed. It removes the start and checks an update, with the API returning no start and keeping `2027-11-30T00:00:00Z` as the end. It then sets the end to `""` and checks an update with the API returning neither date. `--- PASS: TestAccStackweaverAnsibleSchedule_upgradeEmptyDates (10.93s)`: provider 0.10.1 created the schedule with `""` dates, and this provider's plan met `plancheck.ExpectEmptyPlan`. Unit tests pass: `TestAnsibleScheduleUpdateSendsDates` (a cleared date is `null`, an unsent one is absent), `TestScheduleDateChangeIsNoReplacement` (`""` against null is no change, a removed date is a change) and `TestScheduleRefreshDates` (a prior `""` is kept when the API has no date). Limitations: the test clears the start only by removal and the end only by `""`. The two dates share `changedDatePtr`/`scheduleDateNone`, and the unit tests cover both forms.

CRITERION: AC-03 A date changed outside Terraform by a second or more shows as a planned in-place update of that date on the next plan, while a stored date the API returns in another spelling of the same instant plans no change.
VERDICT: met
EVIDENCE: Same run, target 5d8bf00. The last step of `_windowInPlace` PATCHes `end-date-time` through the API. The next plan meets `ExpectResourceAction(update)`, `ExpectKnownValue(end_date_time, "")` and `ExpectKnownValue(start_date_time, null)`, and the apply returns the API to no dates. `--- PASS: TestScheduleRefreshDates`: a stored `2027-01-01T08:00:00+02:00` and a stored `06:00:00.600Z` are kept against an API `06:00:00Z`, and a stored `09:00:00Z` takes the API value. `refreshDate` truncates both instants to the second before comparing them. Limitations: the drift case is end to end and differs by months. The one-second boundary is covered only through `refreshDate`'s comparison logic in the unit test. Sub-second drift is a stated limit (D-01).

CRITERION: AC-04 A workflow schedule imports by ID with its `workflow_id`, and a matching configuration then plans no change.
VERDICT: met
EVIDENCE: Same run, target 5d8bf00. `--- PASS: TestAccStackweaverAnsibleSchedule_importWorkflow (1.22s)`. A workflow and its schedule are created through the API and imported by schedule id with `ImportStatePersist`. `ImportStateCheck` asserts the id, `workflow_id` equal to the created workflow and `type` workflow. The next step with the matching configuration meets `plancheck.ExpectEmptyPlan`. `TestScheduleRefreshReadsWorkflow` (import case) passes. Limitations: none.

CRITERION: AC-05 After the schedule's workflow is deleted outside Terraform, the next plan for a configuration that still names it fails with the missing-target refusal, and the schedule keeps its ID and run count. A replacement to a workflow of the same organization passes the target check, and one of another organization is refused.
VERDICT: met
EVIDENCE: Same run, target 5d8bf00. `--- PASS: TestAccStackweaverAnsibleSchedule_deletedWorkflow (1.50s)`. After `DELETE /ansible/workflows/<id>`, the plan fails matching `Schedule\s+target\s+not\s+found`. A later GET of the same schedule id answers 200 with the `run-count` read before the deletion, so the original record was not replaced. `--- PASS: TestSchedulePlanChecksWorkflowOrganization`: a same-organization workflow passes and another organization's is refused with "Schedule target in another organization". `--- PASS: TestScheduleTargetOrganizationWorkflow` covers the client's `workflow_id` case, which reads `/ansible/workflows/<id>` `organization`. Limitations: the stored run count is 0, because Stackweaver refuses run-now on an empty workflow. Run-count preservation is shown by the same id still answering with an unchanged count, not by a nonzero count.

CRITERION: AC-06 Against a schedule read without `recent-run-counts`, `workflow_id` keeps its state value and the ID-only import of a workflow schedule is refused as it is today.
VERDICT: met
EVIDENCE: `go test ./internal/provider/ -run 'TestScheduleRefreshReadsWorkflow|TestScheduleImportRefusesWorkflow' -v`, target 5d8bf00: both PASS. The "older API" case reads no `recent-run-counts` and no workflow, and keeps `workflow_id` `wf-1` from state. `TestScheduleImportRefusesWorkflow` uses a read fixture without `recent-run-counts` and still gets the import refusal naming workflow. In the code, the refusal is gated on `!schedule.HasRecentRuns` and the workflow refresh on `s.HasRecentRuns`. Limitations: unit level only, because no pre-5.157.0 Stackweaver is available here. The fixtures reproduce the older read shape.

CRITERION: AC-07 `stackweaver_ansible_inventory_source` has no `sync_schedule`: a configuration that sets it fails at plan with the unsupported argument error, and an inventory source created by the published provider plans no change after the upgrade.
VERDICT: met
EVIDENCE: Same acceptance run, target 5d8bf00. `--- PASS: TestAccStackweaverAnsibleInventorySource_syncScheduleRemoved (12.76s)`. Provider 0.10.1 creates the source, then this provider's plan meets `ExpectEmptyPlan`. A configuration with `sync_schedule = "0 * * * *"` fails matching `Unsupported\s+argument`. `TestInventorySourceSendsNoSyncSchedule` passes. Outside `plan/`, `grep -rn sync_schedule` finds the name only in the README and inventory source page migration text, the spec note and the test. Limitations: none.

CRITERION: AC-08 The schedule and inventory source specs, website pages and example describe the changes; the README names Stackweaver 5.157.0 as the minimum for them; the README, the inventory source page and the removing commit's subject tell users to use `stackweaver_ansible_schedule` with `type = "inventory_source"`.
VERDICT: met
EVIDENCE: `git diff origin/main..HEAD` on README.md, both `spec/resources/` files, both `website/docs/r/` pages and `examples/resources/stackweaver_ansible_schedule/resource.tf`, target 5d8bf00. They describe in-place and clearable dates, the workflow read and import from 5.157.0, and the removed `sync_schedule`. The README says "works with Stackweaver 5.157.0 and later" and tells users to use a `stackweaver_ansible_schedule` of `type = "inventory_source"`. The inventory source page gains a "Sync on a schedule" section with that resource. `git log -1 --format=%s d4632a5` prints "feat(provider): remove sync_schedule from stackweaver_ansible_inventory_source; use stackweaver_ansible_schedule with type inventory_source". `go build ./... && go vet ./...` passes, `make test` gives ok for both packages, and `golangci-lint run --new-from-rev=origin/main` reports 0 issues. Limitations: the documentation was checked by reading it.

### R-2

FINDING: F-01
KIND: judgement
SEVERITY: nit
WHERE: Design, Refresh of the dates. Scope, the second `Not handled:` line. AC-03.
EVIDENCE: The design says the refresh keeps the state's string "when it names the same instant as the API's value, compared to the second", but it does not say how a stored value with fractional seconds is reduced to whole seconds. The API truncates: `jsonapi.FormatTime` is `t.UTC().Format(time.RFC3339)` (`backend/internal/api/v2/jsonapi/time.go:15-17` at `f97719948`), and that format drops the fraction without rounding. The PATCH and create accept fractional seconds through `time.Parse(time.RFC3339, ...)` (`schedules.go:150-162`). Take a configured `2027-01-01T08:00:00.600Z`. The API stores it and reads back `08:00:00Z`. An implementation that rounds the state value gets `08:00:01` and reports drift, and every plan after that sends the same instant again. An implementation that truncates keeps the state's string and plans no change. Few users write fractional seconds, so few would hit this.
PROPOSAL: Replace "compared to the second" with "after truncating both instants to the whole second, as the API formats them". Add a fractional-second case to the AC-03 refresh unit test.

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design, Workflow. AC-05 and its Test Plan row. Frontmatter `covers`.
EVIDENCE: Adding `workflow_id` to `scheduleTargetPaths` activates `scheduleTargetOrganizationRefusal` (`internal/provider/resource_stackweaver_ansible_schedule.go:495-512`). However, `internal/stackweaver/schedule_target_org.go:26-46` has no workflow case and returns an error. Valid workflow replacements would consequently fail. Stackweaver at `f97719948`, `backend/internal/api/v2/handlers/ansible/workflows.go:1194-1197`, returns the workflow's organization relationship directly.
PROPOSAL: Extend the organization lookup to workflows, include its implementation in `covers`, and prove that same-organization replacements pass while foreign-organization replacements are refused.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary. Design, Update document, Refresh of the dates, Concurrency, retry and upgrade. AC-02 and AC-03.
EVIDENCE: The current schema accepts empty date strings, and the create document omits them (`internal/provider/resource_stackweaver_ansible_schedule.go:1016-1024`, `internal/stackweaver/ansible_schedule.go:138-139`). The proposed refresh converts an absent date to null, leaving an existing configuration containing `""` with a difference. Sending that empty string through PATCH fails the API's RFC 3339 validation (`f97719948:backend/internal/api/v2/handlers/ansible/schedules.go:150-162`).
PROPOSAL: Define compatible handling of explicit empty strings on refresh and update, including existing state. Prove that upgrading a schedule configured with an empty date produces no persistent difference or rejected update.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Test Plan, AC-04.
EVIDENCE: The proposed test creates the schedule outside Terraform and then uses `ImportStateVerify`. Terraform Plugin Testing v1.16.0, `helper/resource/testing_new_import_state.go:299-355`, compares imported resources against prior Terraform state and fails when the imported ID is absent there. `helper/resource/testing.go:759-763` also establishes that imported state is discarded unless `ImportStatePersist` is enabled.
PROPOSAL: Use an explicit import-state check for the expected schedule and workflow IDs, persist the imported state, and check an empty plan against that state.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Context, Owner summary and Background. Scope, workflow readback. Design, Workflow. AC-05 and its Test Plan row.
EVIDENCE: AC-05 requires a planned replacement for a deleted workflow, while its proof also requires the missing-target refusal. The existing target guard returns an error diagnostic before a replacement plan succeeds (`internal/provider/resource_stackweaver_ansible_schedule.go:505-510`). The equivalent existing acceptance test expects a failed plan and checks that the original schedule remains intact (`resource_stackweaver_ansible_schedule_test.go:1687-1709`).
PROPOSAL: Specify that refresh clears the deleted workflow and the resulting replacement requirement causes planning to fail safely. Verify the refusal and preservation of the original schedule and its run record.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Design, Refresh of the dates. AC-03 and its Test Plan row.
EVIDENCE: The API accepts RFC 3339 timestamps containing fractional seconds but formats responses to whole seconds (`f97719948:backend/internal/api/v2/handlers/ansible/schedules.go:158-162`, `backend/internal/api/v2/jsonapi/time.go:15-17`). A change from `08:00:00Z` to `08:00:00.500Z` is therefore invisible to the proposed refresh, although the scheduler compares window boundaries as full instants (`core/services/ansible/scheduler.go:910-913`). AC-03 promises detection of externally changed dates without stating this precision limit.
PROPOSAL: Resolve the precision contract explicitly and align the drift criterion with the observable API contract. Record the owner's decision if accepting whole-second drift detection limits the requested outcome.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Frontmatter `covers`. Design, Plan and Older APIs. Test Plan, AC-06.
EVIDENCE: `internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go:128-149` uses a date change to prove the legacy-config replacement guard. This test must change when dates cease requiring replacement. The existing workflow import and refresh regression is in `resource_stackweaver_ansible_schedule_read_test.go:282-305`. Neither file is covered.
PROPOSAL: Include both files in `covers`, adapt the replacement test to a genuine replacement, and retain the old-API workflow regression alongside the new read tests.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan, AC-01, AC-02 and AC-03.
EVIDENCE: AC-01 requires preservation of the run count, but its proof checks only the resource ID and dates. AC-02's proof removes one unspecified date, allowing a broken clearing path for the other date to pass. AC-03 accepts any non-empty plan, including a replacement.
PROPOSAL: Establish a nonzero run count and verify its preservation. Prove clearing each date independently and assert that external date drift produces an update with the expected changed attribute.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design, Refresh of the dates. Test Plan, AC-03.
EVIDENCE: The design preserves a prior state's spelling when the API returns an equivalent instant. The test row also expects an empty plan after a configuration step uses an offset spelling of an already stored instant. The current schema uses ordinary string attributes (`internal/provider/resource_stackweaver_ansible_schedule.go:1016-1024`), so the latter scenario requires behavior beyond the proposed refresh rule.
PROPOSAL: Establish the offset spelling in configuration before applying and refreshing it. If changing the configured spelling itself must produce an empty plan, define and test that behavior separately.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan, AC-07.
EVIDENCE: Loading raw state through the schema establishes that the obsolete attribute can be discarded. It cannot establish the criterion's promised empty Terraform plan after upgrading. The pinned `conventions/testing.md`, Test against the real system, requires verification from representative previous-release state for persistent schema changes.
PROPOSAL: Add an upgrade scenario using previous-release inventory source state containing `sync_schedule`. Remove the argument from configuration and assert an empty plan with the new provider.

FINDING: F-10
KIND: factual
SEVERITY: should-fix
WHERE: Context, Owner summary. Scope, inventory source and documentation. AC-08 and its Test Plan row.
EVIDENCE: Issue [#81](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/81) explicitly requires release notes directing users to `stackweaver_ansible_schedule` with `type = "inventory_source"`. The owner summary promises this guidance, but the normative documentation requirements and proof omit it.
PROPOSAL: Include the migration guidance in the documentation criterion and require it in the release note text.

FINDING: F-11
KIND: factual
SEVERITY: nit
WHERE: Context, Owner summary.
EVIDENCE: The summary says a replacement creates an enabled schedule. The current provider already creates disabled schedules when `enabled = false` is configured (`internal/provider/resource_stackweaver_ansible_schedule.go:1258-1276`).
PROPOSAL: Qualify the enabled-state statement to reflect the existing default and explicit configuration behavior.

## Sources

- [vhco-pro/terraform-provider-stackweaver#81](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/81): the four changes and the not-exposed list.
- [vhco-pro/terraform-provider-stackweaver#60](https://github.com/vhco-pro/terraform-provider-stackweaver/issues/60), closed 2026-12-15: `enabled` shipped through PR #85.
- [Schedules redesign, Provider surface](https://github.com/michielvha/stackweaver/blob/main/docs/internal/plans/features/ansible/schedules-redesign.md): the provider rows this feature delivers.
- michielvha/stackweaver at `f97719948`: `backend/internal/api/v2/handlers/ansible/schedules.go`, `job_types.go` and `inventory_sources.go`, the PATCH dates, the workflow relationship, `recent-run-counts` and the `sync-schedule` refusal. Tag 5.157.0 is at this commit.
- terraform-plugin-framework v1.19.0, `internal/fwserver/server_upgraderesourcestate.go`: state attributes the schema lacks are ignored.
