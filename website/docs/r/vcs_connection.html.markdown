---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_vcs_connection"
subcategory: "VCS"
description: |-
  Manages a Generic Git connection: a VCS connection to any Git server over HTTPS or SSH.
---

# stackweaver_vcs_connection

Manages a Generic Git connection: a VCS connection to any Git server over HTTPS or SSH. Workspaces,
playbooks, inventories and registry modules use its repositories. Stackweaver finds changes by polling.

GitHub and Azure DevOps connections are authorized in the browser. Read those with the
[`stackweaver_vcs_connection`](../d/vcs_connection.html) data source.

This resource does not manage which projects may use the connection. Manage project scope with
[`stackweaver_vcs_connection_scope`](vcs_connection_scope.html), which owns that setting.

Managing a connection needs the organization owner role or a team with permission to manage VCS settings.
An organization or team-scoped API key also needs
[Admin permission](https://registry.terraform.io/providers/vhco-pro/stackweaver/latest/docs#organization-api-key-with-admin).

`token`, `private_key` and `passphrase` are write-only and need Terraform or OpenTofu 1.11 or later.

This is a native Stackweaver resource with no Terraform Enterprise equivalent.

## Example Usage

An HTTPS server with a token, used by a workspace:

The ephemeral variable keeps the token out of saved plans and state, and marking it sensitive hides its value in Terraform output.

```hcl
variable "git_token" {
  type      = string
  ephemeral = true
  sensitive = true
}

resource "stackweaver_vcs_connection" "git" {
  organization       = "my-org-name"
  vcs_provider       = "git"
  name               = "Company Git"
  url                = "https://git.example.com"
  auth_method        = "token"
  username           = "stackweaver"
  token              = var.git_token
  credential_version = 1
  test_repository    = "team/infrastructure.git"
}

resource "stackweaver_workspace" "production" {
  organization = "my-org-name"
  name         = "production"

  vcs_repo {
    identifier     = "team/infrastructure.git"
    branch         = "main"
    oauth_token_id = stackweaver_vcs_connection.git.id
  }
}
```

An SSH server with a key that Stackweaver generates. Add `public_key` to the server as a read-only deploy key:

```hcl
resource "stackweaver_vcs_connection" "ssh" {
  organization = "my-org-name"
  vcs_provider = "git"
  name         = "Git over SSH"
  url          = "ssh://git@git.example.com:2222"
  auth_method  = "ssh_key"
  generate_key = true
  known_hosts  = file("${path.module}/git.example.com.known_hosts")
}

output "deploy_key" {
  value = stackweaver_vcs_connection.ssh.public_key
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization. Changing it replaces the connection.
* `vcs_provider` - (Required) The VCS provider: `git`. Changing it replaces the connection.
* `name` - (Required) Name of the connection, unique among the organization's Generic Git connections without regard to letter case. Changing it replaces the connection.
* `url` - (Required) Address of the server: `https://host[:port][/prefix]`, `ssh://user@host[:port][/prefix]` or `user@host:[prefix]`. Changing the address replaces the connection. A trailing slash is ignored when comparing addresses.
* `auth_method` - (Required) `token` or `none` with an HTTPS address, `ssh_key` with an SSH address. Changing it replaces the connection.
* `username` - (Optional) User name sent with the token. Defaults to `git`.
* `token` - (Optional, Sensitive, Write-only) Token or password. Required with `token`.
* `private_key` - (Optional, Sensitive, Write-only) SSH private key. Required with `ssh_key`, unless `generate_key` is `true`.
* `passphrase` - (Optional, Sensitive, Write-only) Passphrase of `private_key`. Stackweaver decrypts the key with it once and does not store it.
* `credential_version` - (Optional) Change this number to send `token`, or `private_key` and `passphrase`, again. Required when setting `generate_key = false` with a private key on an imported SSH connection.
* `generate_key` - (Optional) Whether Stackweaver generates the SSH key, so that the private key never leaves it. Defaults to `false`. Turning it on for a connection with a key of your own replaces the connection.
* `known_hosts` - (Optional) OpenSSH `known_hosts` lines with the server's host keys. Required with an SSH address, except for `github.com`, `gitlab.com`, `bitbucket.org` and `ssh.dev.azure.com` on port 22, whose keys Stackweaver fills in. Compare the fingerprints with the ones the server's administrator publishes.
* `ca_certificate` - (Optional) PEM certificates of the authority that signed an HTTPS server's certificate. Removing it removes the authority.
* `test_repository` - (Optional) Path of a repository that the connection can read, such as `team/infrastructure.git`. Required for updates to connection settings, including `known_hosts` on a connection with a generated key. Required on create unless `generate_key = true`. Stackweaver tests the connection before saving it.

A generated key is not tested on create, because the server does not have it yet. Test the connection in Stackweaver
under **Settings > VCS Connections** after you have added the key. To rotate a generated key, replace the resource with
`terraform apply -replace`. That gives the connection a new ID: workspaces outside this configuration stay disconnected
until you link them again. Set `test_repository` when `known_hosts` changes in the same run. To rotate the key in place, use **Replace credential** in Stackweaver.

Deleting the connection disconnects every workspace that uses it.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The connection's ID, for `oauth_token_id` of a workspace and `vcs_connection_id` elsewhere.
* `public_key` - The public half of the SSH key.
* `verified_at` - When the connection last passed a test. Null until then.
* `capabilities` - What the connection can do: `["branch-listing"]`.

## Import

Import a connection by organization name and connection ID:

```shell
terraform import stackweaver_vcs_connection.git my-org-name/0b8f8c1e-3d0f-4a55-9a0e-2f6d1c7b9e11
```

The credential, `test_repository` and `generate_key` are not imported. Set `credential_version` and
`test_repository` to send a configured token or private key on the next apply. A credential version
is required when setting `generate_key = false` with a private key on an imported SSH connection.
