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

* `agent_pool_id` - (Required) ID of the agent pool the binding belongs to. Changing it replaces the binding.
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

To move consumers to a new binding without that fallback:

1. Add the new binding in its own resource block, with its own name.
2. Point each consumer's `identity_binding_id` at the new binding, and apply.
3. Remove the old binding's block, and apply.

This works when the new binding is on the same pool as the consumers. A consumer selects only a
binding of the pool it runs on, and the provider changes a workspace's pool and its binding in
separate requests, so moving a workspace to a binding on another pool passes through the fallback.
Make each step its own apply:

1. Set the workspace's `identity_binding_id = ""`. Removing the argument keeps the stored selection;
   `""` resets it, and the workspace runs with the binding its project or organization selects, or
   with none.
2. Read what the workspace now resolves with the `stackweaver_effective_settings` data source
   (`object = "workspace"`): `settings.identity_binding_id.value` and its `level`. If it is a project
   or organization binding on the old pool, Stackweaver refuses the pool change. Set that level's
   `identity_binding_id = ""`, or a binding the new pool offers, first. That changes it for every
   workspace that inherits it.
3. Change the workspace's `agent_pool_id`.
4. Set the workspace's `identity_binding_id` to the new pool's binding.

## Import

Identity bindings can be imported by ID. For example:

```shell
terraform import stackweaver_identity_binding.deployer 6f1c2e8a-3b4d-4e5f-8a9b-0c1d2e3f4a5b
```
