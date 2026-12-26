---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_identity_binding"
subcategory: "Runners"
description: |-
  Looks an identity binding up by name across an organization's agent pools and its hosted capacity.
---

# Data Source: stackweaver_identity_binding

Use this data source to look an identity binding up by name across an organization's agent pools
and its hosted capacity.

When more than one binding has the name, set `agent_pool_id` or `hosted` to choose one. The lookup
fails when no binding matches, and when several match it lists the pool of each.

This is a native Stackweaver data source with no Terraform Enterprise equivalent.

## Example Usage

```hcl
data "stackweaver_identity_binding" "deployer" {
  organization = "my-org"
  name         = "deployer"
}
```

Choosing the binding of one pool:

```hcl
data "stackweaver_identity_binding" "deployer_aks" {
  organization  = "my-org"
  name          = "deployer"
  agent_pool_id = stackweaver_agent_pool.aks.id
}
```

Choosing the hosted capacity's binding:

```hcl
data "stackweaver_identity_binding" "hosted" {
  organization = "my-org"
  name         = "default"
  hosted       = true
}
```

## Argument Reference

The following arguments are supported:

* `organization` - (Required) Name of the organization.
* `name` - (Required) Name of the binding.
* `agent_pool_id` - (Optional) ID of the binding's agent pool. Conflicts with `hosted`.
* `hosted` - (Optional) Left out, the lookup considers every binding of the name. `true` chooses the hosted capacity's binding, and `false` only customer pools' bindings; if several customer bindings still match, set `agent_pool_id` in its place. Conflicts with `agent_pool_id`.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the identity binding.
* `agent_pool_id` - ID of the binding's agent pool. For the hosted capacity's binding, the ID of the organization's hosted pool.
* `hosted` - Whether the binding is the hosted capacity's.
* `mechanism` - The workload identity mechanism.
* `service_account` - The Kubernetes ServiceAccount the job pod runs as.
* `annotations` - Annotations on the ServiceAccount. Null when there are none.
* `per_job_sa` - Whether each job gets its own clone of the ServiceAccount.
* `reference` - Whether the ServiceAccount is declared outside Stackweaver.
* `declared_externally` - Whether the binding is declared outside Stackweaver.
* `external_manager` - The tool that declares the binding when it is declared outside Stackweaver. Null otherwise.
* `object_present` - Whether the launcher reports the ServiceAccount present. Null until it reports.
* `deployment_managed` - Whether the binding comes from the deployment's configuration.
* `azure_subscription_id` - The Azure subscription that runs, jobs and syncs with the binding get. Null when the binding has none.
