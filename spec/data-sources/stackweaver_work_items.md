<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_work_items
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
# stackweaver_work_items

**Native data source - no TFE equivalent.** Lists the newest work items of an organization, bounded
by `limit` and filtered by `kind` within that window, so an organization's growing sync history
is not read on every plan.

## Client approach

`native-client`. `PlatformService.ListWorkItems` in `internal/stackweaver/platform.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Optional+Computed | - | provider default | no | |
| `kind` | string | Optional | - | - | no | filter applied within the window |
| `limit` | int | Optional+Computed | - | `100` | no | 1 to 1000, validated at plan |
| `id` | string | Computed | - | - | no | the organization name |
| `items` | list(object) | Computed | - | - | no | newest first; each item has the `stackweaver_work_item` attributes except `output` |

## Wire contract

- **Read:** `GET /organizations/:name/work-items`, pages of 100, newest first, never more than
  `ceil(limit / 100)` pages. The API has no kind filter, so `kind` applies within the window.
- Items are de-duplicated by id across pages (an item created between two page reads repeats the
  last item of the earlier page). The page bound wins: the window holds at most `limit` items and
  fewer when an item arrived during the read.
- The list does not send `output`.

## Acceptance criteria (these ARE the test)

1. With `limit = 1`, the data source returns the item `GET /organizations/:name/work-items?page[size]=1`
   returns in the same step (`TestAccStackweaverWorkItemDataSources_basic`).
2. Unit tests: `limit = 150` requests exactly two pages; a rare `kind` only beyond the window is not
   returned and no further page is requested; with `limit = 200` a page 2 repeating the last item of
   page 1 yields 199 unique items and no third request; no `output` attribute; nulls kept.

## Runtime criterion

`CRUD-only` (read-only).

## Docs + example

- Provider docs page: `website/docs/d/work_items.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
