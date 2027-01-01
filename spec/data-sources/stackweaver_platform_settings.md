<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_platform_settings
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
# stackweaver_platform_settings

**Native data source - no TFE equivalent.** Reads the organization creation policy and the read-only
deployment block the operator configures for the whole installation.

## Client approach

`native-client`. `PlatformService.ReadSettings` in `internal/stackweaver/platform.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | always `platform-settings` |
| `organization_creation` | string | Computed | - | - | no | `everyone` or `platform-admins` |
| `deployment` | object | Computed | - | - | no | see below |
| `deployment.images_allowed_registries` | list(string) | Computed | - | - | no | null when the API sends null |
| `deployment.hosted_default_max_concurrent_jobs` | int | Computed | - | - | no | 0 for unlimited |
| `deployment.provider_lock_mode_default` | string | Computed | - | - | no | null when the server does not report it |
| `deployment.run_timeout_default` / `sync_timeout` | int | Computed | - | - | no | seconds |
| `deployment.job_log_max_bytes` / `cache_size_limit` | int | Computed | - | - | no | bytes |
| `deployment.registry_storage_limit` | int | Computed | - | - | no | default registry storage limit in bytes; null when the server does not report it |
| `deployment.registry_max_concurrent_publishes` | int | Computed | - | - | no | max concurrent registry publishes per API replica; null when the server does not report it |
| `deployment.registry_max_concurrent_publishes_per_organization` | int | Computed | - | - | no | max concurrent registry publishes per organization per API replica; null when the server does not report it |
| `deployment.storage_quota` | int | Computed | - | - | no | default storage quota of an organization in bytes, 0 for none; null when the server does not report it |
| `deployment.runner_rate_limit` / `job_rate_limit` | object | Computed | - | - | no | `{ rps, burst }` |
| `deployment.mirror` | object | Computed | - | - | no | **null** when no mirror is configured |
| `deployment.mirror.galaxy_servers` | list(object) | Computed | - | - | no | `{ name, url, has_token }`; never the token |
| `deployment.mirror.has_ca_certificates` | bool | Computed | - | - | no | never the PEM text |
| `deployment.mirror.*` (URLs, proxies) | string | Computed | - | - | no | `tofu_releases_url`, `tofu_version_index_url`, `provider_network_mirror`, `pip_index_url`, `pip_trusted_host`, `http_proxy`, `https_proxy`, `no_proxy`, as the API returns them (no user information) |

## Wire contract

- **Read:** `GET /platform/settings`, JSON:API type `platform-settings`, attributes
  `organization-creation` and `deployment` (dash-cased members, mapped to snake case).
- The API already strips secrets: Galaxy tokens appear as `has-token`, CA certificates as
  `has-ca-certificates`, proxy URLs without user information.

## Acceptance criteria (these ARE the test)

1. `deployment.run_timeout_default` matches the slot, and `mirror` is null unless
   `STACKWEAVER_ACC_MIRROR=1` (`TestAccStackweaverPlatformSettingsDataSource_basic`).
2. Against an API started with a Galaxy server and its token, a CA file and an HTTPS proxy with
   credentials, `has_token` and `has_ca_certificates` are true and `terraform show -json` contains none
   of the token, the PEM text or the proxy password (`TestAccStackweaverPlatformSettingsDataSource_mirror`).
3. `deployment.storage_quota` matches the API (`TestAccStackweaverOrganizationStorageDataSource_basic`).
4. Unit tests: a null mirror stays null; a present mirror maps every member; no schema attribute holds
   a secret.

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/platform_settings.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
