---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_job_template"
subcategory: "Ansible"
description: |-
  Manages Ansible job templates.
---

# stackweaver_ansible_job_template

Native Stackweaver resource - there is no `terraform-provider-tfe` equivalent.

Provides an Ansible job template: the central, AWX-style reusable run configuration.
A job template binds a playbook, an inventory, and (optionally) a credential together
with the execution knobs (verbosity, forks, tags, become, diff, timeout, concurrency,
slicing) and the launch triggers (schedule, callbacks, webhook) that a launched job
inherits.

Jobs are created *from* a template by a separate launch action; that launch is not part
of this resource's lifecycle.

Related resources:

* Scope variables to a template with [`stackweaver_ansible_job_template_variable`](stackweaver_ansible_job_template_variable.html).
* Attach additional credentials (AWX one-credential-per-type) with [`stackweaver_ansible_job_template_credential`](stackweaver_ansible_job_template_credential.html). The `credential_id` argument below only tracks the single legacy machine credential.

## Example Usage

Basic usage:

```hcl
resource "stackweaver_ansible_job_template" "deploy" {
  organization = "my-org-name"
  name         = "deploy-web"
  playbook_id  = stackweaver_ansible_playbook.site.id
  inventory_id = stackweaver_ansible_inventory.production.id
}
```

With execution knobs and a credential:

```hcl
resource "stackweaver_ansible_job_template" "deploy" {
  organization   = "my-org-name"
  name           = "deploy-web"
  description     = "Deploy the web tier"
  playbook_id    = stackweaver_ansible_playbook.site.id
  inventory_id   = stackweaver_ansible_inventory.production.id
  credential_id  = stackweaver_ansible_credential.ssh.id

  limit          = "web"
  tags           = "deploy"
  verbosity      = 1
  forks          = 10
  become_enabled = true
  diff_mode      = true
  timeout_seconds = 3600

  extra_vars = {
    app_version = "1.2.3"
    replicas    = 3
    regions     = ["eu-west-1", "eu-central-1"]
    feature     = { name = "checkout", enabled = true }
  }
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization. Changing this forces a new job template.
* `name` - (Required) Name of the job template, unique within the project.
* `playbook_id` - (Required) ID of the playbook to run.
* `inventory_id` - (Required) ID of the inventory to run against.
* `project_id` - (Optional) ID of the owning project. Defaults to the organization's first project when omitted. Changing this forces a new job template.
* `credential_id` - (Optional) ID of the legacy single machine credential. Multi-credential attachment is managed by [`stackweaver_ansible_job_template_credential`](stackweaver_ansible_job_template_credential.html).
* `agent_pool_id` - (Optional) ID of the agent pool to run on. Must belong to the same organization. Removing it takes the template off the pool.
* `run_image_id` - (Optional) ID of an Ansible run image of the organization that this template's jobs
  run in. Leave it unset to inherit the run image of the project, organization or deployment; removing it
  returns the template to inheriting. Another organization's image or an OpenTofu image is refused by the
  API. Setting it to `""` fails at plan, or at apply before any request when a value is only known then; remove the argument to inherit.
* `identity_binding_id` - (Optional) ID of the identity binding this template's jobs run as. The agent
  pool the template runs on must offer it, or the API refuses it. Leave it unset to inherit the binding of
  the project, organization or deployment; removing it returns the template to inheriting. Setting it to `""` fails at plan, or at apply before any request when a value is only known then; remove the argument to inherit.
* `description` - (Optional) Human-readable description of the job template.
* `extra_vars` - (Optional) Object of extra variables passed to the playbook run. Defaults to an empty
  object. Each value keeps its JSON type: a string,
  number, boolean, null, list or object. Stackweaver stores numbers as 64-bit floating point, so a number must come back from it unchanged: `3` and `0.1` do, while some integers above 9007199254740992, such as `9007199254740993`, and decimals with more significant digits than a 64-bit float keeps do not; write such a value as a quoted string. A configuration that sets such a number fails at plan or, when the number is only known during apply, at apply before the request that would send it; in a destroy-first replacement Terraform may already have deleted the old object by then.
* `limit` - (Optional) Host pattern limit (`--limit`).
* `tags` - (Optional) Only run plays and tasks tagged with these values (`--tags`).
* `skip_tags` - (Optional) Skip plays and tasks tagged with these values (`--skip-tags`).
* `verbosity` - (Optional) Ansible verbosity level, 0-4. Defaults to `0`.
* `forks` - (Optional) Number of parallel forks. Defaults to `5`. With `0`, Stackweaver 5.191.0 and later
  sets no number, so the applicable `ansible.cfg` or Ansible's own default of 5 decides.
* `become_enabled` - (Optional) Enable privilege escalation (become / sudo). Defaults to `false`.
* `diff_mode` - (Optional) Run in diff mode (`--diff`). Defaults to `false`.
* `job_type` - (Optional) How the template's jobs run: `run`, or `check` for a dry run (`--check`) that changes no host. Defaults to `run`.
* `ask_job_type_on_launch` - (Optional) Whether a launch may choose a job type other than `job_type`. Without it, a launch that asks for another job type is refused. Defaults to `false`.
* `ask_diff_mode_on_launch` - (Optional) Whether a launch may choose a diff mode other than `diff_mode`. Without it, a launch that asks for another diff mode is refused. Defaults to `false`.
* `ask_variables_on_launch` - (Optional) Whether a launch, schedule or workflow node may set extra variables. Without it, a value that differs from `extra_vars` is refused. Left out, it keeps the value Stackweaver holds; a new template starts with it off.
* `ask_limit_on_launch` - (Optional) Whether a launch, schedule or workflow node may set its own limit. Without it, a value that differs from `limit` is refused. Left out, it keeps the value Stackweaver holds; a new template starts with it off.
* `ask_tags_on_launch` - (Optional) Whether a launch, schedule or workflow node may set its own tags. Without it, a value that differs from `tags` is refused. Left out, it keeps the value Stackweaver holds; a new template starts with it off.
* `ask_skip_tags_on_launch` - (Optional) Whether a launch, schedule or workflow node may set its own skip tags. Without it, a value that differs from `skip_tags` is refused. Left out, it keeps the value Stackweaver holds; a new template starts with it off.
* `ask_source_mode_on_launch` - (Optional) Whether a launch may choose another playbook source, cached or fresh, for its one job than the playbook's own. Without it, a launch that asks for another source is refused. Schedules and workflow nodes always use the playbook's own. Left out, it keeps the value Stackweaver holds; a new template starts with it off. On a Stackweaver that does not support it, it reads as null and setting it fails.
* `enabled` - (Optional) Whether the template is enabled. Defaults to `true`.
* `timeout_seconds` - (Optional) Time limit of the template's jobs in seconds. `0` uses the project's,
  the organization's or the installation's limit; there is no unlimited. Defaults to `0`.
* `allow_simultaneous` - (Optional) Allow simultaneous runs of this template (AWX concurrent-run semantics). Defaults to `false`.
* `retention_days` - (Optional) Per-template job retention override in days. `0` keeps jobs forever.
  `-1` removes the override so the template inherits the organization setting, which can delete old
  jobs. Left out, the provider never sends it, so the provider does not change the value Stackweaver
  holds. Stackweaver can still write back a retention it read before another writer changed it, when
  an unrelated edit is saved at the same time
  ([michielvha/stackweaver#1330](https://github.com/michielvha/stackweaver/issues/1330)). Other negative values are refused.
  A template an earlier provider created with `-1` keeps jobs forever while `-1` stays configured;
  set `0` to keep that history, or apply `0` and then `-1` to inherit.
* `job_slice_count` - (Optional) Number of job slices. Defaults to `1`; a value greater than `1` slices the launch.
* `schedule_enabled` - (Optional) Whether the template's schedule is enabled. Defaults to `false`.
* `schedule_cron` - (Optional) Cron expression for the template's schedule.
* `allow_callbacks` - (Optional) Enable provisioning callbacks. This argument is update-only: it is not accepted on create and is applied by a follow-up update.
* `launch_on_webhook` - (Optional) Launch on webhook. This argument is update-only: it is not accepted on create and is applied by a follow-up update.

`run_image_id` and `identity_binding_id` read back as the template's own setting, not the inherited one.
A value set outside Terraform shows as a change in the next plan.

A new template lets a launch change none of its extra variables, limit, tags or skip tags. Set the
matching `ask_*_on_launch` argument for each value that a `stackweaver_ansible_job`, a
`stackweaver_ansible_schedule`, a workflow node or a person sets. A template that Terraform replaces is a
new one, so configure the flags you need instead of relying on the value Stackweaver holds. These
arguments need a Stackweaver release with launch prompts.

An update sends only the arguments whose value changed, so a value set in Stackweaver after the plan,
for another argument, is kept; the next plan shows it as a change.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The job template ID.
* `host_config_key` - (Sensitive) Host config key for provisioning callbacks. Whoever has it can launch the
  template through its callback address. To replace it, apply `allow_callbacks = false` and then `true`.
  Older Stackweaver releases give the same key back.
* `created_at` - Timestamp when the job template was created.
* `updated_at` - Timestamp when the job template was last updated.

## Upgrading from provider 0.6.x and earlier

Earlier providers had no `run_image_id` and `identity_binding_id`. If you set any of them through the Stackweaver UI or API, add the
same values to the configuration before your first apply with this provider: left out, they are
reset. The first plan shows each one that would be cleared.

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


Ansible job templates can be imported; use the job template ID as the import ID. For example:

```shell
terraform import stackweaver_ansible_job_template.deploy 5e7f8a90-1b2c-3d4e-5f60-7a8b9c0d1e2f
```
