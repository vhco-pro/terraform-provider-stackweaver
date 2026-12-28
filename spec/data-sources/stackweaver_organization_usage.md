<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_organization_usage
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
# stackweaver_organization_usage

**Native data source - no TFE equivalent.** Reads one UTC calendar month of execution usage for an
organization: distinct runs, Ansible jobs, sync work items, total execution seconds, rounded-up
minutes per capacity (`hosted` and `own`), and the organization's present member count. Usage is
read-only, so there is no resource.

## Client approach

`native-client`. `OrganizationUsageService.Read` in `internal/stackweaver/organization_usage.go`;
the data source is `internal/provider/data_source_stackweaver_organization_usage.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Required | - | - | no | name of the organization |
| `month` | string | Optional+Computed | - | current UTC month | no | `YYYY-MM` in UTC |
| `id` | string | Computed | - | - | no | the organization's UUID |
| `organization_name` | string | Computed | - | - | no | organization name reported in the summary |
| `member_count` | int64 | Computed | - | - | no | present number of members in the organization; null if omitted or null |
| `hosted` | object | Computed | - | - | no | usage on hosted launchers; null if the API returns null or omits it |
| `hosted.runs` | int64 | Computed | - | - | no | distinct runs ending in the month; null if omitted or null |
| `hosted.jobs` | int64 | Computed | - | - | no | distinct Ansible jobs ending in the month; null if omitted or null |
| `hosted.syncs` | int64 | Computed | - | - | no | distinct sync work items ending in the month; null if omitted or null |
| `hosted.seconds` | number | Computed | - | - | no | total execution time in seconds (exact numeric representation); null if omitted or null |
| `hosted.minutes` | int64 | Computed | - | - | no | total execution time in minutes (month seconds rounded up once); null if omitted or null |
| `own` | object | Computed | - | - | no | usage on the organization's own launchers; null if the API returns null or omits it |
| `own.runs` | int64 | Computed | - | - | no | distinct runs ending in the month; null if omitted or null |
| `own.jobs` | int64 | Computed | - | - | no | distinct Ansible jobs ending in the month; null if omitted or null |
| `own.syncs` | int64 | Computed | - | - | no | distinct sync work items ending in the month; null if omitted or null |
| `own.seconds` | number | Computed | - | - | no | total execution time in seconds (exact numeric representation); null if omitted or null |
| `own.minutes` | int64 | Computed | - | - | no | total execution time in minutes (month seconds rounded up once); null if omitted or null |

## Wire contract

- **Read:** `GET /organizations/:name/usage` (or `GET /organizations/:name/usage?month=YYYY-MM`
  when `month` is set).
- **JSON:API type:** `usage-summaries`, with `id` (UUID) and attributes `month`,
  `organization-name`, `member-count`, `hosted` (`runs`, `jobs`, `syncs`, `seconds`, `minutes`) and
  `own` (`runs`, `jobs`, `syncs`, `seconds`, `minutes`). The client validates `id`, `type`,
  `attributes`, `organization-name` and `month` (`YYYY-MM`), rejects a response whose `month`
  differs from an explicitly requested `month`, decodes metrics with presence so missing or null
  counters stay null instead of zero, and decodes `seconds` as an exact JSON number mapped to
  Terraform `number` so both fractional `hosted.seconds` and large integer `own.seconds` values are
  preserved without 64-bit floating-point rounding.
- **Empty month:** keeps zeros reported by the API. Unreported capacity objects, counters and
  member count stay null. Missing usage alone does not cause an error.
- **Access:** organization members (using a session or user token) and organization tokens with
  organization-wide read permission. Team, project, recovery and launcher credentials are refused.
- **Errors:** refusals (403, 404, 409, 422 for an invalid month) reach the diagnostic with the
  API's text. An older API without the route returns a 404 error.

## Acceptance criteria (these ARE the test)

1. Unit tests verify the schema, omitted `month` (no query parameter), explicit `month`
   (`?month=YYYY-MM`), fractional and large-integer `seconds`, an empty month returning zeros,
   missing or null counters staying null, null capacity objects, summary identity and month
   validation, requested-month mismatch rejection, empty `month` rejection before sending a request,
   and 403/404/409/422 refusals (`TestOrganizationUsageRead`, `TestOrganizationUsageReadValidation`,
   `TestOrganizationUsageReadLargeOwnSeconds`, `TestOrganizationUsageReadMonthMismatch`,
   `TestOrganizationUsageReadRefusals`, `TestOrganizationUsageDataSourceRegistered`,
   `TestOrganizationUsageDataSourceSchema`, `TestOrganizationUsageDataSourceRead`,
   `TestOrganizationUsageDataSourceRefusals`).
2. Acceptance test runs a fixture run in the current UTC month, verifies nonzero usage survives the
   read by comparing the UUID, member count and both capacity objects with the live API response,
   checks an empty past month returning zeros, and confirms an invalid month fails with 422
   (`TestAccStackweaverOrganizationUsageDataSource_basic`; comparison logic unit-tested by
   `TestOrganizationUsageAccCheckMatchesAPI`).

## Runtime criterion

Read-only lookup with no runtime effect or import.

## Docs + example

- Provider docs page: `website/docs/d/organization_usage.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
