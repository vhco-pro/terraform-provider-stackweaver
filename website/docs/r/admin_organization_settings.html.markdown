---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_admin_organization_settings"
subcategory: "Platform"
description: |-
  Manages administrator-level settings of an organization.
---

# stackweaver_admin_organization_settings

Manages settings of an organization as a platform administrator, without requiring membership in the organization. Needs the Stackweaver release after 5.192.0.

This is a native Stackweaver resource with no `terraform-provider-tfe` equivalent.

~> **Important:** This resource needs a user token minted with the platform administrator checkbox, belonging to a platform administrator. Any other token fails with an error naming the token you need.

Each setting is managed only while the configuration sets it. Leaving an attribute out, or removing it later, plans no change and keeps the organization's current value. Destroying this resource removes it from Terraform state and leaves the organization's settings unchanged.

## Example Usage

```hcl
provider "stackweaver" {
  hostname = "stackweaver.example.com"
  token    = var.platform_admin_token
}

resource "stackweaver_admin_organization_settings" "example" {
  organization           = "my-org"
  registry_storage_limit = 107374182400 # 100 GiB in bytes
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization. Changing it replaces the resource.
* `registry_storage_limit` - (Optional) Registry storage limit of the organization in bytes, `0` or more. Set `0` to return the organization to the installation's default limit. Only a platform administrator can set a limit above the default. Leaving it out keeps the organization's current limit. If you also use `stackweaver_organization` for this organization, set `registry_storage_limit` in only one of the two resources and leave it out of the other.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The name of the organization.

## Import

Administrator organization settings can be imported by organization name:

```shell
terraform import stackweaver_admin_organization_settings.example my-org
```
