---
layout: "stackweaver"
subcategory: "Ansible"
page_title: "Stackweaver: stackweaver_ansible_inventory"
description: |-
  Manages an Ansible inventory.
---

# stackweaver_ansible_inventory

Manages an Ansible inventory: a named collection of hosts and groups, either
organization- or project-scoped, of one of four types (`static`, `dynamic`,
`vcs`, `constructed`). Hosts (`stackweaver_ansible_host`), groups
(`stackweaver_ansible_group`), and dynamic sources hang off an inventory, and a
sync action refreshes dynamic, VCS, and constructed inventories.

This is a native Stackweaver resource with no Stackweaver equivalent.

## Example Usage

A static, organization-scoped inventory:

```hcl
resource "stackweaver_ansible_inventory" "production" {
  organization = "my-org"
  name         = "production"
  type         = "static"

  variables = {
    ansible_user    = "deploy"
    ntp_servers     = ["0.pool.ntp.org", "1.pool.ntp.org"]
    max_connections = 200
    proxy           = { host = "proxy.internal", port = 3128 }
  }
}
```

A VCS-backed inventory:

```hcl
resource "stackweaver_ansible_inventory" "from_repo" {
  organization      = "my-org"
  name              = "from-repo"
  type              = "vcs"
  vcs_connection_id = "b1c2d3e4-5f6a-7b8c-9d0e-1f2a3b4c5d6e"
  vcs_repository    = "octocat/ansible-inventory"
  vcs_branch        = "main"
  inventory_path    = "inventories/prod/hosts.yml"

  # A job waits for a sync of the file, unless one succeeded in the last five minutes.
  update_on_launch     = true
  update_cache_timeout = 300
}
```

A `vcs` inventory whose plugin file lists hosts with a stored cloud credential:

```hcl
resource "stackweaver_ansible_inventory" "aws" {
  organization      = "my-org"
  name              = "aws-production"
  type              = "vcs"
  vcs_connection_id = "b1c2d3e4-5f6a-7b8c-9d0e-1f2a3b4c5d6e"
  vcs_repository    = "my-org/inventories"
  inventory_path    = "production.aws_ec2.yml"
  credential_id     = stackweaver_ansible_credential.aws_reader.id
}
```

A constructed inventory composed from other inventories:

```hcl
resource "stackweaver_ansible_inventory" "constructed" {
  organization              = "my-org"
  name                      = "constructed"
  type                      = "constructed"
  source_vars               = <<-EOT
    plugin: constructed
    groups:
      webservers: "'web' in inventory_hostname"
  EOT
  constructed_limit         = "webservers"
  constructed_cache_timeout = 3600
  input_inventory_ids = [
    stackweaver_ansible_inventory.production.id,
  ]
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the owning organization. Changing this
  forces a new inventory to be created.
* `name` - (Required) Name of the inventory, unique within the organization.
* `project_id` - (Optional) ID of the owning project. Left out, Stackweaver places the inventory in the
  organization's `default` project, and this attribute reads that project. An inventory's project
  cannot change, so setting a different project forces a new inventory to be created; removing the
  argument keeps the inventory and its project.
* `description` - (Optional) Human-readable description of the inventory.
* `type` - (Optional) Inventory type: `static` (default), `dynamic`, `vcs`, or
  `constructed`. Changing this forces a new inventory to be created.
* `variables` - (Optional) Object of global inventory variables. Each value keeps its JSON type: a string,
  number, boolean, null, list or object. Stackweaver stores numbers as 64-bit floating point, so a number must come back from it unchanged: `3` and `0.1` do, while some integers above 9007199254740992, such as `9007199254740993`, and decimals with more significant digits than a 64-bit float keeps do not; write such a value as a quoted string. A configuration that sets such a number fails at plan or, when the number is only known during apply, at apply before the request that would send it; in a destroy-first replacement Terraform may already have deleted the old object by then. May carry secret
  values (not encrypted at rest).
* `source` - (Optional) Plugin config or legacy VCS URL. Deprecated for VCS
  inventories.
* `vcs_connection_id` - (Optional) ID of the GitHub App VCS connection backing a
  `vcs` inventory. Removing it keeps the connection. Set to `""`, it fails at plan for a `vcs` inventory
  that has a connection, because Stackweaver cannot detach that one, and detaches the connection of an
  inventory of another type.
* `vcs_repository` - (Optional) Full name of the repository, in `"owner/repo"`
  form, for a `vcs` inventory.
* `vcs_branch` - (Optional) Branch to pull for a `vcs` inventory. Left out,
  Stackweaver stores the repository's default branch when the inventory is
  created and when `vcs_repository` changes. Removing it later keeps the stored
  branch.
* `inventory_path` - (Optional) Path to the inventory file within the repository
  for a `vcs` inventory.
* `identity_binding_id` - (Optional) ID of the identity binding the inventory's
  file syncs run as. Only an inventory of type `vcs` accepts it; setting it with
  any other type fails at plan, or at apply before any request when a value is only known then. Leave it unset to inherit the binding of the
  project or organization; removing it returns the inventory to inheriting. File
  syncs of other inventory types always inherit. Setting it to `""` fails at plan, or at apply before any request when a value is only known then; remove the argument to inherit.
* `credential_id` - (Optional) ID of the stored credential, of type `aws`, `azure`, `gcp` or `vmware`, that the
  inventory's file sync hands to the inventory plugin. Only an inventory of type `vcs` accepts it, and not
  together with `identity_binding_id`; either fails at plan. Removing it removes the credential from the
  inventory. The plugin file in the repository decides what runs with the credential, so anyone who can push
  to the branch can use and read it: use one with read-only access to what the inventory lists.
  Stackweaver approves the credential for the repository the inventory names, so an apply that attaches one,
  or changes the source while keeping it, fails when the VCS connection cannot read that repository. If the
  repository's name later stands for another repository, syncs fail until the credential is removed and set
  again, in two applies. Needs Stackweaver 5.188.0 or later.
* `update_on_launch` - (Optional) Whether a job launched on a `vcs` inventory first waits for a sync of
  its file. When that sync does not succeed, the job runs on the hosts the inventory holds and says so.
  Defaults to `false`. Turning it on for any other type fails at plan.
* `update_cache_timeout` - (Optional) How old, in seconds, a successful sync may be for a launch to reuse
  it instead of syncing, when `update_on_launch` is on. A sync counts by its age: a newer commit in the
  repository does not make it stale. Defaults to `0`, which syncs before every job. The highest value is
  `2147483647`, and any other type than `vcs` accepts only `0`.
* `require_refresh` - (Optional) Whether a job on the inventory fails, instead of running on the hosts the
  inventory holds, when a refresh before it fails, is canceled or does not finish. A refresh is the sync
  of an inventory source with `update_on_launch`, the rebuild of a `constructed` inventory, or the file
  sync of a `vcs` inventory with `update_on_launch`. Applies to every type. Defaults to `false`: the job
  runs and says that the inventory was not refreshed.
* `source_vars` - (Optional) For a `constructed` inventory, the YAML
  compose/groups/keyed_groups rules.
* `constructed_limit` - (Optional) For a `constructed` inventory, the host limit
  expression.
* `constructed_cache_timeout` - (Optional) For a `constructed` inventory, the
  rebuild cache TTL in seconds (`0` = always rebuild).
* `input_inventory_ids` - (Optional) For a `constructed` inventory, an ordered
  list of input inventory IDs. It needs at least one, so removing the last one
  fails at plan.

## Updates

An update sends only the arguments whose value changed, so a value set in Stackweaver after the plan,
for another argument, is kept; the next plan shows it as a change.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `sync_schedulable` - Whether an `inventory_sync` schedule may target the inventory: a VCS inventory
  with a connection, a repository and a path whose file sync has applied once. Null on a Stackweaver
  version that does not report it.
* `id` - The inventory ID.
* `last_sync_at` - Timestamp of the most recent sync.
* `last_sync_status` - Status of the most recent sync (`syncing`, `successful`,
  or `failed`).
* `last_sync_error` - Error message from the most recent sync, if any.
* `last_sync_hosts_discovered` - Number of hosts discovered during the most
  recent sync.
* `last_sync_log` - `ansible-inventory` stderr and warnings from the most recent
  sync.
* `created_at` - Timestamp the inventory was created.
* `updated_at` - Timestamp the inventory was last updated.

## Upgrading from provider 0.6.x and earlier

Earlier providers had no `identity_binding_id`. If you set any of them through the Stackweaver UI or API, add the
same values to the configuration before your first apply with this provider: left out, they are
reset. The first plan shows each one that would be cleared.

## Upgrading from a provider without `update_on_launch`

If you turned on update on launch for an inventory in Stackweaver, add `update_on_launch` and
`update_cache_timeout` to its configuration before your first apply with this provider. Left out, both
are reset, and the first plan shows it. An apply that sets either on a Stackweaver version without them
fails and says so.

## Upgrading from a provider without `require_refresh`

If you turned the refresh requirement on for an inventory in Stackweaver, add `require_refresh = true` to its
configuration before your first apply with this provider. Left out, it is turned off, and the first plan
shows it. An apply that turns it on for a Stackweaver version without the setting fails and says so.

## Upgrading from a provider without `credential_id`

If you gave an inventory a credential in Stackweaver, add `credential_id` to its configuration before your
first apply with this provider. Left out, the credential is removed from the inventory, and the first plan
shows it. An apply that sets it on a Stackweaver version without it fails and says so.

## Import

The required organization name is not returned by the native read API. Import
using `<organization>/<resource-id>`, or set `organization` in the provider
configuration before importing by resource ID. This preserves the immutable
organization during import instead of planning to replace the existing object.
For example:

```hcl
provider "stackweaver" {
  hostname     = "stackweaver.example.com"
  organization = "my-org"
}
```


Ansible inventories can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_inventory.production 7a8b9c0d-1e2f-3a4b-5c6d-7e8f9a0b1c2d
```

The import reads the inventory's project into `project_id`, so a configuration that names the same
project, or leaves `project_id` out, plans no change.
