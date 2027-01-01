<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_organization_storage
tfe_alias: n/a
kind: data-source
family: organizations
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec)
---
# stackweaver_organization_storage

**Native data source - no TFE equivalent.** Reads the last measurement of an organization's stored
data, split into six kinds, and the storage quota in effect. The quota is set through
[`stackweaver_admin_organization_settings`](../resources/stackweaver_admin_organization_settings.md).

## Client approach

`native-client`. `OrganizationStorageService.Read` in `internal/stackweaver/organization_storage.go`;
the data source is `internal/provider/data_source_stackweaver_organization_storage.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Optional+Computed | - | provider's organization | no | trimmed non-empty |
| `id` | string | Computed | - | - | no | organization name |
| `state_bytes` / `configuration_bytes` / `logs_bytes` | int | Computed | - | - | no | bytes |
| `artifacts_bytes` / `cache_bytes` / `registry_bytes` | int | Computed | - | - | no | bytes |
| `total_bytes` | int | Computed | - | - | no | sum of the six kinds |
| `measured_at` | string | Computed | - | - | no | RFC 3339 in UTC; null before the first measurement |
| `complete` | bool | Computed | - | - | no | false while sizes are missing |
| `unsized_count` | int | Computed | - | - | no | items the figures leave out |
| `storage_quota` | int | Computed | - | - | no | quota in effect; null when there is none |
| `storage_quota_level` | string | Computed | - | - | no | `organization`, `deployment` or `none` |
| `over_quota` | bool | Computed | - | - | no | at or over the quota |
| `cache_size_limit` | int | Computed | - | - | no | bytes; null when the API sends null |
| `registry_storage_limit` | int | Computed | - | - | no | limit in effect, in bytes |

Every attribute the API sends as null or omits reads as null.

## Wire contract

- **Read:** `GET /organizations/:name/storage`, JSON:API type `storage-usage` (any other type is an
  error), dash-cased attributes mapped to snake case.
- **Access:** organization members with a user token, and organization tokens. Team and project tokens
  are refused.
- **Errors:** refusals reach the diagnostic with the API's text. An API older than 5.207.0 answers 404.

## Acceptance criteria (these ARE the test)

1. Unit tests cover the schema, the default organization, a measured organization over its quota, one
   without a measurement or a quota, a refusal, another resource type and a blank organization
   (`TestOrganizationStorageDataSource*`).
2. Every attribute matches the live API for an organization without a quota of its own, with one, and
   with the quota turned off (`TestAccStackweaverOrganizationStorageDataSource_basic`).

## Runtime criterion

Read-only lookup with no runtime effect or import.

## Docs + example

- Provider docs page: `website/docs/d/organization_storage.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
