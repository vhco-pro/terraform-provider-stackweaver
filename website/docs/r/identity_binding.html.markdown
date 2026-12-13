---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_identity_binding"
subcategory: "Runners"
description: |-
  Manages an identity binding: the Kubernetes ServiceAccount and cloud workload identity an agent pool offers its jobs.
---

# stackweaver_identity_binding

Manages an identity binding on a customer agent pool. A binding names the Kubernetes
ServiceAccount a job pod runs as and the cloud workload identity mechanism it uses, so jobs reach
the cloud without stored credentials.

This is a native Stackweaver resource with no Terraform Enterprise equivalent.

## Example Usage

An Azure workload identity binding:

```hcl
resource "stackweaver_agent_pool" "aks" {
  name         = "aks"
  organization = "my-org"
}

resource "stackweaver_identity_binding" "deployer" {
  agent_pool_id   = stackweaver_agent_pool.aks.id
  name            = "deployer"
  mechanism       = "azure-workload-identity"
  service_account = "stackweaver-deployer"

  annotations = {
    "azure.workload.identity/client-id" = "00000000-0000-0000-0000-000000000000"
  }
}
```

A binding that refers to a ServiceAccount declared outside Stackweaver:

```hcl
resource "stackweaver_identity_binding" "gke" {
  agent_pool_id   = stackweaver_agent_pool.aks.id
  name            = "gke-runner"
  mechanism       = "gcp-workload-identity"
  service_account = "runner"
  reference       = true
}
```

## Argument Reference

The following arguments are supported:

* `agent_pool_id` - (Required) ID of the agent pool the binding belongs to. Changing it replaces the binding. It must be a canonical lowercase UUID, as Stackweaver returns it; another spelling fails at plan.
* `name` - (Required) Name of the binding, unique within the pool.
* `mechanism` - (Required) The workload identity mechanism. One of `aws-irsa`, `aws-pod-identity`, `azure-workload-identity` or `gcp-workload-identity`.
* `service_account` - (Required) Name of the Kubernetes ServiceAccount the job pod runs as.
* `annotations` - (Optional) Map of annotations on the ServiceAccount, such as the Azure client id or the AWS role ARN. When set it needs at least one entry. Stackweaver requires `azure.workload.identity/client-id` for `azure-workload-identity` and `eks.amazonaws.com/role-arn` for `aws-irsa` when it creates the ServiceAccount (`reference = false`, or `per_job_sa = true`). Remove the argument to clear the annotations.
* `per_job_sa` - (Optional) Whether each job gets its own clone of the ServiceAccount. Defaults to `false`.
* `reference` - (Optional) Whether the ServiceAccount is declared outside Stackweaver, which then only refers to it. Defaults to `false`.

Removing an optional argument from the configuration clears it on the server.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the identity binding.
* `declared_externally` - Whether the binding is declared outside Stackweaver, for example by the deployment's chart.
* `external_manager` - The tool that declares the binding when it is declared outside Stackweaver. Null otherwise.
* `object_present` - Whether the pool's launcher reports the ServiceAccount present. Null until the launcher reports.

A binding declared outside Stackweaver refuses any change to `mechanism`, `service_account`, `annotations`, `per_job_sa` or `reference`; change it where it is declared. It can still be renamed.

`name` and `service_account` must not be empty or start or end with whitespace, because Stackweaver trims them.

## Replacing a binding

Deleting a binding clears it from every workspace, project, organization, job template, inventory source and inventory that selected it, and each of them falls back to the binding of the next level up, or to none. Changing `agent_pool_id` deletes the binding through its replacement in the same way.

Terraform can change these selections with this provider:

* `identity_binding_id` on `stackweaver_workspace`, `stackweaver_project` and `stackweaver_organization`.

A job template, an inventory source or a VCS inventory that selects a binding directly has no
provider argument for it in this version. Change those selections in the Stackweaver UI, or with the
API: `PATCH /api/v2/ansible/job-templates/:id`, `PATCH /api/v2/ansible/inventory-sources/:id` or
`PATCH /api/v2/ansible/inventories/:id` with the `identity-binding-id` attribute.

To move consumers to a new binding on the same pool without the fallback:

1. Record every selection of the old binding before you change anything:
   * Projects and organizations: read their selection directly, as `identity_binding_id` of the
     `stackweaver_project` or `stackweaver_organization` resource, or `identity-binding-id` from
     `GET /api/v2/projects/:id` or `GET /api/v2/organizations/:name`.
   * Workspaces, job templates, inventory sources and inventories: read the
     `stackweaver_effective_settings` data source (`object` of `workspace`, `job_template`,
     `inventory_source` or `inventory`), which covers only these objects, and note each one whose
     `settings.identity_binding_id.value` is the old binding, with its `level`.
2. Add the new binding in its own resource block, with its own name, and apply.
3. Change the selections where they are made, using the `level` you recorded:
   * A project's or organization's selection, and an object whose `level` is its own (`workspace`,
     `job-template`, `inventory-source` or `inventory`), selects the binding directly: point that
     selection at the new binding, with the provider arguments above or, for job templates, inventory
     sources and VCS inventories, the UI or API.
   * An object whose `level` is `project` or `organization` inherits the binding: leave it alone. It
     follows when you change that project or organization, and a selection written on it would stop
     it following later changes there.

   Only a VCS inventory can select a binding directly; Stackweaver refuses `identity-binding-id` on
   any other inventory, which always inherits from its project or organization.
4. Read every recorded selection again the same way, inherited ones included. Each must now be the
   new binding's ID, at the same `level` as before, not just something other than the old one: an
   empty value, a default or another binding means that consumer would run with a different identity.
5. Remove the old binding's block, and apply.

### Moving a workspace to another pool

A consumer selects only a binding of the pool it runs on. Change the workspace's `agent_pool_id` and
its `identity_binding_id` together, in the same apply, and set `execution_mode = "agent"` in that
apply unless the workspace's own `execution_mode` is already `agent`: the provider sends all three to
Stackweaver in one request, so the workspace moves to the new pool's binding without falling back.
This is the way to move a workspace, including one that inherits a binding from its project or
organization.

A workspace can run on an agent pool through its project's or organization's default execution
settings while its own `execution_mode` stays `remote`. Stackweaver refuses a pool for such a
workspace unless the same request sets the mode to `agent`, so without `execution_mode = "agent"` the
move fails with "agent-pool-id needs execution-mode agent".

A workspace that selects no binding of its own runs with the binding its project or organization
selects, and Stackweaver refuses a change of its pool alone while that binding is on the old pool.
Give the workspace its own binding of the new pool in the same apply.

Do not move the shared binding first. A project or organization binding applies to every workspace,
job template, inventory source and inventory that inherits it, and Stackweaver accepts a change there
without checking their pools. If it points at the new pool's binding, the consumers still on the old
pool get runs refused; if it is cleared, they fall back to the next level or to none. Before changing
or clearing a shared binding, read `stackweaver_effective_settings` for every workspace, job template,
inventory source and inventory under that project or organization, and move each one whose
`settings.identity_binding_id.level` is `project` or `organization` first.

A VCS inventory that keeps inheriting moves with the shared binding: its file syncs run on the pool
of the binding it resolves, so changing the project's or organization's binding moves them to the new
binding's pool. Before you change it, check for each such inventory:

* The new binding's pool lets the inventory use it: the pool is organization-scoped, or its
  `stackweaver_agent_pool_allowed_projects` include the inventory's project. Otherwise Stackweaver
  refuses the inventory's syncs, saying the binding "places this file sync on agent pool ..., which
  does not let the inventory's project use it".
* If the inventory's VCS connection holds a stored credential, the organization allows stored VCS
  credentials on agent pools (`allow_stored_vcs_credentials_on_agent_pools` on
  `stackweaver_organization`). Otherwise Stackweaver refuses its syncs on any agent pool.

## Import

Identity bindings can be imported by ID. For example:

```shell
terraform import stackweaver_identity_binding.deployer 6f1c2e8a-3b4d-4e5f-8a9b-0c1d2e3f4a5b
```
