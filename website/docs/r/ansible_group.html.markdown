---
layout: "stackweaver"
subcategory: "Ansible"
page_title: "Stackweaver: stackweaver_ansible_group"
description: |-
  Manages a group within an Ansible inventory.
---

# stackweaver_ansible_group

Manages a group within a `stackweaver_ansible_inventory`: a named grouping of
hosts with group-level variables, optionally nested under a parent group.

This is a native Stackweaver resource with no Stackweaver equivalent.

## Example Usage

Basic usage:

```hcl
resource "stackweaver_ansible_inventory" "example" {
  organization = "my-org"
  name         = "production"
  type         = "static"
}

resource "stackweaver_ansible_group" "webservers" {
  inventory_id = stackweaver_ansible_inventory.example.id
  name         = "webservers"
  description  = "Front-end web tier"
  variables = {
    http_port = 8080
    vhosts    = ["www.example.com", "api.example.com"]
    tls       = { enabled = true, min_version = "1.2" }
  }
}
```

A nested group under a parent:

```hcl
resource "stackweaver_ansible_group" "nginx" {
  inventory_id = stackweaver_ansible_inventory.example.id
  name         = "nginx"
  parent_id    = stackweaver_ansible_group.webservers.id
}
```

## VCS and constructed inventories

A VCS inventory takes its groups from its repository file. On a VCS inventory the API refuses
creating a group, renaming it, and changing its `parent_id`. The plan cannot see the inventory's type,
so it passes, and the apply fails with the API's `409 Conflict` message when the provider sends the
write. Its description and variables can still change. A
constructed inventory refuses creating a group or changing its `parent_id`, because its build
derives every group.

Keep the groups of a VCS inventory in its repository file, not in Terraform, and manage groups
with this resource in static or dynamic inventories.

## Argument Reference

The following arguments are supported:

* `inventory_id` - (Required) ID of the owning inventory, a UUID. A malformed value
  fails at plan with Stackweaver's `Invalid inventory ID`. Changing it to another
  inventory forces a new group to be created; another spelling of the same
  inventory UUID, such as uppercase, does not when it is known at plan, and state
  keeps your spelling. For an existing group, a value unknown at plan, such as
  one taken from a resource created in the same run, fails at plan: Terraform
  could not compare it with the current inventory and would replace the group,
  dropping its host memberships and child groups, even when it resolves to the
  same inventory. Make the inventory id known at plan (apply its source first,
  for example with `-target`); a move needs the destination's id as a known
  value. A new group may take its inventory id from a resource created in the
  same run. Stackweaver creates it only in an inventory that accepts
  manual groups (static or dynamic, not VCS or constructed), only under a parent
  of that inventory, and only when no group of that inventory has the same name.
  The plan checks none of these: like the VCS refusal above, the API refuses the
  create during apply, and in Terraform's default order a refused move
  has already deleted the old group, with its host memberships and its children's
  parent links. Before you move a group, check the destination inventory's `type`,
  that any `parent_id` is one of its groups, and that its group names do not
  include this group's `name`. A successful move deletes the source group too:
  its host memberships are removed and its child groups become top-level, and the
  new group starts without hosts or children. Record the memberships and child
  groups before you move it, and add them again for the destination.
* `name` - (Required) Name of the group, unique within the inventory, 1 to 255
  characters (Unicode code points). Stackweaver refuses an empty name and stores
  at most 255 characters. A known name of another length fails at plan and keeps
  the group. A name only known during apply is checked before the provider sends
  the create or update, but in a move Terraform's default order has already
  destroyed the source group by then.
* `description` - (Optional) Human-readable description of the group.
* `variables` - (Optional) Object of group-specific variables. Each value keeps its JSON type: a string,
  number, boolean, null, list or object. Stackweaver stores numbers as 64-bit floating point, so a number must come back from it unchanged: `3` and `0.1` do, while some integers above 9007199254740992, such as `9007199254740993`, and decimals with more significant digits than a 64-bit float keeps do not; write such a value as a quoted string. A configuration that sets such a number fails at plan or, when the number is only known during apply, at apply before the request that would send it; in a destroy-first replacement Terraform may already have deleted the old object by then. May carry secret
  values (not encrypted at rest).
* `parent_id` - (Optional) ID of the parent group for nested groups. Changing it
  moves the group under the other parent in place. Never choose the group itself
  or one of its descendants: Stackweaver accepts that and the rendered inventory
  gets a cycle ([michielvha/stackweaver#1332](https://github.com/michielvha/stackweaver/issues/1332)). On an in-place update, removing
  it from an existing group fails at plan, or at apply before any request when a
  value is only known then, because Stackweaver cannot detach a group from its
  parent in place, and the group stays under its parent. `""` names no group and
  fails on every create and update, at plan or at apply before any request,
  top-level groups included. A malformed value fails at plan with Stackweaver's
  `Invalid parent group ID`. State keeps your spelling of the parent's UUID, and
  changing only its spelling sends no parent, so it cannot move back a group
  another writer moved.
  Changing `inventory_id` to another inventory replaces the group,
  so leaving `parent_id` out then creates a top-level group in the new inventory
  (see `inventory_id` for the inventories that accept it).
  To make a group top-level in the same inventory:

  1. Remove the group's resource block, and apply. Stackweaver deletes the group:
     its host memberships are removed, and its child groups become top-level
     groups.
  2. Add the block back without `parent_id`, and apply. Stackweaver creates a
     top-level group of that name, without the old group's hosts or children.

  When a change of `inventory_id` sets `parent_id` from a value that is only known
  during apply and resolves to `""`,
  the provider refuses the new group before any request, but in the default order
  Terraform has already destroyed the old group: its host memberships are removed
  and its child groups become top-level groups. To keep the old group, make
  `parent_id` known at plan (apply the resource it comes from first, for example
  with `-target`). With `create_before_destroy`, the failed apply leaves the old
  group in place as a deposed object, but the next plan includes deleting it;
  check the next plan for that deletion before you apply it.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The group ID.
* `source_id` - Always null: Stackweaver does not return which dynamic inventory source owns a group, so
  this attribute cannot tell a source-owned group from one managed by hand, imported ones included.
* `created_at` - Timestamp the group was created.
* `updated_at` - Timestamp the group was last updated.

## Updates and inventory syncs

An update sends only the attributes whose value changed in the plan. A value another writer, such as an
inventory sync, stored in an attribute you did not change is left as it is. Keeping another writer's
unsent fields needs Stackweaver 5.143.0 or later: against an older API the server still reads and
rewrites the whole row, so a concurrent change to an unsent field can be lost. The next refresh records
that value as drift ("Objects have changed outside of Terraform"). When the attribute is set in your
configuration, the plan shows an update back to your value; when it is left out, Terraform has nothing
to change and the plan can be empty, so look for the drift note rather than a proposed change.

A group write can meet a running sync of its inventory. The API then answers with a conflict marked
`inventory-busy` ("this inventory is busy with a sync or another change; nothing was saved, try
again"), and the provider retries the write automatically, waiting 1, 2, 4, 8 and 16 seconds between attempts. The write succeeds without any action
from you once the sync finishes. If the inventory is still busy after six attempts, the apply fails with
that message and nothing is saved.

## Import

Ansible groups can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_group.webservers 9c0d1e2f-3a4b-5c6d-7e8f-9a0b1c2d3e4f
```
