---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_hosted_capacity"
subcategory: "Runners"
description: |-
  Reads an organization's hosted capacity.
---

# Data Source: stackweaver_hosted_capacity

Use this data source to read an organization's hosted capacity: the job limit and placement group
a platform administrator set, the work in flight and queued, and the hosted launchers online.

Only members of the organization can read it. The API answers "You are not a member of this
organization" to anyone else, and "the organization has no hosted capacity" when the organization
has none.

This is a native Stackweaver data source with no Terraform Enterprise equivalent.

## Example Usage

```hcl
data "stackweaver_hosted_capacity" "this" {
  organization = "my-org"
}

output "hosted_launchers_online" {
  value = data.stackweaver_hosted_capacity.this.launchers_online
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Optional) Name of the organization. Defaults to the provider's organization.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The organization's name.
* `pool_id` - ID of the organization's hosted pool.
* `max_concurrent_jobs` - How many jobs the hosted capacity runs at once.
* `placement_group` - The placement group the hosted launchers belong to.
* `in_flight` - Jobs running now.
* `queued` - Jobs waiting for capacity.
* `launchers_online` - Hosted launchers of the placement group that are online.
* `queue_reason` - Why work is queued, when it is. Null otherwise.
