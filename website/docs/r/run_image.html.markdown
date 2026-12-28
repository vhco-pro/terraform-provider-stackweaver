---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_run_image"
subcategory: "Runners"
description: |-
  Manages a run image: an image an organization's OpenTofu runs or Ansible jobs run in.
---

# stackweaver_run_image

Manages a run image: a named image an organization's OpenTofu runs or Ansible jobs run in.
Workspaces, job templates, inventory sources, projects and the organization select a run image by
its ID.

Deleting a run image clears it from every object that selected it.

This is a native Stackweaver resource with no Terraform Enterprise equivalent.

## Example Usage

```hcl
resource "stackweaver_run_image" "ansible" {
  organization = "my-org"
  name         = "ansible-azure"
  kind         = "ansible"
  image        = "ghcr.io/my-org/ansible-runner:2.18"
  digest       = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
  description  = "Ansible with the Azure collections"
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization the run image belongs to. Changing it replaces the run image.
* `name` - (Required) Name of the run image.
* `kind` - (Required) The engine the image runs: `tofu` or `ansible`. Changing it replaces the run image.
* `image` - (Required) The image reference with an optional tag. Pin it with `digest`.
* `digest` - (Optional) The image digest, `sha256:` followed by 64 lowercase hex characters.
* `registry_credential_id` - (Optional) ID of the registry credential the image is pulled with. It must be a canonical lowercase UUID, as Stackweaver returns it; another spelling fails at plan.
* `description` - (Optional) A description of the run image.

`digest`, `registry_credential_id` and `description` must not be empty when set. To clear one,
remove the argument from the configuration. `name`, `image` and `digest` also must not start or end
with whitespace, because Stackweaver trims them; a whitespace-only `digest` fails at plan and leaves
the pin as it is.

## Replacing a run image

Deleting a run image clears it from every workspace, project, organization, job template and inventory
source that selected it, and each of them falls back to the image of the next level up, or to the
default. Changing `kind` or `organization` deletes the image through its replacement in the same way.

To move selections to a new image of the same `kind` in the same organization without the fallback,
pause other writes to selections before step 1. Only you may change selections until deletion succeeds.

1. Record every selection of the old image before you change anything:
   * Projects and organizations: read their selection directly, as `tofu_run_image_id` or
     `ansible_run_image_id` of the `stackweaver_project` or `stackweaver_organization` resource, or
     `tofu-run-image-id` or `ansible-run-image-id` from `GET /api/v2/projects/:id` or
     `GET /api/v2/organizations/:name`.
   * Workspaces, job templates and inventory sources: read the `stackweaver_effective_settings` data
     source (`object` of `workspace`, `job_template` or `inventory_source`), which covers only these
     objects, and note each one whose `settings.run_image_id.value` is the old image, with its
     `level`.
2. Add the new image in its own resource block, with its own name, the same `kind` and the same
   `organization`, and apply.
3. Change the selections where they are made, using the `level` you recorded:
   * A project's or organization's selection, and an object whose `level` is its own (`workspace`,
     `job-template` or `inventory-source`), selects the image directly: point that selection at the
     new image. Terraform changes `run_image_id` on a `stackweaver_workspace` (a `tofu` image) and
     `tofu_run_image_id` or `ansible_run_image_id` on a `stackweaver_project` or
     `stackweaver_organization`, and `run_image_id` on a `stackweaver_ansible_job_template` or
     `stackweaver_ansible_inventory_source` (an `ansible` image).
   * An object whose `level` is `project` or `organization` inherits the image: leave it alone. It
     follows when you change that project or organization, and a selection written on it would stop
     it following later changes there.
4. Read every recorded selection again the same way, inherited ones included. Each must now be the
   new image's ID, at the same `level` as before, not just
   something other than the old one: an empty value, a default or another image means that consumer
   would run in a different image.
5. Right before the delete, check every project, organization, workspace, job template and
   inventory source again, including any consumer missing from the first check. Confirm that
   nothing selects the old image. Deleting it clears every selection that exists at that moment.
6. Remove the old image's block and apply. Resume other writes only after the delete succeeds.

A change of `kind` or `organization` cannot keep the selections: a consumer selects only an image of
its own organization, and a workspace only a `tofu` image, a job template or inventory source only an
`ansible` one. Those consumers fall back when the old image is deleted; select a suitable image for
them afterwards.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the run image.

## Import

Run images can be imported with `<ORGANIZATION NAME>/<RUN IMAGE ID>` as the import ID. The
provider checks that the run image belongs to the organization. For example:

```shell
terraform import stackweaver_run_image.ansible my-org/5b4a3c2d-1e0f-4a9b-8c7d-6e5f4a3b2c1d
```
