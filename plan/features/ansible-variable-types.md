---
status: draft
status_description: "Draft; waits for the owner's answers to Q1 (attribute shape) and Q2 (scope), then one spec review."
issue: https://github.com/vhco-pro/terraform-provider-stackweaver/issues/55
goal: "A variable set on a Stackweaver Ansible inventory, host or group through the provider reaches Stackweaver, and comes back into state, with its JSON type: a number stays a number, a boolean a boolean, a list a list and an object an object."
covers:
  - internal/stackweaver/ansible_inventory.go
  - internal/stackweaver/ansible_host.go
  - internal/stackweaver/ansible_group.go
  - internal/stackweaver/ansible_inventory_test.go
  - internal/stackweaver/ansible_host_test.go
  - internal/stackweaver/ansible_group_test.go
  - internal/provider/resource_stackweaver_ansible_inventory.go
  - internal/provider/resource_stackweaver_ansible_host.go
  - internal/provider/resource_stackweaver_ansible_group.go
  - internal/provider/resource_stackweaver_ansible_inventory_test.go
  - internal/provider/resource_stackweaver_ansible_host_test.go
  - internal/provider/resource_stackweaver_ansible_group_test.go
  - internal/provider/stackweaver_ansible_variables.go
  - internal/provider/stackweaver_ansible_variables_test.go
  - internal/provider/acceptance_helpers_test.go
  - website/docs/r/ansible_inventory.html.markdown
  - website/docs/r/ansible_host.html.markdown
  - website/docs/r/ansible_group.html.markdown
  - spec/resources/stackweaver_ansible_inventory.md
  - spec/resources/stackweaver_ansible_host.md
  - spec/resources/stackweaver_ansible_group.md
  - README.md
---

# Plan: Ansible variables keep their JSON type

The `variables` argument of `stackweaver_ansible_inventory`, `stackweaver_ansible_host` and
`stackweaver_ansible_group` becomes a value of any JSON type, so `retries = 3` reaches Stackweaver
as the number 3 and a nested object as an object. Existing state upgrades without losing a value.

## Context

### Owner summary

Today the three resources model `variables` as a map of strings. Terraform turns `retries = 3`
into `"3"` before the provider sees it, the provider sends it as a JSON string, and Stackweaver
stores a string. A playbook that compares `retries` with an integer, or reads a nested object,
gets the wrong type. A number or object that another writer stored comes back into state as text.

The fix changes `variables` on all three resources to a dynamic value. Configurations keep their
current syntax: `variables = { ansible_user = "deploy", retries = 3, tags = ["web"] }` now sends a
string, a number and a list. A value read from Stackweaver keeps its JSON type in state. Leaving
`variables` out still settles to an empty object.

Stackweaver stores every variable number as a 64-bit float, so it cannot hold an integer such as
9007199254740993 exactly. The provider refuses such a number at plan, naming the variable and
telling the user to write it as a string, instead of storing a rounded value and planning a change
on every run.

All three resources move from schema version 0 to 1. The upgrade cannot know whether a stored
`"3"` was meant as a string, so it keeps every stored value as the string it is, and the refresh
that follows reads the type Stackweaver holds. A configuration of string values plans no change.
A configuration with `retries = 3` plans one in-place update that sends the number; after that
apply the plan is empty. A playbook that compared such a value with a string sees a number after
that apply, and the upgrade note says so. The reverse also shows up once: a value the configuration
writes as a string while Stackweaver holds a number plans an update to the string, which Stackweaver
refuses on a host of a VCS inventory until the configuration uses the file's type. A 0.7.x provider cannot read upgraded state, so rolling
back needs the state backup from before the upgrade.

Two decisions are open for the owner: the shape of the attribute (Q1, recommended: a dynamic value
with the current syntax) and whether job template and schedule `extra_vars` join this feature
(Q2, recommended: their own issue, keeping this scope frozen).

Planned proof: unit tests that fail first on the current code, a live acceptance test on each
resource that reads the stored JSON type back through the API, a refusal test for inexact numbers,
and an upgrade test from every released provider version, 0.4.0 to 0.7.2. None of it has run yet,
and no spec review has run. Acceptance authorizes the tasks and the implementation on a feature
branch; the PR merge stays with the orchestrator.

### Background

Harm: a number, boolean, list or object an Ansible variable holds is stored as a string when
Terraform writes it, so playbooks get the wrong type, and a typed value another writer stored reads
back as JSON text. The simplest alternative without machinery is to keep the string map and document
that values are strings (the issue allows it), but users would still have to cast in every playbook
and could not set a list or object at all. The design below changes one attribute type and adds one
conversion helper and a state upgrader per resource, which is in proportion to fixing the type for
every variable.

Current state, at provider `origin/main` `a87593c`:

- All three resources declare `variables` as `schema.MapAttribute{ElementType: types.StringType,
  Optional, Computed}` (`internal/provider/resource_stackweaver_ansible_inventory.go:289-294`,
  `resource_stackweaver_ansible_host.go:154-158`, `resource_stackweaver_ansible_group.go:140-144`)
  and set no schema `Version`, so they are at version 0.
- `mapVariables` reads the map into `map[string]string`
  (`resource_stackweaver_ansible_inventory.go:405-414`), and the native option structs carry
  `Variables map[string]string` (`internal/stackweaver/ansible_inventory.go:54,87,108`,
  `ansible_host.go:47,61,74`, `ansible_group.go:48,60,69`), so every value is sent as a JSON string.
- On read the response attributes decode into `map[string]interface{}` and `stringifyVars` turns
  every non-string value into its JSON text (`internal/stackweaver/ansible_inventory.go:190-205`,
  used at `:163`, `ansible_host.go:105` and `ansible_group.go:96`). The JSON:API codec decodes with
  plain `json.Unmarshal` (`internal/stackweaver/codec.go`, `jsonAPICodec.Unmarshal`), so numbers
  pass through `float64`.
- Host and group updates send `variables` only when the planned value is known and differs from
  state, and the state after an update keeps every known planned value (`hostUpdateOptions` and
  `hostStateAfterUpdate`, `resource_stackweaver_ansible_host.go:320,349`; `groupUpdateOptions` and
  `groupStateAfterUpdate`, `resource_stackweaver_ansible_group.go:446,469`), the D9 rule of
  `plan/features/ansible-resources-api-parity.md`, which deferred this gap as D-03.
- Every released provider from v0.1.0 to v0.7.2 declares the same string map at schema version 0 on
  all three resources: `git show <tag>:internal/provider/resource_stackweaver_ansible_<r>.go` for each
  tag, checked for `Version:` and `ElementType: types.StringType` in this run.
- The Terraform Registry lists 0.1.0, 0.2.0, 0.3.0, 0.4.0 and 0.4.1
  (`curl https://registry.terraform.io/v1/providers/vhco-pro/stackweaver/versions`), while GitHub
  releases v0.5.0 to v0.7.2 each carry a `linux_amd64.zip` and a `SHA256SUMS`
  (`gh release view <tag> --json assets`).
- The provider already serves Terraform protocol 6 through the framework (`main.go`,
  `providerserver.NewProtocol6` and `tf6muxserver`) on terraform-plugin-framework v1.19.0 (`go.mod`)
  and uses `schema.DynamicAttribute` in `internal/provider/data_source_outputs.go`. That data
  source's JSON conversion is upstream code that reads numbers as `float64` and arrays as lists, so
  this feature does not reuse it.

Stackweaver side, at commit `235b96131` (the API slot 4 runs):

- Variables are `InventoryVariables map[string]interface{}` in a `jsonb` column
  (`core/models/ansible_inventory.go:25`), scanned back with `json.Unmarshal` (`:34-43`).
- The create and update handlers bind `variables` with gin's `ShouldBindJSON`
  (`backend/internal/api/v2/handlers/ansible/hosts.go:84,99,146,212`, `groups.go:79,99,153,217`,
  `inventories.go:145,182,297,596`), and no API decoder enables `UseNumber` (`grep -rn UseNumber
  backend core` finds only three unrelated files). A JSON number is therefore held as a `float64`:
  9007199254740993 is stored as 9007199254740992.
- An update that carries `variables` replaces the whole object (`core/services/ansible/inventory.go:183-184`
  for inventories; the host and group update paths assign `*variables` the same way).

## Scope

In scope:

- `variables` on `stackweaver_ansible_inventory`, `stackweaver_ansible_host` and
  `stackweaver_ansible_group`: write, read, import, changed-only update and plan-time validation.
- The native client structs and decoders for those three objects in `internal/stackweaver/`.
- A state upgrader from schema version 0 to 1 on each of the three resources, proven from every
  released provider version from 0.4.0 to 0.7.2.
- The registry pages, the per-resource specs and a README upgrade note for the three resources.

Out of scope:

- `extra_vars` on `stackweaver_ansible_job_template` and `stackweaver_ansible_schedule`, pending Q2.
- Marking `variables` sensitive or encrypting it; its description keeps saying values are not
  encrypted at rest.
- Any Stackweaver API change, including storing numbers beyond `float64` precision.

Not handled: after an import, a configuration that builds `variables` with a typed collection
(`tomap`, `tolist`, `toset` or a module variable typed `map(...)`) plans one in-place update that
sends the same content, because import has no configuration to take the type from; after that
apply the plan is empty.

## Design

### D1. Attribute shape

Pending Q1. The design below assumes the recommended option A, a `schema.DynamicAttribute` that is
Optional and Computed, keeping the name `variables`. The configuration's value must be an object or
a map; any other top-level value (a string, number, list or null element at the top) fails at plan
with "variables must be an object of variable names to values". Its description reads "Variables as
an object of names to values of any JSON type. Numbers must be exactly representable as a 64-bit
floating point value. May carry secret values (not encrypted at rest)."

### D2. Writing

A shared helper in `internal/provider/stackweaver_ansible_variables.go` converts the planned value to
a `map[string]any` for the request: string, bool and null keep their type, a number becomes the
`float64` it equals (D4 guarantees it is exact), a list, set or tuple becomes a JSON array in its
element order, and a map or object becomes a JSON object. The native option structs change to
`Variables map[string]any`; create sends the object when the planned value is known, as now, and a
host or group update keeps the D9 rule: `variables` is sent, whole, only when its planned value is
known and not equal to state. The inventory update sends `variables` as it does today. `mapVariables`
and `stringifyVars` are removed.

### D3. Reading

The three response structs keep `variables` as `json.RawMessage` and decode it with `UseNumber`, so
the native models carry `Variables map[string]any` holding `json.Number`, string, bool, nil,
`[]any` and `map[string]any`. The helper builds the state value from it: a JSON object becomes an
object value, an array a tuple, a number a `types.Number` parsed from its exact text, and null a
dynamic null, which is how Terraform types the same literal written in HCL. An absent or null
`variables` member reads as an empty object, as today.

Before replacing the state's value, read compares the two as JSON values: objects by key set and
member, arrays by order, numbers by numeric value, strings and booleans exactly. When they are equal
the prior value is kept with its type, so a configuration that uses `tomap()` or a module's
`map(string)` variable does not drift on every refresh. Create and update apply the same comparison
against the planned value, so the state they write always equals the plan when Stackweaver stored
what was sent.

### D4. Numbers Stackweaver cannot store exactly

Terraform holds numbers at arbitrary precision; Stackweaver stores a `float64`. A number in
`variables`, at any depth, is accepted only when converting it to the nearest `float64` and back
gives the same value. Otherwise `ValidateConfig` fails with an attribute error on that path:
"variables.<path> is <n>, which Stackweaver cannot store exactly because it keeps numbers as 64-bit
floating point. Write it as a string, for example \"<n>\"." Examples that pass: `3`, `-2.5e-3`,
`0.1`, `9007199254740992`. Examples that fail: `9007199254740993`, `1e400`. A value unknown at plan is
checked in Create and Update before any request, with the same message, as G1 does for its late
references (`levelReferencesAtApply`).

### D5. State upgrade from version 0

Each resource sets schema version 1 and gains an upgrader for version 0 whose `PriorSchema` is the
current schema with `variables` as the old string map. The framework reads older state with
undefined attributes ignored and missing attributes set to null
(`terraform-plugin-framework@v1.19.0/internal/fwserver/server_upgraderesourcestate.go:60-64`,
`terraform-plugin-go@v0.31.0/tftypes/value_json.go:475-510`), so one prior schema serves every
release from 0.4.0 to 0.7.2. The upgrader writes `variables` as an object whose members are the
stored strings, unchanged; a null map stays null and an empty map becomes an empty object. Every other
attribute is copied. No value is dropped or reinterpreted.

The next refresh then reads the types Stackweaver holds (D3). Where Stackweaver holds the string
`"3"` and the configuration says `retries = 3`, the first plan is one in-place update that sends the
number. A configuration whose values are strings plans nothing where Stackweaver holds strings.
`-refresh=false` gives the same plan, because the upgraded state holds the stored strings.

The reverse case also becomes visible. Where Stackweaver holds a number that another writer stored and
the configuration writes it as a string (`retries = "3"`, which the string map forced before), the first
plan updates it to the string. On a host of a VCS inventory, Stackweaver refuses that update with its
409, because its variables come from the repository file and only a resend of equal values is accepted
(`checkVCSHostEdit`, `core/services/ansible/inventory.go:463-490` at `235b96131`); the user writes the
value with its file type (`retries = 3`). The README note says both.

Rollback: Terraform refuses state whose schema version is newer than the provider's, so a 0.7.x
provider cannot read upgraded state. The README note tells operators to keep the state backup Terraform
writes before upgrading.

### D6. Concurrency, failure and retry

An update that sends `variables` replaces Stackweaver's whole object, as it does today; D9 limits that to
updates whose `variables` changed, and this feature keeps that rule. A refused request (a 409 on a VCS
inventory's host, a 4xx validation error) leaves state unchanged, as today. A retry after a failed apply
sends the same typed object, so replay is idempotent. Nothing in this feature adds a request.

### D7. Documentation

The registry pages `website/docs/r/ansible_{inventory,host,group}.html.markdown` describe `variables` as
an object of any JSON values, with an example holding a number, a list and a nested object, and the
number limit of D4. The per-resource specs change the `variables` row to `dynamic / jsonb` and add the
D4 refusal and the upgrade to their criteria. The README gains "Upgrading from 0.7.x and earlier:
Ansible variables keep their type", covering D5's first plan in both directions, the VCS host case, the
playbook-visible change and rollback.
If a release ships before this feature, the heading names that release instead.

## Acceptance Criteria

- [ ] AC-01: A number, boolean, null, list and nested object set in `variables` on an inventory, a host
      and a group are stored by Stackweaver with those JSON types, as the object's `GET` route shows,
      and the plan after apply is empty. A resource that leaves `variables` out settles to an empty
      object with an empty plan.
- [ ] AC-02: A variable value of any JSON type that another client stored on an inventory, host or group
      reads into state with that JSON type; a configuration stating the same values plans no change, and
      an import of the object reads the same values.
- [ ] AC-03: A configured number Stackweaver cannot store exactly, at any depth of `variables`, fails at
      plan with an error naming its path and telling the user to write it as a string, or, when unknown
      at plan, fails at apply before any request, leaving the stored object unchanged.
- [ ] AC-04: State that each released provider version 0.4.0, 0.4.1, 0.5.0, 0.5.1, 0.6.0, 0.7.0, 0.7.1
      and 0.7.2 wrote for an inventory, a host and a group upgrades without error and without losing a
      variable. A configuration whose values are strings then plans no change; a configuration with
      `retries = 3` plans one in-place update per resource, after which Stackweaver stores a number and
      the next plan is empty.
- [ ] AC-05: A host or group update that does not change `variables` sends no `variables` member, and one
      that changes it sends the whole typed object.
- [ ] AC-06: The registry pages and per-resource specs of the three resources describe `variables` as an
      object of any JSON values with the number limit, and the README carries the upgrade note of D7.

## Test Plan

| Criterion | Proof |
| --- | --- |
| AC-01 | Unit `TestAnsibleVariablesRequestBody` in `internal/stackweaver/ansible_{inventory,host,group}_test.go`: an `httptest` server captures create and update bodies; `variables` must decode to `retries` a JSON number 3, `enabled` true, `nothing` null, `list` `["a",1]` and `obj` `{"a":{"b":1.5}}`. Fails first on the current string structs. Acceptance `TestAccStackweaverAnsibleVariables_types`: one configuration with all three resources holding those values; a check reads each object with `testAccAPIRaw` `GET` and asserts the JSON types; a `PlanOnly` step expects an empty plan; a fourth host without `variables` checks state `variables = {}` and an empty plan. |
| AC-02 | Unit `TestAnsibleVariablesFromJSON` in `internal/provider/stackweaver_ansible_variables_test.go`: each JSON type converts to the expected value, `9007199254740993` in a response keeps every digit, and a prior `map(string)` value equal as JSON is kept with its type. Fails first because the helper does not exist and `stringifyVars` returns text. Acceptance `TestAccStackweaverAnsibleVariables_otherWriter`: a check `PATCH`es each object's `variables` to `{"retries":3,"obj":{"k":[1,"x"]}}` through the API; the next step, with a configuration stating those values, expects an empty plan; an import step with `ImportStateVerify` covers `variables`. |
| AC-03 | Unit `TestAnsibleVariablesExactNumbers`: must pass `3`, `-2.5e-3`, `0.1`, `9007199254740992`; must fail `9007199254740993` and `1e400`, at top level and nested in an object and a list, with the path in the message. Acceptance `TestAccStackweaverAnsibleVariables_inexactNumber`: a plan with `big = 9007199254740993` on a host expects the error; a step whose number comes from a `terraform_data` output unknown at plan expects the same error at apply, and a check `GET`s the host and finds its variables unchanged. |
| AC-04 | Acceptance `TestAccStackweaverAnsibleVariables_upgrade`, one subtest per version: step 1 creates an inventory, host and group with `{ user = "deploy", retries = 3 }` through `ExternalProviders` at that version; step 2 switches to this build with the same configuration and expects, through `ConfigPlanChecks`, exactly one update per resource with `retries` a known number, applies, and `GET`s each object to find `retries` a JSON number; step 3 expects an empty plan. A second subtest per version uses only string values and expects an empty plan right after the switch. 0.4.0 and 0.4.1 come from the Registry; 0.5.0 to 0.7.2 come from a filesystem mirror a test helper builds from the GitHub release zips, each checked against its `SHA256SUMS`, through a `TF_CLI_CONFIG_FILE` the helper writes. Unit `TestAnsibleVariablesUpgradeV0`: the upgrader turns a version 0 map into an object of the same strings, keeps null and empty, and copies every other attribute. |
| AC-05 | Unit `TestHostUpdateOptionsChangedOnly` and `TestGroupUpdateOptionsChangedOnly`, extended: equal typed values give no `Variables`; a changed number gives the whole typed object. Acceptance `TestAccStackweaverAnsibleHost_changedOnly` and `TestAccStackweaverAnsibleGroup_changedOnly` pass unchanged. |
| AC-06 | Manual procedure at the feature head: read the three registry pages, the three per-resource specs and the README; each page and spec states that `variables` takes any JSON values, shows an example with a number, a list and a nested object and states the D4 limit; the README holds the D7 note with the first-plan update in both directions, the VCS host case, the playbook-visible type change and the rollback instruction. |

## Tasks

None yet; written once the document is planned.

## Open Questions

### Q1: How should `variables` take typed values?

**Recommendation:** A. Dynamic value. Configurations keep today's syntax and gain numbers, lists and
objects, with no rewrite.

| Option | You get | It costs |
| --- | --- | --- |
| **A. Dynamic value** (`variables = { retries = 3, tags = ["web"] }`) | Current configurations keep working unchanged; values keep their HCL type; plan output shows each variable | A conversion helper with JSON-equality on read, and the one-update import limit in Scope |
| **B. JSON string** (`variables = jsonencode({ retries = 3 })`) | Familiar pattern (like policy documents elsewhere); normalized JSON comparison is simple | Every existing configuration must be rewritten to `jsonencode(...)`; plan output shows one JSON string |

**Why this is yours:** both meet the goal, but they set different public syntax for three resources,
and B forces every user to edit their configuration.

### Q2: Should job template and schedule `extra_vars` get the same fix in this feature?

**Recommendation:** A. Their own issue. The schedule's `extra_vars` upgrade shipped only in 0.7.x, and
keeping this feature to the three resources the issue names keeps its scope frozen.

| Option | You get | It costs |
| --- | --- | --- |
| **A. Own issue** | This feature stays at three resources; `extra_vars` gets its own spec, upgrade and tests | `extra_vars` keeps the string conversion until that issue ships |
| **B. Join this feature** | One release fixes every Ansible variable type and carries one upgrade note | Two more resources, a second schedule upgrade (version 1 to 2) and more upgrade tests in this feature |

**Why this is yours:** scope. Both meet this issue's goal; the choice decides what ships together.

## Review Log

| Date | Review | Kind | Commit | Model | Isolation | Outcome |
| --- | --- | --- | --- | --- | --- | --- |

## Sources

- [Terraform Registry provider versions API](https://registry.terraform.io/v1/providers/vhco-pro/stackweaver/versions): the Registry lists 0.1.0 to 0.4.1 only.
- [vhco-pro/terraform-provider-stackweaver releases](https://github.com/vhco-pro/terraform-provider-stackweaver/releases): v0.5.0 to v0.7.2 publish `linux_amd64.zip` and `SHA256SUMS` assets for a local mirror.
