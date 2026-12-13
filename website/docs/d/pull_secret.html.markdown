---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_pull_secret"
subcategory: "Runners"
description: |-
  Reads a pull Secret by ID, or by name within an agent pool.
---

# Data Source: stackweaver_pull_secret

Use this data source to read a pull Secret by its ID, or by its name within an agent pool.

This is a native Stackweaver data source with no Terraform Enterprise equivalent.

## Example Usage

By name:

```hcl
data "stackweaver_pull_secret" "ghcr" {
  agent_pool_id = stackweaver_agent_pool.aks.id
  name          = "ghcr"
}
```

By ID:

```hcl
data "stackweaver_pull_secret" "by_id" {
  id = "9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d"
}
```

## Argument Reference

Set either `id`, or `name` together with `agent_pool_id`:

* `id` - (Optional) ID of the pull Secret. Conflicts with `name` and `agent_pool_id`.
* `name` - (Optional) Name of the pull Secret. Requires `agent_pool_id`.
* `agent_pool_id` - (Optional) ID of the agent pool to find `name` in.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the pull Secret.
* `name` - Name of the pull Secret in Stackweaver.
* `agent_pool_id` - ID of the agent pool the pull Secret belongs to.
* `secret_name` - Name of the Kubernetes Secret.
* `registry` - The registry host.
* `registry_credential_id` - ID of the registry credential Stackweaver builds the Secret from. Null when there is none.
* `reference` - Whether the Secret is declared outside Stackweaver.
* `declared_externally` - Whether the pull Secret is declared outside Stackweaver.
* `external_manager` - The tool that declares the pull Secret when it is declared outside Stackweaver. Null otherwise.
* `object_present` - Whether the launcher reports the Secret present. Null until it reports.
