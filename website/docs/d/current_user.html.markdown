---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_current_user"
description: |-
  Get information on the current user associated with the API token.
---

# Data Source: stackweaver_current_user

Use this data source to get information about the current user associated with the API token used to configure the provider. When authenticated with a team or organization token, Stackweaver returns a synthetic service user rather than a real user account, so attributes like `email` and `username` will not reflect a real person.

## Example Usage

```hcl
data "stackweaver_current_user" "current" {}

output "email" {
  value = data.stackweaver_current_user.current.email
}
```

A common use case is dynamically referencing the invoking user, for example when bootstrapping organization membership to avoid a conflict with the implicit owner:

```hcl
data "stackweaver_current_user" "current" {}

resource "stackweaver_organization_membership" "owner" {
  organization = "my-org"
  email        = data.stackweaver_current_user.current.email
}
```

A configuration can also check the caller's platform role before it manages platform administrators:

```hcl
data "stackweaver_current_user" "current" {}

check "platform_admin_token" {
  assert {
    condition     = data.stackweaver_current_user.current.is_site_admin
    error_message = "This configuration needs a platform administrator's token."
  }
}
```

## Argument Reference

This data source does not require any arguments.

## Attributes Reference

In addition to the arguments above, the following attributes are exported:

* `id` - The ID of the user.

* `username` - The username of the current user.

* `email` - The email address of the current user.

* `avatar_url` - Avatar URL of the current user.

* `is_service_account` - Whether the current user is a service account.

* `is_site_admin` - Whether the current user is a platform administrator.

* `platform_admin_declared` - Whether the deployment declares the current user a platform
  administrator. A declared administrator cannot be revoked through the API or managed with
  `stackweaver_platform_admin`.

* `can_create_organizations` - Whether the current user may create organizations, as the platform's
  organization creation setting allows.
