<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_vcs_connection_health
tfe_alias: n/a
kind: data-source
family: vcs
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec and Stackweaver issue michielvha/stackweaver#1382)
---
# stackweaver_vcs_connection_health

**Native data source - no TFE equivalent.** Reads how Stackweaver's calls to the VCS provider go for
one connection. Health is read-only state, so there is no resource.

## Client approach

`native-client`. `PlatformService.ReadVCSConnectionHealth` in `internal/stackweaver/platform.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `vcs_connection_id` | string | Required | - | - | no | |
| `id` | string | Computed | - | - | no | the connection id |
| `status` | string | Computed | - | - | no | `healthy`, `degraded`, `exhausted`, `failing` or `unknown` |
| `rate_limit`, `rate_remaining` | int64 | Computed | - | - | no | null when the provider reports no limit |
| `rate_reset_at`, `rate_observed_at` | string | Computed | - | - | no | RFC 3339, null until known |
| `last_success_at`, `last_error_at` | string | Computed | - | - | no | RFC 3339, null until known |
| `last_error_class` | string | Computed | - | - | no | `auth`, `rate_limited`, `not_found`, `server` or `network`; null when none failed |
| `last_error_status` | int64 | Computed | - | - | no | null when none failed or no answer came |
| `last_webhook_at`, `last_poll_at` | string | Computed | - | - | no | RFC 3339, null until known |
| `polling_enabled` | bool | Computed | - | - | no | the installation's polling setting |
| `poll_target_count` | int64 | Computed | - | - | no | repositories followed through the connection |

## Wire contract

- **Read:** `GET /vcs-connections/:id/health`, a `vcs-connection-health` resource whose id is the
  connection's, with kebab-case attributes named as above. A missing connection is a 404 error.

## Acceptance criteria (these ARE the test)

1. Unit tests: every attribute of a failing connection is read, a remaining budget of 0 included; a
   connection with status `unknown` has null for every value not yet known; a missing connection is
   an error (`TestVCSConnectionHealthDataSourceRead`, `TestVCSConnectionHealthDataSourceNotFound`).
2. Both data sources agree with the API for the connection named by
   `STACKWEAVER_ACC_VCS_CONNECTION_ID` (`TestAccStackweaverVCSConnectionHealthDataSource_basic`).

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/vcs_connection_health.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
