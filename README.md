<!-- Copyright (c) VH & Co BV. SPDX-License-Identifier: MPL-2.0 -->
# Terraform Provider for Stackweaver

[![License MPL-2.0](https://img.shields.io/badge/license-MPL--2.0-blue)](LICENSE)

The official Terraform provider for the [Stackweaver](https://stackweaver.sh) platform - manage
workspaces, projects, teams, variables, runs, agent pools, run tasks, the registry, the runner setup
(identity bindings, pull Secrets, run images, launcher registration tokens), and the full Ansible/AWX
surface (playbooks, inventories, credentials, job templates, schedules, notifications) as code.

It is a standalone provider **derived from** [`hashicorp/terraform-provider-tfe`](https://github.com/hashicorp/terraform-provider-tfe)
and is maintained by VH & Co. See the [fork notice](./FORK-NOTICE.md) for attribution. It is **not** an
official HashiCorp product and is not affiliated with or endorsed by HashiCorp.

## Resource naming

Every TFE-compatible resource is available under a native `stackweaver_*` name **and** a `tfe_*`
alias, so existing Terraform Cloud / Enterprise configurations are a drop-in migration:

```hcl
terraform {
  required_providers {
    stackweaver = {
      source = "registry.terraform.io/vhco-pro/stackweaver"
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

Migrating from `terraform-provider-tfe`? Point the `tfe` provider's `source` at
`registry.terraform.io/vhco-pro/stackweaver` - your `resource "tfe_*"` blocks keep working -
then optionally rename to `stackweaver_*` with `moved {}` blocks.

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

These work with Stackweaver 5.193.0 and later, whose API image is 0.17.274:

- `auto_apply_policy` and `plan_expiry_hours` on `stackweaver_workspace` (`tfe_workspace`) and its data
  source. On an older API, the data source leaves both null, and an omitted configuration on the resource
  plans no change; a configured value is ignored by an older API and shown again on the next plan, and a
  new workspace with a policy other than `all-changes` keeps auto-apply off there.
- changing `project_id` on `stackweaver_workspace` (`tfe_workspace`) moves the workspace in place.
- `target_addrs`, `replace_addrs`, `refresh`, `refresh_only` and `variables` on
  `stackweaver_workspace_run` (and `tfe_workspace_run`). Leaving them out or at their defaults keeps
  working on older APIs; setting any of them against an older API fails with a 422. `variables`
  values are sensitive HCL expressions that are never read back from the API and stay in Terraform
  state, and setting them needs permission to write the workspace's variables.
- the `stackweaver_vcs_connection_scope` resource, and `organization_scoped` and `project_ids` on the
  `stackweaver_vcs_connection` data source. On an older API the data source attributes read as null and
  the resource fails with a clear message.
- `registry_storage_limit` on `stackweaver_organization` and its data source, the
  `stackweaver_admin_organization_settings` resource (which needs a platform administrator token), the
  `stackweaver_registry_storage` and `stackweaver_registry_provider_versions` data sources, and
  `registry_storage_limit`, `registry_max_concurrent_publishes` and
  `registry_max_concurrent_publishes_per_organization` on `stackweaver_platform_settings`. On an older API
  the data source attributes read as null and the new registry routes answer 404.
- `deletion_retention_days` on `stackweaver_organization` and its data source (1 to 365 days; defaults to
  30 on a new organization). On an older API the data source reads it as null, and the resource ignores it
  when omitted.
- the `stackweaver_organization_usage` data source. On an older API reading it fails with a 404.
- `storage_quota` on `stackweaver_admin_organization_settings` and `stackweaver_platform_settings`, and the
  `stackweaver_organization_storage` data source, which need Stackweaver 5.207.0 or newer. An older API refuses
  the quota with a 422, `stackweaver_platform_settings` reads it as null, and the data source fails with a 404.
- the `stackweaver_workspace_preparation` resource, which needs Stackweaver 5.205.0 or newer. On an older API
  reading it fails with a 404.

Stackweaver 5.193.0 needs provider 0.27.0 or later for the `stackweaver_effective_settings` data source
of a job template that has an agent pool. Provider 0.26.1 and earlier fail to read it with a decoding error.

These work with Stackweaver 5.192.0 and later, whose API image is 0.17.273:

- the `stackweaver_vcs_connection` resource for Generic Git connections, and `url`, `public_key`, `verified_at`,
  `capabilities` and `health_status` on its data source. On an older API these attributes read as null. The
  write-only credential needs Terraform or OpenTofu 1.11 or later.
- the `stackweaver_vcs_connection_health` data source, which fails with not found on an older API.
- `provider_lock_mode` on `stackweaver_organization`, `stackweaver_project` and `stackweaver_workspace`,
  `provider_lock_mode_default` on `stackweaver_platform_settings` and `provider_lock` on `stackweaver_run_placement`.
  An older API ignores the mode, and the next plan shows it again.
- a version constraint or `latest` as `terraform_version` of `stackweaver_workspace`.
- `vcs_repo` of `stackweaver_workspace` without `branch`, which follows the repository's default branch, and removing
  `vcs_repo`, which disconnects the repository.

The platform administration and discovery surfaces work with Stackweaver 5.137.1 and later:
`stackweaver_platform_admin`, `stackweaver_platform_admins`, `stackweaver_platform_settings`,
`stackweaver_vcs_connection`, `stackweaver_work_item`, `stackweaver_work_items`,
`stackweaver_run_placement`, the `is_site_admin`, `platform_admin_declared` and
`can_create_organizations` attributes of `stackweaver_current_user`, and the `placement` attribute
of `stackweaver_ansible_job`. `stackweaver_platform_admin` and `stackweaver_platform_admins` also
need a user token minted with the platform administrator checkbox.

The runner surfaces work with Stackweaver 5.142.1 and later, whose API image is 0.17.150:
`stackweaver_identity_binding`, `stackweaver_pull_secret` and `stackweaver_run_image` with their
data sources, `stackweaver_hosted_capacity`, `stackweaver_effective_settings`, the
`stackweaver_agent_pool_jit_token` ephemeral resource, and the native settings and queue depth of
`stackweaver_agent_pool`. From that release the server applies the same agent pool rules to
`stackweaver_agent_pool_allowed_workspaces`, `stackweaver_agent_pool_allowed_projects`,
`stackweaver_agent_pool_excluded_workspaces` and the pool assignment of `stackweaver_workspace`,
which the provider relies on.

The Ansible run settings work with Stackweaver 5.143.0 and later, whose API image is 0.17.153:
`run_image_id` and `identity_binding_id` on `stackweaver_ansible_job_template` and
`stackweaver_ansible_inventory_source`, `sync_timeout` on `stackweaver_ansible_inventory_source`,
`identity_binding_id` on `stackweaver_ansible_inventory`, `registry` credentials, the typed launch
values and tracking attributes of `stackweaver_ansible_schedule` and its `inventory_sync` type, and
the busy retry and changed-only updates of `stackweaver_ansible_host` and `stackweaver_ansible_group`.
That release carries inventory sync schedules and orders host and group edits against inventory syncs:
keeping another writer's unsent fields on a host or group update needs Stackweaver 5.143.0 or later,
because an older API still reads and rewrites the whole row, so a concurrent change to an unsent field
can be lost.

The playbook snapshot commit attributes work with Stackweaver 5.150.0 and later, whose API image is
0.17.157: `cached_commit_subject`, `cached_commit_author` and `snapshot_current` on
`stackweaver_ansible_playbook`, and `source_commit` on `stackweaver_ansible_job`. Against an older
API they read as empty and false.

The column-scoped Ansible updates work with Stackweaver 5.152.0 and later, whose API image is
0.17.159: `enabled` on `stackweaver_ansible_schedule`, which a disabled create needs (against an
older API the provider stops a create with `enabled = false` before anything is written), and
`sync_schedulable` on `stackweaver_ansible_inventory` and its data source, which reads as null on an
older API. The changed-only updates of `stackweaver_ansible_schedule`,
`stackweaver_ansible_job_template`, `stackweaver_ansible_inventory`,
`stackweaver_ansible_inventory_source`, `stackweaver_ansible_playbook`,
`stackweaver_ansible_job_template_variable` and `stackweaver_ansible_notification_template` rely on
that release writing only the attributes it receives.

Custom Ansible credential types work with Stackweaver 5.191.0 and later, whose API image is 0.17.272:
`stackweaver_ansible_credential_type` with its data source, and `credential_type_id`, `inputs`,
`secret_inputs` and `secret_inputs_version` on `stackweaver_ansible_credential`. `secret_inputs` is
write-only and needs Terraform or OpenTofu 1.11 or later.

The inventory project works with Stackweaver 5.152.7 and later, whose API image is 0.17.164:
`project_id` on `stackweaver_ansible_inventory` and its data source is read from the inventory, so
importing an inventory plans no change when the configuration names its project or leaves
`project_id` out. Against an older API the resource keeps the `project_id` it has, an import leaves
it empty, and a configured project then plans a replacement.

`stackweaver_git_credential` and its data source need the Stackweaver release that adds private Git
module credentials, which serves the `/git-credentials` routes. Against an older API every
operation on them fails with a 404.

`stackweaver_ssh_key` (and `tfe_ssh_key`), its data source and a workspace's `ssh_key_id` need the same
release, which serves TFE's `ssh-keys` routes. The key must be a private key without a passphrase;
Stackweaver refuses any other value.

These work with Stackweaver 5.187.0 and later, whose API image is 0.17.268:

- `require_refresh` on `stackweaver_ansible_inventory`.
- `waiting_for` on `stackweaver_ansible_job`, which reads as an empty list on an older API.
- `timeout_seconds`, `timeout_level`, `timed_out` and `timeout_phase` on `stackweaver_ansible_job`, which
  read as null on an older API.
- `check_mode` on `stackweaver_ansible_job`, which reads as `false` on an older API, also for a check job.

These work with Stackweaver 5.188.0 and later, whose API image is 0.17.269: `credential_id` on
`stackweaver_ansible_inventory`, a `stackweaver_ansible_host` without a `port`, and the read-only
`last_skipped_at` and `last_skip_reason` on `stackweaver_ansible_schedule`, for a schedule of a workflow.

These work with Stackweaver 5.189.0 and later, whose API image is 0.17.270:

- `misfire_grace` on `stackweaver_ansible_schedule`. On an older API it reads as null, and an apply that sets
  it fails before it changes anything. From that release `last_skipped_at` and `last_skip_reason` cover
  every schedule type.
- `launch_type` and `workflow_job_id` on `stackweaver_ansible_job`, which read as null on an older API.

These work with Stackweaver 5.190.0 and later, whose API image is 0.17.271:

- `artifacts`, `artifacts_hidden` and `artifacts_dropped` on `stackweaver_ansible_job`, which read as null on
  an older API.
- `received_artifact_names`, `withheld_artifact_names` and `omitted_artifact_count` on the steps of the
  `stackweaver_ansible_workflow_job` data source, which read as null on an older API.
- `callback_address` on `stackweaver_ansible_job`, which reads as null on an older API.
- `ask_source_mode_on_launch` on `stackweaver_ansible_job_template`, which reads as null on an older API. An
  apply that sets it fails there.

`ingress_submodules` on `stackweaver_workspace` is sent, stored and read back on every release. What Stackweaver
does with it is in the Stackweaver documentation.

The Schedules redesign works with Stackweaver 5.157.0 and later, whose API image is 0.17.173:
`start_date_time` and `end_date_time` on `stackweaver_ansible_schedule` change and clear in place
instead of replacing the schedule, and `workflow_id` is read back, so a workflow schedule can be
imported. Against an older API a date change after create leaves the stored date, the next plan shows
the difference again, and a workflow schedule cannot be imported. `stackweaver_ansible_inventory_source`
no longer has `sync_schedule`, which never started a sync: remove it from your configuration and
sync the source with a `stackweaver_ansible_schedule` of `type = "inventory_source"`.

`enabled_var` and `enabled_value` on `stackweaver_ansible_inventory_source` need Stackweaver
5.185.0 or later, whose API image is 0.17.267. An older API ignores them, and an apply that sets them
fails because the answer lacks the value.

The subscription of an Azure identity binding, the image collections of a project and the vault ID of an
Ansible credential need Stackweaver 5.184.0 or later, whose API image is 0.17.266: `azure_subscription_id`
on `stackweaver_identity_binding` and its data source, `ansible_image_collections` on `stackweaver_project`,
and `vault_id` on `stackweaver_ansible_credential`.

### Temporary API errors

This applies to the resources and data sources that only Stackweaver has. It also applies to the
Stackweaver settings of `stackweaver_organization`, `stackweaver_project`, `stackweaver_workspace` and
`stackweaver_agent_pool`, and of the same four under their `tfe_*` names.

The provider sends a request again when Stackweaver answers 429 or reports that an inventory is busy, and
a read when Stackweaver or a gateway in front of it answers 502, 503 or 504. It makes at most six
attempts, 1, 2, 4, 8 and 16 seconds apart, or further apart when a `Retry-After` header asks for it, up to
a minute, and then reports the error. A create, an update or a delete that met a 502, 503 or 504 is not
sent again, because it may have been applied.

The provider treats a 404 as "this object is gone" only when it carries an error document with a title or a
detail, as Stackweaver sends. Any other 404, such as a gateway's error page, is reported as an error and the
object stays in state. Resources that also have a `tfe_*` name differ:
apart from the settings above, HashiCorp's client reads them, and any 404 counts as gone there.

### Upgrading from 0.6.x and earlier: settings set outside Terraform

`stackweaver_ansible_job_template` and `stackweaver_ansible_inventory_source` gain `run_image_id` and
`identity_binding_id`, `stackweaver_ansible_inventory_source` gains `sync_timeout`, and
`stackweaver_ansible_inventory` gains `identity_binding_id`. Leaving one of these out of the
configuration means the provider resets it: an unset selection inherits, and `sync_timeout` returns
to 0. If you already set any of them through the Stackweaver UI or API, add the same values to your
configuration before your first apply with the new provider; the first plan then shows no change for
them. Read the values from the plan, which shows each one being cleared, or from the UI.

A job template's `retention_days` left out of the configuration is never sent, so an upgrade with an
unchanged configuration does not change the value Stackweaver holds. Stackweaver can still write back
a retention it read before another writer changed it, when an unrelated edit of the template is saved
at the same time ([michielvha/stackweaver#1330](https://github.com/michielvha/stackweaver/issues/1330)). `0` keeps jobs forever, and `-1` removes
the override so the template inherits the organization's retention, which can delete old jobs. An
earlier provider could store another negative value, which keeps jobs forever; the new provider
refuses it, so set `0` to keep that history. A template an earlier provider created with `-1` also
keeps jobs forever, and with `-1` still configured the plan shows no change. Set `0` to keep that
history. To inherit, apply `0` first and then `-1`.

### Upgrading from 0.6.x and earlier: schedule launch values

`stackweaver_ansible_schedule` takes its launch values as the `extra_vars`, `limit`, `tags` and
`skip_tags` arguments and has no `config` argument. Before you plan with the new provider, replace
`config = jsonencode({...})` with those arguments. On the first plan, the provider automatically
upgrades stored schedule state only when `config` is in the supported shape: empty (absent, blank, the
JSON literal `null` or `{}`) or a JSON object containing only `extra_vars` (an object), `limit` (a
string), `tags` (a string) and `skip_tags` (a string), moving those values into the new attributes so
the plan shows no change once your configuration matches. Each `extra_vars` value keeps the JSON type the stored `config` held: a number stays a number,
an object an object. An integer larger than 9007199254740992 that an earlier provider or Stackweaver
stored as a JSON number may have been rounded, for example 9007199254740993 stored as
9007199254740992. The next refresh reads the number Stackweaver stores. To keep it, write it as
Stackweaver stores it (`big = 9007199254740992`), and the plan shows no change. Writing the original
digits as a quoted string (`big = "9007199254740993"`) replaces the stored number with that exact
string, which the first plan shows as an in-place update. Apart from those supported shapes, a stored
`config` that is not JSON or not a JSON object, holds any other key, has an `extra_vars` that is not
an object, or has a `limit`, `tags` or `skip_tags` that is not a string fails the state upgrade with
an error naming the schedule. Changing the configuration does not get past this error; remove the
schedule from Terraform state (`terraform state rm <resource_address>`) and import it again
(`terraform import <resource_address> <id>`). A schedule of another type than `job_template` whose stored `config` still holds launch values, which
an older Stackweaver accepted, upgrades with those values in state; because only a `job_template`
schedule takes launch values, leave them out of the configuration, and the first apply clears them in
place (the schedule keeps its id). Stackweaver does not run such a schedule until they are cleared. A schedule of another type whose stored `config` is empty needs no update. A 0.6.x or earlier provider cannot read the upgraded state, so keep
the newer provider once you have applied with it.

A schedule that an older Stackweaver stored with other `config` keys than the four launch values, or
with one of them of the wrong type, for example one you import, keeps them on the server, and
Stackweaver refuses to launch it until they are fixed. Each refresh and import warns, reporting
unsupported keys without printing their names and naming any mistyped launch fields, and an apply
that changes a launch value is refused before any write rather than drop or overwrite them; a plan
that would replace the schedule fails for the same reason. Remove or correct
them in Stackweaver, then apply again. The provider cannot tell `terraform apply -replace` or
`terraform destroy` from an intended destroy, so before you force either on such a schedule, save its
stored config (`GET /api/v2/ansible/schedules/<id>`).

### Upgrading from 0.7.x and earlier: Ansible variables keep their type

`variables` on `stackweaver_ansible_inventory`, `stackweaver_ansible_host` and
`stackweaver_ansible_group`, and `extra_vars` on `stackweaver_ansible_job_template` and
`stackweaver_ansible_schedule`, take values of any JSON type. `retries = 3` is stored as the number 3,
`roles = ["web", "db"]` as a list and `tls = { enabled = true }` as an object. Before this release,
`variables` and the job template's `extra_vars` sent every value as a string, so `retries = 3` became
`"3"`, and so did the schedule's `extra_vars` from 0.7.0; a 0.6.x schedule used `config` instead, as the
section above describes.

Configurations written for 0.7.x keep their syntax. The provider upgrades existing state on the first plan, keeping each
stored value as the string it is, and the refresh that follows reads the type Stackweaver holds. The
first plan then shows:

- An in-place update of each object whose configuration writes a value as a number, boolean, list or
  object where Stackweaver holds a string, such as `retries = 3` where it holds `"3"`. The update sends
  the object's whole set of variables. After that apply, playbooks see the number. A playbook that
  compared such a value with a string needs updating.
- An in-place update of each object whose configuration writes a value as a string where Stackweaver
  holds a number another client stored, such as `retries = "3"` where it holds `3`. Write the number to
  keep it.
- An in-place update that resends the same values of each object whose configuration builds them as a
  typed map, such as a variable or module input of type `map(string)` or `tomap(...)`. The plan after
  that apply is empty.

Stackweaver stores numbers as 64-bit floating point, so it cannot hold every integer above
9007199254740992 or every long decimal exactly. A configuration that writes such a number fails at
plan or, when the number is only known during apply, at apply before the request that would send it; in a
destroy-first replacement Terraform may already have deleted the old object by then. The old string map stored it as a string, so keep that string by quoting a literal
(`big = "9007199254740993"`) or wrapping an expression in `tostring(...)` (`big = tostring(var.big)`).

On a host of a VCS inventory, Stackweaver refuses a change of a variable's type, because the
repository file owns the value. Write each variable with the file's type: `retries = 3` when the file
holds `retries: 3`, and `retries = "3"` when it holds `retries: "3"`.

A 0.7.x or earlier provider cannot read the upgraded state. To keep a way back, save your state before
the first apply with the new provider, for example with `terraform state pull > before-upgrade.tfstate`.

### Upgrading from 0.10.x and earlier: arguments left out of the configuration

Removing an optional argument used to change nothing: the plan was empty and Stackweaver kept the old
value. The argument now returns to its documented default on `stackweaver_ansible_playbook`,
`stackweaver_ansible_inventory`, `stackweaver_ansible_inventory_source`,
`stackweaver_ansible_job_template`, `stackweaver_ansible_job_template_variable` and
`stackweaver_ansible_notification_template`. A removed `agent_pool_id` takes a job template off its pool,
and a removed notification `secret` is deleted.

Read the first plan after the upgrade. It shows every argument your configuration leaves out whose stored
value differs from the default, because someone set it in the Stackweaver UI or because you removed it
earlier. Add the ones you want to keep to the configuration before you apply. An earlier provider could
also blank a playbook's `vcs_branch` and `playbook_path`, and a source's `hostname_var`, during an
unrelated edit; the plan shows those returning to their defaults.

Some arguments still keep their value when left out: every argument of `stackweaver_ansible_host` and
`stackweaver_ansible_group`, which inventory syncs write too (except a host's `port` from 0.22.0), `sensitive` and `description` on a job
template variable, `retention_days` on a job template, `vcs_connection_id` on an inventory, `vcs_branch`
on a playbook and an inventory from 0.17.0, `hostname_var` on an inventory source from 0.21.0, and
`description` on a schedule. Set them explicitly to change them.

From 0.11.2 through 0.26.1, omitted `group_by_*` arguments and `instance_filters` on an inventory
source return to their defaults. From 0.27.0, existing sources keep their stored values when those
arguments are omitted.

### Upgrading from 0.10.x and earlier: a failed Ansible job fails the apply

`stackweaver_ansible_job` used to report success whatever the job's outcome. With `wait_for_completion`,
the default, a job that ends `failed`, `canceled` or `error` now fails the apply, and the next apply launches
it again. Set `wait_for_completion = false` where the outcome must not matter. A job that retention removed
from Stackweaver no longer plans a new launch, unless Terraform had already marked it for replacement.

### Upgrading from 0.11.x and earlier: Ansible credential values set outside Terraform

`stackweaver_ansible_credential` resets `description`, `username`, `azure_tenant_id`,
`azure_client_id`, `ssh_port` and `ssh_become_user` when the configuration omits them: `ssh_port` to
`22`, `ssh_become_user` to `root` and the others to an empty value. Earlier versions kept the stored
value and showed no difference in the plan. The new `azure_subscription_id` argument behaves the same way.

1. Upgrade the provider, then run a plan. Do not apply it yet. A plan with the earlier version does not
   show these resets.
2. Check every `stackweaver_ansible_credential` change in the plan for these arguments.
3. Add each value you want to keep to the configuration, and plan again until it shows no reset you do
   not want.

Applying a reset of `username`, `ssh_port` or `ssh_become_user` can stop jobs from connecting to their
hosts.

`azure_subscription_id` needs a Stackweaver release whose credential API has the
`azure-subscription-id` attribute. An older API ignores it, so leave it unset there.

### Upgrading from 0.14.x and earlier: hidden callback key and channel config

`host_config_key` on `stackweaver_ansible_job_template` and `config` on
`stackweaver_ansible_notification_template` are sensitive, so plans no longer print them. An output that
uses one of them needs `sensitive = true`. Terraform still keeps both values in its state.

### Upgrading from 0.15.x and earlier: credentials for the whole organization

An Ansible credential serves one project or, with `organization_wide = true` on `stackweaver_ansible_credential`,
every project of the organization. This needs a Stackweaver version that has organization-wide credentials. The
provider now reads the project back, so a credential that was moved outside Terraform shows in the plan.

The Stackweaver upgrade makes some existing credentials organization-wide: those of the `default` project, and
those that a job template or inventory source of another project uses. If your configuration sets `project_id`
on one of them, the next plan moves it back to that project, and the other projects can then no longer use it.
To keep it organization-wide, replace `project_id` with `organization_wide = true`. A configuration that sets
neither plans no change.

Newer Stackweaver versions refuse to delete a project that still has Ansible credentials. Let `project_id`
refer to the project resource instead of writing the ID out, so that a destroy removes the credential first.

### Upgrading from 0.16.x and earlier: the branch of a playbook or inventory

An omitted `vcs_branch` on `stackweaver_ansible_playbook` and `stackweaver_ansible_inventory` is now chosen by
Stackweaver, which stores the repository's default branch. Earlier providers sent `main`. Existing objects keep
the branch they have and plan no change. If a configuration leaves the branch out and needs `main` in a
repository with another default branch, set `vcs_branch = "main"`. A Stackweaver version that does not read the
default branch yet stores `main`, as before.

### Upgrading from 0.20.x and earlier: the address of an inventory source

An omitted `hostname_var` on `stackweaver_ansible_inventory_source` is now chosen by Stackweaver, which
stores `auto` for a new AWS, Azure or GCP source. Earlier providers from 0.11.0 sent `public_ip`, and planned
to change a source that had another address. Existing sources keep the address they have and plan no change.
Set `hostname_var = "public_ip"` on a new source whose hosts you reach at their public address.

### Upgrading Stackweaver to 5.191.0: API keys with Admin

If the provider signs in with an organization or team-scoped API key, check the key's permission before you
upgrade Stackweaver to 5.191.0. From that release a key needs Admin to change the organization, its members,
teams and tokens, Git credentials, SSH keys, cloud identities and agent pools. An apply with a Write key fails
with a 403 on those resources. The permission of a key cannot be edited, so create an Admin key and delete the
old one. The provider's documentation
[lists the resources](https://registry.terraform.io/providers/vhco-pro/stackweaver/latest/docs#organization-api-key-with-admin).

### Upgrading from 0.23.x and earlier: the source of a VCS inventory

If you manage VCS inventories, provider 0.24.0 and Stackweaver 5.190.0, whose API image is 0.17.271, need each
other, because the API has new names for an inventory's repository, branch, path and connection. Upgrade both
together, Stackweaver first, and do not plan or apply in between. With an earlier provider and the new
Stackweaver, a write of a VCS inventory fails with `422 Unprocessable Entity`, and a plan shows its repository as
unset. Providers 0.9.x and earlier also fail that way when they change an inventory of any other type. With this
provider and an earlier Stackweaver, a plan stops at an existing VCS inventory, and an apply that creates one
fails after Stackweaver stored it without its repository. The arguments in your configuration keep their names.

### Upgrading from 0.21.x and earlier: the port of a host and the credential of a VCS inventory

`port` on `stackweaver_ansible_host` has no default. Left out, the host names no port, and jobs use the port
of the machine credential, of `ansible.cfg` or Ansible's default. Set `port = 22` on a host that must use 22
beside a credential with another port. Upgrade Stackweaver to 5.188.0 first: an earlier one gives every host a
port, and an apply that leaves `port` out fails there.

Providers 0.6.x and earlier send port 0 with every update of a host that leaves `port` out, which Stackweaver
5.188.0 refuses with a 422. Upgrade the provider, or set `port` on those hosts.

If you gave a VCS inventory a credential in Stackweaver, add `credential_id` to its configuration before your
first apply. Left out, the credential is removed.

### Upgrading from 0.17.x and earlier: update on launch of a VCS inventory

`stackweaver_ansible_inventory` has `update_on_launch` and `update_cache_timeout`. Left out, they are `false` and
`0`. If you turned update on launch on in Stackweaver, add both to the configuration before the first apply; the
first plan shows the reset otherwise.

### Upgrading from 0.17.x and earlier: connection settings of an Ansible credential

`ssh_become_user` and `ssh_port` on `stackweaver_ansible_credential` have no default any more. Left out, a new
credential has no become user and no port, where earlier versions sent `root` and `22`. No job changes by
this, because Stackweaver did not use the two values. A credential that exists plans no change once
Stackweaver is upgraded, which clears a stored `root` and `22`. If your configuration names `root` or `22`, the
next plan sets it again.

This version needs a Stackweaver version whose credentials have connection settings, and that Stackweaver
version needs this provider: earlier providers send `root` and `22` for every credential type, which it
refuses for any type but `ssh` and `machine-ssh`. Upgrade both together, Stackweaver first, and do not
apply in between. If your configuration names either argument on a credential of another type, remove it: the
plan now refuses it.

Removing `become_password` from the configuration now removes the stored password, where earlier versions
left it in place.

`ssh_passphrase` is write-only, which needs Terraform or OpenTofu 1.11 or later. The upgrade takes it out of the
state; earlier state files and their backups still hold it. Add `ssh_passphrase_version` and raise it when you
change the passphrase without a new key.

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
(`~/.terraformrc` `dev_overrides` pointing at the built binary; see the Registry docs). CI runs build + unit;
full acceptance is driven locally because it needs a running stack.

Run the release and Registry validator tests with Python 3 and Git. From an
active Python virtual environment, run these commands.

```sh
python -m pip install --require-hashes -r scripts/requirements.txt
python -m unittest discover -s scripts -v
```

## Releases

Releases follow the shared vhco delivery standard
([tag-driven Go releases](https://github.com/vhco-pro/docs/blob/main/knowledge/tag-driven-go-releases.md)),
in the same arrangement as
[terraform-provider-garage](https://github.com/vhco-pro/terraform-provider-garage):

1. CI (`.github/workflows/ci.yml`) runs the shared go-ci-action and the build and unit
   jobs on pushes that match its path filters. The GoReleaser snapshot runs on those
   pushes to `main`, on manual runs, and on topic branches with changes to release
   inputs. A failed snapshot or artifact check blocks the version job.
2. When the checks pass on `main`, [version-workflow](https://github.com/vhco-pro/version-workflow)
   computes the next version with GitVersion's bundled configuration from the Conventional
   Commit subjects (`feat` is minor; `fix`, `chore`, `perf`, `refactor` and `revert` are patch) and
   pushes the exact `vX.Y.Z` tag. A branch whose open PR carries the `release:preview` label
   gets a prerelease tag instead; every other branch only computes the version.
3. The tag push starts `.github/workflows/release.yml`, which calls
   [go-release-workflow](https://github.com/vhco-pro/go-release-workflow): it checks the tagged
   source again, then GoReleaser builds, signs the SHA256SUMS and publishes the GitHub release
   the Terraform Registry ingests.

The repository needs the `RELEASE_APP_CLIENT_ID` variable and `RELEASE_APP_PRIVATE_KEY` secret
of the `vhco-release-bot` App, and the `GPG_PRIVATE_KEY` secret holding the signing key below.

### Verify a release

Each release publishes `terraform-provider-stackweaver_<version>_SHA256SUMS` and its detached
signature `terraform-provider-stackweaver_<version>_SHA256SUMS.sig`, made with the VHCO Pro release
signing key registered for the `vhco-pro` Terraform Registry namespace. The public key is
[`release-signing-key.asc`](release-signing-key.asc), and its primary fingerprint is:

```text
9A5CD8F7CF9617B1C57F359ED61B8A7F2C06BAB6
```

```sh
gpg --import release-signing-key.asc
gpg --fingerprint release@vhco.pro
gpg --verify terraform-provider-stackweaver_<version>_SHA256SUMS.sig terraform-provider-stackweaver_<version>_SHA256SUMS
shasum -a 256 --check --ignore-missing terraform-provider-stackweaver_<version>_SHA256SUMS
```
