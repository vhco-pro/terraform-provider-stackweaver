<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_run_image
tfe_alias: n/a
kind: data-source
family: runners
origin: native
backing_api: implemented
client_approach: native-client
status: implemented
upstream_file: n/a (native - no terraform-provider-tfe equivalent)
go_tfe_type: n/a
compat_doc: n/a (native surface; source of record is this spec + core/models/run_image.go)
---
# stackweaver_run_image

**Native data source - no TFE equivalent.** Finds a run image by id or name within an organization.

## Client approach

`native-client`. `RunImagesService.List` in `internal/stackweaver/run_image.go`; `findRunImage` in
`internal/provider/data_source_stackweaver_run_image.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `organization` | string | Required | - | - | no | for both lookup forms |
| `id` | string | Optional+Computed | - | - | no | exactly one of `id` and `name` |
| `name` | string | Optional+Computed | - | - | no | |
| `kind` | string | Computed | - | - | no | `tofu` or `ansible` |
| `image` | string | Computed | - | - | no | |
| `digest` | string | Computed | - | - | no | `""` reads as null |
| `registry_credential_id` | string | Computed | - | - | no | null stays null |
| `description` | string | Computed | - | - | no | `""` reads as null |

## Wire contract

- **Read/lookup:** every page of `GET /organizations/:name/run-images` at `page[size]=100`, filtered
  by id or name, so an id from another organization is not found. Errors: "organization %q has no run
  image %q" (id), "organization %q has no run image named %q" (name), "organization %q has N run images
  named %q; look it up by id".
- **JSON:API type:** `run-images`.

## Acceptance criteria (these ARE the test)

1. Lookup by id and by name returns the resource's attributes.

## Runtime criterion

Read-only lookup with no runtime effect.

## Docs + example

- Provider docs page: `website/docs/d/run_image.html.markdown`.

## Divergences from upstream / TFE

Native data source - no TFE equivalent.
