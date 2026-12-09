<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_platform_admins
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
# stackweaver_platform_admins

**Native data source - no TFE equivalent.** Lists every platform administrator, declared or granted.

## Client approach

`native-client`. `PlatformService.ListAdmins` in `internal/stackweaver/platform.go`, through
`Client.platformAdminDo`, so a token without the role gives the same missing-token error as
`stackweaver_platform_admin`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | always `platform-admins` |
| `admins` | list(object) | Computed | - | - | no | each `{ email, username, declared }` |

## Wire contract

- **Read:** `GET /admin/users?filter[admin]=true`, every page (`page[size]=100`, following
  `meta.pagination.next-page`).
- **JSON:API type:** `users`; `declared` maps `platform-admin-declared`.
- **Token:** a user token minted with the platform administrator checkbox.

## Acceptance criteria (these ARE the test)

1. With the platform administrator token, the list contains the declared administrator with
   `declared = true` and the token's own granted user with `declared = false`
   (`TestAccStackweaverPlatformAdminsDataSource_basic`).
2. Unit tests: two pages are both read; a detail-less 404 gives the missing-token error.

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/platform_admins.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
