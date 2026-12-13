<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_pull_secret
tfe_alias: n/a
kind: data-source
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/pull_secret.go)
---
# stackweaver_pull_secret

**Native data source - no TFE equivalent.** Reads a pull Secret by id, or by name within an agent
pool.

## Client approach

`native-client`. `PullSecretsService.Read` (by id) and `List` (by name) in
`internal/stackweaver/pull_secret.go`; `findPullSecret` in
`internal/provider/data_source_stackweaver_pull_secret.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Optional+Computed | - | - | no | exactly one of `id` and `name`; conflicts with `agent_pool_id` |
| `name` | string | Optional+Computed | - | - | no | required together with `agent_pool_id` |
| `agent_pool_id` | string | Optional+Computed | - | - | no | the pool to find `name` in |
| `secret_name` | string | Computed | - | - | no | |
| `registry` | string | Computed | - | - | no | |
| `registry_credential_id` | string | Computed | - | - | no | null stays null |
| `reference` | bool | Computed | - | - | no | |
| `declared_externally` | bool | Computed | - | - | no | |
| `external_manager` | string | Computed | - | - | no | `""` reads as null |
| `object_present` | bool | Computed | - | - | no | nullable |

## Wire contract

- **By id:** `GET /pull-secrets/:id`.
- **By name:** every page of `GET /agent-pools/:id/pull-secrets` at `page[size]=100`, filtered by
  name. No match is "agent pool %q has no pull Secret named %q"; more than one is "agent pool %q has
  N pull Secrets named %q; look it up by id".
- **JSON:API type:** `pull-secrets`.

## Acceptance criteria (these ARE the test)

1. Lookup by id and by name returns the resource's attributes.

## Runtime criterion

Read-only lookup with no runtime effect.

## Docs + example

- Provider docs page: `website/docs/d/pull_secret.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
