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

To move selections to a new image of the same `kind` in the same organization without that
fallback:

1. Add the new image in its own resource block, with its own name, the same `kind` and the same
   `organization`, and apply.
2. Point each consumer that selects the old image at the new one. Terraform changes
   `run_image_id` on a `stackweaver_workspace` (a `tofu` image) and `tofu_run_image_id` or
   `ansible_run_image_id` on a `stackweaver_project` or `stackweaver_organization`. A job template or
   inventory source that selects an image directly has no provider argument for it in this version:
   change it in the Stackweaver UI, or with `PATCH /api/v2/ansible/job-templates/:id` or
   `PATCH /api/v2/ansible/inventory-sources/:id` and the `run-image-id` attribute.
3. Check every selection before deleting the old image:
   * Projects and organizations: read their selection directly, as `tofu_run_image_id` or
     `ansible_run_image_id` of the `stackweaver_project` or `stackweaver_organization` resource, or
     `tofu-run-image-id` or `ansible-run-image-id` from `GET /api/v2/projects/:id` or
     `GET /api/v2/organizations/:name`. It must not be the old image.
   * Workspaces, job templates and inventory sources: read the `stackweaver_effective_settings` data
     source (`object` of `workspace`, `job_template` or `inventory_source`), which covers only these
     objects. `settings.run_image_id.value` must not be the old image.
4. Remove the old image's block, and apply.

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
