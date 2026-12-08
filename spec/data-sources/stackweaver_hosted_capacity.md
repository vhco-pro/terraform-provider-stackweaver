<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_hosted_capacity
tfe_alias: n/a
kind: data-source
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/agent_pool.go)
---
# stackweaver_hosted_capacity

**Native data source - no TFE equivalent.** Reads an organization's hosted capacity as a member of
the organization: the job limit and placement group a platform administrator set, the work in flight
and queued, and the hosted launchers online. Setting the limit and placement group is not part of the
provider yet: it needs a Stackweaver administrator route that a platform administrator who is not a
member of the organization can use.

## Client approach

`native-client`. `RunnerSettingsService.ReadHostedCapacity` in `internal/stackweaver/runner_settings.go`;
the data source is `internal/provider/data_source_stackweaver_hosted_capacity.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Optional+Computed | - | provider default | no | |
| `id` | string | Computed | - | - | no | the organization's name |
| `pool_id` | string | Computed | - | - | no | |
| `max_concurrent_jobs` | int | Computed | - | - | no | |
| `placement_group` | string | Computed | - | - | no | |
| `in_flight` | int | Computed | - | - | no | |
| `queued` | int | Computed | - | - | no | |
| `launchers_online` | int | Computed | - | - | no | |
| `queue_reason` | string | Computed | - | - | no | `""` reads as null |

## Wire contract

- **Read:** `GET /organizations/:name/hosted-capacity`, attributes `pool-id`, `max-concurrent-jobs`,
  `placement-group`, `in-flight`, `queued`, `launchers-online`, `queue-reason`.
- **JSON:API type:** `hosted-capacities`.
- **Errors:** the API's sentences reach the diagnostic unchanged: 403 "You are not a member of this
  organization" (platform administrators included) and 404 "the organization has no hosted capacity".

## Acceptance criteria (these ARE the test)

1. A member reads `max_concurrent_jobs` and `launchers_online`.
2. An owner of another organization gets "You are not a member of this organization".

## Runtime criterion

Read-only lookup with no runtime effect.

## Docs + example

- Provider docs page: `website/docs/d/hosted_capacity.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
