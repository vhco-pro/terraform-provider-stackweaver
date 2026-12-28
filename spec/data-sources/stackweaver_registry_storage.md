<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_registry_storage
tfe_alias: n/a
kind: data-source
family: registry
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface)
---
# stackweaver_registry_storage

**Native data source - no TFE equivalent.** Reads an organization's private registry storage usage
and effective limit.

## Client approach

`native-client`. `RegistryService.ReadStorage` in `internal/stackweaver/registry.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Optional+Computed | - | provider default | no | organization name; defaults only when omitted (null); blank or padded values are rejected |
| `id` | string | Computed | - | - | no | organization name |
| `used_bytes` | int | Computed | - | - | no | bytes used, including files awaiting removal; null when omitted or null on the wire |
| `removing_bytes` | int | Computed | - | - | no | part of `used_bytes` awaiting removal; null when omitted or null on the wire |
| `limit_bytes` | int | Computed | - | - | no | effective storage limit in bytes; null when omitted or null on the wire |
| `limit_level` | string | Computed | - | - | no | `organization` or `deployment` |

## Wire contract

- **Read:** `GET /api/v2/organizations/:name/registry/storage`, JSON:API type `registry-storage`,
  attributes `used-bytes`, `removing-bytes`, `limit-bytes`, `limit-level`.
- Readable by members of the organization. API refusals (403, 404, 409, 422) reach the diagnostic
  with their detail text.

## Acceptance criteria

1. A new organization reports zero used and removing bytes, with the deployment's limit.
   Publishing one signed provider archive increases used bytes by the size of the archive,
   checksums and signature.
2. Unit tests verify schema, registration, default organization fallback, missing organization error,
   and 403/404/409/422 refusals.

## Docs + example

- Provider docs page: `website/docs/d/registry_storage.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
