<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_work_item
tfe_alias: n/a
kind: data-source
family: platform
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec and plan/features/platform-discovery.md)
---
# stackweaver_work_item

**Native data source - no TFE equivalent.** Reads one work item, a sync of the platform's control
plane run on a launcher (playbook snapshot, inventory file sync, constructed rebuild, dynamic source
sync, configuration snapshot, module tag snapshot), with its output and placement.

## Client approach

`native-client`. `PlatformService.ReadWorkItem` in `internal/stackweaver/platform.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Required | - | - | no | work item id |
| `kind`, `status`, `triggered_by`, `image`, `image_level`, `commit`, `error_message`, `created_at` | string | Computed | - | - | no | |
| `timeout_seconds` | int | Computed | - | - | no | |
| `output` | string | Computed | - | - | no | sent only by the single read; null when absent |
| `queued_at`, `started_at`, `finished_at` | string | Computed | - | - | no | null until set |
| `organization_id` | string | Computed | - | - | no | always present |
| `agent_pool_id`, `playbook_id`, `inventory_id`, `inventory_source_id`, `run_id` | string | Computed | - | - | no | from the relationships; empty when absent |
| `placement` | object | Computed | - | - | no | the placement record: `attempt`, `driver`, `placement_id`, `image`, `image_digest`, `image_level`, `identity_binding_id` (nullable), `node`, `queue_reason`, `queue_cap`, `queue_in_flight`, `queue_position` (nullable; null off a hosted pool or when not queued; a null `queue_cap` never reads as 0, which means unlimited) |

## Wire contract

- **Read:** `GET /work-items/:id`, JSON:API type `work-items`; relationships `organization`,
  `agent-pool`, `playbook`, `inventory`, `inventory-source`, `run`.
- Null on the wire stays null in state.

## Acceptance criteria (these ARE the test)

1. After a constructed inventory's sync finishes on a slot with a launcher, the data source reads its
   `status` and a `placement` with a `driver` (`TestAccStackweaverWorkItemDataSources_basic`).
2. Unit tests: every attribute mapped; `output` read; null timestamps, `identity_binding_id` and
   queue fields stay null; a present `queue_cap` of 0 stays 0; an absent output is null.

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/work_item.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
