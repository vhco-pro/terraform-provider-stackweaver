---
layout: "stackweaver"
subcategory: "Ansible"
page_title: "Stackweaver: stackweaver_ansible_host"
description: |-
  Manages a single host within an Ansible inventory.
---

# stackweaver_ansible_host

Manages a single host within a `stackweaver_ansible_inventory`: a named target
with an optional distinct hostname or IP, an SSH port, per-host variables, and an
enabled flag.

This is a native Stackweaver resource with no Stackweaver equivalent.

## Example Usage

Basic usage:

```hcl
resource "stackweaver_ansible_inventory" "example" {
  organization = "my-org"
  name         = "production"
  type         = "static"
}

resource "stackweaver_ansible_host" "web" {
  inventory_id = stackweaver_ansible_inventory.example.id
  name         = "web-01"
  hostname     = "10.0.0.10"
  port         = 2222
  variables = {
    ansible_user = "deploy"
    roles        = ["web", "cache"]
    tuning       = { workers = 4, keepalive = true }
  }
}
```

## VCS and constructed inventories

A VCS inventory takes its hosts from its repository file. On a VCS inventory the API refuses
creating a host, renaming it, and changing its `hostname` or `variables`. The plan cannot see the
inventory's type, so it can pass, and the apply fails with the API's `409 Conflict` message when the
provider sends the write. Its description, port and enabled state can still change. A constructed
inventory refuses creating a host, because its build derives every host.
A move into either inventory type fails at plan and keeps the original host and its group
memberships.

Keep the hosts of a VCS inventory in its repository file, not in Terraform, and manage hosts
with this resource in static or dynamic inventories.

## Argument Reference

The following arguments are supported:

* `inventory_id` - (Required) ID of the owning inventory. Changing it to another
  inventory forces a new host to be created, which removes the host's group
  memberships; another spelling of the same inventory UUID, such as uppercase,
  does not when it is known at plan, and state keeps your spelling. For an
  existing host, a value unknown at plan, such as one taken from a resource
  created in the same run, fails at plan: Terraform could not compare it with
  the current inventory and would replace the host, dropping its group
  memberships, even when it resolves to the same inventory. Make the inventory
  id known at plan (apply its source first, for example with `-target`); a move
  needs the destination's id as a known value. A new host may take its
  inventory id from a resource created in the same run.
* `name` - (Required) Name of the host, unique within the inventory.
* `description` - (Optional) Human-readable description of the host.
* `hostname` - (Optional) Actual hostname or IP if different from `name`.
* `port` - (Optional) SSH port, 1 to 65535. Left out, the host names no port, and jobs use the port of the
  machine credential, of `ansible.cfg` or Ansible's default. A port that is set, `22` included, wins over
  those. An `ansible_port` in the host's `variables` wins over `port`. Removing the argument removes the port.
* `variables` - (Optional) Object of host-specific variables. Each value keeps its JSON type: a string,
  number, boolean, null, list or object. Stackweaver stores numbers as 64-bit floating point, so a number must come back from it unchanged: `3` and `0.1` do, while some integers above 9007199254740992, such as `9007199254740993`, and decimals with more significant digits than a 64-bit float keeps do not; write such a value as a quoted string. A configuration that sets such a number fails at plan or, when the number is only known during apply, at apply before the request that would send it; in a destroy-first replacement Terraform may already have deleted the old object by then. On a host of a VCS
  inventory, write each variable with the type its repository file gives it: Stackweaver refuses a
  change of type there. May carry secret values (not encrypted at rest).
* `enabled` - (Optional) Whether the host is included at run time. Defaults to
  `true`.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The host ID.
* `source_id` - Always null: Stackweaver does not return which dynamic inventory source owns a host, so
  this attribute cannot tell a source-owned host from one managed by hand, imported ones included.
* `created_at` - Timestamp the host was created.
* `updated_at` - Timestamp the host was last updated.

## Updates and inventory syncs

An update sends only the attributes whose value changed in the plan. A value another writer, such as an
inventory sync, stored in an attribute you did not change is left as it is. Keeping another writer's
unsent fields needs Stackweaver 5.143.0 or later: against an older API the server still reads and
rewrites the whole row, so a concurrent change to an unsent field can be lost. The next refresh records
that value as drift ("Objects have changed outside of Terraform"). When the attribute is set in your
configuration, the plan shows an update back to your value; when it is left out, Terraform has nothing
to change and the plan can be empty, so look for the drift note rather than a proposed change.

A host write can meet a running sync of its inventory. The API then answers with a conflict marked
`inventory-busy` ("this inventory is busy with a sync or another change; nothing was saved, try
again"), and the provider retries the write automatically, waiting 1, 2, 4, 8 and 16 seconds between attempts. The write succeeds without any action
from you once the sync finishes. If the inventory is still busy after six attempts, the apply fails with
that message and nothing is saved.

## Upgrading from 0.21.x and earlier: the port of a host

Earlier providers read port `22` for a host without one. `port` no longer has a default, and needs
Stackweaver 5.188.0 or later: an earlier one gives every host a port, so an apply that leaves `port` out
fails there and says so.

* If your configuration leaves `port` out, the plan is empty for a host without a port. A port that was set
  in Stackweaver is removed, and the plan shows it.
* If your configuration sets `port = 22`, the first plan can set it again. The upgrade of Stackweaver removes
  port 22 from existing hosts once, because it cannot tell a chosen 22 from the earlier default.

## Import

Ansible hosts can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_host.web 8b9c0d1e-2f3a-4b5c-6d7e-8f9a0b1c2d3e
```
