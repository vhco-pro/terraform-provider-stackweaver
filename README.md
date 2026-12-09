<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
# Terraform Provider for Stackweaver

The official Terraform provider for the [Stackweaver](https://stackweaver.io) platform - manage
workspaces, projects, teams, variables, runs, agent pools, run tasks, the registry, and the full
Ansible/AWX surface (playbooks, inventories, credentials, job templates, schedules, notifications) as
code.

It is a standalone provider **derived from** [`hashicorp/terraform-provider-tfe`](https://github.com/hashicorp/terraform-provider-tfe)
(MPL-2.0); see [`FORK-NOTICE.md`](./FORK-NOTICE.md). It is **not** an official HashiCorp product and is
not affiliated with or endorsed by HashiCorp.

## Resource naming

Every TFE-compatible resource is available under a native `stackweaver_*` name **and** a `tfe_*`
alias, so existing Terraform Cloud / Enterprise configurations are a drop-in migration:

```hcl
terraform {
  required_providers {
    stackweaver = {
      source = "vhco-pro/stackweaver"
    }
  }
}

provider "stackweaver" {
  hostname     = "app.stackweaver.io" # or your self-hosted host
  token        = var.stackweaver_token
  organization = "my-org"
}

resource "stackweaver_project" "example" {
  organization = "my-org"
  name         = "example"
}
```

Migrating from `terraform-provider-tfe`? Point the `tfe` provider's `source` at
`vhco-pro/stackweaver` - your `resource "tfe_*"` blocks keep working - then optionally rename to
`stackweaver_*` with `moved {}` blocks.

Stackweaver-native resources (no TFE equivalent, e.g. the Ansible surface) are exposed under
`stackweaver_*` only.

## Compatibility

Provider v0.4.0 and later require Stackweaver 5.97.0 or later. From that server release every
native endpoint the provider calls accepts and returns JSON:API documents, and the provider sends
and reads only that shape. The resources and data sources this concerns are
`stackweaver_ansible_schedule`, `stackweaver_ansible_notification_template`,
`stackweaver_ansible_notification_attachment`, `stackweaver_ansible_job_template_credential`,
`stackweaver_vcs_repositories`, `stackweaver_vcs_repository_branches`, `stackweaver_vcs_yaml_files`
and `stackweaver_ansible_vcs_playbook_files`.

The Stackweaver settings of `stackweaver_organization`, `stackweaver_project` and
`stackweaver_workspace` (run timeouts, run images, identity bindings, the default OpenTofu version,
the cache size limit, Ansible job retention and ad hoc modules, and the stored VCS credential switch)
need Stackweaver 5.130.0 or later.

Against a Stackweaver server older than 5.97.0, pin the provider to `~> 0.3.0`. Provider v0.3.0 and
earlier send the plain JSON bodies those endpoints took before 5.97.0, so a 5.97.0 or later server
refuses them; use v0.4.0 or later with it.

The platform administration and discovery surfaces work with Stackweaver 5.137.1 and later:
`stackweaver_platform_admin`, `stackweaver_platform_admins`, `stackweaver_platform_settings`,
`stackweaver_vcs_connection`, `stackweaver_work_item`, `stackweaver_work_items`,
`stackweaver_run_placement`, the `is_site_admin`, `platform_admin_declared` and
`can_create_organizations` attributes of `stackweaver_current_user`, and the `placement` attribute
of `stackweaver_ansible_job`. `stackweaver_platform_admin` and `stackweaver_platform_admins` also
need a user token minted with the platform administrator checkbox.

## Documentation

Per-resource docs and examples live under [`website/docs/`](./website/docs/) and
[`examples/`](./examples/), and are published to the Terraform Registry.

## Development

```sh
make build        # build the provider
make test         # unit tests (native codecs + registration)
make fmt vet lint # format, vet, lint
```

Run acceptance tests against a live Stackweaver stack with a Terraform CLI dev override
(`~/.terraformrc` `dev_overrides` → the built binary; see the Registry docs). CI runs build + unit;
full acceptance is driven locally because it needs a running stack.

## License

[Mozilla Public License 2.0](./LICENSE). Upstream `Copyright (c) HashiCorp, Inc.` headers are
preserved on forked files.
