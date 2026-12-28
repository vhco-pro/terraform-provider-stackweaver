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

  azure_subscription_id = "11111111-1111-1111-1111-111111111111"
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
* `azure_subscription_id` - (Optional) The Azure subscription (a UUID) that runs, jobs and syncs with this binding get, unless they bring an Azure identity or a subscription of their own. Only for the mechanism `azure-workload-identity`; on another one the plan fails. It is not a secret. Stackweaver's [identity bindings guide](https://stackweaver.sh/docs/user-guides/launchers/identity-bindings-and-pull-secrets) lists what gets it. It needs Stackweaver 5.184.0 or later.
* `reference` - (Optional) Whether the ServiceAccount is declared outside Stackweaver, which then only refers to it. Defaults to `false`.

Removing an optional argument from the configuration clears it on the server.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the identity binding.
* `declared_externally` - Whether the binding is declared outside Stackweaver, for example by the deployment's chart.
* `external_manager` - The tool that declares the binding when it is declared outside Stackweaver. Null otherwise.
* `object_present` - Whether the pool's launcher reports the ServiceAccount present. Null until the launcher reports.

A binding declared outside Stackweaver refuses any change to `mechanism`, `service_account`, `annotations`, `per_job_sa` or `reference`; change it where it is declared. It can still be renamed, and its `azure_subscription_id` can be changed.

`name` and `service_account` must not be empty or start or end with whitespace, because Stackweaver trims them.

## Replacing a binding

Deleting a binding clears it from every workspace, project, organization, job template, inventory source and inventory that selected it, and each of them falls back to the binding of the next level up, or to none. Changing `agent_pool_id` deletes the binding through its replacement in the same way.

Terraform can change these selections with this provider:

* `identity_binding_id` on `stackweaver_workspace`, `stackweaver_project` and `stackweaver_organization`.
* `identity_binding_id` on `stackweaver_ansible_job_template`, `stackweaver_ansible_inventory_source` and a VCS `stackweaver_ansible_inventory`.

To replace a binding on the same pool without the fallback, pause other writes to selections before
step 1. Only you may change selections until deletion succeeds.

1. Record every selection of the old binding before you change anything:
   * Projects and organizations: read their selection directly, as `identity_binding_id` of the
     `stackweaver_project` or `stackweaver_organization` resource, or `identity-binding-id` from
     `GET /api/v2/projects/:id` or `GET /api/v2/organizations/:name`.
   * Workspaces, job templates, inventory sources and inventories: read the
     `stackweaver_effective_settings` data source (`object` of `workspace`, `job_template`,
     `inventory_source` or `inventory`), which covers only these objects, and note each one whose
     `settings.identity_binding_id.value` is the old binding, with its `level`.
2. Add the new binding in its own resource block, with its own name and its own `service_account`
   name, never the old binding's, and apply. Staging it then cannot change the account jobs on the
   old binding use, and both identities exist side by side until you switch. Prepare its
   identity, its ServiceAccount and the cloud trust for it, as Stackweaver's
   [identity bindings guide](https://stackweaver.sh/docs/user-guides/launchers/identity-bindings-and-pull-secrets) describes, and confirm that a job using the new binding
   authenticates as intended before you switch any consumer.
3. Change each selection where it is made: a project's or organization's, and an object whose
   `level` is its own. An object whose `level` is `project` or `organization` inherits the binding:
   leave it alone, it follows the change of that level.
4. Read every recorded selection again the same way, inherited ones included. Each must now be the
   new binding's ID, at the same `level` as before, not just something other than the old one.
5. Right before the delete, check every project, organization, workspace, job template, inventory
   source and inventory again, including any consumer missing from the first check. Confirm that
   nothing selects the old binding. Deleting it clears every selection that exists at that moment.
6. Remove the old binding's block and apply. Resume other writes only after the delete succeeds.

### Moving a workspace to another pool

A workspace selects only a binding of the pool it runs on. Change its `agent_pool_id` and its
`identity_binding_id` together, in the same apply, and set `execution_mode = "agent"` in that apply
unless the workspace's own `execution_mode` is already `agent`: the provider sends all three to
Stackweaver in one request, so the workspace moves to the new pool's binding without falling back.

A workspace can run on an agent pool through its project's or organization's default execution
settings while its own `execution_mode` stays `remote`; without `execution_mode = "agent"` the move
fails with "agent-pool-id needs execution-mode agent". A workspace that selects no binding of its
own runs with its project's or organization's binding, and Stackweaver refuses a change of its pool
alone while that binding is on the old pool: give the workspace its own binding of the new pool in
the same apply. Do not move a project's or organization's binding to another pool before the
workspaces that inherit it have moved, or their runs are refused.

### Ansible consumers on another pool

Moving job templates, inventory sources and inventories to a binding on another pool depends on how
Stackweaver places Ansible work, which this provider does not drive. Stackweaver's documentation
describes it; see [michielvha/stackweaver#1328](https://github.com/michielvha/stackweaver/issues/1328).

## Import

Identity bindings can be imported by ID. For example:

```shell
terraform import stackweaver_identity_binding.deployer 6f1c2e8a-3b4d-4e5f-8a9b-0c1d2e3f4a5b
```
