---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_work_items"
subcategory: "Platform"
description: |-
  Lists the newest work items of an organization.
---

# Data Source: stackweaver_work_items

Use this data source to list the newest work items of an organization, newest first. A work item is a
sync Stackweaver runs on a launcher, such as a playbook snapshot or an inventory sync. This is a
native Stackweaver data source with no `terraform-provider-tfe` equivalent.

The data source reads at most the newest `limit` work items, then keeps those of `kind` among
them. An older work item of that kind outside the window is not returned. This keeps a plan from
reading an organization's whole sync history.

## Example Usage

```hcl
data "stackweaver_work_items" "inventory_syncs" {
  organization = "my-org"
  kind         = "inventory_file_sync"
  limit        = 200
}

output "failed_syncs" {
  value = [for w in data.stackweaver_work_items.inventory_syncs.items : w.id if w.status == "failed"]
}
```

## Argument Reference

* `organization` - (Optional) Name of the organization. Defaults to the provider's default
  organization.
* `kind` - (Optional) Return only work items of this kind, among the newest `limit`.
* `limit` - (Optional) Number of newest work items to read, from 1 to 1000. Defaults to `100`.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The organization name.
* `items` - The work items, newest first, with no duplicates. When a work item arrives while the
  list is read, it can hold fewer than `limit` items. Each element has the attributes of
  [`stackweaver_work_item`](work_item.html) except `output`, which the list does not carry:
  `id`, `kind`, `status`, `triggered_by`, `image`, `image_level`, `timeout_seconds`,
  `commit`, `error_message`, `queued_at`, `started_at`, `finished_at`, `created_at`,
  `organization_id`, `agent_pool_id`, `playbook_id`, `inventory_id`, `inventory_source_id`,
  `run_id` and `placement`.
