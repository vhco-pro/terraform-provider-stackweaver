---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_project"
description: |-
  Manages projects.
---

# stackweaver_project

Provides a project resource.

## Example Usage

Basic usage:

```hcl
resource "stackweaver_organization" "test-organization" {
  name  = "my-org-name"
  email = "admin@company.com"
}

resource "stackweaver_project" "test" {
  organization = stackweaver_organization.test-organization.name
  name = "projectname"
}
```

With tags:

```hcl
resource "stackweaver_organization" "test-organization" {
  name  = "my-org-name"
  email = "admin@company.com"
}

resource "stackweaver_project" "test" {
  organization = stackweaver_organization.test-organization.name
  name         = "projectname"
  tags         = {
    cost_center = "infrastructure"
    team        = "platform"
  }
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the project.
    *  Stackweaver versions v202404-2 and earlier support between 3-36 characters
    *  Stackweaver versions v202405-1 and later support between 3-40 characters
* `organization` - (Optional) Name of the organization. If omitted, organization must be defined in the provider config.
* `description` - (Optional) A description for the project.
* `auto_destroy_activity_duration` - A duration string for all workspaces in the project, representing time after each workspace's activity when an auto-destroy run will be triggered.
* `tags` - (Optional) A map of key-value tags to add to the project.
* `ignore_additional_tags` - (Optional) Explicitly ignores `tags`
_not_ defined by config so they will not be overwritten by the configured
tags. This creates exceptional behavior in Terraform with respect
to `tags` and is not recommended. This value must be applied before it
will be used.

The following Stackweaver settings need Stackweaver 5.130.0 or later. Each is optional: leaving one out
of the configuration keeps the value the project has on the server, so a configuration written for
Terraform Enterprise never changes them. To make the project inherit from its organization again, set
the reset value.

* `tofu_version` - (Optional) The OpenTofu version the project's workspaces use when they set none. Reset value: `""`.
* `run_timeout` - (Optional) The run timeout in seconds, from `0` to `86400`, that the project's workspaces and job templates inherit when they set none. Reset value: `0`.
* `tofu_run_image_id` - (Optional) The ID of the run image the project's OpenTofu runs run in. Reset value: `""`.
* `ansible_run_image_id` - (Optional) The ID of the run image the project's Ansible jobs run in. Reset value: `""`.
* `identity_binding_id` - (Optional) The ID of the identity binding the project's runs and jobs use. Reset value: `""`.
* `provider_lock_mode` - (Optional) `readonly` makes the project's OpenTofu runs use only the committed `.terraform.lock.hcl`. Reset value: `inherit`, which takes the mode of the organization.
* `ansible_image_collections` - (Optional) A set of collections, each written `namespace.name`, that the project's Ansible jobs take from the job image instead of from the repository's requirements. At most 50. The project does not inherit it; reset value: `[]`, which clears it. It needs Stackweaver 5.184.0 or later.

When Stackweaver refuses one of these settings while the project is created, the apply still creates
the project and reports the refusal as a warning; the next plan shows the setting as an in-place
update.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The project ID.

## Import

Projects can be imported using an identity. For example:

```hcl
import {
  to = stackweaver_project.test
  identity = {
    id       = "prj-12345678"
    hostname = "app.terraform.io"
  }
}
```

Projects can be imported using the Terraform CLI; use `<PROJECT ID>` as the import ID. For example:

```shell
terraform import stackweaver_project.test prj-niVoeESBXT8ZREhr
```
