---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_ansible_config"
subcategory: "Ansible"
description: |-
  Manages the ansible.cfg content for a scope.
---

# stackweaver_ansible_config

Manages the raw `ansible.cfg` content for a scope. This is a native Stackweaver resource with no
`terraform-provider-tfe` equivalent.

There is exactly **one config per scope entity** (a singleton): a single row keyed by exactly one of
organization or project. A project's config replaces its organization's.

A repository with its own `ansible.cfg` uses that file for its plays. This config applies to the
plays of repositories without one, and to Run Command. Its Galaxy servers are available to every
job's dependency install and are not part of a play's configuration, so a play cannot read their
credentials.

The `[galaxy_server.<name>]` sections have a strict form. Each server needs a `url`, each option is
set once on one line, and a `token`, `password` or `client_secret` has at least eight characters. An
apply of a config that breaks one of these rules fails with the section, the line and the rule.

The config is upserted via PUT: the first apply creates the row and subsequent applies update it in
place. Exactly one of `organization` or `project_id` must be set, and the scope selector is immutable
- changing it targets a different singleton and forces a new resource.

Workspace scope is not manageable through this resource. The API echoes `workspace_id` in its
response, but exposes no workspace route to set it, so `workspace_id` and `scope` are read-only here
and the resource covers organization and project scopes only.

## Example Usage

A project-scoped `ansible.cfg` using a heredoc, for the repositories of the project that have none:

```hcl
resource "stackweaver_ansible_config" "project" {
  project_id = "b7d2f1a4-3c8e-4d6b-9a1f-5e2c8d4b7a3f"

  config_content = <<-EOT
    [defaults]
    host_key_checking = False
    forks             = 25
    stdout_callback   = yaml
  EOT
}
```

An organization-scoped config:

```hcl
resource "stackweaver_ansible_config" "org" {
  organization = "my-org-name"

  config_content = <<-EOT
    [defaults]
    host_key_checking = False
  EOT
}
```

## Argument Reference

The following arguments are supported:

* `config_content` - (Required) The raw `ansible.cfg` content. Updated in place via the same PUT
  upsert.
* `organization` - (Optional) Name of the organization for an org-scoped config. Exactly one of
  `organization` or `project_id` must be set. Changing it forces a new config.
* `project_id` - (Optional) ID of the project for a project-scoped config. Exactly one of
  `organization` or `project_id` must be set. Changing it forces a new config.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The config ID.
* `scope` - Server-returned scope of the config: `organization`, `project`, or `workspace`.
* `workspace_id` - Workspace ID when the config is workspace-scoped. Computed only - there is no
  workspace route to set it via this resource.
* `created_at` - Timestamp when the config was created.
* `updated_at` - Timestamp when the config was last updated.

## Import

Ansible configs can be imported using their ID. For example:

```shell
terraform import stackweaver_ansible_config.project 1a2b3c4d-5e6f-4a7b-8c9d-0e1f2a3b4c5d
```
