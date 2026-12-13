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
* `registry_credential_id` - (Optional) ID of the registry credential the image is pulled with.
* `description` - (Optional) A description of the run image.

`digest`, `registry_credential_id` and `description` must not be empty when set. To clear one,
remove the argument from the configuration. `name`, `image` and `digest` also must not start or end
with whitespace, because Stackweaver trims them; a whitespace-only `digest` fails at plan and leaves
the pin as it is.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the run image.

## Import

Run images can be imported with `<ORGANIZATION NAME>/<RUN IMAGE ID>` as the import ID. The
provider checks that the run image belongs to the organization. For example:

```shell
terraform import stackweaver_run_image.ansible my-org/5b4a3c2d-1e0f-4a9b-8c7d-6e5f4a3b2c1d
```
