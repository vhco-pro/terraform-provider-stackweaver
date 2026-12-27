<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_run_placement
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
# stackweaver_run_placement

**Native data source - no TFE equivalent.** Reads where a run's latest attempt was placed.

## Client approach

`native-client`. `PlatformService.ReadRunPlacement` in `internal/stackweaver/platform.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `run_id` | string | Required | - | - | no | |
| `id` | string | Computed | - | - | no | the run id |
| `attempt` | int | Computed | - | - | no | |
| `driver`, `placement_id`, `image`, `image_digest`, `image_level`, `node`, `queue_reason` | string | Computed | - | - | no | |
| `identity_binding_id` | string | Computed | - | - | no | nullable |
| `queue_cap`, `queue_in_flight`, `queue_position` | int | Computed | - | - | no | null off a hosted pool or when not queued; a null `queue_cap` never reads as 0, which means unlimited |
| `provider_lock` | object | Computed | - | - | no | `GET /runs/:id/provider-lock`: mode, level, the lock file and per phase its providers; null on 404 |

## Wire contract

- **Read:** `GET /runs/:id/placement`, JSON:API type `placements`; null on the wire stays null in
  state.

## Acceptance criteria (these ARE the test)

1. After an OpenTofu run finishes on a slot with a launcher, `driver` is set and matches the API
   (`TestAccStackweaverRunPlacementDataSource_basic`).
2. Unit tests: nulls kept; a present `queue_cap` of 0 stays 0.

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/run_placement.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
