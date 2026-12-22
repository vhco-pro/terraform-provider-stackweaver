---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_platform_admin"
subcategory: "Platform"
description: |-
  Grants a user the platform administrator role.
---

# stackweaver_platform_admin

Grants a user the platform administrator role, and revokes it when the resource is destroyed. A
platform administrator manages the whole installation, above any organization. This is a native
Stackweaver resource with no `terraform-provider-tfe` equivalent.

~> **Important:** This resource needs a user token minted with the platform administrator checkbox,
belonging to a platform administrator. Any other token, such as an organization token or a user token
without that checkbox, fails at plan with an error that names the token you need.

The user must have signed in to Stackweaver once. An administrator the deployment declares (through
`STACKWEAVER_PLATFORM_ADMINS`, or the bootstrap administrator) cannot be managed: planning such a user
fails, because the API refuses to revoke a declared administrator.

## Example Usage

```hcl
provider "stackweaver" {
  hostname = "stackweaver.example.com"
  token    = var.platform_admin_token
}

resource "stackweaver_platform_admin" "ops" {
  email = "ops@example.com"
}
```

## Argument Reference

The following arguments are supported:

* `email` - (Required) Email address of the user, one full address. It is compared without regard to
  letter case, so changing only the case plans no change. Another user's address replaces the resource,
  which revokes the role from the old user and grants it to the new one. The managed user's own new
  address updates in place. When you change `email` on an existing resource, its value must be known at
  plan.

Terraform identifies the user by `user_id`, so the role stays managed when the user's address changes in
the identity provider. The next plan then shows the new address against the one in your configuration.
Set `email` to the new address to keep managing the user. If you leave the old address and another user
has it, the plan shows the role moving to that user; if nobody has it, the plan fails.

Replacing the resource without changing the user, with `-replace` or `replace_triggered_by`, fails at plan,
because it could revoke the role that it grants. Leave this resource out of such triggers.

When an apply grants a user the role before it destroys another object for the same user, the user keeps the
role and the destroy shows a warning. This covers a tainted resource with `create_before_destroy`. It works
only when the same provider configuration handles both and the apply is not interrupted between them.
Otherwise the user can lose the role. A new plan with a refresh then shows the grant, and applying it with a
token that still has the role restores it.

Terraform replaces a tainted resource without that check at plan. Without `create_before_destroy` it revokes
the role first, so if the provider uses that user's own token, it cannot grant the role again. Run
`terraform untaint` instead.

On an installation with 100 or more platform administrators, a refresh fails when it can neither find the
user nor show that the user lost the role. Try again, or use `terraform state rm` if you know that the user
is no longer an administrator.

## Attributes Reference

In addition to all arguments above, the following attributes are exported:

* `id` - The user's ID.
* `user_id` - The user's ID.
* `declared` - Whether the deployment declares the user a platform administrator. It is `true` only
  when the deployment started declaring a user this resource manages. Such a user keeps the role when
  the resource is destroyed, and the destroy removes the resource from state with a warning.

Granting the role to a user who is already a platform administrator succeeds, so an existing
administrator can be brought under management. Destroying the resource for a user who is no longer an
administrator also succeeds.

## Import

Platform administrators can be imported by email. For example:

```shell
terraform import stackweaver_platform_admin.ops ops@example.com
```
