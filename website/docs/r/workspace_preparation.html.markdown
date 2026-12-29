---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_workspace_preparation"
description: |-
  Manages the generator tool of a workspace, such as CDK Terrain or a command of your own.
---

# stackweaver_workspace_preparation

Manages the generator tool of a workspace. The tool runs before the plan and produces the
configuration the run applies, from code in the workspace's repository. Stackweaver offers CDK
Terrain, and a `custom` tool that runs a command of your own in an OpenTofu run image of the
organization.

The resource sets the tool, where it starts and what it runs. Destroying it removes the tool and
every setting that belongs to it, and leaves the workspace in place.

Declare at most one `stackweaver_workspace_preparation` per workspace. It is a separate resource and
not an argument of [`stackweaver_workspace`](workspace.html), which keeps the Terraform Enterprise
arguments of that resource unchanged.

Managing the tool of a workspace needs a Stackweaver release that supports generator tools. Against an
older API, reading it fails with a 404. It also needs permission to administer the workspace.

This is a native Stackweaver resource with no Terraform Enterprise equivalent.

## Example Usage

CDK Terrain, started in the `infra` directory of the repository:

```hcl
resource "stackweaver_workspace" "app" {
  organization      = "my-org-name"
  name              = "app"
  working_directory = "cdktn.out/stacks/app"
}

resource "stackweaver_workspace_preparation" "app" {
  workspace_id = stackweaver_workspace.app.id
  tool         = "cdk-terrain"
  directory    = "infra"
}
```

A command of your own, in a run image of the organization:

```hcl
resource "stackweaver_run_image" "generator" {
  organization = "my-org-name"
  name         = "generator"
  kind         = "tofu"
  image        = "registry.example.com/platform/generator:1"
}

resource "stackweaver_workspace_preparation" "custom" {
  workspace_id = stackweaver_workspace.app.id
  tool         = "custom"
  directory    = "infra"
  command      = "make synth"
  run_image_id = stackweaver_run_image.generator.id
}
```

## Argument Reference

The following arguments are supported:

* `workspace_id` - (Required) ID of the workspace. Changing it replaces the resource.
* `tool` - (Required) The generator tool: `cdk-terrain` or `custom`. Stackweaver lists the tools it
  knows at `GET /api/v2/preparation-tools`, and refuses any other value with an explanation.
* `directory` - (Optional) Where the tool starts, relative to the repository root. Defaults to an
  empty string, the repository root. Write a clean path such as `infra/app`: no leading `/` or `./`,
  no trailing `/` and no `..`, because Stackweaver stores the cleaned path and any other spelling
  would plan a change on every run. The working directory of the workspace must be set, and must not
  be or contain this directory.
* `command` - (Optional) The command that generates the configuration. Defaults to an empty string,
  which runs the command of the project's language. Required for the `custom` tool. It must not start
  or end with whitespace, because Stackweaver trims it.
* `run_image_id` - (Optional) ID of an OpenTofu run image of the organization, as a canonical
  lowercase UUID. Required for the `custom` tool. Removing it from the configuration removes the
  image from the workspace.

Terraform refuses at plan time a `custom` tool without a `command` or a `run_image_id`, and a
`directory` that is not a clean relative path. When Stackweaver refuses a change, for example a
directory inside the workspace's working directory, the error shows its reason.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The workspace's ID.
* `resolved_command` - The command the last preparation ran. Empty until a preparation has run.
* `resolved_image` - The image the last preparation ran in. Empty until a preparation has run.
* `language` - The language the last preparation detected. Empty until a preparation has run.

These three change when a run prepares the workspace, without any change in the configuration.

A workspace without a tool, because someone removed it outside Terraform, makes the next plan
create the resource again.

## Import

Import the settings of a workspace by the workspace's ID:

```shell
terraform import stackweaver_workspace_preparation.app ws-8f3c2a1b9d4e5f60
```
