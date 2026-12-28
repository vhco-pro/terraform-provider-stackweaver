<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_vcs_connection
tfe_alias: n/a
kind: data-source
family: vcs
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec and plan/features/platform-discovery.md)
---
# stackweaver_vcs_connection

**Native data source - no TFE equivalent.** Finds one VCS connection of an organization by provider
and account name, or by installation id, so a configuration needs no copied connection id.

## Client approach

`native-client`. `PlatformService.ListVCSConnections` in `internal/stackweaver/platform.go`; the match
runs in the provider (`platformFindVCSConnection`).

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Optional+Computed | - | provider default | no | |
| `vcs_provider` | string | Optional+Computed | - | - | no | `github`, `azure_devops` or `git`; with `account_name`. The API member `provider` maps here, because Terraform reserves `provider` as a meta-argument |
| `account_name` | string | Optional+Computed | - | - | no | compared case-insensitively; with `vcs_provider` |
| `installation_id` | string | Optional+Computed | - | - | no | instead of `vcs_provider` and `account_name` |
| `id` | string | Computed | - | - | no | the connection id |
| `account_type` | string | Computed | - | - | no | |
| `url`, `public_key`, `verified_at` | string | Computed | - | - | no | set for a Generic Git connection only |
| `capabilities` | list(string) | Computed | - | - | no | null when the server does not report it |
| `health_status` | string | Computed | - | - | no | the API member `health-status`; null when the server does not report it |
| `organization_scoped` | bool | Computed | - | - | no | the API member `organization-scoped`; null when the server does not report it |
| `project_ids` | set(string) | Computed | - | - | no | IDs from `relationships.allowed-projects`; callers without VCS management permission receive only the allowed projects they can read, which may be fewer than the full allowlist; null when the server does not report it |

## Wire contract

- **Read:** `GET /organizations/:name/vcs-connections`, every connection on one page, snake_case
  attributes `provider`, `account_name`, `account_type`, `installation_id`, the read-only
  `health-status` and `organization-scoped` attributes, and the `allowed-projects` relationship.
  For callers without VCS management permission, `allowed-projects.data` lists only the allowed
  projects the caller can read (which may be fewer than `allowed-projects.meta.total`); the data
  source exposes only the returned IDs.
- Arguments must name exactly one lookup: `vcs_provider` with `account_name`, or `installation_id`.
  Anything else is a configuration error, before any request.
- No match is an error; several matches are an error listing them.

## Acceptance criteria (these ARE the test)

1. The connection named by `STACKWEAVER_ACC_VCS_CONNECTION_ID` is found by `vcs_provider` and the
   upper-cased account name, and by installation id when it has one
   (`TestAccStackweaverVCSConnectionDataSource_basic`).
2. Unit tests: case-insensitive match; two connections with the same account name on different
   providers resolved by `vcs_provider`; an ambiguous match listing both; no match; the schema passes
   the framework's `ValidateImplementation` (no reserved attribute name).

3. `health_status` is the value the API reports, and null when the API omits it
   (`TestVCSConnectionDataSourceHealthStatus`).
4. `organization_scoped` and `project_ids` report the connection's scope (including when the API's
   `meta.total` exceeds the caller's readable project IDs), and null when an older API omits them
   (`TestVCSConnectionDataSourceScope`).

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/vcs_connection.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent. The API's `provider` is exposed as `vcs_provider`.
