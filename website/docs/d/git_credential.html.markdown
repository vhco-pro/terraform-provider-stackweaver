---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_git_credential"
subcategory: "VCS"
description: |-
  Reads a Git credential by name within an organization.
---

# Data Source: stackweaver_git_credential

Use this data source to read a Git credential by its name within an organization. It never reads
the credential's token or private key.

This is a native Stackweaver data source with no Terraform Enterprise equivalent.

## Example Usage

```hcl
data "stackweaver_git_credential" "gitlab" {
  organization = "my-org-name"
  name         = "gitlab-modules"
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization to find the credential in.
* `name` - (Required) Name of the credential.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the credential.
* `kind` - The kind of credential: `github-app`, `https-token` or `ssh-key`.
* `host` - The host the credential serves. Null for an `ssh-key` credential that serves any host whose key it pins.
* `path_prefix` - The repository path the credential is limited to. Null when it is not limited.
* `username` - The username of an `https-token` credential.
* `known_hosts` - The `known_hosts` lines of an `ssh-key` credential.
* `global` - Whether the credential is granted to every workspace of the organization.
* `vcs_connection_id` - The GitHub App VCS connection of a `github-app` credential.
* `workspace_ids` - The workspaces the credential is granted to.
* `project_ids` - The projects the credential is granted to.
* `secret_set` - Whether Stackweaver holds a token or private key for the credential.
