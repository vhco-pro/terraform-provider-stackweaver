---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_admin_organization_settings"
subcategory: "Platform"
description: |-
  Manages administrator-level settings of an organization.
---

# stackweaver_admin_organization_settings

Manages settings of an organization as a platform administrator, without requiring membership in the organization. Needs Stackweaver 5.193.0 or later.

This is a native Stackweaver resource with no `terraform-provider-tfe` equivalent.

~> **Important:** This resource needs a user token minted with the platform administrator checkbox, belonging to a platform administrator. Any other token fails with an error naming the token you need.

Each setting is managed only while the configuration sets it, and leaving one out keeps the organization's current value. The two settings differ when you stop managing them:

| | Removed from the configuration | Resource destroyed |
| --- | --- | --- |
| `registry_storage_limit` | No change is planned and the organization keeps its limit. | The organization keeps its limit. |
| `storage_quota` | The organization returns to the installation's default quota. | The organization returns to the installation's default quota, if this resource set one. |

## Example Usage

```hcl
provider "stackweaver" {
  hostname = "stackweaver.example.com"
  token    = var.platform_admin_token
}

resource "stackweaver_admin_organization_settings" "example" {
  organization           = "my-org"
  registry_storage_limit = 107374182400 # 100 GiB in bytes
  storage_quota          = 536870912000 # 500 GiB in bytes
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization. Changing it replaces the resource.
* `registry_storage_limit` - (Optional) Registry storage limit of the organization in bytes, `0` or more. Set `0` to return the organization to the installation's default limit. Only a platform administrator can set a limit above the default. Leaving it out keeps the organization's current limit. If you also use `stackweaver_organization` for this organization, set `registry_storage_limit` in only one of the two resources and leave it out of the other.
* `storage_quota` - (Optional) Storage quota of the organization in whole bytes, `0` or more. `0` means no quota for the organization, also when the installation has a default quota. While an organization is at or over its quota, the API refuses new configuration versions and registry publishes. Leaving it out keeps the organization's quota and leaves this attribute null, so the plan does not show a quota set elsewhere. Removing it after this resource set it returns the organization to the installation's default quota. Needs Stackweaver 5.207.0 or later; an older API refuses it with a 422 error.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The name of the organization.

## Import

Administrator organization settings can be imported by organization name:

```shell
terraform import stackweaver_admin_organization_settings.example my-org
```

`storage_quota` stays null after an import, also when the organization has a quota. Set it in the configuration to manage it; the next plan then shows it as an addition.
