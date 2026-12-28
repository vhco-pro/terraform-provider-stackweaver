---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_inventory_source"
subcategory: "Ansible"
description: |-
  Manages a dynamic inventory source on an Ansible inventory.
---

# stackweaver_ansible_inventory_source

Attaches a dynamic inventory source to an existing Ansible inventory. Hosts are discovered from a
cloud provider (AWS EC2, Azure VMs, GCP Compute, VMware vCenter) or a custom script, using an optional
cloud credential and provider-specific `config`. A sync populates the inventory's hosts and groups.

This is a native Stackweaver resource with no `terraform-provider-tfe` equivalent.

The owning `inventory_id` and the `source_type` are immutable - changing either forces a new source.
The `config` argument is a provider-specific JSON string (use `jsonencode`); its keys depend on
`source_type` (for example AWS regions and filters, Azure resource groups, GCP projects and zones, or
VMware connection settings). The server defaults `config` to an empty object and may reorder its keys.

Syncing an inventory source is a Stackweaver action with no Terraform lifecycle analogue; it is
triggered outside of `terraform apply`.

## Example Usage

An AWS source on an inventory, referencing a cloud credential:

```hcl
resource "stackweaver_ansible_credential" "aws" {
  organization          = "my-org-name"
  name                  = "aws-inventory"
  credential_type       = "aws"
  aws_access_key_id     = var.aws_access_key_id
  aws_secret_access_key = var.aws_secret_access_key
}

resource "stackweaver_ansible_inventory_source" "aws" {
  inventory_id  = "c1d2e3f4-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
  name          = "aws-ec2"
  source_type   = "aws"
  credential_id = stackweaver_ansible_credential.aws.id

  config = jsonencode({
    regions = ["eu-west-1"]
  })

  update_on_launch = true
}
```

An AWS source that also reads stopped instances and disables them, so jobs run on the running ones:

```hcl
resource "stackweaver_ansible_inventory_source" "aws" {
  inventory_id  = "c1d2e3f4-5a6b-4c7d-8e9f-0a1b2c3d4e5f"
  name          = "aws-ec2"
  source_type   = "aws"
  enabled_var   = "state.name"
  enabled_value = "running"

  config = jsonencode({
    regions = ["eu-west-1"]
  })
}
```

## Keeping existing grouping and filters

Omitting a `group_by_*` argument or `instance_filters` lets Stackweaver choose the value for a new
source. For an existing source, omitting or removing one of these arguments keeps the stored
value and gives an empty plan for that argument. Earlier providers reset removed arguments to
their defaults. Set an argument explicitly to change its value.

## Argument Reference

The following arguments are supported:

* `inventory_id` - (Required) ID of the owning inventory. Changing this forces a new source.
* `name` - (Required) Name of the inventory source (1-255 characters).
* `source_type` - (Required) Source type: one of `aws`, `azure`, `gcp`, `vmware`, `custom`. Immutable
  - changing it forces a new source.
* `description` - (Optional) Human-readable description of the source.
* `credential_id` - (Optional) ID of the cloud credential used for discovery. Omit (or set empty) to
  use workload-identity/OIDC.
* `config` - (Optional) Provider-specific configuration as a JSON string (use `jsonencode`). Defaults
  to an empty object. Write a number with more digits than a 64-bit float holds as a string: the plan refuses
  one that would be rounded.
* `update_on_launch` - (Optional) Sync the source before each job run. Defaults to `true`.
* `update_cache_timeout` - (Optional) Seconds a prior sync stays fresh for update-on-launch (`0` =
  always sync). Defaults to `0`.
* `overwrite` - (Optional) Remove source-owned hosts and groups the provider no longer reports.
  Defaults to `false`.
* `overwrite_vars` - (Optional) Replace host vars wholesale on sync (`false` = merge). Defaults to
  `false`.
* `verbosity` - (Optional) Verbosity 0-4, adds `-v`..`-vvvv` to `ansible-inventory`. Defaults to `0`.
* `group_by_instance_id` - (Optional) Group discovered hosts by instance ID. Stackweaver defaults
  this to `false` on a new source.
* `group_by_region` - (Optional) Group discovered hosts by region. Stackweaver defaults this to
  `true` on a new source.
* `group_by_availability_zone` - (Optional) Group discovered hosts by availability zone.
  Stackweaver defaults this to `false` on a new source.
* `group_by_tag` - (Optional) Tag key to group discovered hosts by, such as `Environment`. Set
  `""` to clear it.
* `hostname_var` - (Optional) Address that jobs connect to. An `aws`, `azure` or `gcp` source takes `auto`,
  `public_ip`, `private_ip`, `name` or `dns_name`. Left out, a new source gets what Stackweaver chooses:
  `auto` for those types and `public_ip` for the others. Removing it later keeps the stored value.
* `instance_filters` - (Optional) JSON array of instance filters. Set `""` to clear stored filters.
  Deprecated for `aws`, `azure` and `gcp` sources. Stackweaver refuses nonempty filters on those types.
  Set the filters in `config`, for example with `filters` on AWS and GCP.
* `sync_timeout` - (Optional) Sync timeout in seconds, from `0` to `86400`. Defaults to `0`, which
  inherits the timeout of the project, organization or deployment; removing it returns to `0`. A value
  outside the range fails with "sync-timeout must be zero (inherit) or a number of seconds up to 86400
  (24 hours)": at plan when the value is known, otherwise at apply before anything is written.
* `run_image_id` - (Optional) ID of an Ansible run image of the organization that this source's syncs run
  in. Leave it unset to inherit the run image of the project, organization or deployment; removing it
  returns the source to inheriting. Setting it to `""` fails at plan, or at apply before any request when a value is only known then; remove the argument to inherit.
* `identity_binding_id` - (Optional) ID of the identity binding this source's syncs run as. Leave it unset
  to inherit the binding of the project, organization or deployment; removing it returns the source to
  inheriting. Setting it to `""` fails at plan, or at apply before any request when a value is only known then; remove the argument to inherit.
* `enabled_var` - (Optional) Host variable that decides at each sync whether a host is enabled, for
  example `state.name` on AWS. A dot reaches into a nested value. A host without the variable is left as
  it is. Jobs leave out disabled hosts. Removing the argument clears it, and hosts keep the enabled state
  they have.
* `enabled_value` - (Optional) Value of `enabled_var` that enables a host, for example `running`; any other
  value disables it. Upper and lower case count as the same. Without it, a host is enabled unless its
  variable is false, zero, empty or null. Needs `enabled_var`: the plan fails
  without one. Removing the argument clears it.
* `enabled` - (Optional) Whether the source is enabled. Disabled sources reject sync. Defaults to
  `true`.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The inventory source ID.
* `status` - Sync status: `never_synced`, `syncing`, `successful`, or `failed`.
* `last_sync_at` - Timestamp of the most recent sync.
* `last_sync_error` - Error from the most recent sync, if any.
* `last_sync_log` - Stderr and warnings captured from the most recent sync.
* `hosts_count` - Number of hosts discovered by the most recent sync.

## Upgrading from provider 0.6.x and earlier

Earlier providers had no `run_image_id`, `identity_binding_id` and `sync_timeout`. If you set any of them through the Stackweaver UI or API, add the
same values to the configuration before your first apply with this provider: left out, they are
reset. The first plan shows each one that would be cleared.

The same holds for `enabled_var` and `enabled_value`, which providers up to 0.16.x do not have.

## Sync on a schedule

A source has no schedule argument. To sync it on a schedule, add a `stackweaver_ansible_schedule` with
`type = "inventory_source"`:

```hcl
resource "stackweaver_ansible_schedule" "aws_hourly" {
  name                = "aws-production-hourly"
  type                = "inventory_source"
  inventory_source_id = stackweaver_ansible_inventory_source.aws.id
  cron_expression     = "0 * * * *"
}
```

Earlier provider versions accepted a `sync_schedule` argument that never started a sync, and
Stackweaver now refuses a value for it. Remove `sync_schedule` from your configuration and add a
schedule like the one above; until you do, the plan fails with an unsupported argument error. State that
still holds `sync_schedule` needs no other change.

## Import

Ansible inventory sources can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_inventory_source.aws 7a8b9c0d-1e2f-4a3b-8c4d-5e6f7a8b9c0d
```
