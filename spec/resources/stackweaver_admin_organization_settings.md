<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_admin_organization_settings
tfe_alias: n/a
kind: resource
family: platform
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface)
---
# stackweaver_admin_organization_settings

**Native resource - no TFE equivalent.** Manages organization settings as a platform administrator
without requiring membership in the organization. Registered only as
`stackweaver_admin_organization_settings` (no `tfe_` alias).

## Client approach

`native-client`. `PlatformService.ReadAdminOrganization` and `PlatformService.UpdateAdminOrganization`
in `internal/stackweaver/platform.go`. Requests go through `Client.platformAdminDoBody`, which maps a
detail-less 404 to `ErrPlatformAdminTokenRequired` and keeps the API's detail on every other error.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | organization name |
| `organization` | string | Required | yes | - | no | organization name, trimmed non-empty |
| `registry_storage_limit` | int | Optional+Computed | no | - | no | bytes, 0 or more; 0 uses the deployment default; managed only while set in configuration |
| `storage_quota` | int | Optional | no | - | no | bytes, 0 or more; 0 means no quota; null while the configuration does not set it |

Set `registry_storage_limit` in either this resource or `stackweaver_organization` for an organization.
Omit it from the other resource.

## Wire contract

- **Create:** sends one `PATCH /api/v2/admin/organizations/:name` (JSON:API type `organizations`) with
  the configured attributes, `registry-storage-limit` and `storage-quota`. When neither is set, sends
  `GET /api/v2/admin/organizations/:name` only. An omitted `registry_storage_limit` records the
  server's value; an omitted `storage_quota` stays null.
- **Read:** `GET /api/v2/admin/organizations/:name`. A 404 with detail removes the resource from
  state; a detail-less 404 is reported as a platform administrator token error and keeps state.
  `storage_quota` is read only when the state holds one.
- **Update:** sends `PATCH /api/v2/admin/organizations/:name` with the attributes that
  changed. Removing `registry_storage_limit` plans no change and leaves the server's value unchanged.
  Removing `storage_quota` sends `null`, which returns the organization to the deployment default.
- **Delete:** sends `storage-quota: null` when the state holds a quota; an organization that is gone is
  no error. Sends nothing otherwise, and never changes `registry-storage-limit`.
- **Answer checked:** a value the server did not store as sent, or a quota it still holds after a reset, is
  an error that keeps the prior state, so the next plan tries again.
- **Import:** by organization name. `storage_quota` stays null.
- **Older API:** if the server omits `registry-storage-limit`, leaving it out reads as null; configuring
  it returns a clear error. An API older than 5.207.0 refuses `storage-quota` with a 422.

## Acceptance criteria

1. With a dedicated platform administrator token, apply sets a disposable organization's
   `registry_storage_limit` above the limit reported by the deployment settings.
2. Leaving `registry_storage_limit` out after setting it plans no change and keeps the server value.
3. Import by organization name round-trips.
4. Setting `registry_storage_limit = 0` resets the organization to the installation default.
5. Unit tests cover create with and without the limit, update, reset to 0, removal from config, delete
   without API writes, import, gone organization on read, non-admin 404, 403/404/409/422 refusals, and
   an older API without the attribute.
6. `storage_quota` can be set, changed, set to 0, removed and destroyed. Removal and destroy return the
   organization to the deployment default, and the registry, cache and hosted limits stay as they were
   (`TestAccStackweaverAdminOrganizationSettings_storageQuota`).
7. A quota the configuration leaves out is not sent, stays null on read and import, and survives destroy
   (`TestAccStackweaverAdminOrganizationSettings_unmanagedStorageQuotaKept`,
   `TestAdminOrganizationSettingsStorageQuota`).

## Docs + example

- Provider docs page: `website/docs/r/admin_organization_settings.html.markdown`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
