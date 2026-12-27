---
layout: "stackweaver"
page_title: "Stackweaver: stackweaver_vcs_connection_health"
subcategory: "VCS"
description: |-
  Reads the health of a VCS connection: its status, the requests left and the last webhook and poll.
---

# Data Source: stackweaver_vcs_connection_health

Use this data source to read how Stackweaver's calls to the VCS provider go for a connection, for
example to check it before you rely on it. This is a native Stackweaver data source with no
`terraform-provider-tfe` equivalent.

## Example Usage

```hcl
data "stackweaver_vcs_connection" "github" {
  organization = "my-org"
  vcs_provider = "github"
  account_name = "my-github-org"
}

data "stackweaver_vcs_connection_health" "github" {
  vcs_connection_id = data.stackweaver_vcs_connection.github.id
}

check "github_connection" {
  assert {
    condition     = data.stackweaver_vcs_connection_health.github.status != "failing"
    error_message = "GitHub refuses the VCS connection's credential, or its calls keep failing."
  }
}
```

## Argument Reference

* `vcs_connection_id` - (Required) ID of the VCS connection.

## Attributes Reference

In addition to the argument above, the following attributes are exported. A value that is not known
yet is null. Times are in RFC 3339 format.

* `id` - The VCS connection's ID.
* `status` - Health of the connection:
  * `healthy` - The provider answers the connection.
  * `degraded` - The last call failed, or a tenth or less of the request limit is left.
  * `exhausted` - The provider refuses more requests until its limit resets.
  * `failing` - The provider refuses the credential, or calls keep failing.
  * `unknown` - Stackweaver has not called the provider with the connection yet.
* `rate_limit` - Requests the provider allows per window. Null when the provider reports no limit.
* `rate_remaining` - Requests left in the current window.
* `rate_reset_at` - When the window resets.
* `rate_observed_at` - When the provider last reported its limit.
* `last_success_at` - When a call to the provider last succeeded.
* `last_error_class` - Class of the last failed call: `auth`, `rate_limited`, `not_found`, `server`
  or `network`.
* `last_error_status` - HTTP status of the last failed call.
* `last_error_at` - When a call to the provider last failed.
* `last_webhook_at` - When a webhook last arrived.
* `last_poll_at` - When a repository of the connection was last polled.
* `polling_enabled` - Whether the Stackweaver installation polls repositories.
* `poll_target_count` - Number of repositories followed through the connection.
