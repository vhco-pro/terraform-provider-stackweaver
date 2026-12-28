---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_vcs_connection"
subcategory: "VCS"
description: |-
  Finds one VCS connection of an organization by provider and account name, or by installation ID.
---

# Data Source: stackweaver_vcs_connection

Use this data source to find a VCS connection's ID, for a workspace, playbook or inventory, without
copying it from the UI. It looks the connection up by VCS provider and account name, or by
installation ID. This is a native Stackweaver data source with no `terraform-provider-tfe`
equivalent.

## Example Usage

Find a GitHub connection by its account name:

```hcl
data "stackweaver_vcs_connection" "github" {
  organization = "my-org"
  vcs_provider = "github"
  account_name = "my-github-org"
}

resource "stackweaver_ansible_playbook" "site" {
  project_id        = stackweaver_project.example.id
  name              = "site"
  vcs_connection_id = data.stackweaver_vcs_connection.github.id
  vcs_repository    = "my-github-org/ansible"
  playbook_path     = "site.yml"
}
```

Find a connection by its installation ID:

```hcl
data "stackweaver_vcs_connection" "by_installation" {
  installation_id = "12345678"
}
```

## Argument Reference

Set either `vcs_provider` with `account_name`, or `installation_id`.

* `organization` - (Optional) Name of the organization. Defaults to the provider's default
  organization.
* `vcs_provider` - (Optional) VCS provider of the connection: `github`, `azure_devops` or `git`. Required
  with `account_name`.
* `account_name` - (Optional) Account name of the connection, or the name of a Generic Git connection, compared without regard to letter case.
  Required with `vcs_provider`.
* `installation_id` - (Optional) Installation ID of the connection. Set instead of `vcs_provider`
  and `account_name`.

No matching connection is an error. When several connections match, the error lists them; look the
connection up by `installation_id` instead.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The VCS connection's ID.
* `organization` - Name of the organization.
* `vcs_provider` - VCS provider of the connection.
* `account_name` - Account name of the connection, or the name of a Generic Git connection. Keeps
  your configured spelling when looked up by `account_name`, and reports what Stackweaver stores
  when looked up by `installation_id`.
* `account_type` - Account type of the connection.
* `installation_id` - Installation ID of the connection.
* `url` - Server address of a Generic Git connection. Null for others.
* `public_key` - Public half of a Generic Git connection's SSH key. Null for HTTPS connections and
  other VCS providers.
* `verified_at` - When a Generic Git connection last passed a test. Null until then, and for others.
* `capabilities` - List of what the connection can do: `repository-listing`, `file-browsing`,
  `branch-listing`, `pull-requests`, `commit-statuses` and `webhooks`. Null when the Stackweaver
  server does not report it.
* `health_status` - Health of the connection: `healthy`, `degraded`, `exhausted`, `failing` or
  `unknown`. Null when the Stackweaver server does not report it. Read
  [`stackweaver_vcs_connection_health`](vcs_connection_health.html) for the details.
* `organization_scoped` - Whether every project of the organization may use the connection. Needs
  the Stackweaver release after 5.192.0; null on an older server.
* `project_ids` - IDs of the projects allowed to use the connection when `organization_scoped` is
  `false`. Callers without permission to manage VCS settings receive only the allowed projects they
  can read, which may be fewer than the full allowlist. Needs the Stackweaver release after 5.192.0;
  null on an older server.
