---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_platform_admins"
subcategory: "Platform"
description: |-
  Lists every platform administrator.
---

# Data Source: stackweaver_platform_admins

Use this data source to list every platform administrator of the installation, including those the
deployment declares. This is a native Stackweaver data source with no `terraform-provider-tfe`
equivalent.

~> **Important:** This data source needs a user token minted with the platform administrator
checkbox, belonging to a platform administrator. Any other token fails with an error that names the
token you need.

## Example Usage

```hcl
data "stackweaver_platform_admins" "all" {}

output "declared_admins" {
  value = [for a in data.stackweaver_platform_admins.all.admins : a.email if a.declared]
}
```

## Argument Reference

This data source does not require any arguments.

## Attributes Reference

The following attributes are exported:

* `id` - Always `platform-admins`.
* `admins` - The platform administrators. Each element contains:
  * `email` - Email address of the administrator.
  * `username` - Username of the administrator.
  * `declared` - Whether the deployment declares the administrator, who then cannot be revoked
    through the API or managed with `stackweaver_platform_admin`.
