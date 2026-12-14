---
status: complete
status_description: "Complete on feat/ansible-variable-types: every criterion met in implementation review R-18 except AC-02, residualised on provider #84 by the owner; accepted under the owner's option B exception; awaiting merge."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55
branch: feat/ansible-variable-types
goal: "An Ansible variable set through the provider on an inventory, host or group (`variables`), or on a job template or schedule (`extra_vars`), reaches Stackweaver and comes back into state with its JSON type: a number stays a number, a boolean a boolean, a list a list and an object an object."
covers:
  - internal/stackweaver/ansible_inventory.go
  - internal/stackweaver/ansible_host.go
  - internal/stackweaver/ansible_group.go
  - internal/stackweaver/ansible_job_template.go
  - internal/stackweaver/ansible_schedule.go
  - internal/stackweaver/ansible_inventory_test.go
  - internal/stackweaver/ansible_host_test.go
  - internal/stackweaver/ansible_group_test.go
  - internal/stackweaver/ansible_job_template_test.go
  - internal/stackweaver/ansible_schedule_test.go
  - internal/provider/resource_stackweaver_ansible_inventory.go
  - internal/provider/resource_stackweaver_ansible_host.go
  - internal/provider/resource_stackweaver_ansible_group.go
  - internal/provider/resource_stackweaver_ansible_job_template.go
  - internal/provider/resource_stackweaver_ansible_schedule.go
  - internal/provider/resource_stackweaver_ansible_inventory_test.go
  - internal/provider/resource_stackweaver_ansible_host_test.go
  - internal/provider/resource_stackweaver_ansible_group_test.go
  - internal/provider/resource_stackweaver_ansible_job_template_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_read_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_launch_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_update_test.go
  - internal/provider/resource_stackweaver_ansible_schedule_modifyplan_test.go
  - internal/provider/stackweaver_ansible_variables.go
  - internal/provider/stackweaver_ansible_variables_test.go
  - internal/provider/acceptance_helpers_test.go
  - website/docs/r/ansible_inventory.html.markdown
  - website/docs/r/ansible_host.html.markdown
  - website/docs/r/ansible_group.html.markdown
  - website/docs/r/ansible_job_template.html.markdown
  - website/docs/r/ansible_schedule.html.markdown
  - spec/resources/stackweaver_ansible_inventory.md
  - spec/resources/stackweaver_ansible_host.md
  - spec/resources/stackweaver_ansible_group.md
  - spec/resources/stackweaver_ansible_job_template.md
  - spec/resources/stackweaver_ansible_schedule.md
  - README.md
---

# Plan: Ansible variables keep their JSON type

`variables` on `stackweaver_ansible_inventory`, `stackweaver_ansible_host` and
`stackweaver_ansible_group`, and `extra_vars` on `stackweaver_ansible_job_template` and
`stackweaver_ansible_schedule`, become values of any JSON type. `retries = 3` reaches Stackweaver as
the number 3, a nested object as an object, and existing state upgrades without losing a value.

## Context

### Owner summary

Today all five arguments are maps of strings. Terraform turns `retries = 3` into `"3"` before the
provider sees it, the provider sends a JSON string, and Stackweaver stores a string, so a playbook
comparing `retries` with an integer gets the wrong type and no list or object can be set. Reads are
worse: the inventory, host, group and schedule turn a typed value another client stored into its JSON
text, and the job template turns it into Go's own notation, so an object reads back as `map[a:1]` and a
null as an empty string. Re-applying such a value would overwrite the real one.

The owner decided both open questions on 2026-12-14: "fix it everywhere and ofoucrse A". All five
arguments become dynamic values and keep today's syntax: `{ ansible_user = "deploy", retries = 3,
tags = ["web"] }` now sends a string, a number and a list. No configuration written for 0.7.x has to be
rewritten, with two exceptions (below). A number in one of these maps that Stackweaver cannot hold
exactly is quoted as a literal, or wrapped in `tostring(...)` as an expression such as `var.big`, to keep
the string the old map stored. A host of a VCS inventory must write each variable with the repository
file's type, since Stackweaver refuses a type change there. A schedule still written with 0.6.x's `config = jsonencode(...)` moves to
`extra_vars`, as the 0.7.x upgrade already requires; there, writing the number Stackweaver stored keeps
it a number. A 0.6.x schedule state whose config holds a key other than the four launch values, or one of
them with the wrong shape, still stops the upgrade with the error naming it, as since 0.7.0. A
value read from Stackweaver keeps its JSON type in state. Leaving the argument out behaves as now, and
the schedule keeps Stackweaver's own refusals for its `extra_vars`.

Stackweaver stores variable numbers as 64-bit floats, so it cannot hold an integer such as
9007199254740993 exactly. The provider refuses such a number at plan with a fixed message that names
only the argument, never a value or key, since either may come from a secret, and tells the user to write
the value as a quoted string. A number
that is only known during apply is checked before the request that would send it. When Terraform
replaces an object destroy-first, that check runs after the old object is gone, exactly as any other
create failure would; the next apply with a corrected value creates the new one.

Each resource moves up one schema version: inventory, host, group and job template from 0 to 1, the
schedule from 1 to 2 (and from 0, its 0.6.x and earlier state, straight to 2, keeping the JSON types its
old `config` string held). An upgrade cannot know whether a stored string map entry `"3"` was meant as a
string, so it keeps it as that string, and the refresh after it reads the type Stackweaver holds. Where
Stackweaver holds `"3"` and the configuration says `retries = 3`, the first plan is one update that sends
the number; playbooks then see a number. Where Stackweaver holds a number the configuration writes as a
string, the first plan updates it to the string. On a host of a VCS inventory Stackweaver refuses a type
change either way, so there the configuration must use the repository file's type. A configuration passing a typed `map(string)` (a module
input or `tomap`) plans one update that resends the same values once. A 0.7.x provider cannot read
upgraded state, so rolling back needs the state backup from before the upgrade.

The owner accepted the spec at `3830f22` under the option B exception after spec reviews R-1 to R-12.
Implementation is on `feat/ansible-variable-types`. Observed proof: unit tests written to fail first,
then live acceptance on slot 4 (Stackweaver `235b96131`, Terraform 1.17.2): typed values read back through
the API and Terraform state on all five resources, refusals of inexact numbers with no secret in the
output, a concurrent writer kept on hosts, groups and schedules, and upgrades from every release from
0.4.0 to 0.7.2. Implementation reviews R-13 to R-17 ran those checks themselves; their findings are fixed,
the last at `7b6a4dc` and `1fe6397`. AC-02 stays open as a residual on provider #84, by the owner's
decision: importing a project-scoped inventory with `project_id` configured plans a replacement, because
the inventory read returns no project, a gap that predates this feature. The PR merge stays with the
orchestrator.

### Background

Harm: a number, boolean, list or object an Ansible variable holds is stored as a string when Terraform
writes it, and a typed value another writer stored reads back as text, or on a job template as Go
notation that a later apply writes back over the real value. The simplest alternative without machinery
is to keep the string maps and document that values are strings, which the issue allows; it leaves
every playbook casting, forbids lists and objects, and leaves the job template's corrupting read. The
design changes five attribute types, adds one shared conversion helper and adds a state upgrader per
resource, which is in proportion to fixing every Ansible variable.

Current state, at provider `origin/main` `6114368`:

- The inventory, host and group declare `variables` as `schema.MapAttribute{ElementType:
  types.StringType, Optional, Computed}` (`internal/provider/resource_stackweaver_ansible_inventory.go:289-294`,
  `resource_stackweaver_ansible_host.go:154-158`, `resource_stackweaver_ansible_group.go:140-144`) and
  set no schema `Version`. `mapVariables` reads the map into `map[string]string`
  (`resource_stackweaver_ansible_inventory.go:405-414`), the native option structs carry
  `Variables map[string]string` (`internal/stackweaver/ansible_inventory.go:54,87,108`,
  `ansible_host.go:47,61,74`, `ansible_group.go:48,60,69`), and `stringifyVars` turns every non-string
  value read into its JSON text (`internal/stackweaver/ansible_inventory.go:190-205`, used at `:163`,
  `ansible_host.go:105` and `ansible_group.go:96`).
- The job template declares `extra_vars` the same way (`resource_stackweaver_ansible_job_template.go:280-285`)
  at schema version 0. `mapToExtraVars` sends each value as a string (`:183-198`), and `extraVarsToMap`
  reads a non-string value with `fmt.Sprintf("%v", v)` and a null as `""` (`:160-178`); the native
  response decodes `extra-vars` with plain `json.Unmarshal` into `map[string]any`
  (`internal/stackweaver/ansible_job_template.go:152,189`). An update sends `extra_vars` whenever its
  planned value is known (`resource_stackweaver_ansible_job_template.go:572,616-617`).
- The schedule is at schema version 1 (`scheduleSchema`, `resource_stackweaver_ansible_schedule.go:881-893`)
  with `extra_vars` an Optional string map (`:1003-1009`) inside `scheduleLaunchValues` (`:109-114`).
  Its read keeps a non-string value as JSON text (`scheduleLaunchValuesFromConfig`, `:150-189`), its
  config decodes with `UseNumber` (`internal/stackweaver/ansible_schedule.go`, `scheduleConfig.UnmarshalJSON`),
  an update sends the config only when a launch value changed (`scheduleUpdateConfig`, `:273-283`),
  launch values on a schedule whose type is not `job_template` are refused at plan with the API's
  sentence and a Terraform remedy (`scheduleLaunchValuesConfigError`, `:265-271`), and the version 0
  upgrader turns a 0.6.x `config` string into launch values, stringifying non-string `extra_vars`
  values (`UpgradeState`, `:1072-1104`; `upgradeScheduleConfigV0`, `:815-853`). Changing a target or the
  date window replaces the schedule (`forceNewString` on `start_date_time` and `end_date_time`, `:953-962`).
- Host and group updates send `variables` only when the planned value is known and differs from state,
  and keep every known planned value in the state they write (`hostUpdateOptions`,
  `hostStateAfterUpdate`, `resource_stackweaver_ansible_host.go:320,349`; `groupUpdateOptions`,
  `groupStateAfterUpdate`, `resource_stackweaver_ansible_group.go:446,469`), the D9 rule of
  `plan/features/ansible-resources-api-parity.md`, which deferred this gap as D-03. Their
  `changedOnly` acceptance tests change an unsent attribute through the API from a `PreApply` plan check
  (`TestAccStackweaverAnsibleHost_changedOnly`, `resource_stackweaver_ansible_host_test.go:167-206`).
- Every release from v0.4.0 to v0.7.2 declares the same string maps: the inventory, host, group and job
  template at version 0 in all of them, the schedule at version 0 with a `config` string up to v0.6.0
  and at version 1 with `extra_vars` from v0.7.0 (`git show <tag>:internal/provider/resource_stackweaver_ansible_<r>.go`
  for each tag, checked for `Version:`, `ElementType: types.StringType` and `"config": schema` in this run).
- The Terraform Registry lists 0.1.0 to 0.4.1 only
  (`curl https://registry.terraform.io/v1/providers/vhco-pro/stackweaver/versions`); GitHub releases
  v0.5.0 to v0.7.2 each carry a `linux_amd64.zip` and a `SHA256SUMS` (`gh release view <tag> --json assets`).
- The provider serves protocol 6 through the framework (`main.go`, `providerserver.NewProtocol6`,
  `tf6muxserver`) on terraform-plugin-framework v1.19.0 (`go.mod`) and already uses
  `schema.DynamicAttribute` (`internal/provider/data_source_outputs.go`). That data source's JSON
  conversion is upstream code that reads numbers as `float64` and arrays as lists, so it is not reused.
- In terraform-plugin-testing v1.16.0 a step whose apply fails returns before its `Check` runs
  (`helper/resource/testing_new_config.go:198-239`), and `ImportStateVerify` compares flattened string
  attributes, so it cannot tell a number from a string of the same spelling
  (`helper/resource/testing_new_import_state.go:356-382`); both as reported by spec review R-1.

Stackweaver side, at commit `235b96131` (the API slot 4 runs):

- Inventory, host and group variables are `InventoryVariables map[string]interface{}` in `jsonb`
  (`core/models/ansible_inventory.go:25`), scanned with `json.Unmarshal` (`:34-43`); the job template's
  `ExtraVars` uses the same type (`core/models/ansible_playbook.go:106`), and a schedule's config is
  `ScheduleConfig map[string]interface{}` (`core/models/ansible_schedule.go:35,91`).
- Every create and update handler binds with gin's `ShouldBindJSON` (`backend/internal/api/v2/handlers/ansible/hosts.go:146,212`,
  `groups.go:153,217`, `inventories.go:297,596`, `playbooks.go:1028,1260` for job templates,
  `schedules.go:140`), and no API decoder for these routes enables `UseNumber` (`grep -rn UseNumber
  backend core` finds three unrelated files). A JSON number is held as a `float64` and written back with
  Go's `encoding/json`, so 9007199254740993 is stored as 9007199254740992 and `0.1` reads back as `0.1`.
- An update carrying `variables` or `extra-vars` replaces the whole object
  (`core/services/ansible/inventory.go:183-184,441-442,606-607`; `playbooks.go:1281-1282`). On a VCS
  inventory a host update is refused unless its variables equal the stored ones after a `float64`
  round trip (`checkVCSHostEdit`, `core/services/ansible/inventory.go:463-490`).
- A schedule config is refused with "config is not accepted for <type> schedules; send an empty config"
  on any type but `job_template`, and with "config.extra_vars must be an object" when `extra_vars` is not
  an object (`scheduleLaunchOverrides`, `core/services/ansible/schedule_config.go:40-63`).

## Scope

In scope, for `variables` on the inventory, host and group and `extra_vars` on the job template and
schedule:

- Write, read, import and plan-time validation with JSON types.
- The update rules they have today: changed-only `variables` on hosts and groups with the planned value
  kept in state, changed-only config on schedules, and the inventory and job template sending the
  argument whenever it is known.
- The schedule's existing refusals for `extra_vars`, carried over unchanged.
- The native client structs and decoders for those five objects in `internal/stackweaver/`.
- A state upgrader on each resource, proven from every released provider version from 0.4.0 to 0.7.2.
- The five registry pages, the five per-resource specs and the README upgrade notes.

Out of scope:

- Marking the arguments sensitive or encrypting them; their descriptions keep saying values are not
  encrypted at rest.
- Any Stackweaver API change, including storing numbers beyond `float64` precision.
- `stackweaver_ansible_job_template_variable`, which manages survey variables, not `extra_vars`.

Not handled: a configuration that builds one of these arguments with a typed collection (`tomap`,
`tolist`, `toset` or a module input typed `map(...)`) plans one in-place update that resends the same
content after an import, and after the state upgrade, because neither has a configuration to take the
type from; after that apply the plan is empty (R-1 F-06).

Not handled: when Terraform replaces an object destroy-first and a number that fails D4 becomes known
only during apply, the old object is deleted before Create refuses the number. The replacement deletes
the old object and everything Stackweaver kept with it in any case, so nothing is lost beyond what the
replacement removes; the address stays empty until an apply with a corrected value, as after any other
create failure in a replacement, such as an API validation error (R-2 F-01).

## Design

### D1. Attribute shape (owner decision Q1, option A)

Owner decision 2026-12-14, relayed by the orchestrator: "fix it everywhere and ofoucrse A". Each of the
five arguments becomes a `schema.DynamicAttribute` with its current name and its current Optional and
Computed flags: `variables` and the job template's `extra_vars` Optional and Computed, the schedule's
`extra_vars` Optional. A configured value must be an object or a map at the top level. On the inventory,
host, group and job template any other value fails at plan with "<argument> must be an object of
variable names to values". The schedule keeps Stackweaver's order: on a type other than `job_template`
any launch value, of any shape, gets the existing refusal (`scheduleLaunchValuesConfigError`, "config is
not accepted for <type> schedules; send an empty config. ..."); on a `job_template` schedule a value that
is not an object fails with Stackweaver's sentence followed by the remedy: "config.extra_vars must be an
object. Set extra_vars to an object of variable names to values." Descriptions say the values may be of any JSON type, state the D4
number limit, and keep the existing not-encrypted-at-rest and merge wording.

### D2. Writing

A shared helper in `internal/provider/stackweaver_ansible_variables.go` converts a known value to a
`map[string]any` for the request: strings, booleans and nulls keep their type, a number becomes its
nearest `float64` (D4 makes that the configured value), a list, set or tuple becomes a JSON array in its
element order, and a map or object becomes a JSON object. The inventory, host and group option structs
change to `Variables map[string]any`; the job template and schedule already send `map[string]any`.
`mapVariables`, `stringifyVars`, `mapToExtraVars` and `extraVarsToMap` are removed, and the schedule's
`config` builder takes `extra_vars` through the helper. When each argument is sent is unchanged (Scope).

### D3. Reading and the state an apply writes

The inventory, host, group and job template responses keep the argument as `json.RawMessage` and decode
it with `UseNumber`; the schedule config already does. The helper builds the state value from the
decoded JSON: an object becomes an object value, an array a tuple, a number a `types.Number` parsed from
its exact text, and null a dynamic null, which is how Terraform types the same literal written in HCL.
An absent or null member reads as it does today: an empty object for `variables` and the job template's
`extra_vars`, null for the schedule's `extra_vars`. The schedule keeps reading each launch key on its
own, so an `extra_vars` that is not an object still reads as unset with Read's warning.

Read and import compare the state's value with the one read as JSON values: objects by key set and
members, arrays by order, numbers by numeric value, strings and booleans exactly. When they are equal
the state's value is kept with its type, so a configuration that uses `tomap()` or a module's
`map(string)` input does not drift. Otherwise the value read replaces it.

After a create or update of any of the five resources, the state holds the argument's known planned
value, whether or not the request sent it; the response supplies the argument only when its planned value
was unknown, converted as above. This is the D9 rule hosts and groups have today and the rule the schedule
already follows for its launch values (`echoPlan`, `resource_stackweaver_ansible_schedule.go:1372-1373`).
So a typed edit another writer makes to a host's, group's or schedule's argument during an apply that
changes only `description` neither fails the apply nor is overwritten; the next refresh shows it as
drift.

### D4. Numbers Stackweaver cannot store exactly

Terraform holds numbers at arbitrary precision; Stackweaver keeps a `float64` and returns the JSON text
Go's `encoding/json` writes for it. A number anywhere in one of the five arguments is accepted only when
that text, for the configured number's nearest `float64`, has the same numeric value as the configured
number. A number whose nearest `float64` is infinite or zero while the number is not zero (overflow or
underflow) is refused. Must pass: `3`, `-2.5e-3` (written back as `-0.0025`), `0.1`, `9007199254740992`.
Must fail: `9007199254740993`, `0.10000000000000000555` (written back as `0.1`), `1e400`, `1e-400`.

The provider's diagnostic interpolates nothing from the argument's value: no number, key or member,
because any of them may come from a sensitive expression and Terraform removes sensitivity before the
provider validates (R-2 F-02, R-3 F-01, R-4 F-01). It is one attribute error on the argument's root path,
since a framework path through a set embeds the element's value
(`terraform-plugin-framework@v1.19.0/path/path_step_element_key_value.go:43-47`), with the summary
"Invalid <argument>" and the fixed detail: "<argument> holds a number Stackweaver cannot store exactly,
because it keeps numbers as 64-bit floating point. Write such a value as a quoted string, for example
\"3\" instead of 3." `<argument>` is the attribute name (`variables` or `extra_vars`), the only
variable part. Terraform itself prints the configuration line an error points at, verbatim: a literal
written on that line shows, including a literal wrapped in `sensitive(...)`, while a value that arrives
through a variable, a local or another resource shows only as the expression that names it. That is
Terraform's behavior, outside the provider's diagnostic (R-5 F-01); a secret belongs in a sensitive
input variable, not a literal. The redaction this design promises covers the diagnostics Terraform
renders for a plan or apply. A saved plan's JSON is a different surface: it lists the argument's keys,
including one from a sensitive variable, as Terraform does for every attribute, and stays private to
whoever holds the plan file (R-6 F-01).

`ValidateConfig` checks every known number, including one beside an unknown member in the same object,
list or set; only the unknown members wait. On the schedule this check runs after the schedule-type and
argument-shape refusals of D1, in Stackweaver's own order, so a schedule that is not `job_template`
gets its existing refusal whatever its numbers hold. When a schedule's `type` is unknown at plan, which a
first create allows (`resource_stackweaver_ansible_schedule.go:630-641`), all three checks on its launch
values wait and run in Create, in that order, once the type is known, before any request. A value unknown at plan is checked in Create and
Update before the request that would send it, with the same message, as G1 does for late references
(`levelReferencesAtApply`). Scope states what this means for a destroy-first replacement.

### D5. State upgrades

The inventory, host, group and job template set schema version 1, and the schedule version 2. Each gains
an upgrader from every earlier version whose `PriorSchema` is that version's schema. The framework reads
older state with undefined attributes ignored and missing attributes set to null
(`terraform-plugin-framework@v1.19.0/internal/fwserver/server_upgraderesourcestate.go:60-64`,
`terraform-plugin-go@v0.31.0/tftypes/value_json.go:475-510`), so one prior schema per version serves
every release that wrote it.

- Inventory, host, group and job template, version 0 to 1: the argument becomes an object whose members
  are the stored strings, unchanged; a null map stays null and an empty map becomes an empty object.
  Every other attribute is copied.
- Schedule, version 1 to 2: `extra_vars` converts the same way; every other attribute is copied.
- Schedule, version 0 to 2: the stored `config` string already holds JSON types, so the upgrader parses
  it with `UseNumber` and converts its `extra_vars` with the D3 helper, keeping each value's type. Every
  other rule of the existing version 0 upgrade stays, including its errors for a config it cannot read
  or that holds a key other than the four launch values, or a launch value of the wrong shape (an
  `extra_vars` that is not an object, or a `limit`, `tags` or `skip_tags` that is not a string), all of
  which provider 0.4.0 and an older Stackweaver accepted. Such an upgrade fails with the error naming the schedule and its keys, and Terraform keeps
  the old state unchanged, as it does today since 0.7.0.

No upgrade drops or reinterprets a value. The refresh that follows reads the types Stackweaver holds
(D3). Where Stackweaver holds `"3"` and the configuration says `retries = 3`, the first plan is one
in-place update that sends the number, on every object whose variables Stackweaver lets the update change
(every one except a host of a VCS inventory, below). A configuration that matches what Stackweaver holds plans
nothing; for a schedule upgraded from version 0 that holds what its old config said, this is also true
with `-refresh=false`. A typed collection in the configuration plans the one resend of Scope's stated
limit.

A configuration for one of the string maps (0.4.0 to 0.7.2 for the inventory, host, group and job
template, 0.7.x for the schedule's `extra_vars`) that wrote a numeric literal Stackweaver cannot hold
exactly, such as `big = 9007199254740993`, got the string `"9007199254740993"` from the old map. After the
upgrade the same literal is a number and fails D4 at plan; quoting it (`big = "9007199254740993"`) keeps
the old string, and the plan is then empty. A numeric expression such as `big = var.big` that the old map
turned into a string fails the same way and keeps the old string as `big = tostring(var.big)`. A 0.6.x schedule's `config = jsonencode(...)` was sent as
JSON, so its number reached Stackweaver as a (rounded) number; moving it to `extra_vars` as G1 requires,
the user keeps it a number by writing what Stackweaver stored (`big = 9007199254740992`), which plans
nothing, because the refresh reads that number into state over the digits the old state held; quoting
the original digits instead deliberately changes the stored value to a string and plans an update. The
README note keeps these two cases apart, and the existing schedule upgrade sections of the README and
the schedule page lose their advice to configure the original digits for a corrective update, which
this paragraph replaces.

Where Stackweaver holds a number that another writer stored and the configuration writes it as a string,
the first plan updates it to the string, and the reverse holds too. On a host of a VCS inventory either
update is answered with Stackweaver's 409, because its variables come from the repository file and only
a resend of equal values, types included, is accepted there (`checkVCSHostEdit`). The old string map made
any spelling match: `retries = 3` matched a file holding `retries: "3"`, and `retries = "3"` matched
`retries: 3`. After the upgrade the configuration of a VCS host must use the file's type in both
directions: `retries = "3"` for a file string, `retries = 3` for a file number.

Rollback: Terraform refuses state whose schema version is newer than the provider's, so a 0.7.x provider
cannot read upgraded state. The README note tells operators to keep the state backup from before the
upgrade.

### D6. Concurrency, failure and retry

An update that sends one of these arguments replaces Stackweaver's whole object, as today, and the
changed-only rules of Scope still limit when that happens. D3 keeps a concurrent edit to an unsent
argument from failing a host, group or schedule apply. A refused request (a 409 on a VCS inventory's host, a
4xx validation error) leaves state unchanged, as today. A refusal of D4 happens before the request that
would send the number. A retry after a failed apply sends the same typed
object, so replay is idempotent. The feature adds no request.

### D7. Documentation

The five registry pages describe the argument as an object of any JSON values, with an example holding a
number, a list and a nested object, and state the D4 limit. The five per-resource specs change the
argument's type to `dynamic / jsonb` and add the D4 refusal and the upgrade to their criteria, without
needing an example. The schedule spec and page replace "Values are strings" and the string conversion of
the 0.6.x upgrade with D5's behavior. The README gains "Upgrading from 0.7.x and earlier: Ansible
variables keep their type", covering D5's first plan in both directions, the typed-collection resend,
quoting a numeric literal or wrapping a numeric expression in `tostring(...)` where the old string map stored a string, writing the stored number for a 0.6.x schedule's `config`, the VCS host's file types in both directions, the playbook-visible type change and rollback, and its existing schedule section stops
saying `extra_vars` values become strings. If a release ships before this feature, the heading names that
release instead. When Tasks is written, a task updates
`spec/resources/stackweaver_ansible_{inventory,host,group,job_template,schedule}.md` for AC-06.

## Acceptance Criteria

- [x] AC-01: A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object
      set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a
      `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each
      object's `GET` route shows, and the plan after apply is empty. Each of the five resources that
      leaves the argument out settles as it does today (an empty object for `variables` and the job
      template, null for the schedule) with an empty plan.
      Evidence: unit TestAnsible{Inventory,Host,Group}VariablesRequestBody and TestAnsibleVariablesToRequest pass at 6e18fff (they failed at 616432c and 98673ec); TestAccStackweaverAnsibleVariables_types passes on slot 4 (Stackweaver 235b96131, Terraform v1.17.2) at e72361f: each object's GET shows retries 3, ratio 0.1, delta -0.0025, enabled true, nothing null, list and nested object as JSON types, the plan after apply is empty, and fresh objects without the argument settle to {} (null on the schedule). To rerun on the slot: from a checkout of the commit, `/home/m/code/provider-acc/acc-env-fu.sh go test ./internal/provider/ -run '<test>' -count=1 -v` (slot 4: Stackweaver 235b96131 behind https://localhost:9404, fixtures in provider-acc/state-fu, a lock serializing runs).
- [ ] AC-02: A variable value of any JSON type that another client stored on any of the five objects reads
      into Terraform state with that JSON type after a refresh and after an import, never as text; a
      configuration stating the same values plans no change.
      Residual: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/84
- [x] AC-03: A configured number Stackweaver cannot store exactly, at any depth of any of the five
      arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name
      and tells the user to write the value as a string, so a number or key that reaches the argument
      through a sensitive input variable never appears in the diagnostics Terraform renders for plan or
      apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the
      number is known there, even beside an unknown member, and during apply, before the request that
      would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come
      first, and when the schedule's type is unknown at plan all three wait until Create.
      Evidence: unit TestAnsibleVariablesExactNumbers, TestAnsibleVariablesLateNumberSendsNothing (five resources) and TestScheduleLateTypeLaunchChecks pass at 6e18fff; TestAccStackweaverAnsibleVariables_inexactNumber passes on slot 4 (Stackweaver 235b96131, Terraform v1.17.2) at e72361f: each resource refuses big = 9007199254740993 at plan, also beside a member unknown until apply, and a sensitive key and number appear in neither the plan-time nor the apply-time refusal, after which the host's variables and updated-at are unchanged. To rerun on the slot: from a checkout of the commit, `/home/m/code/provider-acc/acc-env-fu.sh go test ./internal/provider/ -run '<test>' -count=1 -v` (slot 4: Stackweaver 235b96131 behind https://localhost:9404, fixtures in provider-acc/state-fu, a lock serializing runs).
- [x] AC-04: State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1
      and 0.7.2 wrote for each of the five resources upgrades without error and without losing a
      variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than
      the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming
      the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its
      file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a
      configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per
      resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which
      keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is
      empty; a configuration
      passing an unchanged `map(string)` module input plans one in-place update that resends the same
      values, after which the next plan is empty.
      Evidence: TestAccStackweaverAnsibleVariables_upgrade on slot 4 (Stackweaver 235b96131, Terraform v1.17.2): from 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 (0.5.0 onwards from the checksum-verified mirror) typed, matching and typed-collection subtests pass, and the 0.6.x-and-earlier rounded schedule number subtests pass (ba75292); the VCS host subtests pass at e72361f and the refused legacy config at 6e18fff. Unit TestAnsibleVariablesUpgrade and TestScheduleUpgradeThenRefreshReadsStoredNumber pass at 6e18fff. To rerun on the slot: from a checkout of the commit, `/home/m/code/provider-acc/acc-env-fu.sh go test ./internal/provider/ -run '<test>' -count=1 -v` (slot 4: Stackweaver 235b96131 behind https://localhost:9404, fixtures in provider-acc/state-fu, a lock serializing runs).
- [x] AC-05: A host or group update that does not change `variables`, and a schedule update that does not
      change a launch value, send no `variables` member or `config`; one that changes it sends the whole
      typed object; and a typed edit another writer makes to a host's or group's `variables` or a
      schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that
      apply successful, is kept in Stackweaver, and shows on the next refresh.
      Evidence: unit TestHostUpdateOptionsChangedOnly, TestGroupUpdateOptionsChangedOnly, TestScheduleUpdateConfig, the three StateAfterUpdateKeepsPlan tests and TestScheduleTypedNullExtraVarsSettles pass at 1b464c3 (the last failed before 76c9cf6: a typed-null extra_vars resent config {} and refreshed to null); TestAccStackweaverAnsibleVariables_concurrentEdit passes on slot 4 at 3dff75e and in R-15 at 434c3ca (another writer's n = 7 kept on the host, group and schedule, the apply succeeds, the refreshed plan proposes the update); rungs at 1b464c3 pass. To rerun on the slot: from a checkout of the commit, `/home/m/code/provider-acc/acc-env-fu.sh go test ./internal/provider/ -run '<test>' -count=1 -v` (slot 4: Stackweaver 235b96131 behind https://localhost:9404, fixtures in provider-acc/state-fu, a lock serializing runs).
- [x] AC-06: The registry pages of the five resources describe the argument as an object of any JSON
      values with an example holding a number, a list and a nested object and with the number limit; the
      five per-resource specs give its type as dynamic with the number limit and the upgrade; no page,
      spec or README section still says the values are strings; and the README carries the upgrade note
      of D7.
      Evidence: manual procedure at db9b4f6: the five registry pages state that values keep their JSON type, show a number, list and nested object, and give the limit as Stackweaver's 64-bit round trip (3 and 0.1 come back unchanged; some integers above 9007199254740992, such as 9007199254740993, do not) with the late refusal at apply before the request that would send it; the five specs give the type as dynamic with that limit and the upgrade; grep for "values are strings", "becomes a string", "its JSON text" and "exactly representable" over the pages, specs, schema description and README finds nothing about these arguments; the README note covers both first-plan directions, the per-object typed-map resend, quoting and tostring(...), the VCS host's file types, the playbook-visible change and saving state before the first apply. Implementation review R-18 at db9b4f6 read the same files and found it met.
- [x] AC-08: The schedule refuses launch values of any shape on a type other than `job_template` with its
      existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object
      with a message starting "config.extra_vars must be an object"; both refusals take precedence over
      the number check of AC-03. (AC-07 named the documentation
      criterion at `30bbb62` and is not reused, R-2 F-09.)
      Evidence: unit TestScheduleExtraVarsMustBeObject, TestScheduleLateTypeLaunchChecks, TestScheduleTypedNullExtraVarsIsOmitted and TestScheduleUnknownTypedExtraVarsWaits pass at 44249e4; the last drives ValidateConfig, the call Terraform makes at plan, and failed before 7b6a4dc (an unknown typed extra_vars on a playbook_sync schedule was refused at plan) while a known map is still refused; TestAccStackweaverAnsibleSchedule_launchValues and the schedule suite's refusal tests passed in R-16 and R-17 on slot 4; rungs at 44249e4 pass. To rerun on the slot: from a checkout of the commit, `/home/m/code/provider-acc/acc-env-fu.sh go test ./internal/provider/ -run '<test>' -count=1 -v` (slot 4: Stackweaver 235b96131 behind https://localhost:9404, fixtures in provider-acc/state-fu, a lock serializing runs).
## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Units `TestAnsibleInventoryVariablesRequestBody`, `TestAnsibleHostVariablesRequestBody` and `TestAnsibleGroupVariablesRequestBody` in `internal/stackweaver/ansible_{inventory,host,group}_test.go`: an `httptest` server captures create and update bodies; `variables` must decode to `retries` a JSON number 3, `ratio` 0.1, `delta` -0.0025, `enabled` true, `nothing` null, `list` `["a",1]` and `obj` `{"a":{"b":1.5}}`; they fail first on the string structs. Unit `TestAnsibleVariablesToRequest` in `internal/provider/stackweaver_ansible_variables_test.go`: the helper turns the same Terraform value into that `map[string]any`, which the job template and schedule send; it fails first because the helper does not exist. Acceptance `TestAccStackweaverAnsibleVariables_types`: one configuration with all five resources holding those values (`ratio = 0.1`, `delta = -2.5e-3`); a check reads each object with `testAccAPIRaw` `GET` and asserts the JSON types and numeric values; `ConfigStateChecks` assert the typed state values; a `PlanOnly` step expects an empty plan. A second configuration has one of each of the five resources without the argument, checks state `{}` on the inventory, host, group and job template and null on the schedule, and a `PlanOnly` step expects an empty plan. |
| AC-02 | Unit `TestAnsibleVariablesFromJSON` in `internal/provider/stackweaver_ansible_variables_test.go`: each JSON type converts to the expected value, `9007199254740993` in a response keeps every digit, and a prior `map(string)` value equal as JSON is kept with its type. Unit `TestJobTemplateExtraVarsRead`: a response holding `{"obj":{"a":1},"n":null}` reads as an object and a null, not `map[a:1]` and `""`. Both fail first. Acceptance `TestAccStackweaverAnsibleVariables_otherWriter`, on all five resources: step 1 creates them with `{ s = "a" }`. Step 2's `PreConfig` `PATCH`es each object through the API to `{"s":"3","n":3,"b":true,"z":null,"obj":{"k":[1,"x"]}}` (the schedule through its `config.extra_vars`); its configuration states exactly those values, its `ConfigPlanChecks.PreApply` asserts `plancheck.ExpectEmptyPlan()` on the plan Terraform makes after refreshing, so nothing is applied, and its `ConfigStateChecks` assert with `statecheck.ExpectKnownValue` that `s` is the string "3", `n` the number 3, `b` true, `z` null and `obj.k` a tuple of 1 and "x". A refresh that read `n` as "3" plans an update and fails the step. Then one step per resource with `ImportState: true`, `ImportStateKind: resource.ImportBlockWithID` and `ResourceName` set to that fixture's address; the harness removes the address from its temporary state copy and imports it with step 2's configuration, and `ImportPlanChecks.PreApply` asserts `plancheck.ExpectResourceAction(<address>, plancheck.ResourceActionNoop)`, so an import that read any member with another type plans an update and fails. |
| AC-03 | Unit `TestAnsibleVariablesExactNumbers`: must pass `3`, `-2.5e-3`, `0.1`, `9007199254740992`; must fail `9007199254740993`, `9007199254740995`, `0.10000000000000000555`, `1e400` and `1e-400`, at top level, nested in an object and a list, inside a set of objects that also holds a string member, and beside an unknown member of the same object (the known number is refused at plan); each of these precision failures is one diagnostic on the argument's root path whose summary and detail equal, byte for byte, D4's fixed text for that argument name, for inputs whose keys include `retries` and `k7Qsecret`. Unit `TestScheduleLateTypeLaunchChecks`: a schedule whose `type` is unknown at plan passes validation with each of three `extra_vars` values, and Create, against an `httptest` server that records requests, refuses before any request: a known inexact number with the existing type refusal of `scheduleLaunchValuesConfigError` when the type resolves to `playbook_sync`, the same number with the D4 diagnostic when it resolves to `job_template`, and the scalar `"x"` with the "config.extra_vars must be an object" refusal when it resolves to `job_template`. Unit `TestAnsibleVariablesLateNumberSendsNothing`: Create and Update of each of the five resources against an `httptest` server that records requests, with a planned number that fails D4, return that diagnostic and record no request. Acceptance `TestAccStackweaverAnsibleVariables_inexactNumber`: a plan with `big = 9007199254740993` on each of the five resources expects the error; a plan on a host with `variables = { big = 9007199254740993, ip = terraform_data.late.output }`, whose `ip` member is unknown until apply, expects the same error at plan with `ExpectError` matching `variables holds a number Stackweaver cannot store exactly` (or `extra_vars holds` on the job template and schedule). Two steps on a host use two `sensitive = true` input variables as a key and a number, `variables = { (var.secret_key) = var.secret_number }` with key `k7Qsecret` and number 9007199254740993: the plan step sets no `ExpectError`; the late step takes the number through a `terraform_data` output unknown at plan, and a `ConfigPlanChecks.PreApply` check records that its plan succeeded. The test case's `ErrorCheck` folds every run of whitespace in the error to one space, because Terraform wraps diagnostic lines, and accepts the error only when the folded text contains `variables holds a number Stackweaver cannot store exactly` and `Write such a value as a quoted string, for example "3" instead of 3.`, and the raw, unfolded error contains neither `9007199254740993` nor `k7Qsecret`; for the late step it also requires the error to come from the harness's `Error running apply` path and the plan check to have found the member `variables["k7Qsecret"]` unknown in the saved pre-apply plan (`plancheck.ExpectUnknownValue` at `tfjsonpath.New("variables").AtMapKey("k7Qsecret")`), so the refusal came from apply; it records each acceptance, and the next step's `PreConfig` fails unless both were recorded. Must accept: `Error: Invalid variables ... variables holds a number Stackweaver cannot store exactly, because it keeps numbers as 64-bit floating point. Write such a value as a quoted string, for example "3" instead of 3.`, and the same text wrapped after `for`. Must reject: the same text followed by ` (variables.k7Qsecret = 9007199254740993)`. After the late refusal, the next step `GET`s the host and finds its `variables` and `updated-at` unchanged; Stackweaver accepts any number, so a request that reached it would have changed the stored value. |
| AC-04 | Acceptance `TestAccStackweaverAnsibleVariables_upgrade`, with subtests per version. Typed subtest: step 1 creates a static inventory, which allows creating both a host and a group, a host and a group in it, a job template and a `job_template` schedule through `ExternalProviders` at that version with `retries = "3"` (the schedule as `config = jsonencode({extra_vars = {retries = "3"}})` for 0.4.0 to 0.6.0); step 2 switches to this build with `retries = 3` and expects, through `ConfigPlanChecks`, exactly one update per resource with `retries` a known number, applies, and `GET`s each object to find `retries` a JSON number; step 3 expects an empty plan. Refused subtest, for 0.4.0: the current Stackweaver refuses creating a schedule with an unknown config key, so the test creates a supported `job_template` schedule, sets its stored config to `{"extra_vars":{"a":"x"},"other":"y"}` with `testAccSlotSQL`, and imports it with 0.4.0, which reads that config into its state; after the switch the plan fails, with `ExpectError` matching the schedule's id and `other`. That Terraform keeps the old state when an upgrade fails is Terraform's behavior and is not re-proved here. VCS host subtest, for 0.4.1 and 0.7.2: a VCS inventory from the `STACKWEAVER_ACC_VCS_CONNECTION_ID` fixture created without `inventory_path`, so Stackweaver queues no file sync that could overwrite the host (`backend/internal/api/v2/handlers/ansible/inventories.go:435-458` at `235b96131`), and a host row in it whose variables `testAccSlotSQL` sets to `{"n":3,"s":"3"}` as a file sync would; a `GET` confirms both types before each provider step; the old version imports the host with `variables = { n = "3", s = "3" }`, and a `Check` confirms that its state holds both as strings; after the switch the configuration says `variables = { n = 3, s = "3" }`, a normal step's `ConfigPlanChecks.PreApply` asserts `plancheck.ExpectEmptyPlan()` on the refreshed plan, and `ConfigStateChecks` find `n` the number 3 and `s` the string "3". Matching subtest: the same resources with only string values, and for 0.4.0 to 0.6.0 a schedule whose old config held `retries` as the JSON number 3; after the switch, with the same values (`retries = 3` for that schedule), a `PlanOnly` step expects an empty plan. A further matching case, on the host and, for 0.7.x, the schedule, writes `big = 9007199254740993` through the old version's string map, which stores the string, and after the switch states it quoted as `big = "9007199254740993"`: the plan is empty. For 0.4.0 to 0.6.0, a schedule whose old config held `{"extra_vars":{"big":9007199254740993}}`, which Stackweaver stored as 9007199254740992 while the old state kept the original digits, first checks the fixture: a `Check` on step 1 reads the old state's `config` with the original digits and `GET`s the schedule to find 9007199254740992. It then switches, in a normal configuration step, with `extra_vars = { big = 9007199254740992 }`: `ConfigPlanChecks.PreApply` asserts `plancheck.ExpectEmptyPlan()` on the refreshed plan, so nothing is written, and `ConfigStateChecks` find `big` the number 9007199254740992 in state. The `-refresh=false` case is the unit below: a plan without refresh compares the upgraded state with the configuration directly. Typed-collection subtest: the host's `variables` pass through a module input typed `map(string)`; after the switch the plan shows one update whose sent values, read back with `GET`, equal the old strings, and the next plan is empty. 0.4.0 and 0.4.1 come from the Registry; 0.5.0 to 0.7.2 come from a filesystem mirror a test helper in `acceptance_helpers_test.go` builds from the GitHub release zips, each checked against its `SHA256SUMS`, through a `TF_CLI_CONFIG_FILE` it writes. Unit `TestAnsibleVariablesUpgrade`: each upgrader turns a stored string map into an object of the same strings, keeps null and empty, and copies every other attribute; the schedule's version 0 path turns a config holding `{"extra_vars":{"retries":3}}` into a state value equal to the configuration value `{ retries = 3 }` (so a plan without refresh is empty) and, through the registered version 0 upgrader, still fails on an unreadable config, on `{"extra_vars":[]}` and on `{"limit":3}`, each error naming the schedule and the field. `TestScheduleUpgradeThenRefreshReadsStoredNumber` in `resource_stackweaver_ansible_schedule_read_test.go`, adapted: right after the upgrade, a config holding `9007199254740993` gives state the exact number 9007199254740993, and after a refresh against a server holding 9007199254740992 state holds that rounded number; an upgrader that rounded early fails the first assertion. |
| AC-05 | Unit `TestHostUpdateOptionsChangedOnly`, `TestGroupUpdateOptionsChangedOnly` and the schedule's `scheduleUpdateConfig` test in `resource_stackweaver_ansible_schedule_launch_test.go`, extended: equal typed values send nothing; a changed number sends the whole typed object. Unit `TestHostStateAfterUpdateKeepsPlan` and `TestGroupStateAfterUpdateKeepsPlan`, extended with a typed planned value and a different response value: state keeps the planned value. Unit `TestScheduleStateAfterUpdateKeepsPlan`: a description-only update whose response holds different `extra_vars` writes the planned `extra_vars` to state. Acceptance `TestAccStackweaverAnsibleVariables_concurrentEdit`: a host, a group and a `job_template` schedule with typed values; a step that changes only `description` has a `PreApply` plan check that `PATCH`es their `variables` (the schedule's `config.extra_vars`) through the API to add `"n":7`; the apply succeeds, a `GET` finds `n` 7 on each, and the step sets `ExpectNonEmptyPlan: true` with `PostApplyPostRefresh` checks on each of the three addresses: `plancheck.ExpectResourceAction(<address>, plancheck.ResourceActionUpdate)`, and a custom plan check that reads the resource change's `before` value and finds `n` the number 7, and its `after` value equal to the configured object without `n`, so a refresh that dropped `n` or read it as `"7"` fails. |
| AC-06 | Manual procedure at the feature head: read the five registry pages, the five per-resource specs and the README; each registry page states that the argument takes any JSON values, shows an example with a number, a list and a nested object and states the D4 limit; each spec gives the type as dynamic and states the D4 limit and the upgrade; `grep -n -i "values are strings\|becomes a string"` over the five pages, five specs and the README finds no statement about these arguments; the README holds the D7 note with the first-plan update in both directions, the typed-collection resend, quoting a numeric literal and `tostring(...)` for a numeric expression where a string map stored a string, writing the stored number for a 0.6.x schedule's `config` as a separate case, the VCS host's file types in both directions, and the README's and `website/docs/r/ansible_schedule.html.markdown`'s existing schedule upgrade sections with no advice left to configure the original digits for a corrective update, and with no sentence left saying a rounded number is an exception that plans an in-place update, each saying instead that configuring the number Stackweaver stored keeps its type and plans no update after refresh, or linking the new README note's example of it, and nothing in either section contradicting that example, the VCS host case, the playbook-visible type change and the rollback instruction. |
| AC-08 | Unit `TestScheduleExtraVarsMustBeObject`: a schedule configuration with `extra_vars = "x"` and one with `extra_vars = ["a"]` fail validation with a message starting "config.extra_vars must be an object", and a `playbook_sync` schedule with `extra_vars = "x"`, and one with `extra_vars = { retries = 9007199254740993 }`, each fail with only "config is not accepted for playbook_sync schedules", which Stackweaver checks first. The existing `scheduleLaunchValuesConfigError` unit test and acceptance refusal for a non-`job_template` schedule pass with typed `extra_vars`. |

## Tasks

- [x] T1 `internal/provider/stackweaver_ansible_variables_test.go` - unit tests `TestAnsibleVariablesToRequest`, `TestAnsibleVariablesFromJSON` and `TestAnsibleVariablesExactNumbers` as the Test Plan describes; `go test ./internal/provider/ -run 'TestAnsibleVariables'` fails because the helper does not exist (AC-01, AC-02, AC-03)
      Evidence: `go test ./internal/provider/ -run TestAnsibleVariables -count=1` at this commit fails to build with `undefined: ansibleVarsToRequest` and `undefined: ansibleVarsFromJSON`.
- [x] T2 `internal/provider/stackweaver_ansible_variables.go` - the D2 to D4 helper: request conversion, JSON-typed state values, JSON equality that keeps the prior type, the object-only check and the exact-number check with D4's fixed diagnostic; T1 passes (AC-01, AC-02, AC-03)
      Evidence: `go test ./internal/provider/ -run TestAnsibleVariables -count=1 -v` passes `TestAnsibleVariablesToRequest`, `TestAnsibleVariablesFromJSON` and `TestAnsibleVariablesExactNumbers`, which failed to build at T1; `go build ./... && go vet ./internal/provider/ ./internal/stackweaver/` clean; `gofmt -l` empty. The full `make test` and the pinned lint run at the T4 checkpoint, the first commit after this one at which the package builds again.
- [x] T3 `internal/stackweaver/ansible_{inventory,host,group}_test.go`, `internal/provider/resource_stackweaver_ansible_{inventory,host,group}_test.go` - `TestAnsible{Inventory,Host,Group}VariablesRequestBody`, the inventory, host and group cases of `TestAnsibleVariablesUpgrade` and `TestAnsibleVariablesLateNumberSendsNothing`, and the typed cases added to `TestHostUpdateOptionsChangedOnly`, `TestGroupUpdateOptionsChangedOnly`, `TestHostStateAfterUpdateKeepsPlan` and `TestGroupStateAfterUpdateKeepsPlan`; they fail on the string maps (AC-01, AC-03, AC-04, AC-05)
      Evidence: `go vet ./internal/stackweaver/ ./internal/provider/` at this commit fails on the string maps: `cannot use typedVars (variable of type map[string]any) as map[string]string value` and `cannot use types.DynamicUnknown() ... as types.Map value`. The shared `TestAnsibleVariablesUpgrade` and `TestAnsibleVariablesLateNumberSendsNothing` live in `internal/provider/stackweaver_ansible_variables_test.go` beside T1's tests, so later tasks add their resources to the same tables.
- [x] T4 `internal/stackweaver/ansible_{inventory,host,group}.go`, `internal/provider/resource_stackweaver_ansible_{inventory,host,group}.go` - `map[string]any` options and `UseNumber` reads, `stringifyVars` and `mapVariables` removed, `variables` a dynamic attribute at schema version 1 with the D5 upgrader, `ValidateConfig` and the apply-time check of D4, and the D3 state rule; T3 and the existing unit suite pass (AC-01, AC-02, AC-03, AC-04, AC-05)
      Evidence: rungs at d731e5a (go build and go vet, make test, golangci-lint v2.15.0 --new-from-rev=origin/main, gofmt) all pass; T3's tests pass.
- [x] T5 `internal/stackweaver/ansible_job_template_test.go`, `internal/provider/resource_stackweaver_ansible_job_template_test.go` - `TestJobTemplateExtraVarsRead` and the job template cases of `TestAnsibleVariablesUpgrade` and `TestAnsibleVariablesLateNumberSendsNothing`; they fail on the `%v` read and the string map (AC-02, AC-03, AC-04)
      Evidence: at this commit `go test ./internal/stackweaver/ -run TestJobTemplateExtraVarsDecodesTypes -count=1` fails with `"big":9.007199254740992e+15` (decoded through float64) where `"9007199254740993"` is wanted, and `go vet ./internal/provider/` fails with `too many arguments in call to modelFromJobTemplate`, the typed read not yet existing. The job template joins the shared upgrade and late-number tables in `internal/provider/stackweaver_ansible_variables_test.go`.
- [x] T6 `internal/stackweaver/ansible_job_template.go`, `internal/provider/resource_stackweaver_ansible_job_template.go` - `extra_vars` read with `UseNumber`, `extraVarsToMap` and `mapToExtraVars` replaced by the helper, a dynamic attribute at schema version 1 with the D5 upgrader, and the D3 and D4 rules; T5 passes (AC-01, AC-02, AC-03, AC-04)
      Evidence: rungs at 5ab0a09 all pass; T5's tests pass.
- [x] T7 `internal/provider/resource_stackweaver_ansible_schedule_{read,launch,update,modifyplan}_test.go`, `internal/provider/resource_stackweaver_ansible_schedule_test.go` - `TestScheduleExtraVarsMustBeObject`, `TestScheduleLateTypeLaunchChecks`, `TestScheduleStateAfterUpdateKeepsPlan`, the typed `scheduleUpdateConfig` case, `TestScheduleUpgradeThenRefreshReadsStoredNumber` adapted, and the schedule cases of `TestAnsibleVariablesUpgrade` (version 0 and 1, including the wrong-shape and unknown-key refusals) and `TestAnsibleVariablesLateNumberSendsNothing`; they fail on the string map (AC-02, AC-03, AC-04, AC-05, AC-08)
      Evidence: at this commit `go vet ./internal/provider/` fails with `cannot use types.DynamicNull() ... as types.Map value` on the schedule's launch values. The new tests sit in `resource_stackweaver_ansible_schedule_launch_test.go` (`TestScheduleExtraVarsMustBeObject`, `TestScheduleLateTypeLaunchChecks`), `_update_test.go` (`TestScheduleStateAfterUpdateKeepsPlan`) and the shared tables; existing schedule tests that asserted the old string conversion (`TestScheduleLaunchValuesFromConfig`, `TestScheduleConfigUpgradeV0ValueTypes`, `TestScheduleConfigUpgradeV0KeepsNumberPrecision`, `TestScheduleRefreshKeepsNumberPrecision`, `TestScheduleUpgradeThenRefreshReadsStoredNumber`) now assert the typed values D3 and D5 require, each with the reason in its comment. `stackweaver_apply_refusals_test.go` takes the schema version 2 and dynamic fixtures.
- [x] T8 `internal/stackweaver/ansible_schedule.go`, `internal/provider/resource_stackweaver_ansible_schedule.go` - `extra_vars` a dynamic attribute at schema version 2 with the version 1 and version 0 upgraders of D5, launch values through the helper, D1's refusal order including an unknown type, and D4; T7 and the existing schedule unit suite pass (AC-01, AC-02, AC-03, AC-04, AC-05, AC-08)
      Evidence: rungs at de08475 all pass; T7's tests and the existing schedule unit suite pass.
- [x] T9 `internal/provider/acceptance_helpers_test.go` - a helper that builds a filesystem mirror of provider 0.5.0 to 0.7.2 from the GitHub release zips, each checked against its `SHA256SUMS`, and writes the `TF_CLI_CONFIG_FILE` that uses it; a unit test of the checksum refusal passes (AC-04)
      Evidence: `go test ./internal/provider/ -run TestProviderMirrorRefusesWrongSum -count=1 -v` passes (a tampered zip and an unlisted zip are refused). A manual probe with the same CLI configuration on Terraform v1.17.2 installed v0.7.2 from the mirror, whose zip matched the release's SHA256SUMS (13e19fc8...), and v0.4.1 from the Registry (signed, key D61B8A7F2C06BAB6) under the one source address. The test is a plain unit test: names starting `TestAcc` do not run without `TF_ACC`.
- [x] T10 `internal/provider/stackweaver_ansible_variables_test.go` - acceptance `TestAccStackweaverAnsibleVariables_types`, `_otherWriter`, `_inexactNumber` and `_concurrentEdit` as the Test Plan describes; they pass on slot 4 (AC-01, AC-02, AC-03, AC-05)
      Evidence: on slot 4 (Stackweaver 235b96131, Terraform v1.17.2) at e72361f: TestAccStackweaverAnsibleVariables_types, _otherWriter, _inexactNumber (known at plan, from sensitive input variables) and _concurrentEdit pass; at ba75292 the existing host, group, inventory, job template and schedule acceptance suites (37 tests) pass.
- [x] T11 `internal/provider/stackweaver_ansible_variables_test.go` - acceptance `TestAccStackweaverAnsibleVariables_upgrade` with its typed, matching, typed-collection, refused and VCS host subtests for every version from 0.4.0 to 0.7.2; it passes on slot 4 (AC-04)
      Evidence: on slot 4 (Stackweaver 235b96131, Terraform v1.17.2): the typed, matching, typed-collection and rounded subtests for 0.4.0 to 0.7.2 (29) pass at ba75292, whose code differs from 34ffd98 only by lint fixes; 0.4.1 and 0.7.2 VCS host pass at e72361f; 0.4.0 refused legacy config passes at 6e18fff.
- [x] T12 `website/docs/r/ansible_{inventory,host,group,job_template,schedule}.html.markdown` - the D7 argument descriptions, examples and number limit, and the schedule page's upgrade section rewritten to D5; the AC-06 procedure passes for the registry pages (AC-06)
      Evidence: each of the five pages describes the argument as an object whose values keep their JSON type, states the 64-bit limit with `9007199254740993` as the example to quote, and shows an example holding a number, a list and a nested object; the host page adds the VCS file-type rule and the schedule page Stackweaver's `config.extra_vars must be an object` refusal and the rewritten upgrade section (the stored number kept as written, quoted digits replacing it). `grep -n "Values are strings\|becomes a string\|its JSON text"` over the five pages finds nothing.
- [x] T13 `spec/resources/stackweaver_ansible_{inventory,host,group,job_template,schedule}.md` - the argument type `dynamic / jsonb`, the D4 limit and the upgrade in each spec; the AC-06 procedure passes for the specs (AC-06)
      Evidence: each spec's schema row gives the argument as `dynamic / jsonb` (the schedule's `dynamic`) with the typed values and the D4 limit, the host's the VCS file-type rule, the schedule's the `config.extra_vars must be an object` refusal after the type rule; each gains a numbered criterion for the typed round trip, the plan-time refusal and the upgrade; the schedule's upgrade paragraph describes schema version 2 and D5. `go test ./internal/provider/ -run 'TestScheduleSpecMatchesSchema|TestScheduleExampleUsesSchema' -count=1` passes.
- [x] T14 `README.md` - the D7 upgrade note and the existing schedule upgrade section rewritten to D5; the AC-06 procedure passes for the README (AC-06)
      Evidence: README gains "Upgrading from 0.7.x and earlier: Ansible variables keep their type", covering the first plan in both directions, the typed-map resend, quoting a literal and `tostring(...)` for an expression, the VCS host's file types, the playbook-visible type change and saving state before the first apply; its 0.6.x schedule section now says the stored number is kept as written and quoted digits replace it, with no string-conversion or corrective-update wording left (`grep -n "becomes a string\|its JSON text" README.md` finds nothing).

## Open Questions

None.

The owner capped this feature's spec reviews after R-12 on 2026-12-14 (relayed by the orchestrating
session): a pass whose only blocking findings are proof or wording points is applied in place and
accepted as an owner exception, as G1's option B was. The owner accepted this feature at `3830f22` on
2026-12-14 under option B, in their words: "accept #55 at 3830f22 under option B" (relayed by the
orchestrating session). Option B is an owner exception to the rule that only a spec review with no
blocking finding is accepted: R-12's one blocking finding, a test fixture the API refuses to create, and
its two should-fix findings were applied in `3830f22` without a further review.

On 2026-12-14 the owner decided AC-02's residual, in their words: "#55 AC-02 residual on provider #84"
(relayed by the orchestrating session). Every variable type reads correctly on refresh and import; what
stays open is that importing a project-scoped inventory whose configuration sets `project_id` plans a
replacement, because the inventory read returns no project. That gap predates this feature and is tracked
in provider #84 and michielvha/stackweaver#1340.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |
| 2026-12-14 | R-1 | spec | `b1eff7f` | gpt-6.2-sol | procedural | 10 blocking, 2 should-fix; all applied in the next commit |
| 2026-12-14 | R-2 | spec | `30bbb62` | gpt-6.2-sol | procedural | 7 blocking, 2 should-fix; applied in the next commit, F-01 as a stated limit that replaces the R-1 replacement guard |
| 2026-12-14 | R-3 | spec | `3e08c5f` | gpt-6.2-sol | procedural | 5 blocking, 2 should-fix; all applied in the next commit |
| 2026-12-14 | R-4 | spec | `b01f9ce` | gpt-6.2-sol | procedural | 1 blocking, 2 should-fix; all applied in the next commit |
| 2026-12-14 | R-5 | spec | `354a98b` | gpt-6.2-sol | procedural | 3 blocking; convergence trigger fired (3 after 1); owner chose keep going (relayed by the orchestrator), all applied in the next commit |
| 2026-12-14 | R-6 | spec | `9a96491` | gpt-6.2-sol | procedural | 2 blocking, 2 should-fix; all applied in the next commit |
| 2026-12-14 | R-7 | spec | `447dcdc` | gpt-6.2-sol | procedural | 1 blocking, 2 should-fix; all applied in the next commit |
| 2026-12-14 | R-8 | spec | `dc7c695` | gpt-6.2-sol | procedural | 1 blocking, 2 should-fix (test-plan and upgrade-note points, applied in place under the orchestrator's standing instruction after R-5); all applied in the next commit |
| 2026-12-14 | R-9 | spec | `ca29586` | gpt-6.2-sol | procedural | 1 blocking, 3 should-fix (upgrade-note and test-plan points, applied in place under the orchestrator's standing instruction); all applied in the next commit |
| 2026-12-14 | R-10 | spec | `1cfe9d0` | gpt-6.2-sol | procedural | 1 blocking, 2 should-fix (criterion wording and proof points, applied in place under the orchestrator's standing instruction); all applied in the next commit |
| 2026-12-14 | R-11 | spec | `231bce5` | gpt-6.2-sol | procedural | 1 blocking, 2 should-fix (criterion wording and proof points, applied in place under the orchestrator's standing instruction); all applied in the next commit |
| 2026-12-14 | R-12 | spec | `ff7041d` | gpt-6.2-sol | procedural | 1 blocking, 2 should-fix, all test fixtures or wording; applied in place in the next commit; review capped here by the orchestrator, acceptance requested as an owner exception (G1 option B) |
| 2026-12-14 | R-12 | spec | `3830f22` | n/a | n/a | accepted by owner |
| 2026-12-14 | R-13 | implementation | `80d1ab9` | gpt-6.2-sol | procedural | AC-02, AC-06 and AC-08 not met; AC-01, AC-03, AC-04 and AC-05 not verified (no slot reachable from the review) |
| 2026-12-14 | R-14 | implementation | `a5d1907` | gpt-6.2-sol | procedural | AC-01, AC-03, AC-04, AC-05 and AC-08 met; AC-02 not met (import with project_id plans a replacement, provider #84); AC-06 not met (README history wording, integer limit wording) |
| 2026-12-14 | R-15 | implementation | `434c3ca` | gpt-6.2-sol | procedural | AC-01, AC-03, AC-04, AC-06 and AC-08 met; AC-02 not met (provider #84, residual pending the owner); AC-05 not met (a typed-null schedule extra_vars resends config); F-01 should-fix (late refusal wording) |
| 2026-12-14 | R-16 | implementation | `272823a` | gpt-6.2-sol | procedural | every criterion met except AC-02 (provider #84, residual pending the owner); F-01 should-fix (late refusal and destroy-first replacement wording), applied in the next commit |
| 2026-12-14 | R-17 | implementation | `6ec8e17` | gpt-6.2-sol | procedural | AC-08 not met (an unknown typed extra_vars refused at plan on a playbook_sync schedule, F-01 blocking); AC-02 residualised; others met; F-02, F-03 should-fix and F-04 nit applied in the next commits |
| 2026-12-14 | R-18 | implementation | `db9b4f6` | gpt-6.2-sol | procedural | every criterion met except AC-02, residualised on provider #84 by the owner; no findings |

### R-18

CRITERION: AC-01 A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each object's `GET` route shows, and the plan after apply is empty. Each of the five resources that leaves the argument out settles as it does today (an empty object for `variables` and the job template, null for the schedule) with an empty plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_types` passed uncached on isolated slot 4 with Terraform 1.17.2. The five GET responses and typed state checks matched the mixed fixture, including both decimals. The omitted arguments produced the expected defaults and empty follow-up plans. The three native request-body tests also passed.

CRITERION: AC-02 A variable value of any JSON type that another client stored on any of the five objects reads into Terraform state with that JSON type after a refresh and after an import, never as text; a configuration stating the same values plans no change.
VERDICT: not met
EVIDENCE: `TestAccStackweaverAnsibleVariables_otherWriter` passed with `project_id` omitted from the inventory import configuration. A separate live import plan kept the inventory's existing project in configuration and verified the mixed variable types. Terraform planned `[delete create]` with `project_id` as the replacement path. The probe stopped at plan and reproduced the residual recorded on provider #84.

CRITERION: AC-03 A configured number Stackweaver cannot store exactly, at any depth of any of the five arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name and tells the user to write the value as a string, so a number or key that reaches the argument through a sensitive input variable never appears in the diagnostics Terraform renders for plan or apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the number is known there, even beside an unknown member, and during apply, before the request that would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come first, and when the schedule's type is unknown at plan all three wait until Create.
VERDICT: met
EVIDENCE: `TestAnsibleVariablesExactNumbers`, `TestAnsibleVariablesLateNumberSendsNothing`, `TestScheduleLateTypeLaunchChecks` and `TestAccStackweaverAnsibleVariables_inexactNumber` passed uncached. The live test checked plan refusals for all five resources and confirmed that neither the sensitive key nor the number appeared in Terraform's plan or apply diagnostics. Request recorders saw zero requests from all five Create and Update paths on late refusal. The schedule tests confirmed the refusal order and deferred the launch checks when the type was unknown.

CRITERION: AC-04 State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 wrote for each of the five resources upgrades without error and without losing a variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is empty; a configuration passing an unchanged `map(string)` module input plans one in-place update that resends the same values, after which the next plan is empty.
VERDICT: met
EVIDENCE: All 32 `TestAccStackweaverAnsibleVariables_upgrade` cases passed uncached on slot 4. They covered all eight releases, matching plans, in-place numeric updates, typed-map resends, rounded legacy schedule numbers and VCS host types. The live legacy-config case refused the unknown key, named the schedule and returned to the old provider. The schedule upgrade unit tests also passed for unreadable config and wrong-shaped launch values.

CRITERION: AC-05 A host or group update that does not change `variables`, and a schedule update that does not change a launch value, send no `variables` member or `config`; one that changes it sends the whole typed object; and a typed edit another writer makes to a host's or group's `variables` or a schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that apply successful, is kept in Stackweaver, and shows on the next refresh.
VERDICT: met
EVIDENCE: The changed-only update and state-preservation unit tests passed uncached, including `TestScheduleTypedNullExtraVarsSettles`. `TestAccStackweaverAnsibleVariables_concurrentEdit` passed on slot 4. All three applies succeeded, and the GET responses and refreshed plans showed the other writer's numeric `n = 7`.

CRITERION: AC-06 The registry pages of the five resources describe the argument as an object of any JSON values with an example holding a number, a list and a nested object and with the number limit; the five per-resource specs give its type as dynamic with the number limit and the upgrade; no page, spec or README section still says the values are strings; and the README carries the upgrade note of D7.
VERDICT: met
EVIDENCE: Read the five registry pages, five resource specs and README at `db9b4f6`. Each registry page has all three example shapes and the numeric round-trip limit. Each spec documents the dynamic type, limit and upgrade. The README covers both update directions, the typed-map resend, quoted literals, `tostring(...)`, rounded legacy schedule numbers, VCS host types, playbook behavior and rollback. String-only descriptions refer to earlier releases.

CRITERION: AC-08 The schedule refuses launch values of any shape on a type other than `job_template` with its existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object with a message starting "config.extra_vars must be an object"; both refusals take precedence over the number check of AC-03. (AC-07 named the documentation criterion at `30bbb62` and is not reused, R-2 F-09.)
VERDICT: met
EVIDENCE: The schedule refusal unit and acceptance tests passed uncached. Their messages and refusal order matched `core/services/ansible/schedule_config.go:40-63` at Stackweaver `235b96131`. `TestScheduleUnknownTypedExtraVarsWaits` passed at the target and failed when run against the pre-fix code in a scratch overlay. A live Terraform probe applied a `playbook_sync` schedule whose typed `extra_vars` was unknown at plan and resolved to null. The next plan was empty.

### R-17

CRITERION: AC-01 A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each object's `GET` route shows, and the plan after apply is empty. Each of the five resources that leaves the argument out settles as it does today (an empty object for `variables` and the job template, null for the schedule) with an empty plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_types` passed uncached at `6ec8e17` on isolated Stackweaver slot 4 with Terraform 1.17.2. The test checked all five GET responses and Terraform state, including both decimals. The omitted arguments produced the expected defaults and empty follow-up plans.

CRITERION: AC-02 A variable value of any JSON type that another client stored on any of the five objects reads into Terraform state with that JSON type after a refresh and after an import, never as text; a configuration stating the same values plans no change.
VERDICT: not met
EVIDENCE: `TestAccStackweaverAnsibleVariables_otherWriter` passed at `6ec8e17` with `project_id` omitted from the inventory import configuration. A separate live run retained the existing project in the import fixture. Terraform preserved the mixed variable types but planned `["delete","create"]` and marked `project_id` as forcing replacement. The replacement plan was never applied. This reproduces the owner-recorded residual on provider #84.

CRITERION: AC-03 A configured number Stackweaver cannot store exactly, at any depth of any of the five arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name and tells the user to write the value as a string, so a number or key that reaches the argument through a sensitive input variable never appears in the diagnostics Terraform renders for plan or apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the number is known there, even beside an unknown member, and during apply, before the request that would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come first, and when the schedule's type is unknown at plan all three wait until Create.
VERDICT: met
EVIDENCE: `TestAnsibleVariablesExactNumbers`, `TestAnsibleVariablesLateNumberSendsNothing`, `TestScheduleLateTypeLaunchChecks` and `TestAccStackweaverAnsibleVariables_inexactNumber` passed uncached at `6ec8e17`. The live test checked plan refusals for all five resources and confirmed that neither the sensitive key nor the number appeared in Terraform's plan or apply diagnostics. Request recorders saw zero requests from the five Create and Update paths on late refusal. The schedule checks confirmed the refusal order and deferred the launch checks when the type was unknown.

CRITERION: AC-04 State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 wrote for each of the five resources upgrades without error and without losing a variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is empty; a configuration passing an unchanged `map(string)` module input plans one in-place update that resends the same values, after which the next plan is empty.
VERDICT: met
EVIDENCE: All 32 `TestAccStackweaverAnsibleVariables_upgrade` subtests passed uncached at `6ec8e17`, covering all eight releases, both VCS host fixtures, matching plans, typed updates and typed map upgrades. A supplemental host check confirmed the original strings are sent once. A separate Terraform 1.17.2 run with synthetic version 0 state rejected unreadable JSON, an unknown key, and wrong-shaped `extra_vars` and `limit`. Each diagnostic named the schedule, and each state file remained byte-for-byte unchanged.

CRITERION: AC-05 A host or group update that does not change `variables`, and a schedule update that does not change a launch value, send no `variables` member or `config`; one that changes it sends the whole typed object; and a typed edit another writer makes to a host's or group's `variables` or a schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that apply successful, is kept in Stackweaver, and shows on the next refresh.
VERDICT: met
EVIDENCE: The changed-only update and state-preservation unit tests passed uncached at `6ec8e17`, including `TestScheduleTypedNullExtraVarsSettles`. `TestAccStackweaverAnsibleVariables_concurrentEdit` passed on slot 4. Each apply succeeded, and both the subsequent GET and the refreshed plan showed the other writer's numeric `n = 7` on all three resources.

CRITERION: AC-06 The registry pages of the five resources describe the argument as an object of any JSON values with an example holding a number, a list and a nested object and with the number limit; the five per-resource specs give its type as dynamic with the number limit and the upgrade; no page, spec or README section still says the values are strings; and the README carries the upgrade note of D7.
VERDICT: met
EVIDENCE: Read and checked the five registry pages, five resource specs and README at `6ec8e17`. All five registry examples contain the required shapes, and all five specs document the dynamic type, numeric limit and upgrade. The README covers both migration directions, typed map resend, quoted literals, `tostring(...)`, rounded legacy schedule numbers, VCS host types, playbook behavior and rollback.

CRITERION: AC-08 The schedule refuses launch values of any shape on a type other than `job_template` with its existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object with a message starting "config.extra_vars must be an object"; both refusals take precedence over the number check of AC-03. (AC-07 named the documentation criterion at `30bbb62` and is not reused, R-2 F-09.)
VERDICT: not met
EVIDENCE: The schedule acceptance and unit tests at `6ec8e17` passed for supplied launch values, including the refusal order. In a separate Terraform 1.17.2 plan, a `playbook_sync` schedule with `extra_vars = tomap(terraform_data.late.id == "" ? { example = "value" } : null)` got the launch-values refusal even though the expression evaluates to null. The pre-feature provider at `6114368` planned the same schedule with no launch values. The probe used a loopback discovery fixture and did not apply the schedule.

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: `internal/provider/resource_stackweaver_ansible_schedule.go:124`, `ValidateConfig`, and Test Plan AC-08
EVIDENCE: `scheduleLaunchValues.any` checks whether the dynamic wrapper is unknown, but treats an unknown map inside it as present. `ValidateConfig` can therefore reject an omitted launch value before Create can inspect the resolved value. A temporary overlay that also checked `IsUnderlyingValueUnknown` restored the valid plan and still refused a known map on the same schedule type.
PROPOSAL: Defer the launch-value refusal when the underlying value is unknown. Add a Terraform regression test for a typed expression that resolves to null on a `playbook_sync` schedule.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: The `variables` or `extra_vars` schema row in each of the five Ansible resource specs
EVIDENCE: Each row says a late inexact number fails during apply "before any request". `README.md:165` and Design D4 document the narrower guarantee. Terraform can already have deleted the old object in a destroy-first replacement before the provider refuses the new number.
PROPOSAL: Align the five rows with the README. Say that the refusal comes before the request that would send the number and that an earlier replacement delete can already have occurred.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: `plan/features/ansible-variable-types.md:98`, Context / Owner summary
EVIDENCE: The summary says none of the proof has run and asks for acceptance. The document records the owner's acceptance at `3830f22`, and this review ran the live and unit checks at `6ec8e17`.
PROPOSAL: Update the owner summary with the recorded acceptance, the observed verification and the remaining AC-02 and AC-08 outcomes.

FINDING: F-04
KIND: factual
SEVERITY: nit
WHERE: `README.md:154` and `README.md:157`
EVIDENCE: The upgrade note predicts one in-place update for each changed variable value. Terraform plans one update per affected resource, and the provider sends its whole variable object in that update.
PROPOSAL: Describe one in-place update per resource whose configured values differ from what Stackweaver stores.

### R-16

CRITERION: AC-01 A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each object's `GET` route shows, and the plan after apply is empty. Each of the five resources that leaves the argument out settles as it does today (an empty object for `variables` and the job template, null for the schedule) with an empty plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_types` passed uncached at `272823a` with Terraform 1.17.2 on isolated Stackweaver slot 4. All five GET responses and Terraform state held the expected types and values, including both decimals. The omitted arguments produced the expected defaults and empty follow-up plans. The three native request-body tests passed.

CRITERION: AC-02 A variable value of any JSON type that another client stored on any of the five objects reads into Terraform state with that JSON type after a refresh and after an import, never as text; a configuration stating the same values plans no change.
VERDICT: not met
EVIDENCE: `TestAccStackweaverAnsibleVariables_otherWriter` passed at `272823a` with `project_id` omitted from the inventory import configuration. A separate live run changed only the test fixture to keep the inventory's existing project in that configuration. Terraform preserved the mixed variable types but planned `["delete","create"]` and marked `project_id` as forcing replacement. The inventory GET omits the project relationship, and `internal/provider/resource_stackweaver_ansible_inventory.go:263` requires replacement when `project_id` changes. The replacement plan was never applied.

CRITERION: AC-03 A configured number Stackweaver cannot store exactly, at any depth of any of the five arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name and tells the user to write the value as a string, so a number or key that reaches the argument through a sensitive input variable never appears in the diagnostics Terraform renders for plan or apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the number is known there, even beside an unknown member, and during apply, before the request that would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come first, and when the schedule's type is unknown at plan all three wait until Create.
VERDICT: met
EVIDENCE: `TestAnsibleVariablesExactNumbers`, `TestAnsibleVariablesLateNumberSendsNothing`, `TestScheduleLateTypeLaunchChecks` and `TestAccStackweaverAnsibleVariables_inexactNumber` passed uncached at `272823a`. Request recorders saw zero requests from the five Create and Update paths on late refusal. The live test checked known numbers on all five resources and confirmed that neither the sensitive key nor the number appeared in the host's plan or apply diagnostics.

CRITERION: AC-04 State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 wrote for each of the five resources upgrades without error and without losing a variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is empty; a configuration passing an unchanged `map(string)` module input plans one in-place update that resends the same values, after which the next plan is empty.
VERDICT: met
EVIDENCE: All 32 subtests of `TestAccStackweaverAnsibleVariables_upgrade` passed uncached at `272823a`, covering all eight releases, both VCS host fixtures, typed updates, matching plans and typed-map upgrades. The registered upgrader tests passed for valid and refused legacy state. Two scratch checks confirmed that the host update options resend the original strings once and that the old provider still plans no change and sees the original schedule ID after a refused upgrade.

CRITERION: AC-05 A host or group update that does not change `variables`, and a schedule update that does not change a launch value, send no `variables` member or `config`; one that changes it sends the whole typed object; and a typed edit another writer makes to a host's or group's `variables` or a schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that apply successful, is kept in Stackweaver, and shows on the next refresh.
VERDICT: met
EVIDENCE: The changed-only unit checks and `TestAccStackweaverAnsibleVariables_concurrentEdit` passed uncached at `272823a`. The live apply succeeded, and the following GET and refreshed plan showed the other writer's numeric `n = 7` on all three resources. `TestScheduleTypedNullExtraVarsSettles` passed at `272823a` and failed against the pre-fix code in a scratch overlay, which sent `config: {}` and lost the typed null on refresh.

CRITERION: AC-06 The registry pages of the five resources describe the argument as an object of any JSON values with an example holding a number, a list and a nested object and with the number limit; the five per-resource specs give its type as dynamic with the number limit and the upgrade; no page, spec or README section still says the values are strings; and the README carries the upgrade note of D7.
VERDICT: met
EVIDENCE: Read the five registry pages, five per-resource specs and README at `272823a`. Each page showed all three example shapes and the numeric round-trip limit. Each spec documented the dynamic type and upgrade. The README covered both migration directions, typed-map resend, quoted literals, `tostring(...)`, rounded legacy schedule numbers, VCS host types, playbook behavior and rollback.

CRITERION: AC-08 The schedule refuses launch values of any shape on a type other than `job_template` with its existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object with a message starting "config.extra_vars must be an object"; both refusals take precedence over the number check of AC-03. (AC-07 named the documentation criterion at `30bbb62` and is not reused, R-2 F-09.)
VERDICT: met
EVIDENCE: `TestScheduleExtraVarsMustBeObject`, `TestScheduleLateTypeLaunchChecks`, `TestScheduleTypedNullExtraVarsIsOmitted` and `TestAccStackweaverAnsibleSchedule_launchValues` passed uncached at `272823a`. A scratch extension verified that an inexact scalar and a list containing an inexact number receive the shape refusal. Both messages and their order matched `core/services/ansible/schedule_config.go:40-63` at Stackweaver `235b96131`.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: `README.md:166` and the variable argument descriptions on the five registry pages
EVIDENCE: The docs say an inexact number discovered during apply fails "before anything is sent." The feature's Scope at `plan/features/ansible-variable-types.md:212` says Terraform can delete the original object before the replacement's Create receives and refuses that number. The schedule registry page also documents the default destroy-first order at line 139.
PROPOSAL: Say that apply rejects the number before the request that would send it. Explain that Terraform may already have deleted the original object during a destroy-first replacement.

### R-15

CRITERION: AC-01 A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each object's `GET` route shows, and the plan after apply is empty. Each of the five resources that leaves the argument out settles as it does today (an empty object for `variables` and the job template, null for the schedule) with an empty plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_types` passed uncached at `434c3ca` on Stackweaver slot 4 (`235b96131`) with Terraform 1.17.2. All five GETs returned the expected types and numbers, including both decimals. The test confirmed the omitted defaults and empty follow-up plans.

CRITERION: AC-02 A variable value of any JSON type that another client stored on any of the five objects reads into Terraform state with that JSON type after a refresh and after an import, never as text; a configuration stating the same values plans no change.
VERDICT: not met
EVIDENCE: `TestAccStackweaverAnsibleVariables_otherWriter` passed at `434c3ca`, with `project_id` omitted from the inventory import step at `internal/provider/stackweaver_ansible_variables_test.go:720`. A separate Terraform import plan at the same commit, using a local mock of the inventory GET response at Stackweaver `235b96131`, preserved the mixed variable types but planned `["delete","create"]` when the configuration stated the inventory's existing project. The plan named `project_id` as the replacement path. The API response omits the project relationship, and the provider requires replacement when `project_id` changes.

CRITERION: AC-03 A configured number Stackweaver cannot store exactly, at any depth of any of the five arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name and tells the user to write the value as a string, so a number or key that reaches the argument through a sensitive input variable never appears in the diagnostics Terraform renders for plan or apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the number is known there, even beside an unknown member, and during apply, before the request that would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come first, and when the schedule's type is unknown at plan all three wait until Create.
VERDICT: met
EVIDENCE: `TestAnsibleVariablesExactNumbers`, `TestAnsibleVariablesLateNumberSendsNothing`, `TestScheduleLateTypeLaunchChecks` and `TestAccStackweaverAnsibleVariables_inexactNumber` passed uncached at `434c3ca`. The unit tests checked fixed diagnostic text, zero requests from all five resources on late refusal, and schedule refusal order after the type resolved. The live test checked plan refusals and confirmed that neither the sensitive key nor the number appeared in Terraform's plan or apply errors.

CRITERION: AC-04 State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 wrote for each of the five resources upgrades without error and without losing a variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is empty; a configuration passing an unchanged `map(string)` module input plans one in-place update that resends the same values, after which the next plan is empty.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_upgrade` passed all 32 subtests at `434c3ca` on slot 4 with Terraform 1.17.2. The run covered all eight releases, matching configurations, typed updates, typed-map resends, legacy rounded schedule numbers, the refused legacy config, and VCS host imports from 0.4.1 and 0.7.2. The old provider could still use the schedule state after the refused upgrade. The uncached unit suite also passed the string-map and legacy schedule conversion checks.

CRITERION: AC-05 A host or group update that does not change `variables`, and a schedule update that does not change a launch value, send no `variables` member or `config`; one that changes it sends the whole typed object; and a typed edit another writer makes to a host's or group's `variables` or a schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that apply successful, is kept in Stackweaver, and shows on the next refresh.
VERDICT: not met
EVIDENCE: `TestAccStackweaverAnsibleVariables_concurrentEdit` and the changed-only unit checks passed at `434c3ca`. In a separate Terraform 1.17.2 probe against a loopback mock, an imported schedule had empty config and `extra_vars = tomap(null)`. Apply sent `config: {}` despite no change to any launch value, and the next plan proposed the same update. Literal `null` produced a no-op plan. `internal/provider/resource_stackweaver_ansible_schedule.go:294` compares the two null representations as different values. Stackweaver `235b96131`, `core/services/ansible/scheduler.go:1205`, replaces stored config when that member is sent.

CRITERION: AC-06 The registry pages of the five resources describe the argument as an object of any JSON values with an example holding a number, a list and a nested object and with the number limit; the five per-resource specs give its type as dynamic with the number limit and the upgrade; no page, spec or README section still says the values are strings; and the README carries the upgrade note of D7.
VERDICT: met
EVIDENCE: Read all five registry pages, all five per-resource specs and the README at `434c3ca`. The examples contain all three required shapes, the specs describe the dynamic type and upgrade, and the number limit describes the round trip. The README covers both migration directions, typed-map resend, quoted literals and expressions, rounded legacy schedule numbers, VCS host types and rollback.

CRITERION: AC-08 The schedule refuses launch values of any shape on a type other than `job_template` with its existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object with a message starting "config.extra_vars must be an object"; both refusals take precedence over the number check of AC-03. (AC-07 named the documentation criterion at `30bbb62` and is not reused, R-2 F-09.)
VERDICT: met
EVIDENCE: `TestScheduleExtraVarsMustBeObject`, `TestScheduleLateTypeLaunchChecks`, `TestScheduleTypedNullExtraVarsIsOmitted` and `TestAccStackweaverAnsibleSchedule_launchValues` passed uncached at `434c3ca`. The tests confirmed the type refusal before shape or precision, the job-template shape refusal, and omission of a typed null from the launch object. The refusal sentences and order match Stackweaver `235b96131`, `core/services/ansible/schedule_config.go:40`.

FINDING: F-01
KIND: factual
SEVERITY: should-fix
WHERE: README migration note and the variable argument descriptions on all five registry pages
EVIDENCE: `README.md:165` and the registry pages say an inexact number fails at plan. The sensitive late-input case in `TestAccStackweaverAnsibleVariables_inexactNumber` passed at `434c3ca` by confirming the plan succeeded and apply returned the refusal.
PROPOSAL: Say that a known inexact number fails at plan and a number that becomes known later fails during apply.

### R-14

CRITERION: AC-01 A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each object's `GET` route shows, and the plan after apply is empty. Each of the five resources that leaves the argument out settles as it does today (an empty object for `variables` and the job template, null for the schedule) with an empty plan.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_types` passed uncached at `a5d1907` on acceptance slot 4 with Terraform 1.17.2. The test checked each object's GET response and typed Terraform state, then confirmed empty follow-up plans for both the mixed values and the omitted arguments. The native request-body tests for inventory, host and group also passed.

CRITERION: AC-02 A variable value of any JSON type that another client stored on any of the five objects reads into Terraform state with that JSON type after a refresh and after an import, never as text; a configuration stating the same values plans no change.
VERDICT: not met
EVIDENCE: `TestAccStackweaverAnsibleVariables_otherWriter` passed uncached at `a5d1907`. Its inventory import step omits `project_id` (`internal/provider/stackweaver_ansible_variables_test.go:716-744`). A separate Terraform import plan with the provider built at `a5d1907` and a local fixture matching the inventory GET response at Stackweaver `235b96131` preserved every variable type. With the existing project ID in configuration, the plan returned `["delete","create"]` and named `project_id` as the sole replacement path. No replacement was applied.

CRITERION: AC-03 A configured number Stackweaver cannot store exactly, at any depth of any of the five arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name and tells the user to write the value as a string, so a number or key that reaches the argument through a sensitive input variable never appears in the diagnostics Terraform renders for plan or apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the number is known there, even beside an unknown member, and during apply, before the request that would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come first, and when the schedule's type is unknown at plan all three wait until Create.
VERDICT: met
EVIDENCE: `TestAccStackweaverAnsibleVariables_inexactNumber`, `TestAnsibleVariablesExactNumbers`, `TestAnsibleVariablesLateNumberSendsNothing` and `TestScheduleLateTypeLaunchChecks` passed uncached at `a5d1907`. The live test checked refusals on all five resources, including a known inexact member beside an unknown one, and checked Terraform's rendered diagnostics for the sensitive plan and late apply cases. The unit tests checked the root diagnostic, zero requests on Create and Update for all five resources, and the order of the checks when the schedule type resolves during Create.

CRITERION: AC-04 State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 wrote for each of the five resources upgrades without error and without losing a variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is empty; a configuration passing an unchanged `map(string)` module input plans one in-place update that resends the same values, after which the next plan is empty.
VERDICT: met
EVIDENCE: All 32 `TestAccStackweaverAnsibleVariables_upgrade` subtests passed uncached at `a5d1907` on slot 4, including every listed release, the typed-map updates, rounded legacy schedule numbers, the legacy refusal and both VCS host fixtures. I traced the host's changed map through `hostUpdateOptions` into the native PATCH body. The upgrader unit tests passed. In a separate Terraform 1.17.2 probe, `plan -refresh=false` named the schedule for unreadable JSON, a wrong-shaped `extra_vars` and an unknown key. Each failure left its synthetic version 0 state file byte-for-byte unchanged.

CRITERION: AC-05 A host or group update that does not change `variables`, and a schedule update that does not change a launch value, send no `variables` member or `config`; one that changes it sends the whole typed object; and a typed edit another writer makes to a host's or group's `variables` or a schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that apply successful, is kept in Stackweaver, and shows on the next refresh.
VERDICT: met
EVIDENCE: The changed-only and state-preservation unit tests for the host, group and schedule passed uncached at `a5d1907`. `TestAccStackweaverAnsibleVariables_concurrentEdit` passed uncached on slot 4. Each apply succeeded, each GET retained the other writer's numeric `n = 7`, and each refreshed plan showed that number in the prior value and its removal in the proposed update.

CRITERION: AC-06 The registry pages of the five resources describe the argument as an object of any JSON values with an example holding a number, a list and a nested object and with the number limit; the five per-resource specs give its type as dynamic with the number limit and the upgrade; no page, spec or README section still says the values are strings; and the README carries the upgrade note of D7.
VERDICT: not met
EVIDENCE: The manual check at `a5d1907` found the mixed examples and dynamic spec entries on all five resources. `README.md:142-149` still says all earlier versions sent these values as strings and kept the same configuration syntax. `README.md:110-123` documents the legacy schedule's typed `config` values and required syntax change. The five registry pages also describe integers above `9007199254740992` as failing the round trip, while `terraform validate` with the built provider accepted `9007199254740994`.

CRITERION: AC-08 The schedule refuses launch values of any shape on a type other than `job_template` with its existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object with a message starting "config.extra_vars must be an object"; both refusals take precedence over the number check of AC-03. (AC-07 named the documentation criterion at `30bbb62` and is not reused, R-2 F-09.)
VERDICT: met
EVIDENCE: `TestScheduleExtraVarsMustBeObject`, `TestScheduleLateTypeLaunchChecks`, `TestScheduleTypedNullExtraVarsIsOmitted` and `TestAccStackweaverAnsibleSchedule_refusedAtApply` passed uncached at `a5d1907`. The type refusal preceded the shape and number refusals, matching Stackweaver `235b96131:core/services/ansible/schedule_config.go:40-63`. The typed-null test also confirmed that `tomap(null)` is accepted as omission and contributes no `extra_vars` key to the request.

### R-13

CRITERION: AC-01 A number (including the decimals `0.1` and `-2.5e-3`), boolean, null, list and nested object set in `variables` on an inventory, a host and a group, and in `extra_vars` on a job template and a `job_template` schedule, are stored by Stackweaver with those JSON types and numeric values, as each object's `GET` route shows, and the plan after apply is empty. Each of the five resources that leaves the argument out settles as it does today (an empty object for `variables` and the job template, null for the schedule) with an empty plan.
VERDICT: not verified
EVIDENCE: At 80d1ab9, the uncached inventory, host and group request-body tests and `TestAnsibleVariablesToRequest` passed. With `TF_ACC=1`, `TestAccStackweaverAnsibleVariables_types` skipped because the isolated Stackweaver hostname, token and organization were unavailable. The live GETs and empty plans were not observed.

CRITERION: AC-02 A variable value of any JSON type that another client stored on any of the five objects reads into Terraform state with that JSON type after a refresh and after an import, never as text; a configuration stating the same values plans no change.
VERDICT: not met
EVIDENCE: A Terraform import plan with the provider built at 80d1ab9 and a local test server matching the inventory GET response at Stackweaver 235b96131 preserved the imported variable types but planned `[delete, create]` for a project-scoped inventory. The response omits `project_id`, and configuring the existing project forces replacement. The inventory import step at `internal/provider/stackweaver_ansible_variables_test.go:748` explicitly permits a nonempty plan. No apply ran.

CRITERION: AC-03 A configured number Stackweaver cannot store exactly, at any depth of any of the five arguments, is refused with a provider diagnostic whose text is fixed apart from the argument's name and tells the user to write the value as a string, so a number or key that reaches the argument through a sensitive input variable never appears in the diagnostics Terraform renders for plan or apply (Terraform's own echo of a literal on the configuration line aside, D4): at plan when the number is known there, even beside an unknown member, and during apply, before the request that would send it, when it becomes known later. On a schedule the type and shape refusals of AC-08 come first, and when the schedule's type is unknown at plan all three wait until Create.
VERDICT: not verified
EVIDENCE: At 80d1ab9, `TestAnsibleVariablesExactNumbers`, `TestAnsibleVariablesLateNumberSendsNothing` and `TestScheduleLateTypeLaunchChecks` passed uncached. `TestAccStackweaverAnsibleVariables_inexactNumber` skipped because the isolated Stackweaver fixture was unavailable. The Terraform-rendered sensitive diagnostics at plan and apply were not observed.

CRITERION: AC-04 State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1 and 0.7.2 wrote for each of the five resources upgrades without error and without losing a variable, except a version 0 schedule whose config the existing upgrade refuses (a key other than the four launch values, a launch value of the wrong shape, or a config it cannot read), which fails with that upgrade's error naming the schedule and keeps its old state. A host of a VCS inventory whose configuration uses its file's types upgrades to the same types with no change planned. A configuration matching the values Stackweaver holds then plans no change; a configuration with `retries = 3` where Stackweaver holds `"3"` plans one in-place update per resource whose variables Stackweaver accepts updates for (all but a host of a VCS inventory, which keeps its repository file's types, D5), after which Stackweaver stores a number and the next plan is empty; a configuration passing an unchanged `map(string)` module input plans one in-place update that resends the same values, after which the next plan is empty.
VERDICT: not verified
EVIDENCE: At 80d1ab9, the uncached string-map and legacy schedule upgrade tests and `TestScheduleUpgradeThenRefreshReadsStoredNumber` passed. `TestAccStackweaverAnsibleVariables_upgrade` skipped because the isolated Stackweaver fixture was unavailable. The released-provider upgrades and their resulting plans were not observed.

CRITERION: AC-05 A host or group update that does not change `variables`, and a schedule update that does not change a launch value, send no `variables` member or `config`; one that changes it sends the whole typed object; and a typed edit another writer makes to a host's or group's `variables` or a schedule's `extra_vars` between plan and an apply that changes only another attribute leaves that apply successful, is kept in Stackweaver, and shows on the next refresh.
VERDICT: not verified
EVIDENCE: At 80d1ab9, the uncached changed-only update and state-preservation unit tests passed for the host, group and schedule. `TestAccStackweaverAnsibleVariables_concurrentEdit` skipped because the isolated Stackweaver fixture was unavailable. The concurrent edit through apply and refresh was not observed.

CRITERION: AC-06 The registry pages of the five resources describe the argument as an object of any JSON values with an example holding a number, a list and a nested object and with the number limit; the five per-resource specs give its type as dynamic with the number limit and the upgrade; no page, spec or README section still says the values are strings; and the README carries the upgrade note of D7.
VERDICT: not met
EVIDENCE: At 80d1ab9, all five registry pages require exact representation as a 64-bit floating-point value. An exact decimal comparison showed that neither `0.1` nor `-2.5e-3` equals its binary64 representation, while `TestAnsibleVariablesExactNumbers` passed both as D4 requires. The pages need to describe equality after the JSON round trip. `README.md:145-149` also says earlier versions stored every value as a string, contradicting its legacy schedule section at lines 115-122.

CRITERION: AC-08 The schedule refuses launch values of any shape on a type other than `job_template` with its existing message, and on a `job_template` schedule refuses an `extra_vars` that is not an object with a message starting "config.extra_vars must be an object"; both refusals take precedence over the number check of AC-03. (AC-07 named the documentation criterion at `30bbb62` and is not reused, R-2 F-09.)
VERDICT: not met
EVIDENCE: `TestScheduleExtraVarsMustBeObject` and `TestScheduleLateTypeLaunchChecks` passed at 80d1ab9. With the built provider, `terraform validate` accepted a `playbook_sync` schedule with the argument omitted or set to literal `null`, but issued the launch-values refusal for `extra_vars = tomap(null)`. A separate probe of `scheduleLaunchValues.config` also produced `extra_vars: null` for a typed null on the job-template path. The presence and request checks at `internal/provider/resource_stackweaver_ansible_schedule.go:128-142` need to treat an underlying null as an omitted launch value.

### R-12

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-04, refused schedule subtest
EVIDENCE: The new subtest creates a schedule with `config.other` through provider 0.4.0. On the specified acceptance slot, Stackweaver `235b96131` calls `scheduleLaunchOverrides` before storing the schedule (`core/services/ansible/scheduler.go:1099-1108`). That validator rejects `other` (`core/services/ansible/schedule_config.go:77-86`), so the test stops before the provider switch. The final refreshed plan also cannot establish that the state file was preserved, because 0.4.0 can reconstruct `config` from the API on read (`internal/provider/resource_stackweaver_ansible_schedule.go:383-386` at `v0.4.0`).
PROPOSAL: Create a supported schedule in the isolated slot, seed the legacy config on that row, and import it with 0.4.0 into the state the upgrade will use. Verify that the failed plan reports the schedule ID and `other`, then compare the state file before and after the failure.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D5, Acceptance Criteria AC-04, Test Plan AC-04
EVIDENCE: The revised upgrade description lists unreadable config and unknown keys. The existing upgrader also refuses valid JSON objects whose supported keys have the wrong shape, such as `{"limit":3}` or `{"extra_vars":[]}` (`internal/provider/resource_stackweaver_ansible_schedule.go:160-164,183-188,849-851`). Provider 0.4.0 accepted and sent those objects to older Stackweaver (`internal/provider/resource_stackweaver_ansible_schedule.go:216-246` at `v0.4.0`, and `core/services/ansible/scheduler.go:625-655` at `be102f244`). The new proof covers unreadable JSON and unknown keys, so it could pass if the new upgrader silently discarded a recognized key with an invalid value.
PROPOSAL: Name this refusal in D5 and AC-04, and mention the legacy configs that can stop an upgrade in the owner summary. Test a non-object `extra_vars` and a non-string launch field through the registered version 0 upgrader, asserting that each error names the schedule and the field.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-04, VCS host subtest
EVIDENCE: The new subtest writes the host variables through SQL on a VCS inventory. Stackweaver `235b96131` queues an initial sync when a VCS inventory has a connection, repository and path (`backend/internal/api/v2/handlers/ansible/inventories.go:435-458`), and the file sync owns the host variables (`core/services/ansible/inventory.go:463-466`). The proposed setup leaves the SQL values open to being overwritten before the old provider imports the host or the new provider refreshes it.
PROPOSAL: Use a fixture file containing both `n: 3` and `s: "3"`, wait for the sync to finish, and verify both types through the API. Assert that the old provider's import is persisted with both values as strings before switching providers.

### R-11

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Scope, Design D5, Acceptance Criteria AC-04, Test Plan AC-04
EVIDENCE: AC-04 says all state written by the listed releases upgrades without error. D5 preserves the version 0 upgrader's refusal for unrecognized config keys (`internal/provider/resource_stackweaver_ansible_schedule.go:835-847`). Provider v0.4.0 sent arbitrary config objects and kept the configured JSON in state (`internal/provider/resource_stackweaver_ansible_schedule.go:216-246,383-386` at that tag). Stackweaver `be102f244` stored those objects (`core/services/ansible/scheduler.go:625-655`). A schedule created with an extra config key could therefore have valid legacy state that the proposed upgrader must refuse. The successful fixtures in AC-04 only use supported keys.
PROPOSAL: Qualify the upgrade guarantee to cover legacy configs the existing upgrader accepts. Add a fixture for a valid legacy JSON object with an unrecognized key and verify that the upgrade reports the key while preserving the original state.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D5 and D7, Acceptance Criteria AC-04 and AC-06, Test Plan AC-04 and AC-06
EVIDENCE: This revision adds the VCS host's file types to AC-04, but the live upgrade proof creates its host in a static inventory. Stackweaver `235b96131`, `core/services/ansible/inventory.go:463-489`, permits an equal resend on a VCS host and refuses a change of type. The static fixture and the documentation check can both pass if the upgraded provider fails to converge when a VCS host's configuration matches the file.
PROPOSAL: Add one upgrade case for an imported VCS host whose file contains both a numeric value and a quoted numeric value. Require an empty refreshed plan with matching HCL types and verify that both types are preserved in state.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D5 and D7, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: `README.md:115-116` and `website/docs/r/ansible_schedule.html.markdown:222-224` each say that a rounded number is an exception that plans an in-place update. The revised AC-06 procedure can pass if those sentences remain, the advice to configure the original digits is deleted, and each section links to the new example. The local text would still contradict D5's empty refreshed plan when the configuration uses the stored number.
PROPOSAL: Require the documentation check to remove the rounded-number exception from both upgrade sections and verify that each section agrees with the linked migration example.

### R-10

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D5 and D7, Acceptance Criteria AC-04 and AC-06, Test Plan AC-04 and AC-06
EVIDENCE: This revision uses a static inventory for the successful AC-04 test and explains the VCS refusal in D5. AC-04 still promises that `retries = 3` replaces `"3"` on every resource. On a VCS host, Stackweaver `235b96131`, `core/services/ansible/inventory.go:463-489`, refuses that update, and the static fixture can pass while the criterion remains unmet for VCS hosts. The new fixture description also implies that VCS group variables cannot be edited, although `inventory.go:582-607` permits a variables-only update.
PROPOSAL: Limit the successful type-change criterion to editable variables, and carry the VCS host exception into the summary's first-plan example and the documentation check. Keep the static fixture and describe it as allowing both host and group creation.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D5, Acceptance Criteria AC-04, Test Plan AC-04
EVIDENCE: The revised schedule test checks `9007199254740993` in the old state and `9007199254740992` after refresh. An upgrader that prematurely rounds the old state through `float64` passes both checks and the separate unit case using `3`. D5 requires the upgrader to preserve the original number until refresh. The existing `TestScheduleUpgradeThenRefreshReadsStoredNumber` checks those two stages separately in `internal/provider/resource_stackweaver_ansible_schedule_read_test.go:186-205`.
PROPOSAL: Adapt the existing test to assert the exact numeric value immediately after the schema upgrade, then assert the rounded numeric value after refresh.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D5 and D7, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: The revised documentation check requires the new README note to explain how to preserve the stored number, but checks the existing schedule upgrade sections only for removal of the corrective-update advice. Deleting that advice from `website/docs/r/ansible_schedule.html.markdown:223-226` without replacing it would pass the check, even though D7 requires that page to describe D5's migration behavior.
PROPOSAL: Require the schedule upgrade sections to explain that configuring the stored number preserves its type and produces no update on a refreshed plan. A direct reference to the full migration example also satisfies that check.

### R-9

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D5 and D7, Acceptance Criteria AC-04 and AC-06, Test Plan AC-04 and AC-06
EVIDENCE: The summary says only inexact numbers require a 0.7.x configuration edit. On a VCS host whose inventory file stores `retries: "3"`, the 0.7.2 string map made `retries = 3` match the file (`internal/provider/resource_stackweaver_ansible_host.go:154-158` at v0.7.2). The revised provider plans to send the number `3`. Stackweaver `235b96131`, `core/services/ansible/inventory.go:463-489`, refuses a variable type change in either direction. D5 describes the 409 only when the file holds a number and the configuration supplies a string. AC-04 also needs an editable host for its promised successful update.
PROPOSAL: State that configurations for VCS hosts must match the file's types in both directions, including quoting an exactly representable number when the file stores a string. Use an editable host for the successful AC-04 upgrade and check the VCS migration advice in AC-06.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D5, Acceptance Criteria AC-04, Test Plan AC-04
EVIDENCE: The new rounded-schedule case requires an empty refreshed plan and a typed `ConfigStateChecks` assertion. In terraform-plugin-testing v1.16.0, `helper/resource/testing_new_config.go:106-109,244-263,268-335`, a `PlanOnly` step skips state checks and requires the non-refresh plan to be empty first, even though D5 preserves the original digits until refresh. A normal apply step with only a state check and the harness's automatic final empty-plan check can pass after a corrective write.
PROPOSAL: Use a normal config step with `ConfigPlanChecks.PreApply` requiring an empty refreshed plan, then use `ConfigStateChecks` to verify the rounded number. Assert that the legacy fixture starts with the original digits in state and the rounded number in the API.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The live case puts the unknown value in the host's separate `ip` attribute. The `variables` object remains fully known, so that case passes even if provider validation skips an entire `variables` object whenever one of its members is unknown. A check of the number helper alone would also pass if the resource skipped calling it.
PROPOSAL: Put the late expression inside `variables` alongside `big = 9007199254740993` and require the fixed diagnostic during planning.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D5 and D7, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: D5's revised legacy schedule paragraph correctly says to configure the stored number to preserve its type and get an empty plan. The later paragraph still directs the user to write the original digits as a string. `README.md:115-118` and `website/docs/r/ansible_schedule.html.markdown:223-226` also contain the old corrective-update advice. Removing the string-conversion phrases checked by AC-06's grep can leave that advice in place.
PROPOSAL: Consolidate D5's migration guidance and have AC-06 check both existing schedule upgrade sections. Configuring the stored number preserves the value and type, while quoting the original digits deliberately changes the value to a string.

### R-8

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Design D1 and D4, Acceptance Criteria AC-03 and AC-08, Test Plan AC-03 and AC-08
EVIDENCE: The new late-type fixture in AC-03 requires the existing schedule-type refusal when `type` resolves to `playbook_sync`, then applies the D4 diagnostic assertion to “each failure.” The existing refusal has its own text and no attribute path (`internal/provider/resource_stackweaver_ansible_schedule.go:267-271,796-798`). A correct implementation cannot satisfy both assertions for that case. The new fixture also uses only an object, so it can pass even if Create skips the deferred shape check.
PROPOSAL: Apply the exact D4 root-path assertion only to precision failures and assert the existing schedule-type refusal separately. Add a case where an unknown `type` resolves to `job_template` with scalar `extra_vars` and require the shape refusal before any request.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D3 and D5, Acceptance Criteria AC-04, Test Plan AC-04
EVIDENCE: D5 now promises that a legacy schedule can migrate by configuring the rounded number Stackweaver stored. In v0.6.0, `internal/provider/stackweaver_json.go:23-32,47-79` decodes the request through `float64` but can retain the original JSON digits in state even after refresh. The revised AC-04 row tests legacy numeric JSON only with `3` and reserves its large-integer case for string maps. Those checks can pass if the new refresh compares through `float64`, keeps `9007199254740993` in state, and plans an update against a configuration matching the server's `9007199254740992`.
PROPOSAL: Add a version-0 schedule fixture with the original digits in state and the rounded number on the server. Require a refreshed plan with `extra_vars = { big = 9007199254740992 }` to be empty and assert that state holds the rounded number.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D5 and D7, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: The revised summary and D7 limit their migration advice to numeric literals. A v0.7.2 configuration such as `variables = { big = var.big }` with `var.big` typed as a number also passed through a string map (`v0.7.2:internal/provider/resource_stackweaver_ansible_host.go:154-158`). Under D4 it can now fail, and quoting the expression would store the text `var.big` instead of its value. For legacy schedules, D5 offers preserving the rounded number or choosing a string, then ends by directing the user to write a string. The documentation check requires only the quoting advice.
PROPOSAL: Cover numeric expressions with `tostring(...)` where the goal is to preserve the old string. Require the upgrade note and its proof to distinguish that case from a legacy schedule, where configuring the stored number preserves its type and quoting the original digits changes it.

### R-7

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Scope, Design D1 and D4, Acceptance Criteria AC-03 and AC-08, Test Plan AC-03 and AC-08
EVIDENCE: A first schedule create may take its `type` from a value known only during apply, as `internal/provider/resource_stackweaver_ansible_schedule.go:630-641,915` explicitly allows. If `extra_vars` already contains `9007199254740993`, revised AC-03 requires the precision error at plan. If `type` later resolves to `playbook_sync`, AC-08 requires the schedule-type refusal to come first. The provider cannot choose that refusal before it knows the type. The revised tests only overlap these checks with a known schedule type.
PROPOSAL: Defer validation of schedule launch values when `type` is unknown, then check type, shape and precision in that order once it resolves. Prove that a first create with the same known inexact number gets the type refusal when the late type is `playbook_sync` and the precision refusal when it is `job_template`.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The revised AC-03 row adds a partially unknown object to `TestAnsibleVariablesExactNumbers`. Its live plan cases still use either fully known arguments or an offending number that is itself unknown. A resource's `ValidateConfig` can skip the shared validator when any member is unknown while the validator's unit test passes.
PROPOSAL: Add a Terraform plan case with a known inexact number beside an unrelated member that is unknown until apply. Require the fixed root diagnostic during plan.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Scope, Design D5 and D7, Acceptance Criteria AC-04 and AC-06, Test Plan AC-04 and AC-06
EVIDENCE: The revised summary says the only required configuration edit is quoting an inexact numeric literal. This upgrade also covers schedules written by versions 0.4.0 through 0.6.0, whose HCL uses `config = jsonencode(...)`. Version 0.6.0 sends that JSON value as a number, while the new schema requires the separate `extra_vars` argument. Quoting the old digits changes the stored type in this case. See `v0.6.0:internal/provider/resource_stackweaver_ansible_schedule.go:147-151,216-235` and `v0.6.0:internal/provider/stackweaver_json.go:21-32`.
PROPOSAL: Limit the quote-to-preserve-a-string advice and its fixture to releases and arguments that used a string map. Explain in the summary and upgrade note that legacy schedule configurations must move from `config` to the launch attributes, and distinguish preserving the number Stackweaver stored from explicitly replacing it with a string.

### R-6

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The revised AC-03 says a key from a sensitive input variable never appears in Terraform output. In a Terraform 1.17.2 probe using the specified sensitive key and a late `terraform_data` value, `terraform show -json` returned `{"k7Qsecret":true}` under the argument’s `after_unknown`. The prescribed plan check relies on that key being present. `ErrorCheck` examines the CLI error, which is a narrower surface than the criterion promises.
PROPOSAL: Limit the redaction promise to rendered plan and apply diagnostics for the D4 refusal, with the source-snippet exception. Keep saved plan JSON private and use it only to establish that the member was unknown.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Scope, Design D1 and D4, Acceptance Criteria AC-03 and AC-08, Test Plan AC-03 and AC-08
EVIDENCE: A `playbook_sync` schedule with `extra_vars = { retries = 9007199254740993 }` triggers both criteria. AC-03 requires the fixed precision diagnostic, while AC-08 and D1 require the existing schedule-type refusal. Stackweaver at `235b96131`, `core/services/ansible/schedule_config.go:40-63`, refuses launch configuration on that schedule type before inspecting `extra_vars`. The two test rows exercise the refusals separately.
PROPOSAL: Apply the precision check after the schedule-type and argument-shape checks, and state that precedence in AC-03. Add the overlapping case to AC-08’s proof and require the existing schedule-type refusal.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D4, D5 and D7, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: The summary says no configuration needs rewriting. In v0.7.2, `internal/provider/resource_stackweaver_ansible_host.go:154-158` declares `variables` as a string map, so an existing configuration with `variables = { big = 9007199254740993 }` can pass that number as a string. After the upgrade, the same literal reaches D4 as a number and fails planning. D5 describes quoting the original digits for an old schedule, but D7’s upgrade note does not require the warning for the other resources.
PROPOSAL: State that configurations using numeric literals outside Stackweaver’s round-trip precision must quote those literals to preserve the old string behavior. Include that case in the README upgrade note and its proof.

FINDING: F-04
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: AC-03 requires plan-time refusal when the offending number is already known. The plan proof uses fully known arguments, and the late fixture makes the offending number itself unknown. A validator that skips an entire object when any child is unknown could pass both checks while deferring rejection of a known inexact sibling until apply.
PROPOSAL: Add a validation case with a known inexact number beside an unrelated unknown member. Require the fixed root diagnostic during planning.

### R-5

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: AC-03 promises that a key or number from a sensitive expression never appears in Terraform output. Terraform copies the configuration snippet verbatim. In a Terraform v1.17.2 probe, the diagnostic displayed the source line containing `sensitive(9007199254740993)`. D4's fixed provider diagnostic cannot prevent this. The proposed acceptance test supplies both values through input variables, so neither value is written on the highlighted line. [Terraform diagnostic rendering](https://raw.githubusercontent.com/hashicorp/terraform/v1.14.0/internal/command/views/json/diagnostic.go#L195-L233)
PROPOSAL: Keep the fixed provider diagnostic and require the end-to-end test to verify that evaluated sensitive inputs stay out of the output. State that Terraform can still print literals written in the highlighted configuration, including literals inside `sensitive()`.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-03
EVIDENCE: The revised late-value fixture makes the number unknown and leaves the key known. A Terraform v1.17.2 saved-plan probe using the same expression in a dynamic argument returned `{"k7Qsecret":true}` under that argument in `after_unknown`. `terraform-plugin-testing@v1.16.0/plancheck/expect_unknown_value.go:28-45` requires a boolean at the asserted path, so checking the root fails before apply.
PROPOSAL: Assert that the member at `variables["k7Qsecret"]` is unknown in the saved plan. Keep the check that the rejection comes from the apply command.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-03
EVIDENCE: The revised `ErrorCheck` requires the entire remedy as a contiguous substring. With `terraform plan -no-color` on Terraform v1.17.2, the exact D4 detail wrapped after `for`, with `example "3" instead of 3.` on the next line. The harness returns rendered CLI errors through `terraform-plugin-testing@v1.16.0/internal/plugintest/working_dir.go:339-350,374-387`, so the prescribed check rejects a correct diagnostic.
PROPOSAL: Match the remedy with whitespace-tolerant matching. Keep the secret checks against the full raw error and the byte-for-byte checks against the provider diagnostic in the unit test.

### R-4

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: AC-03 forbids any configured key from appearing in the diagnostic, but D4 requires `retries` in the fixed remedy. The document itself uses `retries` as a variable key. A configuration with `retries = 9007199254740993` therefore violates AC-03 even when the provider emits only the required text. Terraform can also include the original configuration line in a rendered diagnostic, including a literal key and number. [Terraform diagnostic rendering](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/command/views/json/diagnostic.go#L195-L233)
PROPOSAL: Require the provider diagnostic to use a fixed argument path and fixed text with no data interpolated from the argument. Keep the end-to-end redaction check for the evaluated sensitive key and number, and distinguish that check from Terraform's display of literal source text.

FINDING: F-02
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-03
EVIDENCE: The late case records that `PreApply` ran and accepts any later error containing the expected refusal. In `terraform-plugin-testing@v1.16.0/helper/resource/testing_new_config.go:134-149,198-213,265-294`, the harness can return that diagnostic from the post-apply plan too. If the apply leaves the host unchanged and the follow-up plan rejects the now-known `terraform_data` output, both the callback and the unchanged-host check can pass without an apply-time refusal.
PROPOSAL: Require the late error to come from the harness's `Error running apply` path and check that the number is unknown in the saved pre-apply plan.

FINDING: F-03
KIND: factual
SEVERITY: should-fix
WHERE: Test Plan AC-05
EVIDENCE: `plancheck.ExpectResourceAction` checks only the resource address and action in `terraform-plugin-testing@v1.16.0/plancheck/expect_resource_action.go:19-46`. The API GET proves `n` survived the write, but an update caused by another attribute or by a type conversion can satisfy the plan check even if refresh dropped `n` or read it as `"7"`.
PROPOSAL: Check each resource's refreshed `before` value for numeric `n = 7` and its planned `after` value for the configured object without `n`.

### R-3

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The revised D4 anchors the diagnostic at the argument root but copies every object and map key into its text. A key can come from a sensitive Terraform expression. HCL v2.23.0 stores the evaluated key and marks the containing object in `hclsyntax/expression.go:1232-1264`. Terraform strips those marks before calling the provider, so printing the key can expose a secret in plan diagnostics. The revised tests cover a secret number and a sibling value, leaving this path unchecked. [Terraform validation call](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/terraform/node_resource_abstract_instance.go#L3656-L3694)
PROPOSAL: Describe how the diagnostic locates the member without printing arbitrary user-supplied keys. Add a test with a key derived from a sensitive expression and check the complete diagnostic for its absence.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: D4 requires rejection of `9007199254740993` and requires that same number in the fixed diagnostic example. AC-03 says no diagnostic contains the configured value. The revision changes the test input to `9007199254740995`, so the test can pass while a required rejection still violates the criterion.
PROPOSAL: Use a fixed string example whose numeric form passes D4, and restore `9007199254740993` as a rejection case that checks the full diagnostic.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-02
EVIDENCE: The revised refresh proof changes the remote variables from a config step's `Check` and expects the next step to test the refresh. In `terraform-plugin-testing@v1.16.0/helper/resource/testing_new_config.go:215-239,265-409`, the first step runs another plan with refresh after `Check`. With a configured baseline that differs from the external edit, a correct Read proposes an update and fails the first step before the intended proof runs.
PROPOSAL: Make the external edit after the fixture step's final plan checks, using `PostApplyFunc` or the next step's `PreConfig`. Check the refresh against the new configuration before applying it.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-02
EVIDENCE: The revised import proof targets a fresh address in an `ImportBlockWithID` step. In `terraform-plugin-testing@v1.16.0/helper/resource/testing_new_import_state.go:66-95,166-179`, the harness obtains the ID from the named resource by default, copies prior state, and runs `terraform state rm` on that address before planning. A fresh address does not exist in the copied state, so even supplying an explicit ID leaves the removal failing before the no-op check.
PROPOSAL: Run one import step for each existing fixture address. Let the harness remove it from its temporary state copy and verify that the import plan has no update.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-05
EVIDENCE: The revised concurrent-edit step expects `PostApplyPostRefresh` to find planned updates that remove the variables added by another writer. After that check, `terraform-plugin-testing@v1.16.0/helper/resource/testing_new_config.go:383-409` fails the step on a nonempty plan unless `ExpectNonEmptyPlan` is set. The existing hostname test checks `ResourceDrift` for an unconfigured attribute and does not establish that the revised step can pass.
PROPOSAL: Mark the step `ExpectNonEmptyPlan` and assert that the refresh plan proposes the expected update on each of the three resource addresses.

FINDING: F-06
KIND: factual
SEVERITY: should-fix
WHERE: Context / Owner summary, Design D4 and D6, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The revised `ErrorCheck` accepts both sensitive cases using the same diagnostic text and a count of callbacks. It can accept two plan failures without showing that the late case reached apply. The request recorder also covers only hosts and job templates, so a missing apply-time check on inventories, groups or schedules can pass the proof. `terraform-plugin-testing@v1.16.0/helper/resource/testing_new_config.go:128-132,198-213` distinguishes plan and apply errors.
PROPOSAL: Require the late case to pass planning and fail during apply. Exercise the before-write check through Create and Update on all five resources.

FINDING: F-07
KIND: factual
SEVERITY: should-fix
WHERE: Scope, Design D7, Acceptance Criteria AC-06, Tasks
EVIDENCE: D7 says the Tasks section assigns all five per-resource specs, but Tasks has no entries. `AGENTS.md:33-38` and the per-resource-spec lens require the feature's own tasks to cover those files.
PROPOSAL: List the five spec files in Tasks and tie their updates to AC-06.

### R-2

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4 and D6, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The revision promises to reject late invalid numbers before every replacement, but its live proof only changes `start_date_time`. `terraform-plugin-framework@v1.19.0/resource/modify_plan.go:25-62` exposes no replacement action on the request. `internal/provider/resource_stackweaver_ansible_schedule.go:644-647,682-724` documents the separate path for `-replace` and `replace_triggered_by`. Terraform calls `ModifyPlan` again with null prior state, and the schedule identifies the replacement from private state. A guard based only on changed attributes can pass the proposed tests and still allow Terraform to delete an object before Create rejects its number.
PROPOSAL: Specify how all five resources identify replacements selected by Terraform, including for upgraded state. Add a live forced replacement with a late invalid number and verify that the original ID and values survive.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D2 and D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: D2 accepts sets, and the revised D4 requires an attribute error on the path to the number. The Framework's set path embeds the element value. `terraform-plugin-framework@v1.19.0/path/path_step_element_key_value.go:43-47` renders that value, and `types/basetypes/object_value.go:376-391` renders every field when the element is an object. A diagnostic path can therefore expose the rejected number or a sibling secret even when the message uses fixed text.
PROPOSAL: Anchor diagnostics at the nearest path that contains no set element value. Verify the full diagnostic output for an inexact number in a set of objects with a distinct sensitive sibling value.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context / Background, Scope, Design D2, D3 and D6, Acceptance Criteria AC-05, Test Plan AC-05
EVIDENCE: The revised D3 says a known planned value was sent on a schedule update and keeps it when the response matches. Scope and AC-05 require omitting config when launch values are unchanged. `internal/provider/resource_stackweaver_ansible_schedule.go:1258-1294,1309,1372-1373` can PATCH only a description and still echo the planned launch values into state. If another writer changes `extra_vars` after plan, using the differing response value can make Terraform reject the result after the description was already updated.
PROPOSAL: Preserve known planned launch values when a schedule update omits config and let the next refresh show the concurrent edit. Extend AC-05's concurrent edit proof to a schedule.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-02
EVIDENCE: The revised row calls for `statecheck.ExpectKnownValue` in a refresh-only step. `terraform-plugin-testing@v1.16.0/helper/resource/teststep_validate.go:250-253` requires a config step for `ConfigStateChecks`, and `testing_new_refresh_state.go:42-63` gives the refresh callback only flattened legacy state. Checking after a later config apply can also hide a broken import because the apply can write the expected values first.
PROPOSAL: Inspect typed state JSON immediately after a refresh-only operation and immediately after import, before any corrective apply. Assert the mixed fixture on all five resources in both cases.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: The revised unit proof requires the configured text `9007199254740993` to be absent even though D4 requires that exact text in its fixed example. The sensitive acceptance case reuses the example as its input, covers only plan, and specifies a path pattern without examples that demonstrate rejection of leaked output. `terraform-plugin-testing@v1.16.0/helper/resource/testing_new.go:455-470` accepts any error for which `ExpectError.MatchString` succeeds.
PROPOSAL: Use a rejected value distinct from the example. For both plan and late apply, check the full diagnostic for the safe path and fixed remedy and for absence of the input. Give the proof a passing diagnostic and a failing diagnostic containing the leaked value.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Context / Background, Scope, Design D1, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: At Stackweaver `235b96131`, `core/services/ansible/schedule_config.go:40-63` refuses nonempty config on a non-`job_template` schedule before inspecting `extra_vars`. The revised D1 requires the object-type refusal for any non-object value and leaves precedence undefined when both rules apply. Both proposed checks can pass while a non-job-template schedule with scalar `extra_vars` gets a different refusal from the API.
PROPOSAL: Specify the API's refusal order and add one case with non-object `extra_vars` on a non-`job_template` schedule.

FINDING: F-07
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-01
EVIDENCE: The revised row assigns `TestAnsibleVariablesRequestBody` to three files. `internal/stackweaver/ansible_inventory_test.go:4`, `ansible_host_test.go:4` and `ansible_group_test.go:4` all declare package `stackweaver`. Three top-level functions with that name fail to compile.
PROPOSAL: Give the three tests distinct names or put all three cases in one table-driven test.

FINDING: F-08
KIND: factual
SEVERITY: should-fix
WHERE: Design D2, D3 and D4, Test Plan AC-01 and AC-03
EVIDENCE: The revised D4 makes decimal round-trip equality part of the number contract. AC-03 tests the accepted decimals only in the validation helper, while AC-01 sends integers and the exactly representable fraction `1.5`. Those checks can pass if `0.1` passes validation but reads back as a different Terraform number and produces a persistent diff.
PROPOSAL: Include `0.1` and `-2.5e-3` in the live round-trip fixture and assert the stored numeric values, typed Terraform state and an empty follow-up plan.

FINDING: F-09
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-06 and AC-07, Test Plan AC-06 and AC-07
EVIDENCE: The dispatch diff moves the documentation criterion from AC-06 to AC-07 and reuses AC-06 for schedule refusals. The pinned `conventions/feature-documents.md:106-107` says criterion IDs are never reused. The stored R-1 findings refer to AC-06 as the documentation criterion.
PROPOSAL: Keep AC-06 for documentation and give schedule refusals the new ID. Update the proof rows and references to match.

### R-1

FINDING: F-01
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D4 and D6, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: AC-03 promises that a number first found invalid during apply leaves the existing object unchanged. Changing a schedule's `start_date_time` forces replacement, and Terraform destroys the existing schedule first by default. A number from a new `terraform_data` output can therefore become known only after the DELETE, before the replacement's Create rejects it. The proposed late-value proof covers a host and a job template and does not exercise replacement. See `internal/provider/resource_stackweaver_ansible_schedule.go:953-961,1313-1333` and the [Terraform replacement order](https://developer.hashicorp.com/terraform/language/meta-arguments/lifecycle#create_before_destroy).
PROPOSAL: Require the variable value to be known at plan where a replacement can destroy the current object before validation. Prove that a date-window change with a late invalid number leaves the original schedule ID and config intact.

FINDING: F-02
KIND: factual
SEVERITY: blocking
WHERE: Design D4 and D7, Acceptance Criteria AC-03, Test Plan AC-03
EVIDENCE: D4 requires the configured number to appear twice in the diagnostic. Ansible variable values can carry secrets, as `spec/resources/stackweaver_ansible_host.md:43` documents. Terraform removes sensitivity marks before sending configuration to `ValidateResourceConfig`, so a sensitive numeric value that fails this check would be printed in diagnostic text and could enter CI logs. See `conventions/coding.md:111-113` and the [Terraform validation call](https://github.com/hashicorp/terraform/blob/v1.14.0/internal/terraform/node_resource_abstract_instance.go#L3656-L3694).
PROPOSAL: Report the attribute path and explain how to supply a string using a fixed example. Assert that the rejected value is absent from both plan and apply diagnostics for a sensitive input.

FINDING: F-03
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D2, D3, D4 and D7, Acceptance Criteria AC-03 and AC-06, Test Plan AC-03 and AC-06
EVIDENCE: D4 requires exact equality after conversion to binary64 and back, while both D4 and AC-03's proof require `0.1` and `-2.5e-3` to pass. Comparing the exact decimals to the exact values of their nearest binary64 numbers returned false for both. The API's JSON encoding can still return `0.1` and `-0.0025`, so the two interpretations accept different inputs.
PROPOSAL: Define the comparison using the numeric value of the JSON text emitted after binary64 conversion, including how underflow and overflow are refused. Prove that the decimal examples return the same numeric value and settle after apply, and include a decimal whose emitted value differs.

FINDING: F-04
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Design D5 and D7, Acceptance Criteria AC-04 and AC-06, Test Plan AC-04
EVIDENCE: Schedule schema version 0 stores a JSON `config` string that can already contain typed values. The specified 0-to-2 chain converts those values to strings through `upgradeScheduleConfigV0` and `scheduleLaunchValuesFromConfig`, so it reinterprets them and depends on refresh to restore their types. The numeric upgrade fixture also sends `retries = 3` as a JSON number through legacy `config`, so the new refresh already sees the configured number and a correct plan has no schedule update. The existing fixture explicitly checks the old API value is a number in `internal/provider/resource_stackweaver_ansible_schedule_test.go:642-669`. See also `internal/provider/resource_stackweaver_ansible_schedule.go:160-175,815-853`.
PROPOSAL: Preserve the JSON types directly from version 0 state while retaining its config validation errors. Test a legacy schedule whose server value starts as a string and updates once, and a legacy schedule whose server value is already numeric and stays unchanged. Check the latter with and without refresh.

FINDING: F-05
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary and Background, Scope, Design D3 and D6, Acceptance Criteria AC-05, Test Plan AC-05
EVIDENCE: The existing host and group update paths retain a known planned `variables` value even when an unsent value changes after planning. D3 only specifies retaining the planned value when it equals the response as JSON. If another writer changes `variables` during a description-only apply, taking the different response into state produces Terraform's inconsistent-result error after the PATCH succeeds. The existing acceptance checks named in AC-05 modify `hostname` and `description`, respectively, and can pass with this regression. See `internal/provider/resource_stackweaver_ansible_host.go:333-367`, `internal/provider/resource_stackweaver_ansible_group.go:456-484`, and their `changedOnly` tests.
PROPOSAL: Preserve the known planned value for an omitted member on update and let refresh show the other writer's value. Prove that a concurrent typed variable edit survives an unrelated apply, that the apply succeeds, and that refresh reports the edit.

FINDING: F-06
KIND: factual
SEVERITY: blocking
WHERE: Context / Owner summary, Scope, Design D1, D3 and D5, Acceptance Criteria AC-04, Test Plan AC-04
EVIDENCE: D5 upgrades a legacy string map to an object. For an existing configuration such as `variables = tomap({ retries = "3" })`, D1 retains the configured map type and D3 preserves the upgraded object type when the JSON values match. Terraform's dynamic attribute then has an object in prior state and a map in the plan even though the strings match. The unconditional empty-plan promise and the literal-only upgrade fixture miss this case.
PROPOSAL: Define the first-upgrade behavior for existing typed string maps and carry it into the README. Use an unchanged `map(string)` module input in an upgrade test and assert the resulting action, whether any member is sent, and that the next plan is empty.

FINDING: F-07
KIND: factual
SEVERITY: blocking
WHERE: Scope, Design D1, D3 and D7, Acceptance Criteria AC-01 and AC-06, Test Plan AC-01 and AC-06
EVIDENCE: D1 applies the generic message `<argument> must be an object of variable names to values` to schedule `extra_vars`. Stackweaver's refusal for an invalid value is `config.extra_vars must be an object`, and it rejects nonempty config on every schedule type except `job_template`. The current schedule resource already preserves the latter refusal with a Terraform remedy. The proposed schedule contract and proof do not state that both API refusals must survive the dynamic conversion. See Stackweaver `235b96131:core/services/ansible/schedule_config.go:40-63`, `internal/provider/resource_stackweaver_ansible_schedule.go:265-271,1033-1046`, and `spec/resources/stackweaver_ansible_schedule.md:49`.
PROPOSAL: Name the schedule-specific refusal sentences in the design and preserve them when adding Terraform guidance. Prove that a non-object `extra_vars` and a launch override on a non-job-template schedule are refused.

FINDING: F-08
KIND: factual
SEVERITY: blocking
WHERE: Test Plan AC-03
EVIDENCE: The late-value proof expects an apply error and says a check then reads each stored object. In `terraform-plugin-testing` v1.16.0, `helper/resource/testing_new_config.go:198-239` returns on the apply error before calling `TestStep.Check`. Even a subsequent GET would only prove the final value, so a request that reached the API and was refused could pass that part of the proof.
PROPOSAL: Read the stored object in a subsequent test step after the expected failure. Use a request recorder on the affected Create and Update paths to prove that validation sends no write.

FINDING: F-09
KIND: factual
SEVERITY: blocking
WHERE: Frontmatter `status_description`, Context / Owner summary
EVIDENCE: Both locations describe this as an advisory review. The convention pinned in `AGENTS.md:4-6` requires a new pass after fixing blocking findings and defines `spec_review_clean` as part of the gate to `planned`. See `conventions/feature-documents.md:302-307,361-363,399` at `9ee5506f3c7a5e373f0b9adaaef55c6ba7ec2a6b`.
PROPOSAL: Describe acceptance using the pinned convention so the status and owner summary match the review and gate the repository uses.

FINDING: F-10
KIND: factual
SEVERITY: should-fix
WHERE: Acceptance Criteria AC-01 and AC-02, Test Plan AC-01 and AC-02
EVIDENCE: AC-01's omission proof leaves out inventory and group. AC-02's live fixture omits boolean and null, and `ImportStateVerify` compares flattened `map[string]string` attributes in `terraform-plugin-testing` v1.16.0, `helper/resource/testing_new_import_state.go:356-382`. That comparison cannot distinguish a number from the corresponding string, so an import-only type regression can pass.
PROPOSAL: Check omission on all five resources. Assert typed Terraform state after refresh and import for the same mixed fixture on every resource, including a boolean, a null member, and a string and number with the same spelling.

FINDING: F-11
KIND: factual
SEVERITY: blocking
WHERE: Design D7, Acceptance Criteria AC-06, Test Plan AC-06
EVIDENCE: D7 requires a number, list and nested-object example on the five registry pages. The AC-06 procedure requires those examples on all five per-resource specs as well. A change that delivers the registry examples and updates the spec type, limit and migration criteria exactly as D7 describes fails the procedure.
PROPOSAL: Put the example requirement in D7 and AC-06 for both sets of documents, or scope the proof's example check to the registry pages.

FINDING: F-12
KIND: factual
SEVERITY: should-fix
WHERE: Scope, Design D7, Tasks
EVIDENCE: Scope and D7 name all five per-resource specs, but Tasks contains no task mapping those files to the implementation. `AGENTS.md:33-38` requires the feature's own tasks to update every affected per-resource spec.
PROPOSAL: When populating Tasks, explicitly assign all five spec files and link their completion to AC-06.

## Sources

- [Terraform Registry provider versions API](https://registry.terraform.io/v1/providers/vhco-pro/stackweaver/versions): the Registry lists 0.1.0 to 0.4.1 only.
- [vhco-pro/terraform-provider-stackweaver releases](https://github.com/vhco-pro/terraform-provider-stackweaver/releases): v0.5.0 to v0.7.2 publish `linux_amd64.zip` and `SHA256SUMS` assets for a local mirror.
