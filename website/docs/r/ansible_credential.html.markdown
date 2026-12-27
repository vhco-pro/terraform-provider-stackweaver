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

Secret material is accepted on write and **never returned by credential reads**. Except for
`ssh_passphrase` and `secret_inputs`, Terraform keeps the value you wrote in state, marked sensitive, so protect the state
and its backups. Stackweaver stores
its own copy encrypted. A launcher authorized for the organization receives a `registry` credential's
password from Stackweaver to pull run images; the credential API never returns it. The provider does not
reconcile secret attributes from the read response, so an omitted server value never produces a
perpetual diff. Rotating a secret is a normal in-place update: send the new value.

`ssh_passphrase` is write-only: it is in no plan and no state. Terraform therefore cannot see that it
changed. The provider sends it with a new `ssh_private_key` and whenever `ssh_passphrase_version`
changes, so raise that number when you change the passphrase alone. Pass it through an ephemeral variable
or resource, because Terraform keeps the literals of a configuration in a saved plan. It needs Terraform
or OpenTofu 1.11 or later.

`secret_inputs`, the secrets of a custom credential, is write-only in the same way. The provider sends it
when it creates the credential and whenever `secret_inputs_version` changes. Each secret field in the map
is replaced then, and a secret field that the map leaves out is cleared. A value for a field that the
credential type does not mark as secret is refused, and so is one in `inputs` for a secret field.

For five of the secrets the API surfaces a computed presence boolean - `has_ssh_private_key`,
`has_ssh_passphrase`, `has_password`, `has_vault_password`, and `has_become_password` - so you can confirm a secret is
stored without reading it back. The AWS, Azure, and GCP secrets have no presence readback; their
presence can only be tracked from state.

The API accepts eight built-in credential types and `custom`. Which secret attributes apply depends on `credential_type`:

* `ssh` and `machine-ssh` - `ssh_private_key`, `ssh_passphrase`, `password`, `become_password`, plus
  `username`, `become_method`, `ssh_become_user`, and `ssh_port`.
* `vault` - `vault_password`, and optionally `vault_id`.
* `aws` - `aws_access_key_id` and `aws_secret_access_key`.
* `azure` - `azure_tenant_id`, `azure_client_id`, `azure_client_secret`, and optionally `azure_subscription_id`.
* `gcp` - `gcp_service_account`.
* `vmware` - `username` and `password`.
* `registry` - `username` and `password` for a container registry, where `password` holds the registry
  password or access token. Launchers use it to pull run images; it never reaches a job.
* `custom` - `credential_type_id`, `inputs` and `secret_inputs`, for a credential of a
  [`stackweaver_ansible_credential_type`](ansible_credential_type.html).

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

A key with a passphrase, and the account a play becomes when it names none of its own:

```hcl
variable "oracle_key_passphrase" {
  type      = string
  ephemeral = true
}

resource "stackweaver_ansible_credential" "oracle_hosts" {
  organization           = "my-org-name"
  name                   = "oracle-hosts"
  credential_type        = "ssh"
  username               = "deploy"
  ssh_private_key        = var.oracle_ssh_key
  ssh_passphrase         = var.oracle_key_passphrase
  ssh_passphrase_version = 1
  become_method          = "su"
  ssh_become_user        = "oracle"
  ssh_port               = 2222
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

One vault credential for each vault ID of a repository, attached to the same job template:

```hcl
resource "stackweaver_ansible_credential" "vault" {
  for_each = { prod = var.prod_vault_password, dev = var.dev_vault_password }

  organization    = "my-org-name"
  name            = "vault-${each.key}"
  credential_type = "vault"
  vault_id        = each.key
  vault_password  = each.value
}

resource "stackweaver_ansible_job_template_credential" "vault" {
  for_each = stackweaver_ansible_credential.vault

  job_template_id = stackweaver_ansible_job_template.site.id
  credential_id   = each.value.id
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

A credential of a custom type, whose secret is in no state:

```hcl
variable "monitoring_token" {
  type      = string
  ephemeral = true
}

resource "stackweaver_ansible_credential" "monitoring" {
  organization       = "my-org-name"
  name               = "monitoring"
  credential_type    = "custom"
  credential_type_id = stackweaver_ansible_credential_type.monitoring.id

  inputs                = { url = "https://monitoring.example.com" }
  secret_inputs         = { token = var.monitoring_token }
  secret_inputs_version = 1
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the owning organization. Changing this forces a new credential.
* `name` - (Required) Name of the credential, unique within the organization.
* `credential_type` - (Required) Credential type: one of `ssh`, `vault`, `machine-ssh`, `aws`, `azure`,
  `gcp`, `vmware`, `registry`, `custom`. Immutable - changing it forces a new credential. Any other value fails
  at apply with the API's error.
* `credential_type_id` - (Optional) ID of the `stackweaver_ansible_credential_type` of a `custom`
  credential, which requires it. Changing this forces a new credential. Custom credentials need Stackweaver
  5.191.0 or later.
* `inputs` - (Optional) Values of the custom type's fields that are not secret, as a map by field ID. Write
  `true` or `false` for a boolean field. A field left out has its default, or no value.
* `secret_inputs` - (Optional, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral/write-only)) Values
  of the custom type's secret fields, as a map by field ID.
* `secret_inputs_version` - (Optional) A number to change when `secret_inputs` changes. Every change of it
  sends `secret_inputs` again and clears the optional secrets that the map leaves out.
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
* `ssh_port` - (Optional) SSH port of the hosts that name no port of their own, from 1 to 65535.
* `ssh_become_user` - (Optional) User that a play becomes when it escalates and names no user of its own.
* `become_method` - (Optional) How a play becomes another user when it names no method of its own: one of `sudo`, `su`, `pbrun`, `pfexec`, `dzdo`, `pmrun`, `runas`, `enable`, `doas`, `ksu` or `machinectl`.
* `vault_id` - (Optional) The label of the vault, as in Ansible's `--vault-id`, for a credential of type
  `vault`. A job passes the vault password under this label, and a job template can hold several vault
  credentials when their vault IDs differ. One without a vault ID counts as `default`, so a template cannot
  hold it beside one with that vault ID. At most 100 ASCII characters, without `@`, a semicolon, control
  characters or white space at either end. It is a label and not a secret: it is readable in Stackweaver, in
  plans and in state. Changing or removing it forces a new credential; see
  [Changing a vault ID](#changing-a-vault-id). It needs Stackweaver 5.184.0 or later.
* `ssh_private_key` - (Optional, Sensitive) SSH private key. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
* `ssh_passphrase` - (Optional, Sensitive, [Write-only](https://developer.hashicorp.com/terraform/language/resources/ephemeral/write-only)) Passphrase that opens the SSH private key. It is in no plan and no state; Stackweaver stores it encrypted.
* `ssh_passphrase_version` - (Optional) A number to raise when `ssh_passphrase` changes without a new key. Every change of it sends the passphrase again.
* `password` - (Optional, Sensitive) Password for host or VMware access, or the password or access token
  of a `registry` credential. Terraform keeps it in state; Stackweaver stores it encrypted, and credential
  reads never return it.
* `vault_password` - (Optional, Sensitive) Ansible Vault password. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
* `become_password` - (Optional, Sensitive) Privilege-escalation (sudo) password. Removing it from the configuration, or setting it to `""`, removes the stored one. Terraform keeps it in state; Stackweaver stores it encrypted, and credential reads never return it.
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
`azure_client_id` or `azure_subscription_id` is omitted or null, the provider sets it to an empty value,
and it removes a stored `become_method`, `ssh_become_user` or `ssh_port` that the configuration leaves
out. This also applies to an imported credential and to values set in the Stackweaver UI or API. To keep
such a value, add it to the configuration before you apply. Removing `username` or one of the three can
stop jobs from connecting to their hosts or change the account they run as.

-> **Of the secrets, only `become_password` is removed with its argument.** A `become_password` that is not in
the state, such as one of an imported credential or one set in the Stackweaver UI, stays. Removing any other
secret from the configuration leaves the stored one in place: replace it with a new value, or replace the
credential.

`become_method`, `ssh_become_user` and `ssh_port` have no default. They apply only to a credential of type
`ssh` or `machine-ssh`, and a credential without one sets none: Ansible's own default or the repository's
`ansible.cfg` decides. They are defaults too when they are set. A play, a task, a host or an inventory that
names its own value keeps it, and none of them switches become on. They need a Stackweaver version whose
credentials have connection settings.

## Changing a vault ID

Stackweaver does not change the vault ID of a credential that exists, so a changed `vault_id` replaces the
credential. The old one is deleted first. Its attachments to job templates go with it, and Stackweaver
refuses the delete while a job still refers to the credential. To relabel a credential that is in use:

1. Add a second `stackweaver_ansible_credential` with another name, the new `vault_id` and the same
   `vault_password`.
2. Attach it to the job templates and apply.
3. Remove the first credential and its attachments from the configuration when no job refers to it.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The credential ID.
* `has_ssh_private_key` - Whether an SSH private key is stored.
* `has_ssh_passphrase` - Whether a passphrase for the SSH private key is stored.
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
keep: the first plan after an import resets each one the configuration omits, and replaces a credential
whose `vault_id` it omits. For example:

```shell
terraform import stackweaver_ansible_credential.web_ssh 3f8c1e2a-9b4d-4f7a-8c1e-2a9b4d4f7a8c
```
