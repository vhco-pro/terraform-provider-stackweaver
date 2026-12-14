<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
---
name: stackweaver_run_image
tfe_alias: n/a
kind: resource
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

**Native resource - no TFE equivalent.** A run image is a named image an organization's OpenTofu
runs (`kind = "tofu"`) or Ansible jobs (`kind = "ansible"`) run in. Workspaces, job templates,
inventory sources, projects and the organization select one by id, and deleting a run image clears
it from every object that selected it. Registered as `stackweaver_run_image` only (no `tfe_` alias).

## Client approach

`native-client`. Served by `RunImagesService` in `internal/stackweaver/run_image.go` (List, Create,
Read, Update, Delete), a framework resource in `internal/provider/resource_stackweaver_run_image.go`.

## Schema

| Attribute | Type | Req/Opt/Computed | ForceNew | Default | Sensitive | Notes |
|-----------|------|------------------|----------|---------|-----------|-------|
| `id` | string | Computed | - | - | no | server id |
| `organization` | string | Required | yes | - | no | the route's organization name; kept from configuration, prior state or the import ID, never read from the `organization` relationship (which carries the organization's UUID) |
| `name` | string | Required | no | - | no | |
| `kind` | string | Required | yes | - | no | plan-time `OneOf` `tofu`, `ansible` |
| `image` | string | Required | no | - | no | reference with an optional tag |
| `digest` | string | Optional | no | - | no | non-empty and without leading or trailing whitespace when set (plan-time; the API trims it, and a whitespace-only value would clear the pin); `""` reads as null; removal sends `""` |
| `registry_credential_id` | string | Optional | no | - | no | non-empty when set; a canonical lowercase UUID (plan-time), as the API returns it; null stays null; removal sends `""` |
| `description` | string | Optional | no | - | no | non-empty when set; `""` reads as null; removal sends `""` |

## Wire contract

- **Create:** `POST /organizations/:name/run-images` with `name`, `kind`, `image`, `digest?`,
  `registry-credential-id?`, `description?`.
- **Read:** `GET /run-images/:id`. 404 removes the resource from state. A read never changes
  `organization`, so a refresh never plans a replacement.
- **Trimmed values:** the API trims `name`, `image` and `digest`; a configured value that is empty or
  starts or ends with whitespace fails at plan.
- **Update:** `PATCH /run-images/:id` with only the changed attributes; a removed Optional attribute
  is sent as `""`.
- **Delete:** `DELETE /run-images/:id`; a 404 counts as deleted. The API clears the image from every
  workspace, project, organization, job template and inventory source that selected it, and each
  falls back to the next level (`run_images.go:297-323` at `70610744d`). A change of `kind` or
  `organization` deletes it through the replacement. The API refuses a selection of another
  organization's image or of the wrong kind (`backend/internal/api/v2/levelrefs/levelrefs.go:44-62`),
  so only a new image of the same kind in the same organization can take over the selections; the
  registry page gives that order and names each consumer's selection attribute (`run_image_id` on a
  workspace, `tofu_run_image_id` and `ansible_run_image_id` on a project or organization). A job
  template's or inventory source's direct selection has no provider argument in this version and
  changes through the UI or `PATCH /api/v2/ansible/job-templates/:id` or
  `/ansible/inventory-sources/:id` with `run-image-id` (`handlers/ansible/playbooks.go:336-337`,
  `inventory_sources.go:165-166` at `70610744d`). Before anything changes, every selection of the old
  image is recorded: project and organization selections read directly (the resources'
  `tofu_run_image_id` and `ansible_run_image_id`, or the API's `tofu-run-image-id` and
  `ansible-run-image-id`), and workspaces, job templates and inventory sources with
  `stackweaver_effective_settings`, which covers only workspaces, job templates, inventory sources and
  inventories (`routes/routes.go:552-555`). Before the old image is deleted, each recorded selection
  is read again and must be the new image's id, not merely another value. The `level`
  `stackweaver_effective_settings` reports separates a direct selection, changed on the object
  itself, from an inherited one (`project` or `organization`), which follows the parent's change and
  is only verified.
- **JSON:API type:** `run-images`. The API's 422 sentences reach the diagnostic unchanged, such as
  "digest must be sha256:<64 lowercase hex characters>".
- **Import:** `<organization>/<run image id>`. Any other form fails with "the run image import ID must
  be <organization>/<run image id>, got ..."; an id not among the organization's run images fails
  with "organization ... has no run image ...".

## Acceptance criteria (these ARE the test)

1. `apply` creates an `ansible` run image; the next plan is empty.
2. Changing `image` and `digest` applies in place.
3. Removing `digest` sends `"digest": ""` and the API then reads it empty.
4. Import with `<organization>/<id>` and `ImportStateVerify` passes.
5. Changing `kind` plans a replacement; `digest = ""` fails at plan.
6. `destroy` removes the run image.

## Runtime criterion

A run or job whose effective run image is this one runs in the image. The provider's tests prove the
configuration; the runtime effect belongs to the launcher.

## Docs + example

- Provider docs page: `website/docs/r/run_image.html.markdown`.

## Divergences from upstream / TFE

Native resource - no TFE equivalent.
