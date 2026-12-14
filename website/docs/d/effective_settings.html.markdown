---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_effective_settings"
subcategory: "Runners"
description: |-
  Reads the effective settings of a workspace, job template, inventory source or inventory.
---

# Data Source: stackweaver_effective_settings

Use this data source to read the effective settings of a workspace, job template, inventory source
or inventory: the value Stackweaver resolves for each setting and the level it came from.

This is a native Stackweaver data source with no Terraform Enterprise equivalent.

## Example Usage

```hcl
data "stackweaver_effective_settings" "web" {
  object = "workspace"
  id     = stackweaver_workspace.web.id
}

output "run_timeout_level" {
  value = data.stackweaver_effective_settings.web.settings["run_timeout"].level
}
```

## Argument Reference

The following arguments are supported:

* `object` - (Required) Kind of object: `workspace`, `job_template`, `inventory_source` or `inventory`.
* `id` - (Required) ID of the object.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `settings` - Map of the settings Stackweaver resolves for the object, keyed by setting name in snake case, such as `run_timeout`, `run_image_id` or `identity_binding_id`. Only the settings that apply to the object appear; an inventory has only `identity_binding_id`. Each entry has:
  * `value` - The resolved value as a string. Numbers are in decimal, and an unset value is empty.
  * `level` - The level the value came from, such as `workspace`, `project`, `organization` or `deployment`.
