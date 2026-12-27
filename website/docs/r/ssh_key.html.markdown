---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ssh_key"
description: |-
  Manages an organization SSH key.
---

# stackweaver_ssh_key

Manages an SSH key that workspaces use to fetch private Git module sources over SSH. Assign it to a
workspace with the workspace's `ssh_key_id`.

An SSH key is an organization Git credential of the `ssh-key` kind. A key created here has no host
limit or known hosts of its own, so Stackweaver offers it only to the public Git hosts it trusts by
default. To limit a key to a host and path, or to trust another host, use
`stackweaver_git_credential` instead.

The key must be a private key without a passphrase. Stackweaver refuses any other value.

An organization or team-scoped API key needs
[Admin permission](https://registry.terraform.io/providers/vhco-pro/stackweaver/latest/docs#organization-api-key-with-admin) to manage an SSH key and to assign
one to a workspace.

## Example Usage

```hcl
resource "stackweaver_ssh_key" "modules" {
  name           = "private-modules"
  key_wo         = file("~/.ssh/modules_ed25519")
  key_wo_version = 1
}

resource "stackweaver_workspace" "app" {
  name       = "app"
  ssh_key_id = stackweaver_ssh_key.modules.id
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the SSH key. Changing it updates the key in place.
* `organization` - (Optional) Name of the organization. If omitted, organization must be defined in
  the provider config.
* `key` - (Optional) The text of the private key. Terraform keeps it in state. Conflicts with `key_wo`;
  set one of the two.
* `key_wo` - (Optional, write-only) The text of the private key, never written to state. Requires
  `key_wo_version`.
* `key_wo_version` - (Optional) Version of `key_wo`. Change it to replace the key with a new `key_wo`
  value.

Stackweaver never returns the private key, so Terraform cannot detect a key changed outside
Terraform. The API cannot change a stored key either: changing `key` only updates state. To rotate a
key, set it through `key_wo` and raise `key_wo_version`, which replaces the key.

## Attributes Reference

* `id` - The ID of the SSH key.

## Import

Import an SSH key by its ID, or by `<ORGANIZATION>/<KEY ID>` when it is not in the provider's
organization:

```shell
terraform import stackweaver_ssh_key.modules sshkey-GxrePWre1Ezug7aM
terraform import stackweaver_ssh_key.modules my-org/sshkey-GxrePWre1Ezug7aM
```

The private key cannot be read back, so the first apply after an import writes the configured `key`
into state without changing the key. With `key_wo`, the first apply after an import replaces the key,
because the imported key has no `key_wo_version`.
