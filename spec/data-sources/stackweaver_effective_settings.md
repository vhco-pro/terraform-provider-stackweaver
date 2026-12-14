<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_effective_settings
tfe_alias: n/a
kind: data-source
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + backend/internal/api/v2/handlers/effective_settings.go)
---
# stackweaver_effective_settings

**Native data source - no TFE equivalent.** Reads the effective settings of a workspace, job
template, inventory source or inventory: the value Stackweaver resolves for each setting and the level
it came from.

## Client approach

`native-client`. `RunnerSettingsService.ReadEffectiveSettings` in
`internal/stackweaver/runner_settings.go`; the data source is
`internal/provider/data_source_stackweaver_effective_settings.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `object` | string | Required | - | - | no | plan-time `OneOf` `workspace`, `job_template`, `inventory_source`, `inventory` |
| `id` | string | Required | - | - | no | the object's id |
| `settings` | map(object) | Computed | - | - | no | keyed by the API's setting name in snake case; each entry `{value, level}` (strings) |

`value` is a string: a string as itself, a number in decimal, a boolean as `true` or `false`, and
null as `""`. `level` is the API's level (such as `workspace`, `project`, `organization`,
`deployment`); a null level reads as null.

## Wire contract

- **Read:** `GET /workspaces/:id/effective-settings`, `GET /ansible/job-templates/:id/effective-settings`,
  `GET /ansible/inventory-sources/:id/effective-settings` or
  `GET /ansible/inventories/:id/effective-settings`, by `object`.
- **JSON:API type:** `effective-settings`; each attribute is `{value, level}`. Only the settings the
  API returns for the object appear (for example `execution-mode`, `agent-pool-id`, `tofu-version`,
  `run-timeout`, `run-image-id`, `identity-binding-id` become `execution_mode` and so on); an
  inventory reports only `identity_binding_id`.

## Acceptance criteria (these ARE the test)

1. With an organization run timeout and identity binding set through the API, a workspace, a job
   template and an inventory source read `run_timeout` with level `organization`, and an inventory
   reads `identity_binding_id` with level `organization`. The organization's values are restored
   afterwards.

## Runtime criterion

Read-only lookup with no runtime effect.

## Docs + example

- Provider docs page: `website/docs/d/effective_settings.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
