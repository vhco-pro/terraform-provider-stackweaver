<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_identity_binding
tfe_alias: n/a
kind: data-source
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/identity_binding.go)
---
# stackweaver_identity_binding

**Native data source - no TFE equivalent.** Looks an identity binding up by name across an
organization's agent pools and its hosted capacity, the way configurations refer to a binding.

## Client approach

`native-client`. `IdentityBindingsService.ListOrganization` in `internal/stackweaver/identity_binding.go`
reads every page; `findIdentityBinding` in `internal/provider/data_source_stackweaver_identity_binding.go`
filters the result.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Required | - | - | no | |
| `name` | string | Required | - | - | no | |
| `agent_pool_id` | string | Optional+Computed | - | - | no | narrows the lookup; conflicts with `hosted`; for the hosted binding, the organization's hosted pool id, which the API returns in the `agent-pool` relationship (`core/repository/identity_binding.go:247-272`) |
| `hosted` | bool | Optional+Computed | - | - | no | omitted: every binding of the name, hosted and customer; `true`: only the hosted capacity's binding; `false`: only customer pools' bindings, and when several still match the error asks for `agent_pool_id` in place of `hosted`; conflicts with `agent_pool_id` |
| `id` | string | Computed | - | - | no | |
| `mechanism` | string | Computed | - | - | no | |
| `service_account` | string | Computed | - | - | no | |
| `annotations` | map(string) | Computed | - | - | no | an empty map reads as null |
| `per_job_sa` | bool | Computed | - | - | no | |
| `reference` | bool | Computed | - | - | no | |
| `declared_externally` | bool | Computed | - | - | no | |
| `external_manager` | string | Computed | - | - | no | `""` reads as null |
| `object_present` | bool | Computed | - | - | no | nullable |
| `deployment_managed` | bool | Computed | - | - | no | |
| `azure_subscription_id` | string | Computed | - | - | no | `""` reads as null |

## Wire contract

- **Read/lookup:** `GET /organizations/:name/identity-bindings?page[size]=100&page[number]=N`,
  following `meta.pagination.total-pages` until the last page, then filtering by name and the
  narrowing argument. The organization list carries `agent-pool-name`, `hosted` and
  `deployment-managed` beside the resource's attributes.
- **JSON:API type:** `identity-bindings`.
- **Errors:** no match is "organization %q has no identity binding named %q"; more than one is
  "organization %q has N identity bindings named %q, on <pools>; set agent_pool_id or hosted to choose
  one", where each candidate is named by its `agent-pool-name` or "hosted"; with `hosted` set, it ends
  "set agent_pool_id instead of hosted to choose one", since the two conflict.

## Acceptance criteria (these ARE the test)

1. A binding is found by name and its attributes equal the resource's.
2. The same name in two pools is an error listing both pools, also when the two matches are on
   pages 1 and 2 of 100 (both pages are requested).
3. A customer binding named like the hosted one: left without `hosted` or `agent_pool_id` the lookup
   is ambiguous; `hosted = true` resolves the hosted one, `hosted = false` the customer one, and
   `agent_pool_id` the customer one.
4. With `hosted = false` and two customer bindings of the name (and a hosted one), the error names
   both pools and asks for `agent_pool_id` in place of `hosted`; `agent_pool_id` alone resolves one.
5. No match is an error naming the organization and name.

## Runtime criterion

Read-only lookup with no runtime effect.

## Docs + example

- Provider docs page: `website/docs/d/identity_binding.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
