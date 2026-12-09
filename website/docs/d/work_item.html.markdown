---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_work_item"
subcategory: "Platform"
description: |-
  Reads one work item, a sync of the platform's control plane.
---

# Data Source: stackweaver_work_item

Use this data source to read one work item by ID. A work item is a sync Stackweaver runs on a
launcher, such as a playbook snapshot, an inventory sync or the capture of a run's configuration from
VCS. It reports the status, the output and where the work item was placed. This is a native
Stackweaver data source with no `terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_work_item" "sync" {
  id = "wi-0123456789abcdef"
}

output "sync_status" {
  value = data.stackweaver_work_item.sync.status
}
```

## Argument Reference

* `id` - (Required) ID of the work item.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `kind` - Kind of sync: `playbook_snapshot`, `inventory_file_sync`, `constructed_rebuild`,
  `dynamic_source_sync`, `configuration_snapshot` or `module_tag_snapshot`.
* `status` - `pending`, `running`, `completed`, `failed` or `canceled`.
* `triggered_by` - What requested the work item.
* `image` - Image the work item runs in.
* `image_level` - Level the image setting came from.
* `timeout_seconds` - Timeout of the work item in seconds.
* `commit` - Commit the work item captured, when it reads a repository.
* `error_message` - Error message of a failed work item.
* `output` - Output of the work item. Null when it has none.
* `queued_at`, `started_at`, `finished_at` - When the work item was queued, started and
  finished. Each is null until set.
* `created_at` - When the work item was created.
* `organization_id` - ID of the organization.
* `agent_pool_id`, `playbook_id`, `inventory_id`, `inventory_source_id`, `run_id` - IDs of
  the agent pool it runs on and of the object it syncs. Each is empty when it does not apply.
* `placement` - Where the work item was placed:
  * `attempt` - Attempt number of the placement.
  * `driver` - Driver that placed the work: in-process, container or Kubernetes.
  * `placement_id` - ID the driver gave the placed executor.
  * `image` - Image the work ran in.
  * `image_digest` - Digest of that image.
  * `image_level` - Level the image setting came from.
  * `identity_binding_id` - Identity binding the work ran with. Null when none applies.
  * `node` - Node the work ran on.
  * `queue_reason` - Why waiting work on a hosted pool has not started, empty otherwise.
  * `queue_cap` - The hosted pool's concurrency cap, `0` for unlimited. Null off a hosted pool.
  * `queue_in_flight` - Work in flight on the hosted pool. Null off a hosted pool.
  * `queue_position` - Place in the hosted pool's queue, `1` for the next to start. Null off a
    hosted pool or when the work is not waiting.
