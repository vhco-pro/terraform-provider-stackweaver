---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_vcs_connection_scope"
subcategory: "VCS"
description: |-
  Manages which projects of an organization may use a VCS connection.
---

# stackweaver_vcs_connection_scope

Manages the project scope of a VCS connection. A connection serves either the whole organization
or only the projects listed in `project_ids`.

This resource owns a connection's project scope. [`stackweaver_vcs_connection`](vcs_connection.html)
does not manage scope and leaves it alone, so the two resources work together without conflicting.
Declare at most one `stackweaver_vcs_connection_scope` per connection.

Destroying this resource sets the connection back to organization-scoped and leaves the connection
itself in place.

Managing a connection's scope needs the Stackweaver release after 5.192.0. It also needs the
organization owner role or a team with permission to manage VCS settings. An organization or
team-scoped API key needs
[Admin permission](https://registry.terraform.io/providers/vhco-pro/stackweaver/latest/docs#organization-api-key-with-admin).

This is a native Stackweaver resource with no Terraform Enterprise equivalent.

## Example Usage

Limit a GitHub connection to two projects:

```hcl
data "stackweaver_vcs_connection" "github" {
  organization = "my-org"
  vcs_provider = "github"
  account_name = "my-github-org"
}

resource "stackweaver_vcs_connection_scope" "github" {
  vcs_connection_id   = data.stackweaver_vcs_connection.github.id
  organization_scoped = false
  project_ids = [
    stackweaver_project.platform.id,
    stackweaver_project.payments.id,
  ]
}
```

Limit a Generic Git connection managed in the same configuration:

```hcl
resource "stackweaver_vcs_connection_scope" "git" {
  vcs_connection_id   = stackweaver_vcs_connection.git.id
  organization_scoped = false
  project_ids         = [stackweaver_project.platform.id]
}
```

## Argument Reference

The following arguments are supported:

* `vcs_connection_id` - (Required) ID of the VCS connection, as a canonical lowercase UUID. Changing
  it replaces the resource.
* `organization_scoped` - (Optional) Whether every project of the organization and organization-wide
  resources may use the connection. When omitted, Stackweaver keeps its current setting and
  Terraform stores that value in state.
* `project_ids` - (Optional) IDs of the projects allowed to use the connection while
  `organization_scoped` is `false`, as canonical lowercase UUIDs. When omitted, Stackweaver keeps
  its current allowed projects and Terraform stores them in state. Set `project_ids = []` to clear
  the allowed projects.

Stackweaver refuses a change that would cut off a workspace, playbook, inventory, registry module
or Git credential outside the proposed projects, and names the affected resources in the error.

## Attributes Reference

In addition to all arguments above, the following attribute is exported:

* `id` - The VCS connection's ID.

## Import

Import a connection's scope by the VCS connection's ID:

```shell
terraform import stackweaver_vcs_connection_scope.github 0b8f8c1e-3d0f-4a55-9a0e-2f6d1c7b9e11
```
