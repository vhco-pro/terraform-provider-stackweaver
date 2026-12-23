---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_credential"
subcategory: "Ansible"
description: |-
  Manages an Ansible credential - a named, typed secret bundle.
---

# stackweaver_ansible_credential

Manages an Ansible credential: a named, typed secret bundle scoped to an organization (and optionally
narrowed to a project) that job templates, jobs, and inventory sources attach for host access, vault
decryption, or cloud-inventory authentication. A `registry` credential lets launchers pull run images
from a private container registry.

This is a native Stackweaver resource with no `terraform-provider-tfe` equivalent. It is the intended
home for an eventual `stackweaver_ssh_key`-style face over the `ssh` credential type.

## Secret behavior

Secret material is accepted on write and **never returned by credential reads**. Terraform keeps the
value you wrote in state, marked sensitive, so protect the state and its backups. Stackweaver stores
its own copy encrypted. A launcher authorized for the organization receives a `registry` credential's
password from Stackweaver to pull run images; the credential API never returns it. The provider does not
reconcile secret attributes from the read response, so an omitted server value never produces a
perpetual diff. Rotating a secret is a normal in-place update: send the new value.

For four of the secrets the API surfaces a computed presence boolean - `has_ssh_private_key`,
`has_password`, `has_vault_password`, and `has_become_password` - so you can confirm a secret is
stored without reading it back. The AWS, Azure, and GCP secrets have no presence readback; their
presence can only be tracked from state.

The API accepts eight credential types. Which secret attributes apply depends on `credential_type`:

* `ssh` and `machine-ssh` - `ssh_private_key`, `ssh_passphrase`, `password`, `become_password`, plus
  `username`, `ssh_port`, and `ssh_become_user`.
* `vault` - `vault_password`.
* `aws` - `aws_access_key_id` and `aws_secret_access_key`.
* `azure` - `azure_tenant_id`, `azure_client_id`, `azure_client_secret`, and optionally `azure_subscription_id`.
* `gcp` - `gcp_service_account`.
* `vmware` - `username` and `password`.
* `registry` - `username` and `password` for a container registry, where `password` holds the registry
  password or access token. Launchers use it to pull run images; it never reaches a job.

## Example Usage

Basic usage - an SSH credential fed from a variable:

```hcl
variable "ssh_private_key" {
  type      = string
  sensitive = true
}

resource "stackweaver_ansible_credential" "web_ssh" {
  organization    = "my-org-name"
  name            = "web-ssh"
  description     = "SSH key for the web fleet"
  credential_type = "ssh"
  username        = "ansible"
  ssh_private_key = var.ssh_private_key
}
```

An AWS credential for dynamic-inventory discovery:

```hcl
variable "aws_access_key_id" {
  type      = string
  sensitive = true
}

variable "aws_secret_access_key" {
  type      = string
  sensitive = true
}

resource "stackweaver_ansible_credential" "aws" {
  organization          = "my-org-name"
  name                  = "aws-inventory"
  credential_type       = "aws"
  aws_access_key_id     = var.aws_access_key_id
  aws_secret_access_key = var.aws_secret_access_key
}
```

A registry credential for pulling run images from a private registry:

```hcl
variable "registry_token" {
  type      = string
  sensitive = true
}

resource "stackweaver_ansible_credential" "registry" {
  organization    = "my-org-name"
  name            = "ghcr-pull"
  credential_type = "registry"
  username        = "ci-bot"
  password        = var.registry_token
}
```

A credential for one project, and one for the whole organization:

```hcl
resource "stackweaver_ansible_credential" "web" {
  organization    = "my-org-name"
  project_id      = stackweaver_project.web.id
  name            = "web-hosts"
  credential_type = "ssh"
  username        = "deploy"
  ssh_private_key = var.web_ssh_key
}

resource "stackweaver_ansible_credential" "shared_vault" {
  organization      = "my-org-name"
  organization_wide = true
  name              = "shared-vault"
  credential_type   = "vault"
  vault_password    = var.vault_password
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the owning organization. Changing this forces a new credential.
* `name` - (Required) Name of the credential, unique within the organization.
* `credential_type` - (Required) Credential type: one of `ssh`, `vault`, `machine-ssh`, `aws`, `azure`,
  `gcp`, `vmware`, `registry`. Immutable - changing it forces a new credential. Any other value fails
  at apply with the API's error.
* `project_id` - (Optional) ID of the project the credential serves. A new credential without it goes to the
  organization's `default` project and serves only that one.
* `organization_wide` - (Optional) Set to `true` to let every project of the organization use the credential.
  This needs the organization-level permission to manage Ansible, and conflicts with `project_id`. To go back
  to one project, set `project_id` instead. It also needs a Stackweaver version with organization-wide
  credentials: on an older one the apply fails after the credential was written, and the credential then
  serves one project.
* `description` - (Optional) Human-readable description of the credential.
* `username` - (Optional) Username for host, VMware or container registry access.
* `azure_tenant_id` - (Optional) Azure tenant ID (not a secret).
* `azure_client_id` - (Optional) Azure client ID (not a secret).
* `azure_subscription_id` - (Optional) Azure subscription ID (not a secret). Jobs receive it as
  `AZURE_SUBSCRIPTION_ID` and `ARM_SUBSCRIPTION_ID`, so tasks can omit `subscription_id`. It must
  be a UUID, and Stackweaver accepts it only on a credential of type `azure`.
* `ssh_port` - (Optional) SSH port for host access. Defaults to `22`.
* `ssh_become_user` - (Optional) User to become for privilege escalation. Defaults to `root`.
* `ssh_private_key` - (Optional, Sensitive) SSH private key. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
* `ssh_passphrase` - (Optional, Sensitive) Passphrase for the SSH private key. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
* `password` - (Optional, Sensitive) Password for host or VMware access, or the password or access token
  of a `registry` credential. Terraform keeps it in state; Stackweaver stores it encrypted, and credential
  reads never return it.
* `vault_password` - (Optional, Sensitive) Ansible Vault password. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
* `become_password` - (Optional, Sensitive) Privilege-escalation (sudo) password. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
* `aws_access_key_id` - (Optional, Sensitive) AWS access key ID. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it. It has no presence
  attribute.
* `aws_secret_access_key` - (Optional, Sensitive) AWS secret access key. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it. It has no
  presence attribute.
* `azure_client_secret` - (Optional, Sensitive) Azure client secret. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it. It has no presence
  attribute.
* `gcp_service_account` - (Optional, Sensitive) GCP service account JSON. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it. It has no
  presence attribute.

-> **The scope is not reset.** Removing `project_id` or `organization_wide` from the configuration leaves the
credential where it is. To move it, set the other argument or another project. A change of `credential_type`
creates a new credential: if the old one served another project than `default`, or the whole organization, the
plan asks you to set the scope of the new one. Terraform does not give the provider the old scope of a tainted
credential, so set `project_id` or `organization_wide` before you replace one. Otherwise it goes to the
`default` project.

-> **Deleting a project.** Newer Stackweaver versions refuse to delete a project that still has Ansible credentials. To
destroy both together, let `project_id` refer to the project resource, so that Terraform deletes the
credential first. With a written-out ID, or without `project_id`, the order is not certain.

~> **Omitted arguments are reset.** When `description`, `username`, `azure_tenant_id`,
`azure_client_id`, `azure_subscription_id`, `ssh_port` or `ssh_become_user` is omitted or null, the
provider sets it to its default: `22` for `ssh_port`, `root` for `ssh_become_user` and an empty value
for the others. This also applies to an imported credential and to values set in the Stackweaver UI or
API. To keep such a value, add it to the configuration before you apply. Resetting `username`,
`ssh_port` or `ssh_become_user` can stop jobs from connecting to their hosts.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The credential ID.
* `has_ssh_private_key` - Whether an SSH private key is stored.
* `has_password` - Whether a password is stored.
* `has_vault_password` - Whether a vault password is stored.
* `has_become_password` - Whether a become password is stored.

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


Ansible credentials can be imported using their ID. Secret attributes cannot be imported (the API
never returns them); set them in configuration after import. Also add the readable values you want to
keep: the first plan after an import resets each one the configuration omits. For example:

```shell
terraform import stackweaver_ansible_credential.web_ssh 3f8c1e2a-9b4d-4f7a-8c1e-2a9b4d4f7a8c
```
