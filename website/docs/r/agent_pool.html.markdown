---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_agent_pool"
description: |-
  Manages agent pools
---

# stackweaver_agent_pool

An agent pool represents a group of agents, often related to one another by sharing a common
network segment or purpose. A workspace may be configured to use one of the organization's agent
pools to run remote operations with isolated, private, or on-premises infrastructure.

## Example Usage

Basic usage:

```hcl
resource "stackweaver_organization" "test-organization" {
  name  = "my-org-name"
  email = "admin@company.com"
}

resource "stackweaver_agent_pool" "test-agent-pool" {
  name         = "my-agent-pool-name"
  organization = stackweaver_organization.test-organization.name
  organization_scoped = true
}
```

With job limits and failed-job retention:

```hcl
resource "stackweaver_agent_pool" "aks" {
  name                 = "aks"
  organization         = "my-org-name"
  cpu_limit            = "2"
  memory_limit         = "4Gi"
  limits_required      = true
  keep_failed_jobs_for = 3600
  local_readthrough    = true
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the agent pool.
* `organization` - (Optional) Name of the organization. If omitted, organization must be defined in the provider config.
* `organization_scoped` - (Optional) Whether or not the agent pool is scoped to all workspaces in the organization. Defaults to `true`. Should be `false` when limiting workspaces that can use the agent pool with the [stackweaver_agent_pool_allowed_workspaces](agent_pool_allowed_workspaces.html) resource.

The following Stackweaver settings are also supported. Each is optional and has no default, so a
configuration that does not name them, such as an existing `tfe_agent_pool` configuration, plans no
change.

* `keep_failed_jobs_for` - (Optional) How long, in seconds, a failed job's container or pod is kept for inspection. `0` removes it at once.
* `cpu_limit` - (Optional) Each job's CPU limit, as cores (`0.5`, `2`) or millicores (`500m`), at least `10m`.
* `memory_limit` - (Optional) Each job's memory limit, as bytes or a number with `Ki`, `Mi`, `Gi`, `Ti`, `K`, `M`, `G` or `T` (`512Mi`, `2Gi`), at least `6Mi`.
* `limits_required` - (Optional) Whether a job is refused a placement that cannot enforce its limits. Needs `cpu_limit` or `memory_limit`.
* `local_readthrough` - (Optional) Whether the pool's launchers keep a node-local, read-only copy of the organization's cache for their jobs. A new pool has it on.

Removing one of these settings from the configuration keeps the value Stackweaver holds. To clear
a setting, set its reset value, which returns it to what a new pool has:

| Setting | Reset value |
|---------|-------------|
| `keep_failed_jobs_for` | `0` |
| `cpu_limit` | `""` |
| `memory_limit` | `""` |
| `limits_required` | `false` |
| `local_readthrough` | `true` |

`cpu_limit` and `memory_limit` must not start or end with whitespace, because Stackweaver trims
them; a whitespace-only value fails at plan instead of clearing the limit. Use `""` to reset one.

While `limits_required` is `true`, the pool needs at least one limit: clearing the last one is refused
with "limits-required needs a cpu-limit or a memory-limit". Set `limits_required = false` in the same
change, or keep the other limit.

The provider writes these settings in a separate request. A create sends the pool, then one request
with every setting you configured. An update that changes `name` or `organization_scoped` sends that
change, then one request with the settings that changed; an update of these settings alone sends only
that request. When the settings request fails after a create, the pool is still created, and the
apply returns one warning:

* If Stackweaver refused the settings, or the outcome of the request is unknown (a server error or a
  lost response), and the pool could be read back, the pool is saved with the values Stackweaver
  holds, and the next plan shows any setting that did not apply as an in-place update.
* If the pool could not be read back, including when Stackweaver does not find it right after
  creating it, it is saved with the configured values, which the warning names as not confirmed.
  Refresh it (`terraform apply -refresh-only`) before the next apply.

When a refresh reads the pool but not its settings, the pool keeps its last known settings and the
plan shows a warning that they are not confirmed; the next refresh reads them again.

If Stackweaver refuses the settings on an update, the apply fails.

## Attributes Reference

* `id` - The ID of the agent pool.
* `name` - The name of agent pool.
* `organization` - The name of the organization associated with the agent pool.
* `keep_failed_jobs_for`, `cpu_limit`, `memory_limit`, `limits_required`, `local_readthrough` - The values Stackweaver holds for the pool's settings.

## Import

Agent pools can be imported using an identity. For example:

```hcl
import {
  to = stackweaver_agent_pool.test
  identity = {
    id       = "apool-12345678"
    hostname = "app.terraform.io"
  }
}
```

Agent pools can be imported via the Terraform CLI; use `<AGENT POOL ID>` or `<ORGANIZATION NAME>/<AGENT POOL NAME>` as the import ID. For example:

```shell
terraform import stackweaver_agent_pool.test apool-rW0KoLSlnuNb5adB
```

```shell
terraform import stackweaver_agent_pool.test my-org-name/my-agent-pool-name
```
