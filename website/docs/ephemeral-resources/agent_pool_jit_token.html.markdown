---
layout: "stackweaver"
page_title: "Stackweaver: Ephemeral: stackweaver_agent_pool_jit_token"
subcategory: "Runners"
description: |-
  Mints a just-in-time launcher registration token for an agent pool.
---

# Ephemeral: stackweaver_agent_pool_jit_token

Mints a just-in-time launcher registration token for an agent pool. The token registers one
launcher once, for example a single-job launcher started per job, and expires after a short
lifetime.

Each time Terraform opens the ephemeral resource it mints a new token. Neither the resource nor the
token is stored in Terraform state.

Minting a token needs an organization API key with the `runner:register` scope on the pool's
organization, an agent token of the pool, or a user who manages agent pools.

This is a native Stackweaver ephemeral resource with no Terraform Enterprise equivalent.

~> **NOTE:** Ephemeral resources need Terraform 1.10 or later. [Learn more](https://developer.hashicorp.com/terraform/language/v1.10.x/resources/ephemeral).

## Example Usage

```hcl
ephemeral "stackweaver_agent_pool_jit_token" "launcher" {
  agent_pool_id = stackweaver_agent_pool.aks.id
  expires_in    = 600
}
```

Pass the token to the launcher through an ephemeral reference, such as a write-only argument or a
provisioner, so it never reaches state.

## Argument Reference

The following arguments are supported:

* `agent_pool_id` - (Required) ID of the agent pool the launcher registers with.
* `expires_in` - (Optional) Lifetime of the token in seconds, from 1 to 3600. When omitted, the token lives for ten minutes.

## Attributes Reference

This ephemeral resource exports the following attributes in addition to the arguments above:

* `token` - The registration token. This value is sensitive and is not stored in state.
* `expires_at` - When the token expires, in RFC 3339 format.
