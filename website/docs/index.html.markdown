---
layout: "stackweaver"
page_title: "Provider: Stackweaver"
description: |-
  The Stackweaver provider manages Stackweaver platform resources - organizations, workspaces, projects, teams, variables, runs, agent pools, run tasks, the private registry, and the full Ansible/AWX surface - with Terraform.
---

# Stackweaver Provider

The Stackweaver provider is used to manage resources on the
[Stackweaver](https://stackweaver.sh) platform: organizations, workspaces, projects, teams,
variables, run triggers, agent pools, run tasks, the private module/provider registry, and the
Ansible/AWX surface (playbooks, inventories, credentials, job templates, schedules, notifications).

It is a standalone provider **derived from** `hashicorp/terraform-provider-tfe` (MPL-2.0); see the
repository's `FORK-NOTICE.md`. It is **not** an official HashiCorp product and is not affiliated with
or endorsed by HashiCorp.

## Example Usage

```hcl
terraform {
  required_providers {
    stackweaver = {
      source  = "registry.terraform.io/vhco-pro/stackweaver"
      version = "~> 0.1"
    }
  }
}

provider "stackweaver" {
  hostname     = "app.stackweaver.sh" # or your self-hosted host
  token        = var.stackweaver_token
  organization = "my-org"
}

resource "stackweaver_project" "example" {
  organization = "my-org"
  name         = "example"
}
```

Keep `registry.terraform.io` in the source: the provider is published in that registry, and OpenTofu looks
in its own registry when the source names none, so `tofu init` fails. Terraform accepts the same line.

## Authentication

The provider authenticates with a Stackweaver API token, supplied via the `token` argument or the
`TFE_TOKEN` environment variable, and targets a host via the `hostname` argument or `TFE_HOSTNAME`
(the `TFE_*` variable names are retained for drop-in compatibility). Tokens can be generated from the
Stackweaver UI.

### Platform administrator token

A few surfaces act on the whole installation. They need a user token, minted with the
platform administrator checkbox, of a user who is a platform administrator:

* `stackweaver_terraform_version` (alias `tfe_terraform_version`)
* the `stackweaver_organizations` data source with `admin = true`
* `stackweaver_platform_admin`
* `stackweaver_platform_admins`
* `stackweaver_admin_organization_settings`

Any other token, such as an organization token or a user token minted without the checkbox, is
refused. For `stackweaver_platform_admin`, `stackweaver_platform_admins` and
`stackweaver_admin_organization_settings` the provider's error
names the token you need. The checkbox is offered only when the token is minted in the Stackweaver UI.

### Organization API key with Admin

An organization API key has **Read**, **Write** or **Admin** permission. From Stackweaver 5.191.0, a key needs
Admin to create, change or delete what administers the organization. The same holds for a team-scoped key.
These resources need it, also under a `tfe_*` name:

| Area | Resources |
| --- | --- |
| Organization | `stackweaver_organization`, `stackweaver_organization_default_settings`, `stackweaver_organization_membership`, `stackweaver_organization_token`, `stackweaver_audit_trail_token` |
| Teams | `stackweaver_team`, `stackweaver_team_members`, `stackweaver_team_organization_member`, `stackweaver_team_organization_members`, `stackweaver_team_access`, `stackweaver_team_project_access`, `stackweaver_team_token`, `stackweaver_team_notification_configuration` |
| Git and cloud access | `stackweaver_git_credential`, `stackweaver_vcs_connection`, `stackweaver_vcs_connection_scope`, `stackweaver_ssh_key`, `ssh_key_id` on `stackweaver_workspace`, `stackweaver_aws_oidc_configuration`, `stackweaver_azure_oidc_configuration`, `stackweaver_gcp_oidc_configuration`, `stackweaver_vault_oidc_configuration` |
| Agent pools | `stackweaver_agent_pool`, `stackweaver_agent_pool_allowed_projects`, `stackweaver_agent_pool_allowed_workspaces`, `stackweaver_agent_pool_excluded_workspaces`, `stackweaver_agent_token`, `stackweaver_run_image`, `stackweaver_pull_secret`, `stackweaver_identity_binding` |

With a Write key, an apply that changes one of them fails with a 403. Reading them works with any
permission. Write is enough for workspaces, projects, variables, runs and Ansible resources.

The permission of a key cannot be edited: create a new key and delete the old one. A key never does more
than its owner may. User tokens, organization tokens and team tokens are not affected.

## `tfe_*` aliases and migrating from terraform-provider-tfe

Every Stackweaver-compatible resource is available under **both** its native `stackweaver_*` name and
a `tfe_*` alias, so existing Terraform Cloud / Enterprise configurations are a drop-in migration:
point the `tfe` provider's `source` at `registry.terraform.io/vhco-pro/stackweaver` and your existing `resource "tfe_*"`
blocks keep working. Once migrated, rename resources to `stackweaver_*` with `moved {}` blocks or
`terraform state mv`.

Stackweaver-native resources that have no `terraform-provider-tfe` equivalent (the Ansible surface,
runner and VCS data sources, and so on) are exposed under `stackweaver_*` only.

## Argument Reference

The provider configuration block accepts:

* `hostname` - (Optional) The Stackweaver hostname. Defaults to `app.stackweaver.sh`, or the
  `TFE_HOSTNAME` environment variable.
* `token` - (Optional) A Stackweaver API token. May also be set with the `TFE_TOKEN` environment
  variable or a Terraform CLI credentials block.
* `organization` - (Optional) The default organization for resources that do not set one explicitly.
* `ssl_skip_verify` - (Optional) Skip TLS certificate verification. Defaults to `false`.
