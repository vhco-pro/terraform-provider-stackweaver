---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_organization"
description: |-
  Manages organizations.
---

# stackweaver_organization

Manages a Stackweaver organization. Creating one also creates its `default` project and an owners
team with the creator in it, so the token that created the organization can manage it straight away.

This resource is also available as `tfe_organization`. Set `provider = stackweaver` on a block that
uses a `tfe_` name, or Terraform looks for it in the `hashicorp/tfe` provider.

~> **A user token is required to create an organization.** An organization-scoped token is refused
with 403 ("organization-scoped tokens cannot create organizations; use a user token"), as in Terraform
Enterprise. Create a user token in the Stackweaver UI under your user settings, or with
`terraform login`.

~> **Organization names cannot be reused.** A deleted organization's name stays reserved, because it is
part of the subject of the workload identity tokens its runs were issued. Creating an organization
with a reserved name fails with 422.

## Example Usage

```terraform
resource "stackweaver_organization" "example" {
  name                   = "my-org-name"
  email                  = "admin@example.com"
  registry_storage_limit = 10737418240 # 10 GiB in bytes
}
```

## Schema

### Required

- `email` (String) Admin email address.
- `name` (String) Name of the organization. Compared without case; changing it renames the organization in place.

### Optional

- `aggregated_commit_status_enabled` (Boolean) Whether to post one aggregated commit status for all of the organization's workspaces on a commit instead of one per workspace. If enabled, `send_passing_statuses_for_untriggered_speculative_plans` must be `false`.
- `allow_force_delete_workspaces` (Boolean) Whether workspace administrators may delete workspaces that still have resources under management. If false, only organization owners may. Defaults to `false`.
- `assessments_enforced` (Boolean) Whether drift detection runs on every eligible workspace, overriding each workspace's own setting.
- `collaborator_auth_policy` (String) Authentication policy (`password` or `two_factor_mandatory`). Defaults to `password`. Stored; `two_factor_mandatory` is not yet enforced.
- `cost_estimation_enabled` (Boolean) Stored for compatibility. Stackweaver has no cost estimation feature.
- `enforce_hyok` (Boolean) Not supported by Stackweaver; always read back as `false`. Defaults to `false`.
- `max_ttl_enabled` (Boolean) Not supported by Stackweaver; always read back as `false`. Defaults to `false`.
- `owners_team_saml_role_id` (String) Not supported by Stackweaver, which signs users in through OIDC; always read back as empty. Setting it causes a change on every plan.
- `send_passing_statuses_for_untriggered_speculative_plans` (Boolean) Whether to post a passing commit status for workspaces a pull request does not trigger. Defaults to `false`.
- `session_remember_minutes` (Number) Not supported by Stackweaver; sessions are governed by the identity provider. Always read back as unset, so setting it causes a change on every plan.
- `session_timeout_minutes` (Number) Not supported by Stackweaver; sessions are governed by the identity provider. Always read back as unset, so setting it causes a change on every plan.
- `speculative_plan_management_enabled` (Boolean) Whether a newer commit on a branch cancels the pending speculative plans of older commits on that branch. Defaults to `true`.
- `stacks_enabled` (Boolean) Not supported by Stackweaver; always read back as `false`.
- `user_tokens_enabled` (Boolean) Whether user tokens may be used on the organization's resources. Owners are exempt, so an owner cannot lock themselves out. Defaults to `true`.

### Optional Stackweaver settings

These settings are Stackweaver's own and need Stackweaver 5.130.0 or later. Each is optional: leaving
one out of the configuration keeps the value the organization has on the server, so a configuration
written for Terraform Enterprise never changes them. To return a setting to inheriting, set its reset
value.

- `allow_stored_vcs_credentials_on_agent_pools` (Boolean) Whether file syncs of inventories whose VCS connection holds a stored credential may run on agent pools. A new organization has `false`.
- `ansible_adhoc_modules` (String) The comma-separated list of modules ad hoc Ansible commands may use, as the API stores it. Reset value: `""`, the built-in list.
- `ansible_job_retention_days` (Number) How many days finished Ansible jobs are kept; `0` keeps them forever. A new organization has `90`. It has no reset value.
- `ansible_run_image_id` (String) The ID of the run image the organization's Ansible jobs run in. Reset value: `""`, the deployment's image.
- `cache_size_limit` (Number) The organization's cache size limit in bytes, `0` or more. Reset value: `0`, the deployment's limit. A limit above the deployment's ceiling needs a platform administrator token.
- `default_terraform_version` (String) The OpenTofu version the organization's workspaces use when neither the workspace nor its project sets one. Reset value: `""`, which clears it back to the installation default.
- `deletion_retention_days` (Number) How many days a deleted workspace, project or organization can be restored before it is purged, from `1` to `365`. Needs the Stackweaver release after 5.192.0. A new organization has `30`. It has no reset value, and a change applies only to later deletes.
- `identity_binding_id` (String) The ID of the identity binding the organization's runs and jobs use. Reset value: `""`, the platform identity.
- `provider_lock_mode` (String) Whether the organization's OpenTofu runs use only the committed `.terraform.lock.hcl`: `readonly` requires it and `update` lets runs change it. A project or workspace can add the requirement and not remove it. Reset value: `inherit`, the mode of the installation.
- `registry_storage_limit` (Number) The organization's private registry storage limit in bytes, `0` or more. Needs the Stackweaver release after 5.192.0. Set `0` to use the installation's default. An organization owner can set a limit up to the installation's default. To set a higher limit as a platform administrator, use `stackweaver_admin_organization_settings`. Set `registry_storage_limit` in only one of the two resources and leave it out of the other.
- `run_timeout` (Number) The run timeout in seconds, from `0` to `86400`, that workspaces and job templates inherit when they and their project set none. Reset value: `0`, the deployment's timeout.
- `tofu_run_image_id` (String) The ID of the run image the organization's OpenTofu runs run in. Reset value: `""`, the deployment's image.

Changing any of these settings needs permission to manage the organization. When Stackweaver refuses
a setting while the organization is created, the apply still creates the organization and reports
the refusal as a warning; the next plan shows the setting as an in-place update.

### Read-Only

- `default_project_id` (String) The ID of the organization's `default` project.
- `id` (String) The name of the organization.

## Import

An organization can be imported by name:

```shell
terraform import stackweaver_organization.example my-org-name
```
