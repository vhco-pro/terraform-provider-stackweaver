---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_git_credential"
subcategory: "VCS"
description: |-
  Manages a Git credential that OpenTofu runs fetch private Git module sources with.
---

# stackweaver_git_credential

Manages a Git credential: what OpenTofu runs in Stackweaver fetch private Git module sources with.
A credential is one of three kinds:

* `github-app` mints a short-lived token for each repository through a GitHub App VCS connection. It stores no secret.
* `https-token` sends a stored token, with a username, to one HTTPS host.
* `ssh-key` signs in with a stored SSH private key, trusting only the host keys it pins.

A credential serves only the runs of the workspaces it is granted to: every workspace of the
organization (`global`), the workspaces of the granted projects, and the granted workspaces.

Managing credentials needs the organization owner role or a team with permission to manage VCS settings.
An organization or team-scoped API key also needs
[Admin permission](https://registry.terraform.io/providers/vhco-pro/stackweaver/latest/docs#organization-api-key-with-admin).

This is a native Stackweaver resource with no Terraform Enterprise equivalent. `tfe_ssh_key` manages
SSH key credentials through the Terraform Enterprise API.

## Example Usage

An HTTPS token for one group of a self-hosted GitLab, granted to a project:

```hcl
resource "stackweaver_git_credential" "gitlab" {
  organization = "my-org-name"
  name         = "gitlab-modules"
  kind         = "https-token"
  host         = "gitlab.example.com"
  path_prefix  = "platform/modules"
  username     = "oauth2"
  token        = var.gitlab_token
  project_ids  = [stackweaver_project.platform.id]
}
```

An SSH key with a pinned host key, granted to two workspaces:

```hcl
resource "stackweaver_git_credential" "ssh" {
  organization  = "my-org-name"
  name          = "git-ssh"
  kind          = "ssh-key"
  host          = "git.example.com"
  private_key   = var.git_private_key
  known_hosts   = "git.example.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIEXAMPLEEXAMPLEEXAMPLEEXAMPLEEXAMPLEEX\n"
  workspace_ids = [stackweaver_workspace.network.id, stackweaver_workspace.dns.id]
}
```

A GitHub App credential for one GitHub organization, granted to every workspace:

```hcl
resource "stackweaver_git_credential" "github" {
  organization      = "my-org-name"
  name              = "github-acme"
  kind              = "github-app"
  path_prefix       = "acme"
  vcs_connection_id = data.stackweaver_vcs_connection.github.id
  global            = true
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization the credential belongs to. Changing it replaces the credential.
* `name` - (Required) Name of the credential, unique within the organization.
* `kind` - (Required) The kind of credential: `github-app`, `https-token` or `ssh-key`. Changing it replaces the credential.
* `host` - (Optional) The lower-case host, with an optional port, the credential serves, such as `git.example.com:8443`. Required for `https-token`. A `github-app` credential serves only `github.com`, which is also its default. Leave it unset on an `ssh-key` credential to serve any host whose key `known_hosts` pins.
* `path_prefix` - (Optional) Limits the credential to repositories under this path, in whole segments, such as `acme` or `acme/modules`. It must not start or end with a slash. An `ssh-key` credential needs `host` with it.
* `username` - (Optional) The username an `https-token` credential sends with its token. Defaults to `git`. Only for `https-token`.
* `token` - (Optional, Sensitive) The token of an `https-token` credential, and required for it.
* `private_key` - (Optional, Sensitive) The unencrypted OpenSSH or PEM private key of an `ssh-key` credential, and required for it. A passphrase-protected key is refused.
* `known_hosts` - (Optional) OpenSSH `known_hosts` lines that pin the host keys an `ssh-key` credential trusts. Only for `ssh-key`.
* `global` - (Optional) Whether the credential is granted to every workspace of the organization. Defaults to `false`.
* `vcs_connection_id` - (Optional) ID of the GitHub App VCS connection a `github-app` credential mints its tokens with, and required for it. It must be a canonical lowercase UUID.
* `workspace_ids` - (Optional) IDs of the workspaces the credential is granted to. Grants made elsewhere are removed.
* `project_ids` - (Optional) IDs of the projects the credential is granted to. Grants made elsewhere are removed.

Stackweaver never returns `token` or `private_key`. Terraform keeps the configured value in state and
sends it again only when it changes, so a secret rotated outside Terraform shows no drift. Removing
either from the configuration keeps the stored secret.

Removing another optional argument from the configuration clears it on the server.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the credential.
* `secret_set` - Whether Stackweaver holds a token or private key for the credential.

## Import

Git credentials can be imported by ID. `token` and `private_key` are not imported; the next apply
sends the configured value. For example:

```shell
terraform import stackweaver_git_credential.gitlab gitcred-9a8b7c6d5e4f
```
