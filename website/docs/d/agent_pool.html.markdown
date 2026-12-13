---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_agent_pool"
description: |-
  Get information on an agent pool.
---

# Data Source: stackweaver_agent_pool

Use this data source to get information about an agent pool.

## Example Usage

```hcl
data "stackweaver_agent_pool" "test" {
  name          = "my-agent-pool-name"
  organization  = "my-org-name"
}
```

## Argument Reference

The following arguments are supported:

* `name` - (Required) Name of the agent pool.
* `organization` - (Required) Name of the organization.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The agent pool ID.
* `allowed_project_ids` - The set of project IDs that have permission to use the agent pool.
* `allowed_workspace_ids` - The set of workspace IDs that have permission to use the agent pool.
* `excluded_workspace_ids` - The set of workspace IDs that are excluded from the scope of the agent pool.
* `organization_scoped` - Whether or not the agent pool can be used by all workspaces in the organization.
* `keep_failed_jobs_for` - How long, in seconds, a failed job's container or pod is kept for inspection.
* `cpu_limit` - Each job's CPU limit. Empty when unset.
* `memory_limit` - Each job's memory limit. Empty when unset.
* `limits_required` - Whether a job is refused a placement that cannot enforce its limits.
* `local_readthrough` - Whether the pool's launchers keep a node-local, read-only copy of the organization's cache for their jobs.
* `pending_by_engine` - Map of the pool's waiting work by the engine it needs, with the keys `tofu`, `ansible` and `any` (work any launcher takes, such as snapshot syncs).
* `capacity` - How many jobs the pool's online launchers take at once.
* `in_flight` - Jobs the pool's launchers hold now.
* `headroom` - How many more jobs the pool's launchers can take now.

The queue depth (`pending_by_engine`, `capacity`, `in_flight` and `headroom`) needs more access than
the rest of the pool:

* A user's own credential needs permission to manage the organization's agent pools.
* A scoped organization API key needs the `runner:register` scope on the pool's organization, and its
  owner needs permission to manage the organization's agent pools.
* An agent token must belong to the pool.

When Stackweaver refuses the queue depth, or cannot return it (a server error or a lost response),
the data source still returns the pool and its settings, leaves the queue-depth attributes null and
returns a warning with the reason. If the pool is found but its settings cannot be read, the data
source returns the pool with the settings and the queue depth null and a warning. A failure to find
the pool still fails the lookup.
