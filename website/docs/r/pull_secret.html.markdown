---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_pull_secret"
subcategory: "Runners"
description: |-
  Manages a pull Secret: the Kubernetes registry Secret an agent pool pulls run images with.
---

# stackweaver_pull_secret

Manages a pull Secret on a customer agent pool: Stackweaver's record of the Kubernetes registry
Secret the pool's jobs pull their run images with. The pool's launcher either creates the Secret
from a registry credential of the organization, or refers to a Secret declared elsewhere.

Destroying the resource deletes the Stackweaver record only. A Kubernetes Secret the launcher created
stays in the cluster, holding the registry credential; remove it with your cluster tooling once no
job needs it. A Secret declared elsewhere (`reference = true`) is never touched.

This is a native Stackweaver resource with no Terraform Enterprise equivalent.

## Example Usage

A Secret Stackweaver creates from a registry credential:

```hcl
resource "stackweaver_pull_secret" "ghcr" {
  agent_pool_id          = stackweaver_agent_pool.aks.id
  name                   = "ghcr"
  secret_name            = "ghcr-pull"
  registry               = "ghcr.io"
  registry_credential_id = "3d2c1b0a-9f8e-4d7c-8b6a-5f4e3d2c1b0a"
}
```

A Secret declared outside Stackweaver:

```hcl
resource "stackweaver_pull_secret" "internal" {
  agent_pool_id = stackweaver_agent_pool.aks.id
  name          = "internal"
  secret_name   = "internal-registry"
  registry      = "registry.example:5000"
  reference     = true
}
```

## Argument Reference

The following arguments are supported:

* `agent_pool_id` - (Required) ID of the agent pool the pull Secret belongs to. Changing it replaces the pull Secret. It must be a canonical lowercase UUID, as Stackweaver returns it; another spelling fails at plan.
* `name` - (Required) Name of the pull Secret in Stackweaver.
* `secret_name` - (Required) Name of the Kubernetes Secret.
* `registry` - (Required) The registry host, such as `ghcr.io` or `registry.example:5000`.
* `registry_credential_id` - (Optional) ID of the registry credential Stackweaver builds the Secret from. Required unless `reference` is `true`, and checked at plan. It must not be empty when set. To remove it, set `reference = true` in the same change. It must be a canonical lowercase UUID, as Stackweaver returns it; another spelling fails at plan.
* `reference` - (Optional) Whether the Secret is declared outside Stackweaver, which then only refers to it. Defaults to `false`.

`name`, `secret_name` and `registry` must not be empty or start or end with whitespace, because Stackweaver trims them.

A pull Secret declared outside Stackweaver refuses any change to `secret_name`, `registry`, `registry_credential_id` or `reference`; change it where it is declared.

Removing an optional argument from the configuration clears it on the server.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The ID of the pull Secret.
* `declared_externally` - Whether the pull Secret is declared outside Stackweaver.
* `external_manager` - The tool that declares the pull Secret when it is declared outside Stackweaver. Null otherwise.
* `object_present` - Whether the pool's launcher reports the Secret present. Null until the launcher reports.

## Import

Pull Secrets can be imported by ID. For example:

```shell
terraform import stackweaver_pull_secret.ghcr 9a8b7c6d-5e4f-4a3b-8c2d-1e0f9a8b7c6d
```
