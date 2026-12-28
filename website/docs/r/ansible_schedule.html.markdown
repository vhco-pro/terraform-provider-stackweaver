---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_schedule"
subcategory: "Ansible"
description: |-
  Manages a cron schedule that periodically triggers an Ansible target.
---

# stackweaver_ansible_schedule

Provides an Ansible schedule - a declarative cron schedule that periodically triggers an Ansible target: a
job template, an inventory-source sync, a playbook sync, a workflow, or the file sync of a VCS inventory.
The `type` selects which target id is required.

This is a native Stackweaver resource with no `terraform-provider-tfe` equivalent. The organization is
taken from the provider configuration; it is not an argument on this resource.

## Example Usage

A daily job-template schedule:

```hcl
provider "stackweaver" {
  hostname     = "stackweaver.example.com"
  token        = var.stackweaver_token
  organization = "my-org"
}

resource "stackweaver_ansible_schedule" "nightly" {
  name            = "nightly-deploy"
  type            = "job_template"
  job_template_id = stackweaver_ansible_job_template.deploy.id

  cron_expression = "0 2 * * *"
  timezone        = "America/New_York"

  extra_vars = {
    environment = "staging"
    batch_size  = 5
    services    = ["api", "worker"]
    rollout     = { canary = true, pause_seconds = 30 }
  }
  limit     = "webservers"
  skip_tags = "slow"
}
```

A nightly file sync of a VCS inventory:

```hcl
resource "stackweaver_ansible_schedule" "inventory_refresh" {
  name         = "nightly-inventory-sync"
  type         = "inventory_sync"
  inventory_id = stackweaver_ansible_inventory.fleet.id

  cron_expression = "30 1 * * *"
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Display name of the schedule, 1 to 255 characters, counted as Unicode code points
  as Stackweaver counts them. Another length fails at plan, or, when the name is only known during
  apply, before any request.
  If a schedule already has an empty name, for example set through the API, configure a non-empty
  name: the next apply updates it in place.
* `type` - (Required) What the schedule triggers: `job_template`, `inventory_source`, `playbook_sync`,
  `workflow`, or `inventory_sync`. Determines which target id is required. Changing this forces a new
  schedule. For an existing schedule, a value only known during apply fails at plan; see
  [Replacing a schedule](#replacing-a-schedule).
* `cron_expression` - (Required) Standard 5-field cron expression (`minute hour day month weekday`).
* `job_template_id` - (Optional) Target job template (set iff `type = job_template`). Changing this forces
  a new schedule.
* `inventory_source_id` - (Optional) Target inventory source (set iff `type = inventory_source`). Changing
  this forces a new schedule.
* `playbook_id` - (Optional) Target playbook (set iff `type = playbook_sync`). Changing this forces a new
  schedule.
* `workflow_id` - (Optional) Target workflow (set iff `type = workflow`). Changing this forces a new
  schedule. On Stackweaver 5.157.0 and later each refresh reads it, so a workflow deleted outside
  Terraform shows up in the next plan.
* `inventory_id` - (Optional) Target inventory (set iff `type = inventory_sync`). The inventory must be a
  VCS inventory of the organization with a VCS connection, a repository and a path, and must have
  synced successfully at least once; otherwise the apply fails with the API's reason, such as "only a
  VCS inventory with a repository and path can be synced on a schedule". Changing this forces a new schedule.
* `description` - (Optional) A human-readable description of the schedule.
* `timezone` - (Optional) IANA timezone for the cron expression (e.g. `America/New_York`). Defaults to
  `UTC` when left out. An explicit `""` fails at plan, or at apply before any request when it is only
  known then: leave the argument out for UTC.
* `enabled` - (Optional) Whether the schedule runs. Defaults to `true`. With `false`, Stackweaver stores
  the schedule disabled in its create, so it never runs before you enable it; that needs Stackweaver
  5.152.0 or later (API image 0.17.159), and on an older one the create fails without creating
  anything. Changing it enables or disables the existing schedule in place. A schedule disabled in
  Stackweaver is enabled again by the next apply unless the configuration sets `enabled = false`.
* `misfire_grace` - (Optional) How many seconds after its time an occurrence may still start work: `60`
  to `604800` (seven days), or `0` for no limit. An occurrence that Stackweaver's scheduler reaches later
  than this, for example after an outage, is skipped and recorded with the reason `late`. Left out, a new
  schedule has Stackweaver's default of `3600` (one hour). Removing the argument returns the schedule to
  that default, and so does an apply without it when the limit was changed in Stackweaver. Another value
  fails at plan. It needs Stackweaver 5.189.0 or later (API image 0.17.270); on an
  older one an apply that sets it fails before it changes anything.
* `start_date_time` - (Optional) RFC3339 instant after which the schedule becomes active. Changing it
  updates the schedule in place, which keeps its run history; removing it, or setting it to `""`,
  clears it. A refresh reads the date, so one changed outside Terraform shows as drift, to the whole
  second; the same instant written another way plans no change. Changing it after create needs
  Stackweaver 5.157.0 or later: an older one keeps the stored date, and the next plan shows the
  difference again.
* `end_date_time` - (Optional) RFC3339 instant after which the schedule stops. Updated, cleared and
  read like `start_date_time`.
* `extra_vars` - (Optional) Object of extra variables merged over the job template's, key by key, when
  the schedule launches: a key set here wins, a template key left out still applies, and leaving the
  argument out (or an empty object) launches with the template's variables. Variable sets marked
  priority still win over both. Each value keeps its JSON type: a string,
  number, boolean, null, list or object. Stackweaver stores numbers as 64-bit floating point, so a number must come back from it unchanged: `3` and `0.1` do, while some integers above 9007199254740992, such as `9007199254740993`, and decimals with more significant digits than a 64-bit float keeps do not; write such a value as a quoted string. A configuration that sets such a number fails at plan or, when the number is only known during apply, at apply before the request that would send it; in a destroy-first replacement Terraform may already have deleted the old object by then. A value that is not an object
  fails with Stackweaver's message, `config.extra_vars must be an object`. Matching `stackweaver_ansible_job_template` and `stackweaver_ansible_job`, `extra_vars` is not marked sensitive: values appear in Terraform plans and are stored unencrypted in Terraform state and in Stackweaver's schedule config, so place secrets in `stackweaver_ansible_credential` or a sensitive `stackweaver_ansible_job_template_variable` instead.
* `limit` - (Optional) Host pattern the launched job is limited to, in place of the template's. `""` runs
  with an empty limit.
* `tags` - (Optional) Tags the launched job runs, in place of the template's. `""` runs with no tags.
* `skip_tags` - (Optional) Tags the launched job skips, in place of the template's. `""` skips none.

A schedule of a job template may set `extra_vars`, `limit`, `tags` and `skip_tags` only when the template has
the matching `ask_variables_on_launch`, `ask_limit_on_launch`, `ask_tags_on_launch` or
`ask_skip_tags_on_launch` turned on. Stackweaver refuses any other value that differs from the template's.

Exactly one of `job_template_id`, `inventory_source_id`, `playbook_id`, `workflow_id`, or `inventory_id`
must be set, and it must match `type`: a schedule without its type's target fails with Stackweaver's
reason, such as "job-template-id is required for job_template schedules", at plan when the type is
known, otherwise at apply before any request. An `inventory_sync` schedule takes only `inventory_id`: naming
another target with that type fails with "an inventory_sync schedule takes only inventory-id", at plan
when the type is known, otherwise at apply before any request.

`extra_vars`, `limit`, `tags` and `skip_tags` are launch values and apply only to a `job_template`
schedule; setting one on a schedule of another type fails with "config is not accepted for <type>
schedules; send an empty config", at plan when the type is known, otherwise at apply before any
request. A launch value unknown at plan is judged once it resolves. An unset launch value leaves the
job template's value in place. Removing a launch value from
configuration removes it from the schedule, so the job uses the template's value again.

### Replacing a schedule

Changing `type`, or the target that `type` names, replaces the schedule; another target argument
never does, even one whose value is only known during apply, which the provider checks once known.
For an existing schedule, `type` must be known at plan: a value only known during apply fails at plan,
because Terraform could not compare it and would replace the schedule, which Stackweaver creates enabled
and without its run history, even when it resolves to the current type. A new schedule may take its
type from a value only known during apply.
For an existing schedule, the target that `type` names must be known at plan: a value only known
during apply, such as one taken from a resource created in the same run, fails at plan, because
Terraform could not compare it and would replace the schedule, losing its status (for example
disabled) and run history, even when it resolves to the same target. Take the id from a value known at
plan (apply its source first, for example with `-target`). A new schedule may take its target from a
resource created in the same run, and so may a same-type replacement of a schedule whose target was
deleted, which has to be replaced anyway: the plan shows that replacement from the start, for example
when the deleted target is recreated in the same run. Changing an existing schedule's `type` requires
the new type's target to be known at plan so the plan can verify it before replacing the schedule. An
`inventory_sync` schedule is also an exception: Stackweaver accepts only an
inventory that has synced at least once, and an inventory created in the same run has not, so a plan
that would replace the schedule onto it fails. Create the inventory first (for example
`terraform apply -target` on it), wait for its first sync, then apply again.

Terraform's default order deletes the schedule before it creates the replacement, so a replacement
Stackweaver refuses loses the schedule and its run record. Before any replacement whose new target is
known at plan, a type change included, the plan reads that target and fails while it does not exist or
belongs to another organization than the provider's, so the schedule stays: set an existing target of
the organization, or create the target first. For an `inventory_sync` target the plan also checks whether Stackweaver reports the inventory's
`sync_schedulable` as true. Against an older Stackweaver that does not return `sync_schedulable`, the
plan falls back to checking that the inventory is a VCS inventory with a connection, a repository and
a path, and that it has a last sync time; on that older API, an inventory synced only before
Stackweaver kept its sync record can pass the plan and still be refused at apply.

Before any replacement the plan also reads the schedule's stored config: while it holds values
Terraform cannot manage (see Import), the replacement would create the schedule without them and delete
the original, so the plan fails with the same guidance. This also holds for a replacement Terraform
selects outside the schedule's own arguments, through `lifecycle.replace_triggered_by`,
`terraform apply -replace` or a tainted schedule. That check needs the schedule id the provider records
in Terraform state when it creates, updates or refreshes the schedule, so a plan run with
`-refresh=false` on state last written by provider 0.7.x and earlier does not make it. A destroy is not
checked: save the stored config first (see Import).

The plan checks what the configuration says: that a known `name` is 1 to 255 characters, that a set
`timezone` is not empty, that `type` is one of the five types, that exactly one target is set, that it
matches `type`, that it is a UUID (a mistyped id fails with Stackweaver's sentence, such as
`Invalid inventory-id`), and the launch argument rules. When the new
configuration breaks one of these rules and its values are known at plan, the plan fails and the
schedule stays.

Three cases pass the plan and are refused only when the provider creates the new schedule:

* A value other than `type` and the target that resolves during apply, such as a `name` taken from a
  resource created in the same run: the provider refuses an invalid one before it creates the new
  schedule, but by then Terraform's default order has removed the old one.
* Against an older Stackweaver that does not return `sync_schedulable`, an `inventory_sync` inventory
  synced only before Stackweaver kept its sync record (see above); or any inventory that loses
  eligibility between a saved plan and apply.
* An invalid `cron_expression`, `timezone`, `start_date_time` or `end_date_time`: apart from an empty
  `timezone`, which the provider refuses, Stackweaver alone validates them, for example with
  `invalid cron expression`. It checks the cron expression and a non-empty timezone on both create and
  update, so an invalid value in an in-place edit fails that apply and leaves the schedule and its
  timing as they were; it checks the dates on create and on update.

In Terraform's default order the old schedule is destroyed before that create, so the apply fails
with the old schedule already gone. With `create_before_destroy`, the failed apply leaves the old
schedule in Stackweaver, and Terraform records it as deposed. That is not a lasting guarantee: the
next plan includes deleting the deposed schedule, and applying it removes it, whether or not the new
schedule was created. Check the next plan for that deletion before you apply it.

To keep the schedule, avoid these cases before you plan the replacement: apply the resources the
values come from first (for example with `-target`), so they are known at plan; check that the new
target exists in your organization; check the cron expression, timezone and date window; and read the new inventory of an `inventory_sync` schedule (its
type, its VCS connection and its last sync).

## Updates and replacements

An update sends only the arguments whose value changed, so a value set in Stackweaver after the plan,
for another argument, is kept; the next plan shows it as a change.

Before a plan replaces an `inventory_sync` schedule, it checks that Stackweaver reports the target
inventory's `sync_schedulable` as true. When it is false, the plan fails, so the old schedule is never
deleted for a replacement Stackweaver would refuse. A plan saved while the inventory was eligible and
applied after it lost eligibility still deletes the old schedule before the create is refused.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The schedule ID.
* `status` - `enabled` or `disabled`, as Stackweaver reports it; `enabled` sets it.
* `next_run_at` - Next calculated run time.
* `last_run_at` - Most recent execution time.
* `last_run_status` - Status of the most recent execution.
* `last_job_id` - ID of the most recent job the schedule created.
* `last_work_item_id` - ID of the work item recorded for the last run, when one exists. `inventory_sync`,
  `inventory_source` and `playbook_sync` runs request a work item; a `job_template` run records a job
  (`last_job_id`) and a `workflow` run neither, so it is empty for those.
* `last_run_error` - Why the last occurrence of an `inventory_sync` schedule requested no work, such as
  an inventory that is no longer eligible. Empty when it requested work, and for other schedule types.
  Needs Stackweaver 5.143.0 or later.
* `run_count` - Total number of executions.
* `last_skipped_at` - When the schedule last skipped an occurrence. A skipped occurrence starts nothing and
  leaves the last run as it was. Null when none was skipped, and for a `workflow` schedule when the token
  may not read the workflow's runs. Stackweaver 5.188.0 records only the skips of `workflow` schedules;
  the other types need 5.189.0 or later.
* `last_skip_reason` - Why that occurrence was skipped: `late` (past `misfire_grace`),
  `previous_occurrence_queued` (work of an earlier occurrence had not started) or `queue_full` (the
  workflow already had as many queued runs as it may). A skip stays here after later occurrences run.

## Upgrading from 0.6.x and earlier

The `config` argument is replaced by `extra_vars`, `limit`, `tags` and `skip_tags`. Replace `config` in
your configuration with those arguments before you plan:

```hcl
# Before
config = jsonencode({
  extra_vars = { environment = "staging" }
  limit      = "webservers"
})

# After
extra_vars = { environment = "staging" }
limit      = "webservers"
```

On the first plan, the provider automatically upgrades stored state only when `config` is in the
supported shape: empty (absent, blank, the JSON literal `null` or `{}`) or a JSON object containing
only `extra_vars` (an object), `limit` (a string), `tags` (a string) and `skip_tags` (a string). For
those states, the provider moves the stored values into the new attributes, so the plan shows no
change once the configuration matches. Each `extra_vars` value keeps the JSON type the stored `config` held: a number stays a number,
an object an object. An integer larger than 9007199254740992 that an earlier provider or Stackweaver
stored as a JSON number may have been rounded, for example 9007199254740993 stored as
9007199254740992. The next refresh reads the number Stackweaver stores. To keep that number, write it
as Stackweaver stores it (`big = 9007199254740992`), and the plan shows no change. Writing the original
digits as a quoted string (`big = "9007199254740993"`) replaces the stored number with that exact
string, which the first plan shows as an in-place update.

Any other stored `config` (text that is not JSON, a JSON value that is not an object, any other key,
an `extra_vars` that is not an object, or a `limit`, `tags` or `skip_tags` that is not a string) fails
the state upgrade with an error naming the schedule. Changing the Terraform configuration does not get
past this error, because Terraform runs the state upgrade before it plans. To recover, remove the
schedule from Terraform state and import it again using the schedule ID from the error (this leaves
the schedule untouched in Stackweaver):

```shell
terraform state rm stackweaver_ansible_schedule.nightly
terraform import stackweaver_ansible_schedule.nightly 5d3b7f9c-2a1e-4d8b-9c0f-6e7a8b1c2d34
```

If Stackweaver still stores unsupported keys or mistyped values on that schedule, the import warns
(reporting unsupported keys without printing their names, and naming any mistyped launch fields);
remove or correct them in Stackweaver before changing launch values or replacing the schedule (see
[Import](#import)).

A schedule of another type than `job_template` whose stored `config` still holds launch values, which
an older Stackweaver accepted, upgrades with those values in state; because only a `job_template`
schedule takes launch values, leave them out of the configuration, and the first apply clears them in
place (the schedule keeps its id). Stackweaver does not run such a schedule until they are cleared. A schedule of another type whose stored `config` is empty needs no update. State upgraded this way cannot be read by a 0.6.x or earlier provider,
so keep the newer provider once you have applied with it.

## Import

Ansible schedules can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_schedule.nightly 5d3b7f9c-2a1e-4d8b-9c0f-6e7a8b1c2d34
```

Match the existing target and dates in configuration and review the plan. Stackweaver 5.157.0 and
later return every target, the workflow included. Against an older Stackweaver, importing a `workflow`
schedule fails: the read has no workflow, so Terraform would see no `workflow_id` and plan to replace the
schedule, losing its status and run history. Upgrade Stackweaver, then import again.

A schedule an older Stackweaver stored with other `config` keys than these four, or with one of them
of the wrong type (such as a number for `limit`), keeps them on the server, and Stackweaver refuses to
launch it until they are fixed. Terraform cannot show such values: each refresh and import reads the
valid launch values, reads a mistyped one as unset, and warns, reporting unsupported keys without
printing their names and naming any mistyped launch fields. An apply
that changes `extra_vars`, `limit`, `tags` or `skip_tags` would rewrite the whole config, so the
provider refuses it before any write rather than drop or overwrite them, and a plan that would replace
the schedule, such as a change of `type`, fails for the same reason; other in-place edits
apply. Remove or
correct them in Stackweaver, keeping any launch values you need in your configuration, then apply
again.

Terraform cannot keep a value it cannot represent. Before you destroy a schedule whose stored config
may hold such values, save that config first (read the schedule through the API,
`GET /api/v2/ansible/schedules/<id>`): the provider refuses replacements, but it cannot tell a destroy
from an intended one.
