---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_registry_storage"
subcategory: "Registry"
description: |-
  Reads an organization's private registry storage usage and effective limit.
---

# Data Source: stackweaver_registry_storage

Reads an organization's private registry storage usage and effective storage limit. Needs the Stackweaver release after 5.192.0.

Only members of the organization can read it. This is a native Stackweaver data source with no `terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_registry_storage" "this" {
  organization = "my-org"
}

output "registry_used_bytes" {
  value = data.stackweaver_registry_storage.this.used_bytes
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Optional) Name of the organization. Defaults to the provider's organization.

## Attributes Reference

The following attributes are exported:

* `id` - The organization's name.
* `used_bytes` - Bytes held in storage by the organization's published modules and providers, including files awaiting removal. Null when the server does not report it.
* `removing_bytes` - Part of `used_bytes` awaiting removal from storage. Null when the server does not report it.
* `limit_bytes` - Effective registry storage limit of the organization, in bytes. Null when the server does not report it.
* `limit_level` - Where the effective limit comes from: `organization` or `deployment`.
