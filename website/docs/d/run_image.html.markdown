---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_run_image"
subcategory: "Runners"
description: |-
  Finds a run image by ID or name within an organization.
---

# Data Source: stackweaver_run_image

Use this data source to find a run image by its ID or name within an organization.

This is a native Stackweaver data source with no Terraform Enterprise equivalent.

## Example Usage

```hcl
data "stackweaver_run_image" "ansible" {
  organization = "my-org"
  name         = "ansible-azure"
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization.
* `id` - (Optional) ID of the run image. Set either `id` or `name`.
* `name` - (Optional) Name of the run image. Set either `id` or `name`.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the run image.
* `name` - Name of the run image.
* `kind` - The engine the image runs: `tofu` or `ansible`.
* `image` - The image reference.
* `digest` - The image digest. Null when there is none.
* `registry_credential_id` - ID of the registry credential the image is pulled with. Null when there is none.
* `description` - The run image's description. Null when there is none.
