<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_registry_provider_versions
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
# stackweaver_registry_provider_versions

**Native data source - no TFE equivalent.** Lists the published versions of a provider in an
organization's private registry, including each version's stored size in bytes.

## Client approach

`native-client`. `RegistryService.ListProviderVersions` in `internal/stackweaver/registry.go`,
reading every page via `meta.pagination.next-page`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | `<organization>/<registry_name>/<namespace>/<name>` |
| `organization` | string | Optional+Computed | - | provider default | no | organization name; defaults only when omitted (null); blank or padded values are rejected |
| `registry_name` | string | Optional+Computed | - | `private` | no | `private` or `public` |
| `namespace` | string | Optional+Computed | - | org (for private) | no | required for `public`, forbidden for `private` |
| `name` | string | Required | - | - | no | provider name |
| `versions` | list(object) | Computed | - | - | no | each item has `id`, `version`, `key_id`, `protocols`, `shasums_uploaded`, `shasums_sig_uploaded`, `size_bytes` (null when omitted or null on the wire), `created_at`, `updated_at` |

## Wire contract

- **Read:** `GET /api/v2/organizations/:name/registry-providers/:registry_name/:namespace/:provider_name/versions`,
  JSON:API type `registry-provider-versions`, paginated (`page[number]`, `page[size]`).
- Readable by members of the organization. API refusals (403, 404, 409, 422) reach the diagnostic
  with their detail text.

## Acceptance criteria

1. Reading a private provider with no published versions returns an empty `versions` list with
   `registry_name = "private"` and `namespace = <organization>`.
2. After publishing one signed archive, the data source lists its version and the total size of
   the archive, checksums and signature.
3. Unit tests verify schema, registration, `ValidateConfig` for public vs private namespace rules,
   multi-page collection, `size_bytes` mapping, and 403/404/409/422 refusals.

## Docs + example

- Provider docs page: `website/docs/d/registry_provider_versions.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
