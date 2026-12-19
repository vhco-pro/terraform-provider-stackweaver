---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_inventory"
subcategory: "Ansible"
description: |-
  Reads an Ansible inventory by id, including whether an inventory_sync schedule may target it.
---

# stackweaver_ansible_inventory (Data Source)

Use this data source to read an Ansible inventory by id. Its `sync_schedulable` attribute tells you
whether an `inventory_sync` schedule may target the inventory before you create one.

This is a native Stackweaver data source with no `terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_ansible_inventory" "repo" {
  id = "inv-0123456789abcdef"
}

resource "stackweaver_ansible_schedule" "nightly_sync" {
  count = data.stackweaver_ansible_inventory.repo.sync_schedulable ? 1 : 0

  name            = "nightly-inventory-sync"
  type            = "inventory_sync"
  inventory_id    = data.stackweaver_ansible_inventory.repo.id
  cron_expression = "0 1 * * *"
}
```

## Argument Reference

* `id` - (Required) ID of the inventory.

## Attributes Reference

* `name` - Name of the inventory.
* `description` - Description of the inventory.
* `type` - Inventory type: `static`, `dynamic`, `vcs` or `constructed`.
* `project_id` - ID of the inventory's project. Null for an inventory without a project, and on a
  Stackweaver version that does not report it.
* `sync_schedulable` - Whether an `inventory_sync` schedule may target the inventory: a VCS inventory
  with a connection, a repository and a path whose file sync has applied once. Null on a Stackweaver
  version that does not report it.
