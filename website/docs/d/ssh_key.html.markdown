---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ssh_key"
description: |-
  Get information on an organization SSH key.
---

# Data Source: stackweaver_ssh_key

Use this data source to find the ID of an SSH key by name, for example to assign a key managed
elsewhere to a workspace. It never reads the private key.

## Example Usage

```hcl
data "stackweaver_ssh_key" "modules" {
  name = "private-modules"
}

resource "stackweaver_workspace" "app" {
  name       = "app"
  ssh_key_id = data.stackweaver_ssh_key.modules.id
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the SSH key.
* `organization` - (Optional) Name of the organization. If omitted, organization must be defined in
  the provider config.

## Attributes Reference

* `id` - The ID of the SSH key.
